package orchestrator

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"stackpilot/internal/dependency"
	"stackpilot/internal/health"
	"stackpilot/internal/service"
)

func load(ctx context.Context, tx *sql.Tx, w string) (Snapshot, error) {
	var s Snapshot
	items, err := service.Inventory(ctx, tx, w)
	if err != nil {
		return s, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,source_service_id,target_service_id,ifnull(target_endpoint_id,''),relationship_type,startup_condition,auto_start,startup_timeout_ms,enabled,created_at,updated_at FROM service_dependencies WHERE workspace_id=? ORDER BY id`, w)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	edges := []dependency.Edge{}
	for rows.Next() {
		d := dependency.Edge{Workspace: w}
		if err = rows.Scan(&d.ID, &d.Source, &d.Target, &d.Endpoint, &d.Kind, &d.Condition, &d.Auto, &d.Timeout, &d.Enabled, &d.Created, &d.Updated); err != nil {
			return s, err
		}
		edges = append(edges, d)
	}
	if err = rows.Err(); err != nil {
		return s, err
	}
	s.Graph, err = dependency.New(items, edges)
	if err != nil {
		return s, err
	}
	checks, err := tx.QueryContext(ctx, `SELECT h.id,service_id,endpoint_id,configuration,h.created_at,h.updated_at FROM health_checks h JOIN services n ON h.service_id=n.id WHERE n.workspace_id=? ORDER BY h.id`, w)
	if err != nil {
		return s, err
	}
	defer checks.Close()
	s.Checks = map[string]health.Check{}
	for checks.Next() {
		var c health.Check
		var b []byte
		if err = checks.Scan(&c.ID, &c.Service, &c.Endpoint, &b, &c.Created, &c.Updated); err != nil {
			return s, err
		}
		if err = json.Unmarshal(b, &c.Config); err != nil {
			return s, err
		}
		s.Checks[c.Endpoint] = c
	}
	// Approval does not change what was reviewed. Config writes always bump updated_at.
	hash := sha256.New()
	for _, n := range items {
		fmt.Fprintln(hash, n.ID, n.UpdatedAt)
	}
	json.NewEncoder(hash).Encode(edges)
	json.NewEncoder(hash).Encode(s.Checks)
	s.Revision = fmt.Sprintf("%x", hash.Sum(nil))
	return s, checks.Err()
}

// base reads saved configuration for editing.
func (m *Engine) base(ctx context.Context, w string) (Snapshot, error) {
	tx, err := m.services.Database().BeginTx(ctx, nil)
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()
	return load(ctx, tx, w)
}

// read applies the active profile. Planning and monitoring use this view.
func (m *Engine) read(ctx context.Context, w string) (Snapshot, error) {
	return m.under(ctx, w, service.Active)
}

func (m *Engine) under(ctx context.Context, w, profileID string) (Snapshot, error) {
	tx, err := m.services.Database().BeginTx(ctx, nil)
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()
	s, err := load(ctx, tx, w)
	if err != nil {
		return s, err
	}
	c, err := service.LoadConfiguration(ctx, tx, w, profileID)
	if err != nil {
		return s, err
	}
	return overlay(s, c), nil
}

func writeEdges(ctx context.Context, tx *sql.Tx, s Snapshot, id string, edges []dependency.Edge) error {
	original := s.Out[id]
	other := slices.DeleteFunc(slices.Clone(s.Edges), func(e dependency.Edge) bool { return e.Source == id })
	old := map[string]dependency.Edge{}
	for _, e := range s.Out[id] {
		old[e.ID] = e
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for i := range edges {
		e := &edges[i]
		if e.ID == "" {
			e.ID = rand.Text()
			e.Created = now
		} else {
			prev, ok := old[e.ID]
			if !ok {
				return errors.New("Unknown or duplicate relationship ID")
			}
			delete(old, e.ID)
			e.Created = prev.Created
			e.Updated = prev.Updated
		}
		e.Source = id
		e.Workspace = s.Nodes[id].WorkspaceID
	}
	nodes := make([]service.Service, 0, len(s.IDs))
	for _, key := range s.IDs {
		nodes = append(nodes, s.Nodes[key])
	}
	g, err := dependency.New(nodes, append(other, edges...))
	if err != nil {
		return err
	}
	s.Graph = g
	if err = s.validate(); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM service_dependencies WHERE source_service_id=?", id); err != nil {
		return err
	}
	for i, e := range edges {
		if !slices.Contains(original, e) {
			edges[i].Updated = now
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO service_dependencies VALUES(?,?,?,?,nullif(?,''),?,?,?,?,?,?,?)`, e.ID, e.Workspace, id, e.Target, e.Endpoint, e.Kind, e.Condition, e.Auto, e.Timeout, e.Enabled, e.Created, edges[i].Updated); err != nil {
			return err
		}
	}
	return nil
}

func writeCheck(ctx context.Context, tx *sql.Tx, s Snapshot, id string, c *health.Check, remove bool) error {
	if !remove {
		if s.Owners[c.Endpoint] != id {
			return errors.New("Select an endpoint owned by this service")
		}
		if err := c.Validate(s.Endpoints[c.Endpoint]); err != nil {
			return err
		}
		if prev, ok := s.Checks[c.Endpoint]; ok && prev.ID != c.ID {
			return errors.New("Edit the existing check for this endpoint")
		}
	}
	for ep, prev := range s.Checks {
		if c.ID != prev.ID {
			continue
		}
		if remove || ep != c.Endpoint || !c.Enabled {
			for _, d := range s.In[id] {
				if d.Condition == "ready" && d.Endpoint == ep && d.Enabled && d.Kind != "informational" {
					return fmt.Errorf("Disable the readiness relationship from %s first", s.Nodes[d.Source].Name)
				}
			}
		}
	}
	if remove {
		_, err := tx.ExecContext(ctx, "DELETE FROM health_checks WHERE id=?", c.ID)
		return err
	}
	c.Updated = time.Now().UTC().Format(time.RFC3339Nano)
	if c.ID == "" {
		c.ID = rand.Text()
		c.Created = c.Updated
	}
	c.Service = id
	b, err := json.Marshal(c.Config)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO health_checks VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET endpoint_id=excluded.endpoint_id,configuration=excluded.configuration,updated_at=excluded.updated_at`, c.ID, id, c.Endpoint, string(b), c.Created, c.Updated)
	return err
}

// Load reads saved configuration inside the caller's transaction.
func Load(ctx context.Context, tx *sql.Tx, workspace string) (Snapshot, error) {
	return load(ctx, tx, workspace)
}

// Link validates and writes imported health checks and dependencies of one
// service inside the caller's transaction.
func Link(ctx context.Context, tx *sql.Tx, workspace, id string, checks []health.Check, edges []dependency.Edge) error {
	s, err := load(ctx, tx, workspace)
	if err != nil {
		return err
	}
	for i := range checks {
		if err = writeCheck(ctx, tx, s, id, &checks[i], false); err != nil {
			return err
		}
	}
	if edges == nil {
		return nil
	}
	return writeEdges(ctx, tx, s, id, edges)
}
