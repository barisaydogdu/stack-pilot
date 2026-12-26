package git

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// File is one changed path. A file can have a staged and an unstaged change at
// the same time.
type File struct {
	// ID names the file in later requests. Clients never send paths.
	ID   string `json:"id"`
	Path string `json:"path"`
	From string `json:"original_path,omitempty"`
	// Staged and Unstaged are modified, added, deleted, renamed, copied,
	// type_changed or empty.
	Staged     string `json:"staged"`
	Unstaged   string `json:"unstaged"`
	Untracked  bool   `json:"untracked"`
	Conflicted bool   `json:"conflicted"`
	Submodule  bool   `json:"submodule,omitempty"`
	// Protected files can hold secrets and never show a diff.
	Protected bool `json:"protected"`
}

// Counts overlap, because one file can appear in several of them. Changed is
// the number of unique files.
type Counts struct {
	Changed    int `json:"changed"`
	Staged     int `json:"staged"`
	Unstaged   int `json:"unstaged"`
	Modified   int `json:"modified"`
	Untracked  int `json:"untracked"`
	Deleted    int `json:"deleted"`
	Renamed    int `json:"renamed"`
	Conflicted int `json:"conflicted"`
}

type Upstream struct {
	// State is tracking, none, unavailable or detached.
	State  string `json:"state"`
	Name   string `json:"name,omitempty"`
	Remote string `json:"remote,omitempty"`
	// Ahead and Behind compare with the locally known reference only.
	Ahead   *int       `json:"ahead"`
	Behind  *int       `json:"behind"`
	Fetched *time.Time `json:"last_fetch_at"`
}

type status struct {
	head, branch string
	detached     bool
	unborn       bool
	upstream     Upstream
	stashes      int
	files        []File
	counts       Counts
}

func short(id string) string { return id[:min(len(id), 7)] }

func identity(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

var changes = map[byte]string{'M': "modified", 'A': "added", 'D': "deleted", 'R': "renamed", 'C': "copied", 'T': "type_changed"}

// parseStatus reads git status --porcelain=v2 --branch --show-stash -z.
func parseStatus(b []byte) status {
	s := status{files: []File{}}
	records := strings.Split(string(b), "\x00")
	if n := len(records); n > 0 {
		records = records[:n-1] // text after the last NUL is incomplete
	}
	tracked := false
	for i := 0; i < len(records); i++ {
		line := records[i]
		if line == "" {
			continue
		}
		switch line[0] {
		case '#':
			key, value, _ := strings.Cut(strings.TrimPrefix(line, "# "), " ")
			switch key {
			case "branch.oid":
				if value == "(initial)" {
					s.unborn = true
				} else {
					s.head = value
				}
			case "branch.head":
				if value == "(detached)" {
					s.detached = true
				} else {
					s.branch = value
				}
			case "branch.upstream":
				s.upstream.Name = value
			case "branch.ab":
				ahead, behind, _ := strings.Cut(value, " ")
				a, e1 := strconv.Atoi(strings.TrimPrefix(ahead, "+"))
				z, e2 := strconv.Atoi(strings.TrimPrefix(behind, "-"))
				if e1 == nil && e2 == nil {
					s.upstream.Ahead, s.upstream.Behind, tracked = &a, &z, true
				}
			case "stash":
				s.stashes, _ = strconv.Atoi(value)
			}
		case '1', '2', 'u':
			fields := map[byte]int{'1': 9, '2': 10, 'u': 11}[line[0]]
			part := strings.SplitN(line, " ", fields)
			if len(part) != fields || len(part[1]) != 2 {
				continue
			}
			f := File{Path: part[fields-1], Submodule: part[2][0] == 'S'}
			if line[0] == '2' && i+1 < len(records) {
				i++
				f.From = records[i]
			}
			if line[0] == 'u' {
				f.Conflicted = true
			} else {
				f.Staged, f.Unstaged = changes[part[1][0]], changes[part[1][1]]
			}
			s.files = append(s.files, f)
		case '?':
			s.files = append(s.files, File{Path: line[2:], Untracked: true})
		}
	}
	for i := range s.files {
		f := &s.files[i]
		f.ID = identity(f.Path)
		f.Protected = secret(f.Path) || f.From != "" && secret(f.From)
		c := &s.counts
		c.Changed++
		for _, x := range []struct {
			hit bool
			n   *int
		}{
			{f.Staged != "", &c.Staged}, {f.Unstaged != "", &c.Unstaged}, {f.Untracked, &c.Untracked}, {f.Conflicted, &c.Conflicted},
			{f.Staged == "modified" || f.Unstaged == "modified" || f.Staged == "type_changed" || f.Unstaged == "type_changed", &c.Modified},
			{f.Staged == "deleted" || f.Unstaged == "deleted", &c.Deleted}, {f.Staged == "renamed" || f.Unstaged == "renamed", &c.Renamed},
		} {
			if x.hit {
				*x.n++
			}
		}
	}
	switch {
	case s.detached:
		s.upstream = Upstream{State: "detached"}
	case tracked:
		s.upstream.State = "tracking"
	case s.upstream.Name != "":
		s.upstream.State = "unavailable"
	default:
		s.upstream.State = "none"
	}
	return s
}

type Commit struct {
	Hash    string     `json:"hash"`
	Short   string     `json:"short_hash"`
	Author  string     `json:"author"`
	Time    *time.Time `json:"committed_at"`
	Subject string     `json:"subject"`
}

const commitFormat = "--format=%H%x00%an%x00%ct%x00%s"

func when(text string) *time.Time {
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return nil
	}
	t := time.Unix(n, 0).UTC()
	return &t
}

