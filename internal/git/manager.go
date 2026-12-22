package git

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"stackpilot/internal/events"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/service"
)

type Associate struct {
	ID        string `json:"service_id"`
	Name      string `json:"name"`
	Workspace string `json:"workspace_id"`
}

// Repository is one working tree. Linked worktrees of the same repository are
// separate entries, because their files and branches are independent.
type Repository struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Path     string      `json:"path"`
	Services []Associate `json:"services"`
	Worktree bool        `json:"linked_worktree"`
	// State is clean, modified, conflicted or unavailable.
	State    string   `json:"state"`
	Branch   string   `json:"branch"`
	Detached bool     `json:"detached"`
	Unborn   bool     `json:"unborn"`
	Head     string   `json:"head"`
	Short    string   `json:"short_head"`
	Upstream Upstream `json:"upstream"`
	Remotes  []Remote `json:"remotes"`
	Counts   Counts   `json:"counts"`
	Stashes  int      `json:"stash_count"`
	Commit   *Commit  `json:"commit"`
	// Operation is merge, rebase, cherry-pick, revert, bisect or empty.
	Operation string     `json:"operation"`
	Checked   *time.Time `json:"checked_at"`
	Duration  float64    `json:"duration_ms"`
	// Stale data comes from the last successful inspection.
	Stale bool   `json:"stale"`
	Error string `json:"error,omitempty"`
	// Filters reports content filters of the repository that were not run.
	Filters bool `json:"filters_disabled"`

	shared string // common Git directory
}

type operation struct{ name, path string }

type repo struct {
	refreshing sync.Mutex // one inspection at a time
	id, root   string
	common     string
	linked     bool
	operations []operation
	fetched    string

	// Protected by Manager.mu.
	view   Repository
	files  []File
	tried  time.Time
	took   time.Duration
	issued map[string]bool // object names that this backend listed
}

type location struct {
	repo *repo // nil without a repository
	at   time.Time
}

type Manager struct {
	services *service.Manager
	catalog  *service.Catalog
	hub      *events.Hub
	log      *slog.Logger
	git      *runner
	interval func() time.Duration

	finding sync.Mutex // orders discovery
	mu      sync.RWMutex
	places  map[string]location // by service directory
	repos   map[string]*repo
	ready   bool
}

const (
	parallel     = 3
	quietPeriod  = time.Minute // interval while nobody watches
	rediscover   = time.Minute
	statusLimit  = 8 << 20
	outputLimit  = 1 << 20
	maxIssued    = 4000
	defaultPage  = 20
	maximumPage  = 100
	maximumDepth = 10000
)

func New(services *service.Manager, catalog *service.Catalog, logger *slog.Logger, interval func() time.Duration) *Manager {
	return &Manager{services: services, catalog: catalog, hub: services.Logs().Hub, log: logger, git: newRunner(parallel), interval: interval, places: map[string]location{}, repos: map[string]*repo{}}
}

func (m *Manager) Available() bool { return m.git.path != "" }

// uses reports whether a service works with a local directory at all.
func uses(s service.Service) bool { return s.Mode != "remote" && s.Docker == nil && s.Directory != "" }

// locate finds the working tree of one directory through Git itself, which
// understands linked worktrees, submodules and nested directories.
func (m *Manager) locate(ctx context.Context, dir string) (*repo, error) {
	if !m.services.Permitted(dir) {
		return nil, errNone
	}
	args := []string{"rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir", "--git-path", "FETCH_HEAD"}
	marks := []struct{ name, file string }{{"rebase", "rebase-merge"}, {"rebase", "rebase-apply"}, {"merge", "MERGE_HEAD"}, {"cherry-pick", "CHERRY_PICK_HEAD"}, {"revert", "REVERT_HEAD"}, {"bisect", "BISECT_LOG"}}
	for _, k := range marks {
		args = append(args, "--git-path", k.file)
	}
	out, _, err := m.git.run(ctx, dir, 64<<10, nil, args...)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 4+len(marks) {
		return nil, ErrFailed // a path with a line break
	}
	// A .git file can point anywhere. All parts must be in permitted roots.
	for _, path := range lines[:3] {
		if !m.services.Permitted(path) {
			return nil, errNone
		}
	}
	r := &repo{id: identity(lines[0]), root: lines[0], common: lines[2], linked: lines[1] != lines[2], fetched: lines[3], issued: map[string]bool{}}
	for i, k := range marks {
		r.operations = append(r.operations, operation{k.name, lines[4+i]})
	}
	r.view = blank(r)
	return r, nil
}

