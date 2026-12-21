package middleware

import (
	"crypto/rand"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	chimw "github.com/go-chi/chi/v5/middleware"
	"stackpilot/internal/httpapi"
)

func trusted(r *http.Request, port int) bool {
	suffix := ":" + strconv.Itoa(port)
	if r.Host != "127.0.0.1"+suffix && r.Host != "localhost"+suffix {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	switch origins[0] {
	case "http://" + r.Host, "http://127.0.0.1:5173", "http://localhost:5173":
		return true
	}
	return false
}

func Requests(logger *slog.Logger, port int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
			start := time.Now()
			id := rand.Text()
			w := chimw.NewWrapResponseWriter(out, r.ProtoMajor)
			w.Header().Set("X-Request-ID", id)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			defer func() {
				if failure := recover(); failure != nil {
					logger.Error("request panic", "request_id", id, "error", failure)
					if w.Status() == 0 {
						httpapi.Error(w, 500, "internal_error", "Unexpected server error", nil)
					}
				}
				logger.Info("http request", "request_id", id, "method", r.Method, "path", r.URL.Path, "status", w.Status(), "duration", time.Since(start))
			}()
			if !trusted(r, port) {
				httpapi.Error(w, 403, "forbidden", "Untrusted host or origin", nil)
				return
			}
			limit := int64(32 << 10)
			for _, suffix := range []string{"/environment", "/environment/import", "/environment/parse", "/workspaces/import", "/workspaces/import/preview", "/profiles/import"} {
				// Pasted environment files and workspace documents are larger.
				if strings.HasSuffix(r.URL.Path, suffix) {
					limit = 512 << 10
				}
			}
			if r.ContentLength > limit {
				httpapi.Error(w, 413, "body_too_large", "Request body too large", nil)
				return
			}
			if r.ContentLength != 0 || r.Method == http.MethodPatch {
				kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if kind != "application/json" {
					httpapi.Error(w, 415, "invalid_content_type", "Expected application/json", nil)
					return
				}
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			next.ServeHTTP(w, r)
		})
	}
}
