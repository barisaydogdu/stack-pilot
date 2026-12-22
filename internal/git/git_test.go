package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseStatus(t *testing.T) {
	oid := strings.Repeat("a", 40)
	text := strings.Join([]string{
		"# branch.oid " + oid, "# branch.head feature/ünïcode", "# branch.upstream origin/main", "# branch.ab +3 -2", "# stash 4",
		"1 MM N... 100644 100644 100644 " + oid + " " + oid + " both changed.go",
		"1 .D N... 100644 100644 000000 " + oid + " " + oid + " gone.go",
		"2 R. N... 100644 100644 100644 " + oid + " " + oid + " R100 new name.go", "old\nname.go",
		"u UU N... 100644 100644 100644 100644 " + oid + " " + oid + " " + oid + " clash.go",
		"? -rf", "? config/.env", "? cut",
	}, "\x00")
	s := parseStatus([]byte(text)) // the last record has no terminator
	if s.branch != "feature/ünïcode" || s.head != oid || s.stashes != 4 || s.upstream.State != "tracking" || *s.upstream.Ahead != 3 || *s.upstream.Behind != 2 {
		t.Fatalf("%+v", s)
	}
	if want := (Counts{Changed: 6, Staged: 2, Unstaged: 2, Modified: 1, Untracked: 2, Deleted: 1, Renamed: 1, Conflicted: 1}); s.counts != want {
		t.Fatalf("%+v", s.counts)
	}
	if f := s.files[2]; f.From != "old\nname.go" || f.Path != "new name.go" {
		t.Fatalf("%+v", f)
	}
	if s.files[4].Path != "-rf" || !s.files[5].Protected {
		t.Fatalf("%+v", s.files)
	}
	gone := parseStatus([]byte("# branch.oid (initial)\x00# branch.head main\x00# branch.upstream origin/gone\x00"))
	if !gone.unborn || gone.head != "" || gone.upstream.State != "unavailable" || gone.upstream.Ahead != nil {
		t.Fatalf("%+v", gone)
	}
	if s := parseStatus([]byte("# branch.oid " + oid + "\x00# branch.head (detached)\x00")); !s.detached || s.upstream.State != "detached" {
		t.Fatalf("%+v", s)
	}
}

func TestSanitize(t *testing.T) {
	for raw, want := range map[string][2]string{
		"https://dev:hunter2@git.example.test/team/shop.git?token=abc#x": {"git.example.test/team/shop", "https://git.example.test/team/shop"},
		"https://ghp_secretvalue@git.example.test/shop":                  {"git.example.test/shop", "https://git.example.test/shop"},
		"git@git.example.test:team/shop.git":                             {"git.example.test/team/shop", ""},
		"ssh://git:pw@git.example.test:2222/shop.git":                    {"git.example.test:2222/shop", ""},
		"user:hunter2@git.example.test:shop":                             {"Hidden address", ""},
		"/srv/git/shop.git":                                              {"Local path", ""},
		"file:///srv/git/shop.git":                                       {"Local path", ""},
		"ext::sh -c hunter2":                                             {"Custom remote helper", ""},
		"https://dev:hunter2%zz@git.example.test/x":                      {"Hidden address", ""},
	} {
		display, web := sanitize(raw)
		if display != want[0] || web != want[1] {
			t.Errorf("%s: %q %q", raw, display, web)
		}
	}
}

func TestSecretNames(t *testing.T) {
	for _, name := range []string{".env", "app/.env.local", "prod.env", "certs/server.key", "a.PEM", ".ssh/config", "secrets.yaml", "service-account-x.json", ".npmrc", "id_ed25519"} {
		if !secret(name) {
			t.Error(name, "is not protected")
		}
	}
	for _, name := range []string{".env.example", "main.go", "keys.go", "environment.ts", "docs/secrets.md"} {
		if secret(name) {
			t.Error(name, "is protected")
		}
	}
}

func TestParseDiff(t *testing.T) {
	text := "diff --git a/x b/x\nindex 1..2 100644\n--- a/x\n+++ b/x\n@@ -1,3 +1,3 @@ func main()\n same\n-old\n+password = \"correct-horse\"\n \n\\ No newline at end of file\n"
	d := parseDiff([]byte(text), false, Diff{Path: "x"})
	if d.Added != 1 || d.Removed != 1 || len(d.Lines) != 6 || d.Lines[2].Old != 2 || d.Lines[3].New != 2 || d.Lines[4].Old != 3 || d.Lines[4].New != 3 {
		t.Fatalf("%+v", d)
	}
	if strings.Contains(d.Lines[3].Text, "horse") {
		t.Fatal("credential is visible")
	}
	combined := "diff --cc x\n@@@ -1,1 -1,1 +1,5 @@@\n++<<<<<<< HEAD\n +ours\n++=======\n+ theirs\n++>>>>>>> other\n"
	if d = parseDiff([]byte(combined), false, Diff{Path: "x"}); d.Added != 5 || d.Lines[2].Text != "ours" {
		t.Fatalf("%+v", d)
	}
	if d = parseDiff([]byte("diff --git a/x b/x\nBinary files a/x and b/x differ\n"), false, Diff{}); !d.Binary || len(d.Lines) != 0 {
		t.Fatalf("%+v", d)
	}
	long := "@@ -0,0 +1,9000 @@\n" + strings.Repeat("+line\n", 9000)
	if d = parseDiff([]byte(long), false, Diff{}); !d.Truncated || len(d.Lines) != maxDiffLines || d.Added != 9000 {
		t.Fatal(d.Truncated, len(d.Lines), d.Added)
	}
	key := created([]byte("-----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY-----\n"), Diff{Path: "notes.txt"})
	if key.Lines[1].Text != hidden {
		t.Fatalf("%+v", key.Lines)
	}
}

func TestRunnerFailures(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, _, err := newRunner(1).run(t.Context(), t.TempDir(), 100, nil, "status"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	// Any executable proves the limits without a slow repository.
	r := &runner{path: "/bin/sleep", slots: make(chan struct{}, 1), limit: 50 * time.Millisecond}
	stub := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexec /bin/sleep 5\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r.path = stub
	started := time.Now()
	if _, _, err := r.run(t.Context(), "/", 100, nil, "status"); !errors.Is(err, ErrTimeout) || time.Since(started) > 3*time.Second {
		t.Fatal(err)
	}
	r.slots <- struct{}{} // every slot is taken
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, _, err := r.run(ctx, "/", 100, nil, "status"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
