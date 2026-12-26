package server

import (
	"os"
	"path/filepath"
	"testing"

	"stackpilot/internal/service"
)

func TestProjectTerminal(t *testing.T) {
	l := newLab(t)
	dir := filepath.Join(l.dir, "Example project; $(echo hello)")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s := decode[service.Service](t, l.api("POST", l.base+"/services", map[string]string{"name": "Project", "working_directory": dir, "executable": "never-run"}, 201))
	path := servicePath + s.ID + "/terminal"
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("DISPLAY", ":test")
	t.Setenv("STACKPILOT_TOKEN", "private")
	t.Setenv("OUTPUT", filepath.Join(bin, "result"))
	l.api("POST", path, map[string]string{"directory": "/tmp"}, 400)
	l.api("POST", servicePath+"missing/terminal", nil, 404)
	l.api("POST", path, nil, 503)
	launcher := filepath.Join(bin, "xdg-terminal-exec")
	script := `#!/bin/sh
[ "$#" = 1 ] && [ -z "$STACKPILOT_TOKEN" ] || exit 1
{ pwd -P; printf '%s' "$1"; } > "$OUTPUT"
`
	if err := os.WriteFile(launcher, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	l.api("POST", path, nil, 204)
	if got, err := os.ReadFile(os.Getenv("OUTPUT")); err != nil || string(got) != dir+"\n--dir="+dir {
		t.Fatalf("terminal invocation %q: %v", got, err)
	}
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	l.api("POST", path, nil, 503)
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	l.api("POST", path, nil, 422)
	if err := os.Symlink(bin, dir); err != nil {
		t.Fatal(err)
	}
	l.api("POST", path, nil, 422)
}
