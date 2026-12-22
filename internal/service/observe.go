package service

import (
	"context"
	"sync"
	"time"

	"stackpilot/internal/docker"
	"stackpilot/internal/events"
	"stackpilot/internal/process"
)

// Live and the methods below give monitoring read-only access to both
// runtimes without a second registry or connection.
func (m *Manager) Live() []process.Live { return m.runtime.Live() }

func (m *Manager) Sample(ctx context.Context, s Service) (docker.Counters, error) {
	return m.docker.Sample(ctx, s.target())
}

// Output returns the retained diagnostic tail of the last native execution.
func (m *Manager) Output(s Service) string {
	r := m.status(s, true)
	return r.Stdout + "\n" + r.Stderr
}

// Permitted reports whether a directory is inside the configured project roots.
func (m *Manager) Permitted(path string) bool {
	root, _, err := m.roots.Open(path)
	if err != nil {
		return false
	}
	root.Close()
	return true
}

func (m *Manager) ReadFile(directory, name string, limit int64) ([]byte, error) {
	return m.roots.ReadFile(directory, name, limit)
}

// Catalog caches the effective services of all workspaces for samplers, so
// that a sampling interval normally needs no database access.
type Catalog struct {
	m     *Manager
	sub   *events.Subscriber
	mu    sync.Mutex
	at    time.Time
	items []Service
	names map[string]string
}

func (m *Manager) Catalog(ctx context.Context) *Catalog {
	kinds := map[string]bool{}
	for _, kind := range []string{"service.configuration.changed", "workspace.removed", "workspace.duplicated", "profile.created", "profile.updated", "profile.deleted", "profile.applied", "profile.application.failed", "remote.environment.updated", "remote.endpoint.updated", "orchestration.started", "orchestration.completed", "orchestration.failed", "orchestration.cancelled"} {
		kinds[kind] = true
	}
	return &Catalog{m: m, sub: m.Logs().Hub.Subscribe(ctx, events.Filter{Types: kinds})}
}

// Services returns a shared read-only slice and the workspace names.
func (c *Catalog) Services(ctx context.Context) ([]Service, map[string]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	stale := time.Since(c.at) > 15*time.Second
	for {
		batch, _, lost := c.sub.Drain()
		stale = stale || lost || len(batch) > 0
		if len(batch) == 0 {
			break
		}
	}
	if !stale {
		return c.items, c.names, nil
	}
	c.at = time.Time{} // A failed read is repeated by the next caller.
	names := map[string]string{}
	rows, err := c.m.db.QueryContext(ctx, "SELECT id,name FROM workspaces ORDER BY id")
	if err != nil {
		return nil, nil, err
	}
	order := []string{}
	for rows.Next() {
		var id, name string
		if err = rows.Scan(&id, &name); err != nil {
			break
		}
		names[id] = name
		order = append(order, id)
	}
	rows.Close()
	if err == nil {
		err = rows.Err()
	}
	if err != nil {
		return nil, nil, err
	}
	items := []Service{}
	for _, id := range order {
		list, _, err := c.m.current(ctx, id)
		if err == ErrWorkspace {
			continue // removed since the query
		}
		if err != nil {
			return nil, nil, err
		}
		items = append(items, list...)
	}
	c.items, c.names, c.at = items, names, time.Now()
	return items, names, nil
}
