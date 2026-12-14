package filesystem

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestExplicitProjectRoots(t *testing.T) {
	home, extra, outside := t.TempDir(), t.TempDir(), t.TempDir()
	roots, err := New(home, extra, filepath.Join(home, "unmounted"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{home, extra} {
		listing, err := roots.List(path, false)
		if err != nil || listing.Parent != "" || len(listing.Roots) != 2 {
			t.Fatal(listing, err)
		}
	}
	if err = os.Mkdir(filepath.Join(home, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", outside, filepath.Join(home, ".ssh")} {
		if _, err = roots.List(path, true); !errors.Is(err, ErrDenied) {
			t.Fatalf("accepted %s: %v", path, err)
		}
	}
	if err = os.Symlink(extra, filepath.Join(home, "project link")); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(home, "blocked")); err != nil {
		t.Fatal(err)
	}
	listing, err := roots.List(home, true)
	if err != nil || len(listing.Directories) != 1 || listing.Directories[0].Path != extra {
		t.Fatal(listing, err)
	}
	if err = os.WriteFile(filepath.Join(outside, ".env"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	root, _, err := roots.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if Exists(root, "blocked/.env") || ValidReference("../other/.env") || ValidReference("/etc/passwd") {
		t.Fatal("reference escaped project")
	}
}
