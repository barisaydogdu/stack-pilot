package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"

	"stackpilot/internal/events"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/process"
)

type Manager struct {
	db      *sql.DB
	roots   filesystem.Roots
	runtime *process.Manager
}

func New(db *sql.DB, roots filesystem.Roots, runtime *process.Manager) *Manager {
	return &Manager{db, roots, runtime}
}

func (m *Manager) List(ctx context.Context, workspaceID string) ([]Service, error) {
	items, err := m.saved(ctx, workspaceID)
	for i := range items {
		m.inspect(&items[i])
	}
	return items, err
}

func (m *Manager) saved(ctx context.Context, workspaceID string) ([]Service, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = exists(ctx, tx, workspaceID); err != nil {
		return nil, err
	}
	items, err := list(ctx, tx, workspaceID)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}

	return items, nil
}

func (m *Manager) record(ctx context.Context, id string) (Service, error) {
	return scan(m.db.QueryRowContext(ctx, selection+"WHERE id=?", id))
}

func (m *Manager) Get(ctx context.Context, id string) (Service, error) {
	s, err := m.record(ctx, id)
	if err == nil {
		m.inspect(&s)
	}
	return s, err
}

func (m *Manager) Create(ctx context.Context, workspaceID string, c Changes) (Service, error) {
	s := Service{ID: rand.Text(), WorkspaceID: workspaceID, Config: Config{Mode: "local", Category: "custom", ProjectType: "custom", Enabled: true, Arguments: []string{}, Endpoints: []Endpoint{}, Tags: []string{}, EnvironmentFiles: []string{}}}
	c.apply(&s.Config)
	if err := m.validate(&s.Config, ""); err != nil {
		return Service{}, err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Service{}, err
	}
	defer tx.Rollback()
	if err = exists(ctx, tx, workspaceID); err != nil {
		return Service{}, err
	}
	return m.persist(ctx, tx, s, true)
}

func (m *Manager) persist(ctx context.Context, tx *sql.Tx, s Service, create bool) (Service, error) {
	if err := save(ctx, tx, &s, create); err != nil {
		return Service{}, err
	}
	if err := tx.QueryRowContext(ctx, "SELECT trusted FROM services WHERE id=?", s.ID).Scan(&s.Trusted); err != nil {
		return Service{}, err
	}
	if err := tx.Commit(); err != nil {
		return Service{}, err
	}
	m.changed(s)
	m.inspect(&s)
	return s, nil
}

func (m *Manager) Update(ctx context.Context, id string, c Changes) (Service, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Service{}, err
	}
	defer tx.Rollback()
	s, err := scan(tx.QueryRowContext(ctx, selection+"WHERE id=?", id))
	if err != nil {
		return Service{}, err
	}
	if c.Mode != nil && *c.Mode != s.Mode {
		if err = m.runtime.CheckIdle(id, ""); err != nil {
			return Service{}, err
		}
	}
	valid := map[string]bool{}
	for _, e := range s.Endpoints {
		valid[e.ID] = true
	}
	previous := s.Directory
	if s.Mode != "local" && c.Mode != nil && *c.Mode == "local" {
		previous = ""
	}
	c.apply(&s.Config)
	for _, e := range s.Endpoints {
		if e.ID != "" && !valid[e.ID] {
			return Service{}, Fields{"endpoints": "Unknown or repeated endpoint ID"}
		}
		delete(valid, e.ID)
	}
	if err = m.validate(&s.Config, previous); err != nil {
		return Service{}, err
	}
	return m.persist(ctx, tx, s, false)
}

func (m *Manager) Duplicate(ctx context.Context, id string) (Service, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Service{}, err
	}
	defer tx.Rollback()
	s, err := scan(tx.QueryRowContext(ctx, selection+"WHERE id=?", id))
	if err != nil {
		return Service{}, err
	}
	s.ID = rand.Text()
	base := []rune(s.Name)
	for n := 1; ; n++ {
		suffix := " Copy"
		if n > 1 {
			suffix = fmt.Sprintf(" Copy %d", n)
		}
		s.Name = string(base[:min(len(base), 80-len(suffix))]) + suffix
		result, err := m.persist(ctx, tx, s, true)
		if !errors.Is(err, ErrDuplicate) {
			return result, err
		}
	}
}

func (m *Manager) Delete(ctx context.Context, id string) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = m.runtime.CheckIdle(id, ""); err != nil {
		return err
	}
	var workspace string
	if err := tx.QueryRowContext(ctx, "SELECT workspace_id FROM services WHERE id=?", id).Scan(&workspace); errors.Is(err, sql.ErrNoRows) {
		return ErrMissing
	} else if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM services WHERE id=?", id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrMissing
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		m.runtime.Forget(id, "")
		m.changed(Service{ID: id, WorkspaceID: workspace})
	}
	return err
}

func (m *Manager) changed(s Service) {
	m.Logs().Hub.Publish(events.Identity{Workspace: s.WorkspaceID, Service: s.ID}, "service.configuration.changed", nil, 0)
}
