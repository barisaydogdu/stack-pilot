package server

import (
	"context"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"time"

	"github.com/go-chi/chi/v5"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/git"
	"stackpilot/internal/httpapi"
	"stackpilot/internal/monitoring"
	"stackpilot/internal/orchestrator"
	"stackpilot/internal/portable"
	"stackpilot/internal/ports"
	"stackpilot/internal/server/middleware"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
)

type Server struct {
	*http.Server
	events *sockets
	Engine *orchestrator.Engine
	// Monitor owns every read-only sampling loop.
	Monitor *monitoring.Manager
}

func (s *Server) StopSubscriptions() { s.events.stopAdmission() }

func (s *Server) CloseEvents(ctx context.Context) error {
	s.Engine.Close()
	s.Monitor.Close()
	return s.events.close(ctx)
}

func New(port int, logger *slog.Logger, workspaces *workspace.Service, services *service.Manager, roots filesystem.Roots, token string) *Server {
	r := chi.NewRouter()
	r.Use(middleware.Requests(logger, port))
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authorized := token != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) == 1
			if r.URL.Path == socketPath {
				authorized = authorized || socketAuth(r, token)
			}
			if r.URL.Path != "/api/v1/health" && !authorized {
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
		httpapi.JSON(w, 200, map[string]string{"status": "ok", "version": "0.10.0", "os": runtime.GOOS})
	})
	sockets := &sockets{services: services, hub: services.Logs().Hub, heartbeat: 15 * time.Second, timeout: 5 * time.Second}
	r.Get(socketPath, sockets.serve)
	logRoutes(r, services)
	projectRoutes(r, roots)
	engine := orchestrator.New(services)
	engine.Protect(port)
	engine.Register(r)
	monitor := monitoring.New(services, logger, roots.Home())
	monitor.Register(r)
	monitor.Start()
	inspector := ports.New(services, monitor.Catalog(), logger)
	inspector.Register(r)
	monitor.Loop("ports", func(s monitoring.Settings) int { return s.Ports }, inspector.Collect)
	engine.Ports = inspector.Check
	repositories := git.New(services, monitor.Catalog(), logger, func() time.Duration { return time.Duration(monitor.Settings().Git) * time.Second })
	repositories.Register(r)
	monitor.Loop("git", func(s monitoring.Settings) int { return s.Git }, repositories.Collect)
	service.Register(r, services, logger)
	(&portable.Porter{Services: services, Workspaces: workspaces}).Register(r)
	r.Mount("/api/v1/workspaces", workspace.Routes(workspaces, logger))
	return &Server{&http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: r, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 3 * time.Minute, IdleTimeout: 60 * time.Second}, sockets, engine, monitor}
}
