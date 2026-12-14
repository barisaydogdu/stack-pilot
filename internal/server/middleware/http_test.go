package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRecoveryAndCorrelation(t *testing.T) {
	var logs bytes.Buffer
	handler := Requests(slog.New(slog.NewJSONHandler(&logs, nil)), 9473)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("sensitive failure")
	}))
	r := httptest.NewRequest("GET", "http://127.0.0.1:9473/api/v1/workspaces", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	id := w.Header().Get("X-Request-ID")
	if w.Code != 500 || !json.Valid(w.Body.Bytes()) || strings.Contains(w.Body.String(), "sensitive") {
		t.Fatal(w)
	}
	if id == "" || strings.Count(logs.String(), id) != 2 {
		t.Fatal("missing request ID", logs.String())
	}
}
