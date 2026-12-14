package app

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"stackpilot/internal/config"
	"stackpilot/internal/database"
	"stackpilot/internal/filesystem"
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
	srv := server.New(cfg.Port, logger, workspace.NewService(workspace.NewRepository(db)), service.New(db, roots), roots)
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("start API: %w", err)
	}
	logger.Info("StackPilot listening", "address", srv.Addr)
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		logger.Info("stopping StackPilot")
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err = srv.Shutdown(shutdown); err != nil {
			srv.Close()
			return err
		}
		if err = <-done; err != http.ErrServerClosed {
			return err
		}
		return nil
	}
}
