package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"stackpilot/internal/database"
	"stackpilot/internal/docker"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/process"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
)

const endpoint = "/api/v1/workspaces"

func testAPI(t *testing.T, path string) (http.Handler, func()) {
	t.Helper()
	srv, done := testServer(t, path)
	return srv.Handler, done
}

func testServer(t *testing.T, path string) (*Server, func()) {
	t.Helper()
	return dockerServer(t, path, filepath.Join(t.TempDir(), "absent.sock"))
}

func dockerServer(t *testing.T, path, socket string) (*Server, func()) {
	t.Helper()
	db, err := database.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	roots, err := filesystem.New(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if err = process.EnableSubreaper(); err != nil {
		t.Fatal(err)
	}
	runtime := process.New(roots, 300*time.Millisecond, 2)
	ws := workspace.NewService(workspace.NewRepository(db), runtime)
	services := service.New(db, roots, runtime)
	containers := docker.New(runtime.Logs, []string{socket})
	services.AttachDocker(containers)
	srv := New(9473, slog.New(slog.NewTextHandler(io.Discard, nil)), ws, services, roots, "test")
	return srv, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := runtime.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		if err := srv.CloseEvents(ctx); err != nil {
			t.Error(err)
		}
		if err := containers.Close(ctx); err != nil {
			t.Error(err)
		}
		db.Close()
	}
}

func call(t *testing.T, h http.Handler, method, url, body string, want int) []byte {
	t.Helper()
	r := httptest.NewRequest(method, "http://127.0.0.1:9473"+url, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer test")
	r.Header.Set("Origin", "http://127.0.0.1:5173")
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want || w.Header().Get("X-Request-ID") == "" {
		t.Fatalf("%s %s got %d, want %d: %s", method, url, w.Code, want, w.Body.String())
	}
	if want >= 400 && !strings.Contains(w.Body.String(), `"error":`) {
		t.Fatalf("inconsistent error: %s", w.Body.String())
	}
	return w.Body.Bytes()
}

func decode[T any](t *testing.T, b []byte) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWorkspaceLifecycleAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspaces.db")
	h, closeDB := testAPI(t, path)
	project := t.TempDir()
	file := filepath.Join(project, "source")
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	call(t, h, "GET", "/api/v1/health", "", 200)
	create := fmt.Sprintf(`{"name":"  Example  ","description":"test","root_directory":%q}`, project)
	w := decode[workspace.Workspace](t, call(t, h, "POST", endpoint, create, 201))
	if w.ID == "" || w.Name != "Example" || w.LastOpenedAt != nil || w.CreatedAt.IsZero() {
		t.Fatal(w)
	}
	url := endpoint + "/" + w.ID
	read := func() workspace.Workspace { return decode[workspace.Workspace](t, call(t, h, "GET", url, "", 200)) }
	if read().LastOpenedAt != nil || read().LastOpenedAt != nil {
		t.Fatal("GET changed recency")
	}
	call(t, h, "PATCH", url, `{"name":"Edited","is_pinned":true}`, 200)
	if got := read(); got.Name != "Edited" || got.Description != "test" || got.RootDirectory != project || !got.Pinned {
		t.Fatal(got)
	}
	call(t, h, "PATCH", url, `{"is_pinned":false}`, 200)
	if read().Pinned {
		t.Fatal("unpin failed")
	}
	call(t, h, "POST", url+"/open", "", 200)
	opened := read().LastOpenedAt
	if opened == nil {
		t.Fatal("missing last open time")
	}
	for _, name := range []string{"Edited Copy", "Edited Copy 2"} {
		duplicate := decode[workspace.Workspace](t, call(t, h, "POST", url+"/duplicate", "", 201))
		if duplicate.Name != name || duplicate.ID == w.ID || duplicate.LastOpenedAt != nil || duplicate.RootDirectory != project {
			t.Fatal(duplicate)
		}
		call(t, h, "PATCH", endpoint+"/"+duplicate.ID, `{"description":"copy"}`, 200)
	}
	closeDB()
	h, closeDB = testAPI(t, path)
	defer closeDB()
	if got := read(); got.Description != "test" || got.LastOpenedAt == nil || !got.LastOpenedAt.Equal(*opened) {
		t.Fatal(got)
	}
	if body := call(t, h, "DELETE", url, "", 204); len(body) != 0 {
		t.Fatal("unexpected delete response")
	}
	call(t, h, "GET", url, "", 404)
	call(t, h, "PATCH", url, `{"is_pinned":true}`, 404)
	call(t, h, "DELETE", url, "", 404)
	call(t, h, "POST", url+"/open", "", 404)
	call(t, h, "POST", url+"/duplicate", "", 404)
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "original" {
		t.Fatal("source changed", err)
	}
}