func blank(r *repo) Repository {
	return Repository{ID: r.id, Name: filepath.Base(r.root), Path: r.root, Worktree: r.linked, State: "unavailable", Upstream: Upstream{State: "none"}, Remotes: []Remote{}, Services: []Associate{}, shared: r.common}
}

// discover maps the directories of configured services to working trees.
// Nothing outside these directories is searched.
func (m *Manager) discover(ctx context.Context, fresh bool) error {
	m.finding.Lock()
	defer m.finding.Unlock()
	items, _, err := m.catalog.Services(ctx)
	if err != nil {
		return err
	}
	wanted := map[string]bool{}
	for _, s := range items {
		if uses(s) {
			wanted[s.Directory] = true
		}
	}
	m.mu.RLock()
	previous := m.places
	m.mu.RUnlock()
	places, repos := map[string]location{}, map[string]*repo{}
	for dir := range wanted {
		if err := ctx.Err(); err != nil {
			return err
		}
		place, ok := previous[dir]
		if !ok || fresh || time.Since(place.at) > rediscover {
			found, err := m.locate(ctx, dir)
			switch {
			case err == nil:
			case errors.Is(err, errNone):
				found = nil
			case errors.Is(err, ErrUntrusted):
				found = &repo{id: identity(dir), root: dir, issued: map[string]bool{}}
				found.view = blank(found)
				found.view.Error = err.Error()
			default:
				if ok { // Keep a known repository through a temporary failure.
					found = place.repo
				}
			}
			place = location{found, time.Now()}
		}
		if r := place.repo; r != nil {
			// Services in one working tree share one record and its state.
			m.mu.RLock()
			old := m.repos[r.id]
			m.mu.RUnlock()
			if known := repos[r.id]; known != nil {
				place.repo = known
			} else if old != nil && old.linked == r.linked && len(old.operations) == len(r.operations) {
				place.repo = old
			}
			repos[r.id] = place.repo
		}
		places[dir] = place
	}
	m.mu.Lock()
	m.places, m.repos, m.ready = places, repos, true
	m.mu.Unlock()
	return nil
}

// inspect runs the read-only commands for one working tree.
func (m *Manager) inspect(ctx context.Context, r *repo) (Repository, []File, error) {
	raw, _, err := m.git.run(ctx, r.root, outputLimit, nil, "config", "--show-scope", "--includes", "-z", "--get-regexp", `^(remote\..*\.url|filter\..*)$`)
	if errors.Is(err, ErrFailed) {
		raw, err = nil, nil // exit status 1 means that nothing is configured
	}
	if err != nil {
		return Repository{}, nil, err
	}
	config := parseConfig(raw)
	// Dirty submodules would start a nested git with their own configuration.
	raw, cut, err := m.git.run(ctx, r.root, statusLimit, config.off, "status", "--porcelain=v2", "--branch", "--show-stash", "-z", "--untracked-files=all", "--ignore-submodules=dirty")
	if err != nil {
		return Repository{}, nil, err
	}
	s := parseStatus(raw)
	v := blank(r)
	v.Branch, v.Detached, v.Unborn, v.Head, v.Short = s.branch, s.detached, s.unborn, s.head, short(s.head)
	v.Upstream, v.Remotes, v.Counts, v.Stashes, v.Filters = s.upstream, config.remotes, s.counts, s.stashes, config.filtered
	if v.Upstream.Name != "" {
		for _, remote := range v.Remotes {
			if strings.HasPrefix(v.Upstream.Name, remote.Name+"/") {
				v.Upstream.Remote = remote.Name
			}
		}
		if info, err := os.Stat(r.fetched); err == nil {
			at := info.ModTime().UTC()
			v.Upstream.Fetched = &at
		}
	}
	for _, o := range r.operations {
		if _, err := os.Lstat(o.path); err == nil {
			v.Operation = o.name
			break
		}
	}
	switch {
	case s.counts.Conflicted > 0:
		v.State = "conflicted"
	case s.counts.Changed > 0:
		v.State = "modified"
	default:
		v.State = "clean"
	}
	if cut {
		v.Error = "This working tree has too many changes. Counts are incomplete"
	}
	m.mu.RLock()
	last := r.view.Commit
	m.mu.RUnlock()
	if last != nil && last.Hash == s.head {
		v.Commit = last
	} else if !s.unborn {
		raw, _, err = m.git.run(ctx, r.root, outputLimit, nil, "log", "-1", "-z", commitFormat, "HEAD", "--")
		if err != nil {
			return Repository{}, nil, err
		}
		if list := parseCommits(raw); len(list) == 1 {
			v.Commit = &list[0]
		}
	}
	return v, s.files, nil
}

