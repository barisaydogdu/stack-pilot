package git

import (
	"bytes"
	"strconv"
	"strings"
)

const (
	maxDiffBytes = 512 << 10
	maxDiffLines = 4000
	maxLine      = 2000
	maxFiles     = 2000
)

// Line has no number on the side where it does not exist.
type Line struct {
	Kind string `json:"kind"` // hunk, context, added, removed or note
	Old  int    `json:"old,omitempty"`
	New  int    `json:"new,omitempty"`
	Text string `json:"text"`
}

// Diff belongs to one file and exists only for one response.
type Diff struct {
	Path      string `json:"path"`
	From      string `json:"original_path,omitempty"`
	Added     int    `json:"added"`
	Removed   int    `json:"removed"`
	Binary    bool   `json:"binary"`
	Protected bool   `json:"protected"`
	Truncated bool   `json:"truncated"`
	Message   string `json:"message,omitempty"`
	Lines     []Line `json:"lines"`
}

func clip(text string) (string, bool) {
	text = strings.ToValidUTF8(strings.TrimSuffix(text, "\r"), "\uFFFD")
	if len(text) > maxLine {
		return strings.ToValidUTF8(text[:maxLine], "") + "…", true
	}
	return text, false
}

func span(text string) (int, bool) {
	number, _, _ := strings.Cut(text[1:], ",")
	n, err := strconv.Atoi(number)
	return n, err == nil
}

// parseDiff reads a unified diff of a single file. Combined diffs of
// conflicts have one marker column for each parent.
func parseDiff(b []byte, truncated bool, d Diff) Diff {
	d.Lines, d.Truncated = []Line{}, truncated
	hide := newRedactor(d.Path)
	old, now, columns := 0, 0, 0
	for raw := range bytes.Lines(b) {
		text := strings.TrimSuffix(string(raw), "\n")
		if strings.HasPrefix(text, "@@") && columns >= 0 {
			marks := len(text) - len(strings.TrimLeft(text, "@"))
			part := strings.Fields(text)
			if len(part) < marks+2 {
				continue
			}
			a, ok1 := span(part[1])
			z, ok2 := span(part[marks])
			if !ok1 || !ok2 {
				continue
			}
			old, now, columns = a, z, marks-1
			header, _ := clip(hide.line(text))
			d.Lines = append(d.Lines, Line{Kind: "hunk", Text: header})
			continue
		}
		if columns == 0 {
			if strings.HasPrefix(text, "Binary files ") || strings.HasPrefix(text, "GIT binary patch") {
				d.Binary = true
				return d
			}
			continue // file header
		}
		if strings.HasPrefix(text, "\\") {
			d.Lines = append(d.Lines, Line{Kind: "note", Text: strings.TrimPrefix(text, "\\ ")})
			continue
		}
		if len(text) < columns {
			text += strings.Repeat(" ", columns-len(text))
		}
		mark := text[:columns]
		body, cut := clip(text[columns:])
		body = hide.line(body)
		d.Truncated = d.Truncated || cut
		l := Line{Kind: "context", Text: body}
		switch {
		case strings.Contains(mark, "+"):
			l.Kind, l.New = "added", now
			now++
			d.Added++
		case strings.Contains(mark, "-"):
			l.Kind, l.Old = "removed", old
			old++
			d.Removed++
		default:
			l.Old, l.New = old, now
			old++
			now++
		}
		if len(d.Lines) >= maxDiffLines {
			d.Truncated = true
			continue // keep counting
		}
		d.Lines = append(d.Lines, l)
	}
	return d
}

// created shows an untracked file as entirely new.
func created(content []byte, d Diff) Diff {
	d.Lines = []Line{}
	if bytes.IndexByte(content[:min(len(content), 8000)], 0) >= 0 {
		d.Binary = true
		return d
	}
	hide := newRedactor(d.Path)
	for raw := range bytes.Lines(content) {
		d.Added++
		if len(d.Lines) >= maxDiffLines {
			d.Truncated = true
			continue
		}
		text, cut := clip(strings.TrimSuffix(string(raw), "\n"))
		d.Truncated = d.Truncated || cut
		d.Lines = append(d.Lines, Line{Kind: "added", New: d.Added, Text: hide.line(text)})
	}
	return d
}

// Changed is one file of a commit or stash.
type Changed struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	From      string `json:"original_path,omitempty"`
	Change    string `json:"change"`
	Added     *int   `json:"added"` // null for binary files
	Removed   *int   `json:"removed"`
	Protected bool   `json:"protected"`
}

// parseChanged reads git diff --raw --numstat -z. All raw records come first.
func parseChanged(b []byte) []Changed {
	list := []Changed{}
	index := map[string]int{}
	f := strings.Split(string(b), "\x00")
	for i := 0; i < len(f); i++ {
		text := f[i]
		if strings.HasPrefix(text, ":") {
			part := strings.Fields(text)
			if len(part) < 5 || i+1 >= len(f) {
				break
			}
			c := Changed{Change: changes[part[4][0]]}
			i++
			c.Path = f[i]
			if (part[4][0] == 'R' || part[4][0] == 'C') && i+1 < len(f) {
				i++
				c.From, c.Path = c.Path, f[i]
			}
			c.ID = identity(c.Path)
			c.Protected = secret(c.Path) || c.From != "" && secret(c.From)
			index[c.Path] = len(list)
			list = append(list, c)
			continue
		}
		part := strings.SplitN(text, "\t", 3)
		if len(part) != 3 {
			continue
		}
		name := part[2]
		if name == "" && i+2 < len(f) { // renamed: two more fields
			i += 2
			name = f[i]
		}
		if at, ok := index[name]; ok {
			if n, err := strconv.Atoi(part[0]); err == nil {
				list[at].Added = &n
			}
			if n, err := strconv.Atoi(part[1]); err == nil {
				list[at].Removed = &n
			}
		}
	}
	return list
}
