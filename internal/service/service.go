package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"

	"stackpilot/internal/docker"
	"stackpilot/internal/environment"
	"stackpilot/internal/events"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/process"
	"stackpilot/internal/secrets"
)

type InUse string

func (e InUse) Error() string { return string(e) }

type Manager struct {
	SaveLinks func(context.Context, *sql.Tx, Service, []Relationship) error
	// Guard reserves explicit lifecycle requests alongside planned operations.
	Guard func(Service, string) (func(string), error)
	// Readiness validates and normalizes the check of a remote endpoint.
	Readiness func(*RemoteEndpoint) error
	db        *sql.DB
	roots     filesystem.Roots
	runtime   *process.Manager
	docker    *docker.Manager
	// Secrets holds values. The default store keeps them in memory only.
	Secrets   *secrets.Store
	overrides overrides
}

func New(db *sql.DB, roots filesystem.Roots, runtime *process.Manager) *Manager {
	return &Manager{db: db, roots: roots, runtime: runtime, Secrets: secrets.New(nil), overrides: overrides{values: map[string]map[string]string{}}}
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
	s := Service{ID: rand.Text(), WorkspaceID: workspaceID, Config: Config{Mode: "local", Category: "custom", ProjectType: "custom", Enabled: true, Arguments: []string{}, Endpoints: []Endpoint{}, Tags: []string{}, EnvironmentFiles: []string{}, RequiredFiles: []string{}}}
	c.apply(&s.Config)
	if err := m.validate(&s.Config, "", ""); err != nil {
		return Service{}, err
	}
	return m.insert(ctx, s, c.Dependencies, c.Remote)
}

func (m *Manager) insert(ctx context.Context, s Service, links *[]Relationship, remote *[]RemoteInput) (Service, error) {
	workspaceID := s.WorkspaceID
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Service{}, err
	}
	defer tx.Rollback()
	if err = exists(ctx, tx, workspaceID); err != nil {
		return Service{}, err
	}
	return m.persist(ctx, tx, s, true, links, remote)
}

func (m *Manager) persist(ctx context.Context, tx *sql.Tx, s Service, create bool, links *[]Relationship, remote *[]RemoteInput) (Service, error) {
	if err := save(ctx, tx, &s, create); err != nil {
		return Service{}, err
	}
	if remote != nil {
		for i, in := range *remote {
			c, err := LoadConfiguration(ctx, tx, s.WorkspaceID, Base)
			if err != nil {
				return Service{}, err
			}
			if _, err = m.InsertRemote(ctx, tx, c, s.ID, in); err != nil {
				var fields Fields
				if !errors.As(err, &fields) {
					return Service{}, err
				}
				nested := Fields{}
				for k, v := range fields {
					nested[fmt.Sprintf("remote_endpoints.%d.%s", i, k)] = v
				}
				return Service{}, nested
			}
		}
	}
	if links != nil {
		if m.SaveLinks == nil {
			return Service{}, Fields{"dependencies": "Unavailable"}
		}
		if err := m.SaveLinks(ctx, tx, s, *links); err != nil {
			return Service{}, Fields{"dependencies": err.Error()}
		}
	}
	if !create {
		var invalid bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM service_dependencies d WHERE target_service_id=? AND
 ((target_endpoint_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM service_endpoints WHERE id=d.target_endpoint_id))
 OR (?='external' AND (auto_start OR (relationship_type!='informational' AND startup_condition='running'))))
 UNION ALL SELECT 1 FROM health_checks h WHERE service_id=? AND NOT EXISTS(SELECT 1 FROM service_endpoints WHERE id=h.endpoint_id))`, s.ID, s.Mode, s.ID).Scan(&invalid); err != nil {
			return Service{}, err
		}
		if invalid {
			return Service{}, InUse("Remove dependent relationships or health checks before deleting their endpoint or changing ownership")
		}
	}
	if err := tx.QueryRowContext(ctx, "SELECT trusted FROM services WHERE id=?", s.ID).Scan(&s.Trusted); err != nil {
		return Service{}, err
	}
	if err := tx.Commit(); err != nil {
		return Service{}, err
	}
	m.track(ctx, s)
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
	if c.Remote != nil {
		return Service{}, Fields{"remote_endpoints": "Edit remote endpoints separately"}
	}
	valid, named := map[string]bool{}, map[string]string{}
	for _, e := range s.Endpoints {
		valid[e.ID], named[e.ID] = true, e.Key
	}
	previous, previousMode := s.Directory, s.Mode
	if s.Mode != "local" && c.Mode != nil && *c.Mode == "local" {
		previous = ""
	}
	c.apply(&s.Config)
	for i, e := range s.Endpoints {
		if e.Key == "" {
			s.Endpoints[i].Key = named[e.ID]
		}
		if e.ID != "" && !valid[e.ID] {
			return Service{}, Fields{"endpoints": "Unknown or repeated endpoint ID"}
		}
		delete(valid, e.ID)
	}
	if err = m.validate(&s.Config, previous, previousMode); err != nil {
		return Service{}, err
	}
	return m.persist(ctx, tx, s, false, c.Dependencies, nil)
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
	if s.Docker != nil {
		return Service{}, errRegistered
	}
	c, err := LoadConfiguration(ctx, tx, s.WorkspaceID, "")
	if err != nil {
		return Service{}, err
	}
	source := s.ID
	s.ID, s.Key = rand.Text(), ""
	base := []rune(s.Name)
	for n := 1; ; n++ {
		suffix := " Copy"
		if n > 1 {
			suffix = fmt.Sprintf(" Copy %d", n)
		}
		s.Name = string(base[:min(len(base), 80-len(suffix))]) + suffix
		err := save(ctx, tx, &s, true)
		if errors.Is(err, ErrDuplicate) {
			continue
		}
		if err != nil {
			return Service{}, err
		}
		if err = environment.Replace(ctx, tx, environment.Owner{Workspace: s.WorkspaceID, Service: s.ID}, nil, c.scope("", source)); err != nil {
			return Service{}, err
		}
		for _, env := range c.Environments {
			for _, e := range env.Endpoints {
				if e.Service == source {
					e.ID, e.Service, e.Created = rand.Text(), s.ID, ""
					if err = writeRemote(ctx, tx, &e); err != nil {
						return Service{}, err
					}
				}
			}
		}
		s.Trusted = false
		if err = tx.Commit(); err != nil {
			return Service{}, err
		}
		m.changed(s)
		m.inspect(&s)
		return s, nil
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
	s, err := scan(tx.QueryRowContext(ctx, selection+"WHERE id=?", id))
	if err != nil {
		return err
	}
	workspace := s.WorkspaceID
	if s.Docker != nil {
		if err = m.docker.CheckIdle(s.target()); err != nil {
			return err
		}
	}
	var names string
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(group_concat(DISTINCT s.name),'') FROM service_dependencies d JOIN services s ON s.id=d.source_service_id WHERE target_service_id=?`, id).Scan(&names); err != nil {
		return err
	}
	if names != "" {
		return InUse("Remove dependencies first. Referenced by " + names)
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
		m.overrides.set(id, nil)
		m.track(ctx, s)
		m.changed(Service{ID: id, WorkspaceID: workspace})
	}
	return err
}

func (m *Manager) changed(s Service) {
	m.Logs().Hub.Publish(events.Identity{Workspace: s.WorkspaceID, Service: s.ID}, "service.configuration.changed", nil, 0)
}

// Inspect performs filesystem checks after the graph transaction has closed.
func (m *Manager) Inspect(n Service) Service { m.inspect(&n); return n }
