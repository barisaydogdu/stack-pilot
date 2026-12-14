package server

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectAPIBoundary(t *testing.T) {
	dir := t.TempDir()
	h, closeDB := testAPI(t, filepath.Join(dir, "data.db"))
	defer closeDB()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("TOKEN=PRIVATE_VALUE"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"projects/detect", "filesystem/directories", "projects/references", "commands/parse"} {
		req := httptest.NewRequest("POST", "http://127.0.0.1:9473/api/v1/"+route, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://untrusted.example")
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != 403 {
			t.Fatal(route, res.Code)
		}
	}
	result := call(t, h, "POST", "/api/v1/projects/references", `{"path":"`+dir+`","environment_files":[".env","config/.env"]}`, 200)
	if strings.Contains(string(result), "PRIVATE_VALUE") || !strings.Contains(string(result), `".env":true`) {
		t.Fatal("unexpected reference data")
	}
	call(t, h, "POST", "/api/v1/projects/detect", `{"path":"/etc"}`, 403)
	call(t, h, "POST", "/api/v1/filesystem/directories", `{"path":"relative"}`, 422)
	call(t, h, "POST", "/api/v1/commands/parse", `{"command":"make run && other"}`, 422)
	call(t, h, "POST", "/api/v1/projects/references", `{"path":"`+dir+`","environment_files":["../.env"]}`, 422)
}
