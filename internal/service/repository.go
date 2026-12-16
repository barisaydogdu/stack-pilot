package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const selection = `SELECT id,workspace_id,name,description,category,project_type,execution_mode,
 working_directory,executable,arguments_json,browser_url,tags_json,enabled,trusted,created_at,updated_at,
 (SELECT json_group_array(json_object('id',e.id,'name',e.name,'host',e.host,'protocol',e.protocol,
 'port',e.port,'path',e.path,'is_primary',json(iif(e.is_primary,'true','false'))) ORDER BY position)
 FROM service_endpoints e WHERE e.service_id=s.id),
 (SELECT json_group_array(json_object('id',f.id,'path',f.path) ORDER BY position)
 FROM service_environment_files f WHERE f.service_id=s.id)
 FROM services s `

func scan(row interface{ Scan(...any) error }) (Service, error) {
	var s Service
	var args, tags, endpoints, refs, created, updated string
	err := row.Scan(&s.ID, &s.WorkspaceID, &s.Name, &s.Description, &s.Category, &s.ProjectType, &s.Mode, &s.Directory, &s.Executable, &args, &s.BrowserURL, &tags, &s.Enabled, &s.Trusted, &created, &updated, &endpoints, &refs)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrMissing
	}
	if err != nil {
		return s, err
	}
	if s.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return s, err
	}
	if s.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
		return s, err
	}
	if err = json.Unmarshal([]byte(args), &s.Arguments); err != nil {
		return s, err
	}
	if err = json.Unmarshal([]byte(tags), &s.Tags); err != nil {
		return s, err
	}
	if err = json.Unmarshal([]byte(endpoints), &s.Endpoints); err != nil {
		return s, err
	}
	if err = json.Unmarshal([]byte(refs), &s.References); err != nil {
		return s, err
	}
	s.EnvironmentFiles = []string{}
	for _, ref := range s.References {
		s.EnvironmentFiles = append(s.EnvironmentFiles, ref.Path)
	}
	return s, nil
}

func exists(ctx context.Context, tx *sql.Tx, workspaceID string) error {
	var found bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM workspaces WHERE id=?)", workspaceID).Scan(&found); err != nil {
		return err
	}
	if !found {
		return ErrWorkspace
	}
	return nil
}

func list(ctx context.Context, tx *sql.Tx, workspaceID string) ([]Service, error) {
	rows, err := tx.QueryContext(ctx, selection+"WHERE workspace_id=? ORDER BY name_key", workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	services := []Service{}
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, err
		}
		services = append(services, s)
	}
	return services, rows.Err()
}

func save(ctx context.Context, tx *sql.Tx, s *Service, create bool) error {
	args, _ := json.Marshal(s.Arguments)
	tags, _ := json.Marshal(s.Tags)
	s.UpdatedAt = time.Now().UTC()
	values := []any{s.Name, fold(s.Name), s.Description, s.Category, s.ProjectType, s.Mode, s.Directory, s.Executable, string(args), s.BrowserURL, string(tags), s.Enabled, s.UpdatedAt.Format(time.RFC3339Nano), s.ID}
	query := `UPDATE services SET name=?,name_key=?,description=?,category=?,project_type=?,execution_mode=?,working_directory=?,executable=?,arguments_json=?,browser_url=?,tags_json=?,enabled=?,updated_at=? WHERE id=?`
	if create {
		s.CreatedAt = s.UpdatedAt
		values = append(values, s.WorkspaceID, s.CreatedAt.Format(time.RFC3339Nano))
		query = `INSERT INTO services(name,name_key,description,category,project_type,execution_mode,working_directory,executable,arguments_json,browser_url,tags_json,enabled,updated_at,id,workspace_id,created_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
	}
	if _, err := tx.ExecContext(ctx, query, values...); err != nil {
		var dbErr *sqlite.Error
		if errors.As(err, &dbErr) && dbErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
			return ErrDuplicate
		}
		return err
	}
	if !create {
		if _, err := tx.ExecContext(ctx, "DELETE FROM service_endpoints WHERE service_id=?", s.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM service_environment_files WHERE service_id=?", s.ID); err != nil {
			return err
		}
	}
	for i := range s.Endpoints {
		e := &s.Endpoints[i]
		if create || e.ID == "" {
			e.ID = rand.Text()
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO service_endpoints(id,service_id,position,name,name_key,protocol,host,port,path,is_primary)
 VALUES(?,?,?,?,?,?,?,?,?,?)`, e.ID, s.ID, i, e.Name, fold(e.Name), e.Protocol, e.Host, e.Port, e.Path, e.Primary)
		if err != nil {
			return err
		}
	}
	refs := make([]Reference, 0, len(s.EnvironmentFiles))
	for i, path := range s.EnvironmentFiles {
		ref := Reference{ID: rand.Text(), Path: path}
		if !create {
			for _, old := range s.References {
				if old.Path == path {
					ref.ID = old.ID
					break
				}
			}
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO service_environment_files(id,service_id,position,path) VALUES(?,?,?,?)", ref.ID, s.ID, i, path)
		if err != nil {
			return err
		}
		refs = append(refs, ref)
	}
	s.References = refs
	return nil
}

// CopyWorkspace uses the transaction that created the destination workspace.
func CopyWorkspace(ctx context.Context, tx *sql.Tx, source, target string) error {
	items, err := list(ctx, tx, source)
	if err != nil {
		return err
	}
	for _, s := range items {
		s.ID = rand.Text()
		s.WorkspaceID = target
		if err := save(ctx, tx, &s, true); err != nil {
			return err
		}
	}
	return nil
}