func explain(err error) string {
	for _, known := range []error{ErrUnavailable, ErrTimeout, ErrUntrusted} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return ErrFailed.Error()
}

// refresh updates one working tree. A failure keeps the last known data and
// marks it as stale.
func (m *Manager) refresh(ctx context.Context, r *repo) error {
	r.refreshing.Lock()
	defer r.refreshing.Unlock()
	started := time.Now()
	v, files, err := m.inspect(ctx, r)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	took := time.Since(started)
	m.mu.Lock()
	old := r.view
	r.tried, r.took = time.Now(), took
	if err != nil {
		r.view.Error = explain(err)
		r.view.Stale = old.Checked != nil
		changed := old.Error != r.view.Error
		m.mu.Unlock()
		if changed {
			m.announce(r, "git.status.changed")
		}
		return err
	}
	now := time.Now().UTC()
	v.Checked, v.Duration = &now, float64(took.Microseconds())/1000
	changed := old.Checked == nil || old.Stale || !slices.Equal(r.files, files) || summary(old) != summary(v)
	r.view, r.files = v, files
	if v.Commit != nil {
		r.issue(v.Commit.Hash)
	}
	m.mu.Unlock()
	if changed {
		m.announce(r, "git.status.changed")
	}
	if old.Checked != nil && (old.Branch != v.Branch || old.Detached != v.Detached) {
		m.announce(r, "git.branch.changed")
	}
	if old.Checked != nil && (old.Counts.Conflicted != v.Counts.Conflicted || old.Operation != v.Operation) {
		m.announce(r, "git.conflicts.changed")
	}
	return nil
}

func summary(v Repository) string {
	number := func(n *int) string {
		if n == nil {
			return "-"
		}
		return strconv.Itoa(*n)
	}
	return strings.Join([]string{v.Head, v.Branch, v.Operation, v.Error, v.Upstream.State, v.Upstream.Name, number(v.Upstream.Ahead), number(v.Upstream.Behind), strconv.Itoa(v.Stashes)}, "\x00")
}

// issue remembers an object name that clients may ask for. Called with mu.
func (r *repo) issue(hash string) {
	if len(r.issued) >= maxIssued {
		r.issued = map[string]bool{}
	}
	r.issued[hash] = true
}

// announce names the repository only. File names and content stay on HTTP.
func (m *Manager) announce(r *repo, kind string) {
	workspaces := map[string]bool{}
	for _, a := range m.associates()[r.id] {
		workspaces[a.Workspace] = true
	}
	for id := range workspaces {
		m.hub.Publish(events.Identity{Workspace: id}, kind, map[string]string{"repository_id": r.id}, 128)
	}
}

