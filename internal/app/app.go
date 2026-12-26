package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"time"

	"stackpilot/internal/config"
	"stackpilot/internal/database"
	"stackpilot/internal/docker"
	"stackpilot/internal/events"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/logstream"
	"stackpilot/internal/process"
	"stackpilot/internal/secrets"
	"stackpilot/internal/server"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
)

func Run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err = cfg.Prepare(); err != nil {
		return err
	}
	db, err := database.Open(ctx, filepath.Join(cfg.DataDir, "stackpilot.db"))
	if err != nil {
		return fmt.Errorf("initialize local database: %w", err)
	}
	defer db.Close()
	roots, err := filesystem.New(cfg.Home, cfg.ProjectRoots...)
	if err != nil {
		return fmt.Errorf("configure STACKPILOT_PROJECT_ROOTS: %w", err)
	}
	token, err := cfg.Token()
	if err != nil {
		return fmt.Errorf("initialize local authentication: %w", err)
	}
	if err = process.EnableSubreaper(); err != nil {
		return fmt.Errorf("enable child process cleanup: %w", err)
	}
	logs := logstream.New(events.New(), cfg.Logs, token)
	processes := process.NewWithLogs(roots, cfg.StopTimeout, cfg.Parallel, logs)
	services := service.New(db, roots, processes)
	if cfg.Keyring {
		services.Secrets = secrets.New(secrets.System{})
	}
	containers := docker.New(logs, cfg.DockerSockets)
	services.AttachDocker(containers)
	workspaces := workspace.NewService(workspace.NewRepository(db), processes)
	workspaces.Forget = services.ForgetSecrets
	srv := server.New(cfg.Port, logger, workspaces, services, roots, token)
	defer srv.Engine.Close()
	defer srv.Monitor.Close()
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("start API: %w", err)
	}
	logger.Info("StackPilot listening", "address", srv.Addr)
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		logger.Info("stopping StackPilot")
	}
	shutdown, cancel := context.WithTimeout(context.Background(), cfg.StopTimeout+5*time.Second)
	defer cancel()
	srv.StopSubscriptions()
	httpDone := make(chan error, 1)
	go func() { httpDone <- srv.Shutdown(shutdown) }()
	srv.Engine.Close()
	srv.Monitor.Close()
	cleanup := processes.Shutdown(shutdown)
	// Containers outlive the backend. Only monitoring and log readers stop.
	cleanup = errors.Join(cleanup, containers.Close(shutdown))
	eventsErr := srv.CloseEvents(shutdown)
	httpErr := <-httpDone
	if httpErr != nil {
		srv.Close()
	}
	return errors.Join(err, cleanup, httpErr, eventsErr)
}
