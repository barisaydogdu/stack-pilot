package server

import (
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"time"

	"github.com/go-chi/chi/v5"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/httpapi"
	"stackpilot/internal/server/middleware"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
)

func New(port int, logger *slog.Logger, workspaces *workspace.Service, services *service.Manager, roots filesystem.Roots, token string) *http.Server {
	r := chi.NewRouter()
	r.Use(middleware.Requests(logger, port))
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/health" && (token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1) {
				httpapi.Error(w, 401, "unauthorized", "Unlock StackPilot with the local API token", nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		httpapi.Error(w, 404, "not_found", "Endpoint not found", nil)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		httpapi.Error(w, 405, "method_not_allowed", "Method not allowed", nil)
	})
	r.Get("/api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		httpapi.JSON(w, 200, map[string]string{"status": "ok", "version": "0.3.0", "os": runtime.GOOS})
	})
	projectRoutes(r, roots)
	service.Register(r, services, logger)
	r.Mount("/api/v1/workspaces", workspace.Routes(workspaces, logger))
	return &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: r, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 3 * time.Minute, IdleTimeout: 60 * time.Second}
}