func (m *Manager) associates() map[string][]Associate {
	items, _, err := m.catalog.Services(context.Background())
	result := map[string][]Associate{}
	if err != nil {
		return result
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range items {
		if r := m.places[s.Directory].repo; r != nil && uses(s) {
			result[r.id] = append(result[r.id], Associate{s.ID, s.Name, s.WorkspaceID})
		}
	}
	return result
}

// Collect refreshes repositories that are due. A repository that takes long
// is inspected less often, so it uses at most a tenth of the time.
func (m *Manager) Collect(ctx context.Context) {
	if !m.Available() {
		return
	}
	if err := m.discover(ctx, false); err != nil {
		return
	}
	base, used := m.interval(), m.associates()
	m.each(ctx, func(r *repo) bool {
		interval := base
		if !slices.ContainsFunc(used[r.id], func(a Associate) bool {
			return m.hub.Wanted(events.Identity{Workspace: a.Workspace}, "git.status.changed")
		}) {
			interval = max(interval, quietPeriod)
		}
		// The loop itself takes slightly less than one interval.
		return r.tried.IsZero() || time.Since(r.tried) >= max(interval-interval/10, 10*r.took)
	})
}

func (m *Manager) each(ctx context.Context, due func(*repo) bool) {
	m.mu.RLock()
	list := []*repo{}
	for _, r := range m.repos {
		if r.operations != nil && due(r) { // untrusted repositories have none
			list = append(list, r)
		}
	}
	m.mu.RUnlock()
	limit := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for _, r := range list {
		limit <- struct{}{}
		wg.Go(func() {
			defer func() { <-limit }()
			_ = m.refresh(ctx, r) // recorded in the view
		})
	}
	wg.Wait()
}

type Summary struct {
	Total      int `json:"repositories"`
	Clean      int `json:"clean"`
	Modified   int `json:"modified"`
	Conflicted int `json:"conflicted"`
	Behind     int `json:"behind"`
	Files      int `json:"changed_files"`
	Stashes    int `json:"stashes"`
}

type Report struct {
	Available    bool         `json:"available"`
	Error        string       `json:"error,omitempty"`
	Summary      Summary      `json:"summary"`
	Repositories []Repository `json:"repositories"`
}

// Report lists working trees of matching services.
func (m *Manager) Report(ctx context.Context, keep func(Associate) bool) Report {
	out := Report{Available: m.Available(), Repositories: []Repository{}}
	if !out.Available {
		out.Error = ErrUnavailable.Error()
		return out
	}
	m.mu.RLock()
	ready := m.ready
	m.mu.RUnlock()
	if !ready {
		m.Collect(ctx)
	} else {
		_ = m.discover(ctx, false) // new services appear at once
		m.each(ctx, func(r *repo) bool { return r.tried.IsZero() })
	}
	used := m.associates()
	m.mu.RLock()
	for _, r := range m.repos {
		if !slices.ContainsFunc(used[r.id], keep) {
			continue
		}
		v := r.view
		v.Services = used[r.id]
		out.Repositories = append(out.Repositories, v)
	}
	m.mu.RUnlock()
	slices.SortFunc(out.Repositories, func(a, b Repository) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Path, b.Path))
	})
	seen := map[string]bool{}
	for _, v := range out.Repositories {
		s := &out.Summary
		s.Total++
		s.Files += v.Counts.Changed
		switch v.State {
		case "clean":
			s.Clean++
		case "modified":
			s.Modified++
		case "conflicted":
			s.Conflicted++
		}
		if n := v.Upstream.Behind; n != nil && *n > 0 {
			s.Behind++
		}
		// Linked worktrees share one stash list.
		if !seen[v.shared] {
			seen[v.shared] = true
			s.Stashes += v.Stashes
		}
	}
	return out
}

func (m *Manager) find(id string) (*repo, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if r := m.repos[id]; r != nil {
		return r, nil
	}
	return nil, errMissing
}

func (m *Manager) read(r *repo) (Repository, []File) {
	used := m.associates()[r.id]
	m.mu.RLock()
	defer m.mu.RUnlock()
	v := r.view
	if v.Services = used; used == nil {
		v.Services = []Associate{}
	}
	return v, r.files
}

var (
	errMissing = errors.New("Repository not found")
	errFile    = errors.New("This file has no such change any more. Refresh the status")
	errObject  = errors.New("Choose a commit or stash from the list")
)

// file resolves a file identity against the newest known status.
func (m *Manager) file(ctx context.Context, r *repo, id string) (File, error) {
	for attempt := range 2 {
		_, files := m.read(r)
		if i := slices.IndexFunc(files, func(f File) bool { return f.ID == id }); i >= 0 {
			return files[i], nil
		}
		if attempt == 0 {
			if err := m.refresh(ctx, r); err != nil {
				return File{}, err
			}
		}
	}
	return File{}, errFile
}

var diffOptions = []string{"--no-ext-diff", "--no-textconv", "--no-color", "--find-renames", "--ignore-submodules=dirty", "--unified=3"}

func protected(d Diff) Diff {
	d.Protected, d.Lines, d.Message = true, []Line{}, "This file can contain secrets. StackPilot does not show its content"
	return d
}

func (m *Manager) filters(ctx context.Context, r *repo) [][2]string {
	raw, _, err := m.git.run(ctx, r.root, outputLimit, nil, "config", "--show-scope", "--includes", "-z", "--get-regexp", `^filter\..*$`)
	if err != nil {
		return nil // nothing configured
	}
	return parseConfig(raw).off
}

// worktreeDiff shows one staged or unstaged change.
func (m *Manager) worktreeDiff(ctx context.Context, r *repo, id string, staged bool) (Diff, error) {
	f, err := m.file(ctx, r, id)
	if err != nil {
		return Diff{}, err
	}
	d := Diff{Path: f.Path, From: f.From, Lines: []Line{}}
	if f.Protected {
		return protected(d), nil
	}
	if f.Untracked {
		if staged {
			return Diff{}, errFile
		}
		return m.untracked(r, d)
	}
	if staged && f.Staged == "" || !staged && f.Unstaged == "" && !f.Conflicted {
		return Diff{}, errFile
	}
	args := append([]string{"diff"}, diffOptions...)
	if staged {
		args = append(args, "--cached")
	}
	args = append(args, "--", f.Path)
	if f.From != "" {
		args = append(args, f.From)
	}
	raw, cut, err := m.git.run(ctx, r.root, maxDiffBytes, m.filters(ctx, r), args...)
	if err != nil {
		return Diff{}, err
	}
	return parseDiff(raw, cut, d), nil
}

