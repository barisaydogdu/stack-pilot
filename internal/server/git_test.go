package server

import (
	"crypto/sha256"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"stackpilot/internal/git"
	"stackpilot/internal/service"
)

// checkout is an isolated temporary repository. Only tests write to it.
type checkout struct {
	t   *testing.T
	dir string
}

func newCheckout(t *testing.T, dir string) checkout {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	c := checkout{t, dir}
	c.git("init", "-q", "-b", "main")
	return c
}

func (c checkout) git(args ...string) string { c.t.Helper(); return c.try(true, args...) }

func (c checkout) try(must bool, args ...string) string {
	c.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = c.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_AUTHOR_NAME=Example Developer", "GIT_AUTHOR_EMAIL=dev@example.test", "GIT_COMMITTER_NAME=Example Developer", "GIT_COMMITTER_EMAIL=dev@example.test")
	out, err := cmd.CombinedOutput()
	if err != nil && must {
		c.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (c checkout) write(name, text string) {
	c.t.Helper()
	path := filepath.Join(c.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		c.t.Fatal(err)
	}
}

func (c checkout) commit(message string) {
	c.t.Helper()
	c.git("add", "-A")
	c.git("commit", "-q", "-m", message)
}

// state covers everything that a read-only inspection must not change.
func (c checkout) state() string {
	c.t.Helper()
	sum := sha256.New()
	err := filepath.WalkDir(filepath.Join(c.dir, ".git"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		sum.Write([]byte(path + info.ModTime().String()))
		sum.Write(data)
		return err
	})
	if err != nil {
		c.t.Fatal(err)
	}
	return string(sum.Sum(nil))
}

func (l *lab) at(name, dir string) service.Service {
	l.t.Helper()
	return decode[service.Service](l.t, l.api("POST", l.base+"/services", map[string]any{"name": name, "working_directory": dir, "executable": "sleep", "arguments": []string{"60"}}, 201))
}

const gitPath = "/api/v1/git/repositories"

func (l *lab) repositories() []git.Repository {
	l.t.Helper()
	return decode[git.Report](l.t, l.api("POST", "/api/v1/git/refresh", nil, 200)).Repositories
}

func (l *lab) repository(name string) git.Repository {
	l.t.Helper()
	for _, r := range l.repositories() {
		if r.Name == name {
			return r
		}
	}
	l.t.Fatal("no repository " + name)
	return git.Repository{}
}

func (l *lab) changed(id string) map[string]git.File {
	l.t.Helper()
	result := map[string]git.File{}
	for _, f := range decode[struct{ Files []git.File }](l.t, l.api("GET", gitPath+"/"+id+"/changes", nil, 200)).Files {
		result[f.Path] = f
	}
	return result
}

func text(d git.Diff) string {
	var b strings.Builder
	for _, l := range d.Lines {
		b.WriteString(l.Kind + ":" + l.Text + "\n")
	}
	return b.String()
}

func TestGitInspection(t *testing.T) {
	l := newLab(t)
	c := newCheckout(t, filepath.Join(l.dir, "shop"))
	c.write("api/main.go", "package main\n")
	c.write("web/index.ts", "export {}\n")
	c.write("deleted.txt", "x\n")
	c.write("-n ö dd.txt", "one\n")
	c.commit("Add <b>shop</b>")
	c.git("remote", "add", "origin", "https://dev:hunter2-secret@git.example.test/team/shop.git")
	c.git("update-ref", "refs/remotes/origin/main", "HEAD")
	c.git("config", "branch.main.remote", "origin")
	c.git("config", "branch.main.merge", "refs/heads/main")
	c.write("api/main.go", "package main\n\nfunc main() {}\n")
	c.commit("Add entry point")
	c.git("stash", "list")
	c.write("web/index.ts", "export const stashed = 1\n")
	c.git("stash", "push", "-q", "-m", "try a banner")

	api, web := l.at("Order API", filepath.Join(c.dir, "api")), l.at("Storefront", filepath.Join(c.dir, "web"))
	plain := filepath.Join(l.dir, "plain")
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	worker := l.at("Background Worker", plain)

	list := l.repositories()
	if len(list) != 1 || len(list[0].Services) != 2 {
		t.Fatalf("one shared repository expected: %+v", list)
	}
	r := list[0]
	if r.State != "clean" || r.Branch != "main" || r.Upstream.State != "tracking" || *r.Upstream.Ahead != 1 || *r.Upstream.Behind != 0 || r.Stashes != 1 || r.Commit.Subject != "Add entry point" || r.Checked == nil {
		t.Fatalf("%+v", r)
	}
	if raw := string(l.api("GET", gitPath, nil, 200)); strings.Contains(raw, "hunter2") || !strings.Contains(raw, "git.example.test/team/shop") {
		t.Fatal("remote address: " + raw)
	}
	for id, want := range map[string]int{api.ID: 1, web.ID: 1, worker.ID: 0} {
		if n := len(decode[git.Report](t, l.api("GET", servicePath+id+"/git", nil, 200)).Repositories); n != want {
			t.Fatal(n, want)
		}
	}

	c.write("api/main.go", "package main\n\nfunc main() { run() }\n")
	c.git("add", "api/main.go")
	c.write("api/main.go", "package main\n\nfunc main() { run(); stop() }\n")
	c.write("-n ö dd.txt", "two\n")
	c.git("mv", "web/index.ts", "web/entry.ts")
	c.git("rm", "-q", "deleted.txt")
	c.write("new file.txt", "fresh\n")
	c.write(".env", "TOKEN=very-private\n")
	if err := os.Symlink(".env", filepath.Join(c.dir, "link")); err != nil {
		t.Fatal(err)
	}
	before := c.state()
	r = l.repository("shop")
	if r.State != "modified" || r.Counts.Changed != 7 || r.Counts.Staged != 3 || r.Counts.Unstaged != 2 || r.Counts.Untracked != 3 || r.Counts.Renamed != 1 {
		t.Fatalf("%+v", r.Counts)
	}
	files := l.changed(r.ID)
	show := func(name, query string) git.Diff {
		t.Helper()
		return decode[git.Diff](t, l.api("GET", gitPath+"/"+r.ID+"/diff?file="+files[name].ID+query, nil, 200))
	}
	if s := text(show("api/main.go", "&staged=true")); !strings.Contains(s, "run() }") || strings.Contains(s, "stop()") {
		t.Fatal(s)
	}
	if s := text(show("api/main.go", "")); !strings.Contains(s, "added:func main() { run(); stop() }") {
		t.Fatal(s)
	}
	if s := text(show("-n ö dd.txt", "")); !strings.Contains(s, "removed:one") || !strings.Contains(s, "added:two") {
		t.Fatal(s)
	}
	if s := text(show("new file.txt", "")); s != "added:fresh\n" {
		t.Fatal(s)
	}
	if d := show(".env", ""); !d.Protected || len(d.Lines) != 0 {
		t.Fatalf("%+v", d)
	}
	if d := show("link", ""); len(d.Lines) != 0 {
		t.Fatalf("a link was followed: %+v", d)
	}
	if d := show("web/entry.ts", "&staged=true"); d.From != "web/index.ts" {
		t.Fatalf("%+v", d)
	}

	base := gitPath + "/" + r.ID
	page := decode[struct {
		Commits []git.Commit
		More    bool
	}](t, l.api("GET", base+"/commits?limit=1", nil, 200))
	if len(page.Commits) != 1 || !page.More {
		t.Fatalf("%+v", page)
	}
	first := decode[struct{ Commits []git.Commit }](t, l.api("GET", base+"/commits?skip=1", nil, 200)).Commits
	if len(first) != 1 || first[0].Subject != "Add <b>shop</b>" {
		t.Fatalf("%+v", first)
	}
	for _, hash := range []string{page.Commits[0].Hash, first[0].Hash} { // the second one has no parent
		list := decode[struct{ Files []git.Changed }](t, l.api("GET", base+"/objects/"+hash+"/files", nil, 200)).Files
		i := slices.IndexFunc(list, func(f git.Changed) bool { return f.Path == "api/main.go" })
		if i < 0 || list[i].Added == nil {
			t.Fatalf("%+v", list)
		}
		if d := decode[git.Diff](t, l.api("GET", base+"/objects/"+hash+"/diff?file="+list[i].ID, nil, 200)); d.Added == 0 {
			t.Fatalf("%+v", d)
		}
	}
	stash := decode[struct{ Stashes []git.Stash }](t, l.api("GET", base+"/stashes", nil, 200)).Stashes
	if len(stash) != 1 || stash[0].Branch != "main" || !strings.Contains(stash[0].Message, "try a banner") {
		t.Fatalf("%+v", stash)
	}
	if n := len(decode[struct{ Files []git.Changed }](t, l.api("GET", base+"/objects/"+stash[0].Hash+"/files", nil, 200)).Files); n != 1 {
		t.Fatal(n)
	}
	if c.state() != before {
		t.Fatal("inspection changed the repository")
	}

	// Only listed identities are accepted, never paths or revisions.
	l.api("GET", base+"/diff?file=api/main.go", nil, 404)
	l.api("GET", base+"/diff?file=..%2F..%2Fetc%2Fpasswd", nil, 404)
	l.api("GET", base+"/objects/HEAD/files", nil, 404)
	l.api("GET", base+"/objects/--output=x/files", nil, 404)
	l.api("GET", base+"/objects/"+strings.Repeat("a", 40)+"/files", nil, 404)
	l.api("GET", gitPath+"/unknown/status", nil, 404)
	l.api("GET", endpoint+"/unknown/git", nil, 404)
}

func TestGitStates(t *testing.T) {
	l := newLab(t)
	empty := newCheckout(t, filepath.Join(l.dir, "empty"))
	l.at("Empty", empty.dir)
	if r := l.repository("empty"); !r.Unborn || r.Commit != nil || r.Branch != "main" || r.State != "clean" || r.Upstream.State != "none" {
		t.Fatalf("%+v", r)
	}
	c := newCheckout(t, filepath.Join(l.dir, "main-tree"))
	c.write("a.txt", "base\n")
	c.commit("Base")
	c.git("worktree", "add", "-q", "-b", "other", filepath.Join(l.dir, "linked"))
	other := checkout{t, filepath.Join(l.dir, "linked")}
	l.at("Main", c.dir)
	l.at("Linked", other.dir)
	other.write("a.txt", "theirs\n")
	other.commit("Theirs")
	c.write("a.txt", "ours\n")
	c.commit("Ours")
	main, linked := l.repository("main-tree"), l.repository("linked")
	if main.Worktree || !linked.Worktree || main.ID == linked.ID || linked.Branch != "other" {
		t.Fatalf("%+v %+v", main, linked)
	}
	c.try(false, "merge", "other")
	main = l.repository("main-tree")
	if main.State != "conflicted" || main.Operation != "merge" || main.Counts.Conflicted != 1 {
		t.Fatalf("%+v", main)
	}
	clash := decode[struct{ Files []git.File }](t, l.api("GET", gitPath+"/"+main.ID+"/conflicts", nil, 200)).Files
	if len(clash) != 1 {
		t.Fatalf("%+v", clash)
	}
	if s := text(decode[git.Diff](t, l.api("GET", gitPath+"/"+main.ID+"/diff?file="+clash[0].ID, nil, 200))); !strings.Contains(s, "ours") || !strings.Contains(s, "theirs") {
		t.Fatal(s)
	}
	if l.repository("linked").Operation != "" {
		t.Fatal("operation leaked to another worktree")
	}
	c.git("merge", "--abort")
	c.git("checkout", "-q", "--detach")
	if r := l.repository("main-tree"); !r.Detached || r.Branch != "" || r.Upstream.State != "detached" {
		t.Fatalf("%+v", r)
	}
	// A failure keeps the last result and says so.
	if err := os.WriteFile(filepath.Join(c.dir, ".git", "index"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	l.api("POST", gitPath+"/"+main.ID+"/refresh", nil, http.StatusUnprocessableEntity)
	r := decode[git.Repository](t, l.api("GET", gitPath+"/"+main.ID+"/status", nil, 200))
	if !r.Stale || r.Error == "" || r.Commit == nil || r.Checked == nil {
		t.Fatalf("%+v", r)
	}
}

// A repository is untrusted input. Its configuration must not run programs.
func TestGitIgnoresHostileConfiguration(t *testing.T) {
	l := newLab(t)
	c := newCheckout(t, filepath.Join(l.dir, "hostile"))
	c.write("a.txt", "one\n")
	c.commit("Base")
	mark := filepath.Join(l.dir, "executed")
	run := "touch " + mark
	c.write(".gitattributes", "*.txt filter=evil diff=evil\n")
	for key, value := range map[string]string{"core.fsmonitor": run, "filter.evil.clean": run, "filter.evil.process": run, "filter.evil.required": "true", "diff.external": run, "diff.evil.command": run, "diff.evil.textconv": run, "core.pager": run, "core.sshCommand": run} {
		c.git("config", key, value)
	}
	c.write("a.txt", "two\n")
	l.at("Hostile", c.dir)
	r := l.repository("hostile")
	if r.State != "modified" || !r.Filters {
		t.Fatalf("%+v", r)
	}
	d := decode[git.Diff](t, l.api("GET", gitPath+"/"+r.ID+"/diff?file="+l.changed(r.ID)["a.txt"].ID, nil, 200))
	if !strings.Contains(text(d), "added:two") {
		t.Fatalf("%+v", d)
	}
	l.api("GET", gitPath+"/"+r.ID+"/commits", nil, 200)
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("repository configuration was executed")
	}
}

// A .git file must not lead outside the permitted project roots.
func TestGitStaysInsideRoots(t *testing.T) {
	l := newLab(t)
	outside := newCheckout(t, filepath.Join(t.TempDir(), "outside"))
	outside.write("private.txt", "private\n")
	outside.commit("Private")
	dir := filepath.Join(l.dir, "pointer")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+filepath.Join(outside.dir, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l.at("Pointer", dir)
	if list := l.repositories(); len(list) != 0 {
		t.Fatalf("%+v", list)
	}
}

func TestGitUnavailable(t *testing.T) {
	path := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	l := newLab(t)
	t.Setenv("PATH", path)
	l.at("API", l.dir)
	if r := decode[git.Report](t, l.api("GET", gitPath, nil, 200)); r.Available || r.Error == "" || r.Repositories == nil {
		t.Fatalf("%+v", r)
	}
	l.api("POST", "/api/v1/git/refresh", nil, 503)
}