func TestValidationAndOrdering(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspaces.db")
	h, closeDB := testAPI(t, path)
	defer closeDB()
	create := func(name string) workspace.Workspace {
		return decode[workspace.Workspace](t, call(t, h, "POST", endpoint, fmt.Sprintf(`{"name":%q}`, name), 201))
	}
	for _, body := range []string{`{}`, `{"name":"   "}`, fmt.Sprintf(`{"name":%q}`, strings.Repeat("a", 81)), fmt.Sprintf(`{"name":"A","description":%q}`, strings.Repeat("z", 501)), fmt.Sprintf(`{"name":"A","root_directory":%q}`, path), `{"name":"A","root_directory":"/missing/stackpilot-test"}`, `{"name":"A","color":"red"}`, `{"name":"A","icon":"bad"}`} {
		call(t, h, "POST", endpoint, body, 422)
	}
	a := create("Alpha")
	b := create("Straße")
	c := create("Beta")
	for _, name := range []string{"Alpha", " ALPHA ", "STRASSE"} {
		call(t, h, "POST", endpoint, fmt.Sprintf(`{"name":%q}`, name), 409)
	}
	call(t, h, "PATCH", endpoint+"/"+b.ID, `{"name":"Alpha"}`, 409)
	check := func(query string, names ...string) {
		t.Helper()
		items := decode[[]workspace.Workspace](t, call(t, h, "GET", endpoint+query, "", 200))
		if len(items) != len(names) {
			t.Fatalf("got %v, want %v", items, names)
		}
		for i, w := range items {
			if w.Name != names[i] {
				t.Fatal(items, names)
			}
		}
	}
	check("", "Beta", "Straße", "Alpha")
	call(t, h, "POST", endpoint+"/"+a.ID+"/open", "", 200)
	check("", "Alpha", "Beta", "Straße")
	call(t, h, "PATCH", endpoint+"/"+b.ID, `{"is_pinned":true}`, 200)
	check("", "Straße", "Alpha", "Beta")
	check("?sort=name", "Alpha", "Beta", "Straße")
	check("?sort=created", "Beta", "Straße", "Alpha")
	check("?search=BE", "Beta")
	check("?search=%25")
	call(t, h, "GET", endpoint+"?sort=invalid", "", 400)
	call(t, h, "PATCH", endpoint+"/"+c.ID, `{"name":""}`, 422)
	long := create(strings.Repeat("界", 80))
	call(t, h, "POST", endpoint+"/"+long.ID+"/duplicate", "", 201)
}

func TestHTTPBoundaries(t *testing.T) {
	h, closeDB := testAPI(t, filepath.Join(t.TempDir(), "workspaces.db"))
	defer closeDB()
	for _, body := range []string{"null", "{", "{}{}", "[]", `{"invalid":"value"}`} {
		call(t, h, "POST", endpoint, body, 400)
	}
	call(t, h, "POST", endpoint, strings.Repeat("x", 33000), 413)
	for _, tc := range []struct {
		host, origin, kind string
		status             int
	}{
		{"example.org", "", "application/json", 403},
		{"127.0.0.1:9473", "https://example.org", "application/json", 403},
		{"127.0.0.1:9473", "", "text/plain", 415},
	} {
		r := httptest.NewRequest("POST", endpoint, strings.NewReader("{}"))
		r.Host = tc.host
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		r.Header.Set("Content-Type", tc.kind)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatal(w)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := httptest.NewRequestWithContext(ctx, "POST", "http://localhost:9473"+endpoint, strings.NewReader(`{"name":"Canceled"}`))
	r.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if string(call(t, h, "GET", endpoint, "", 200)) != "[]\n" {
		t.Fatal("canceled write persisted")
	}
}