func (m *Manager) untracked(r *repo, d Diff) (Diff, error) {
	info, err := os.Lstat(filepath.Join(r.root, d.Path))
	if err != nil {
		return Diff{}, errFile
	}
	if !info.Mode().IsRegular() {
		// A link could lead to a protected file.
		d.Message = "Only regular files can be shown"
		return d, nil
	}
	content, err := m.services.ReadFile(r.root, d.Path, maxDiffBytes)
	switch {
	case errors.Is(err, filesystem.ErrFileSize):
		d.Truncated, d.Message = true, "The file is too large to show"
		return d, nil
	case err != nil:
		d.Message = "The file cannot be read"
		return d, nil
	}
	return created(content, d), nil
}

func (m *Manager) allowed(r *repo, hash string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return objectID.MatchString(hash) && r.issued[hash]
}

// between builds the comparison of a commit or stash with its first parent.
func (m *Manager) between(ctx context.Context, r *repo, hash string, options ...string) []string {
	parent, _, err := m.git.run(ctx, r.root, 256, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", hash+"^1")
	if base := strings.TrimSpace(string(parent)); err == nil && objectID.MatchString(base) {
		return slices.Concat([]string{"diff"}, diffOptions, options, []string{base, hash, "--"})
	}
	return slices.Concat([]string{"diff-tree", "--root", "--no-commit-id", "-r", "-p"}, diffOptions, options, []string{hash, "--"})
}

func (m *Manager) objectFiles(ctx context.Context, r *repo, hash string) ([]Changed, bool, error) {
	if !m.allowed(r, hash) {
		return nil, false, errObject
	}
	args := m.between(ctx, r, hash, "--raw", "--numstat", "-z")
	args = slices.DeleteFunc(args, func(a string) bool { return a == "-p" || strings.HasPrefix(a, "--unified") })
	raw, cut, err := m.git.run(ctx, r.root, outputLimit, nil, args...)
	if err != nil {
		return nil, false, err
	}
	list := parseChanged(raw)
	if len(list) > maxFiles {
		return list[:maxFiles], true, nil
	}
	return list, cut, nil
}

func (m *Manager) objectDiff(ctx context.Context, r *repo, hash, id string) (Diff, error) {
	files, _, err := m.objectFiles(ctx, r, hash)
	if err != nil {
		return Diff{}, err
	}
	i := slices.IndexFunc(files, func(f Changed) bool { return f.ID == id })
	if i < 0 {
		return Diff{}, errFile
	}
	f := files[i]
	d := Diff{Path: f.Path, From: f.From, Lines: []Line{}}
	if f.Protected {
		return protected(d), nil
	}
	args := append(m.between(ctx, r, hash), f.Path)
	if f.From != "" {
		args = append(args, f.From)
	}
	raw, cut, err := m.git.run(ctx, r.root, maxDiffBytes, nil, args...)
	if err != nil {
		return Diff{}, err
	}
	return parseDiff(raw, cut, d), nil
}

func (m *Manager) commits(ctx context.Context, r *repo, skip, limit int) ([]Commit, bool, error) {
	if v, _ := m.read(r); v.Unborn {
		return []Commit{}, false, nil
	}
	raw, _, err := m.git.run(ctx, r.root, outputLimit, nil, "log", "-z", commitFormat, "--max-count="+strconv.Itoa(limit+1), "--skip="+strconv.Itoa(skip), "HEAD", "--")
	if err != nil {
		return nil, false, err
	}
	list := parseCommits(raw)
	more := len(list) > limit
	list = list[:min(len(list), limit)]
	m.mu.Lock()
	for _, c := range list {
		r.issue(c.Hash)
	}
	m.mu.Unlock()
	return list, more, nil
}

func (m *Manager) stashes(ctx context.Context, r *repo) ([]Stash, error) {
	if v, _ := m.read(r); v.Stashes == 0 {
		return []Stash{}, nil
	}
	raw, _, err := m.git.run(ctx, r.root, outputLimit, nil, "stash", "list", "-z", "--format=%H%x00%ct%x00%gs", "--max-count=200")
	if err != nil {
		return nil, err
	}
	list := parseStashes(raw)
	m.mu.Lock()
	for _, s := range list {
		r.issue(s.Hash)
	}
	m.mu.Unlock()
	return list, nil
}
