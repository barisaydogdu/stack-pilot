package discovery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"stackpilot/internal/filesystem"
	"strings"
	"testing"
)

func fixture(t *testing.T, files map[string]string) (filesystem.Roots, string) {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	roots, err := filesystem.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	return roots, dir
}
func TestGoMakeDiscovery(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "executed")
	roots, dir := fixture(t, map[string]string{
		"go.mod": "module domain/api\n", "main.go": "package main",
		"cmd/api/main.go": "package main", "cmd/worker/app.go": "package main",
		"cmd/migration/main.go": "package main", "cmd/support/main.go": "package support",
		"Makefile": "SIDE := $(shell touch " + marker + ")\ntest:\nrun:\n\ttouch " + marker + "\ndev:\nbuild:\n.PHONY: build\n",
		".env.dev": "SECRET=undisclosed", ".env": "SECRET=undisclosed",
	})
	result, err := Detect(t.Context(), roots, dir)
	if err != nil || result.Module != "domain/api" || result.ProjectType != "go" || len(result.Targets) != 4 || len(result.Environment) != 2 {
		t.Fatal(result, err)
	}
	if !slices.Equal(result.Commands, []string{"make run", "make dev", "go run .", "go run ./cmd/api", "go run ./cmd/worker"}) {
		t.Fatal(result.Commands)
	}
	data, _ := json.Marshal(result)
	if strings.Contains(string(data), "undisclosed") {
		t.Fatal("environment contents returned")
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("Makefile executed")
	}
}
func TestProjectTypes(t *testing.T) {
	for kind, files := range map[string]map[string]string{
		"go":     {"go.work": "go 1.26"},
		"node":   {"package.json": "{}"},
		"python": {"pyproject.toml": ""}, "rust": {"Cargo.toml": ""}, "java": {"build.gradle.kts": ""},
		"dotnet": {"app.csproj": ""}, "shell": {"start.sh": ""}, "docker": {"Dockerfile": "EXPOSE 9000"},
		"compose": {"compose.yaml": ""}, "custom": {},
	} {
		roots, dir := fixture(t, files)
		got, err := Detect(t.Context(), roots, dir)
		if err != nil || got.ProjectType != kind {
			t.Fatal(kind, got, err)
		}
	}
	for framework, pm := range map[string]string{"react": "npm", "vue": "pnpm", "next": "yarn", "nuxt": "bun"} {
		roots, dir := fixture(t, map[string]string{"web/package.json": `{"packageManager":"` + pm + `@9","name":"ui","devDependencies":{"` + framework + `":"1"},"scripts":{"dev":"vite --port 5173","build":"vite build"}}`, "node_modules/go.mod": ""})
		parent, _ := Detect(t.Context(), roots, dir)
		if parent.ProjectType != "custom" {
			t.Fatal(parent)
		}
		child, err := Detect(t.Context(), roots, filepath.Join(dir, "web"))
		if err != nil || child.ProjectType != framework || child.Manager != pm || child.Name != "ui" || child.Category != "frontend" || !slices.Equal(child.Ports, []int{5173}) || len(child.Scripts) != 2 {
			t.Fatal(child, err)
		}
	}
}
func TestMalformedAndOversized(t *testing.T) {
	roots, dir := fixture(t, map[string]string{"package.json": "{", "Makefile": strings.Repeat("x", 300000), "readme.md": ""})
	result, err := Detect(t.Context(), roots, dir)
	if err != nil || len(result.Warnings) < 2 || len(result.Commands) != 0 {
		t.Fatal(result, err)
	}
}
func TestDirectoryBoundary(t *testing.T) {
	roots, dir := fixture(t, map[string]string{"örnek app/.env": "", "normal.txt": "", "hidden/.env": "", ".hidden/.env": ""})
	outside := t.TempDir()
	for name, target := range map[string]string{"escape": outside, "package.json": filepath.Join(outside, "file")} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := roots.List(dir, false)
	if err != nil || len(entries.Directories) != 2 {
		t.Fatal(entries, err)
	}
	entries, err = roots.List(dir, true)
	if err != nil || len(entries.Directories) != 3 {
		t.Fatal(entries, err)
	}
	if _, err = Detect(t.Context(), roots, filepath.Join(dir, "escape")); err == nil {
		t.Fatal("escaped project root")
	}
	if _, err = roots.List("../", false); err == nil {
		t.Fatal("relative path accepted")
	}
	if err = os.Chmod(filepath.Join(dir, "hidden"), 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Join(dir, "hidden"), 0700)
	if _, err = roots.List(filepath.Join(dir, "hidden"), false); err == nil && os.Getuid() != 0 {
		t.Fatal("permission denied not detected")
	}
}
