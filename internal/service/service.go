package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"

	"stackpilot/internal/filesystem"
)

type Manager struct {
	db    *sql.DB
	roots filesystem.Roots
}

func New(db *sql.DB, roots filesystem.Roots) *Manager { return &Manager{db, roots} }

func (m *Manager) List(ctx context.Context, workspaceID string) ([]Service, error) {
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
	for i := range items {
		m.inspect(&items[i])
	}
	return items, nil
}
func (m *Manager) Get(ctx context.Context, id string) (Service, error) {
	s, err := scan(m.db.QueryRowContext(ctx, selection+"WHERE id=?", id))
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
	if err := tx.Commit(); err != nil {
		return Service{}, err
	}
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
	result, err := m.db.ExecContext(ctx, "DELETE FROM services WHERE id=?", id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrMissing
	}
	return err
}