// parseCommits reads records of four NUL-terminated fields.
func parseCommits(b []byte) []Commit {
	list := []Commit{}
	f := strings.Split(string(b), "\x00")
	for i := 0; i+3 < len(f); i += 4 {
		if !objectID.MatchString(f[i]) {
			break
		}
		list = append(list, Commit{f[i], short(f[i]), f[i+1], when(f[i+2]), f[i+3]})
	}
	return list
}

type Stash struct {
	Index   int        `json:"index"`
	Hash    string     `json:"hash"`
	Message string     `json:"message"`
	Branch  string     `json:"branch"`
	Time    *time.Time `json:"created_at"`
}

var (
	objectID    = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	stashBranch = regexp.MustCompile(`^(?:WIP on|On) (.+?): `)
)

func parseStashes(b []byte) []Stash {
	list := []Stash{}
	f := strings.Split(string(b), "\x00")
	for i := 0; i+2 < len(f); i += 3 {
		if !objectID.MatchString(f[i]) {
			break
		}
		s := Stash{Index: len(list), Hash: f[i], Time: when(f[i+1]), Message: f[i+2]}
		if m := stashBranch.FindStringSubmatch(s.Message); m != nil && m[1] != "(no branch)" {
			s.Branch = m[1]
		}
		list = append(list, s)
	}
	return list
}

type Remote struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Web  string `json:"browser_url,omitempty"`
}

var scp = regexp.MustCompile(`^(?:[^@/:\s]+@)?([\w.-]+):([^:\s].*)$`)

// sanitize drops user information, queries and fragments. What cannot be
// parsed is hidden, because it could still contain a credential.
func sanitize(raw string) (display, web string) {
	if strings.Contains(raw, "::") {
		return "Custom remote helper", ""
	}
	if !strings.Contains(raw, "://") {
		if m := scp.FindStringSubmatch(raw); m != nil && !strings.Contains(m[2], "@") {
			return m[1] + "/" + strings.TrimSuffix(strings.TrimPrefix(m[2], "/"), ".git"), ""
		}
		if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, ".") || strings.HasPrefix(raw, "~") {
			return "Local path", ""
		}
		return "Hidden address", ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "Hidden address", ""
	}
	if u.Scheme == "file" {
		return "Local path", ""
	}
	if u.Host == "" {
		return "Hidden address", ""
	}
	clean := url.URL{Scheme: u.Scheme, Host: u.Host, Path: strings.TrimSuffix(path.Clean("/"+u.Path), ".git")}
	if u.Scheme == "http" || u.Scheme == "https" {
		web = clean.String()
	}
	return u.Host + clean.Path, web
}

// configuration is the part of the merged Git configuration that inspection
// needs. It exists in memory only.
type configuration struct {
	remotes []Remote
	// off disables content filters that the repository itself defines.
	off      [][2]string
	filtered bool
}

// parseConfig reads git config --show-scope -z --get-regexp. Each entry is
// scope NUL key newline value NUL.
func parseConfig(b []byte) configuration {
	c := configuration{remotes: []Remote{}}
	f := strings.Split(string(b), "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		key, value, _ := strings.Cut(f[i+1], "\n")
		if rest, ok := strings.CutPrefix(key, "remote."); ok {
			name := strings.TrimSuffix(rest, ".url")
			if name == rest || len(c.remotes) > 0 && c.remotes[len(c.remotes)-1].Name == name {
				continue
			}
			display, web := sanitize(value)
			c.remotes = append(c.remotes, Remote{name, display, web})
			continue
		}
		// Filters from the developer's own configuration, such as Git LFS,
		// are trusted. A repository must not choose a program for us.
		if strings.HasPrefix(key, "filter.") && (f[i] == "local" || f[i] == "worktree") {
			c.filtered = true
			value := ""
			if strings.HasSuffix(key, ".required") {
				value = "false"
			}
			c.off = append(c.off, [2]string{key, value})
		}
	}
	return c
}
