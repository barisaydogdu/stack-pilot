package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"stackpilot/internal/endpoint"
)

const selection = `SELECT id,workspace_id,name,description,category,project_type,execution_mode,
 working_directory,executable,arguments_json,browser_url,tags_json,enabled,trusted,created_at,updated_at,service_key,
 (SELECT json_group_array(json_object('id',e.id,'key',e.endpoint_key,'name',e.name,'host',e.host,'protocol',e.protocol,
 'port',e.port,'path',e.path,'container_port',e.container_port,'is_primary',json(iif(e.is_primary,'true','false'))) ORDER BY position)
 FROM service_endpoints e WHERE e.service_id=s.id),
 (SELECT json_group_array(json_object('id',f.id,'path',f.path,'required',json(iif(f.required,'true','false'))) ORDER BY position)
 FROM service_environment_files f WHERE f.service_id=s.id),
 (SELECT json_object('engine_id',engine_id,'container_id',container_id,'container_name',container_name,'image_reference',image_reference,
 'management_mode',management_mode,'auto_start',json(iif(auto_start,'true','false')),'auto_stop',json(iif(auto_stop,'true','false')),
 'stop_timeout_seconds',stop_timeout_seconds,'collect_logs',json(iif(collect_logs,'true','false')),'native_health',json(iif(native_health,'true','false')))
 FROM docker_services d WHERE d.service_id=s.id)
 FROM services s `

func scan(row interface{ Scan(...any) error }) (Service, error) {
	var s Service
	var args, tags, endpoints, refs, created, updated string
	var docker *string
	err := row.Scan(&s.ID, &s.WorkspaceID, &s.Name, &s.Description, &s.Category, &s.ProjectType, &s.Mode, &s.Directory, &s.Executable, &args, &s.BrowserURL, &tags, &s.Enabled, &s.Trusted, &created, &updated, &s.Key, &endpoints, &refs, &docker)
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
	if docker != nil {
		if err = json.Unmarshal([]byte(*docker), &s.Docker); err != nil {
			return s, err
		}
	}
	s.EnvironmentFiles, s.RequiredFiles = []string{}, []string{}
	for _, ref := range s.References {
		s.EnvironmentFiles = append(s.EnvironmentFiles, ref.Path)
		if ref.Required {
			s.RequiredFiles = append(s.RequiredFiles, ref.Path)
		}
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
	if err := assignKeys(ctx, tx, s, create); err != nil {
		return err
	}
	args, _ := json.Marshal(s.Arguments)
	tags, _ := json.Marshal(s.Tags)
	s.UpdatedAt = time.Now().UTC()
	values := []any{s.Name, fold(s.Name), s.Description, s.Category, s.ProjectType, s.Mode, s.Directory, s.Executable, string(args), s.BrowserURL, string(tags), s.Enabled, s.UpdatedAt.Format(time.RFC3339Nano), s.ID}
	query := `UPDATE services SET name=?,name_key=?,description=?,category=?,project_type=?,execution_mode=?,working_directory=?,executable=?,arguments_json=?,browser_url=?,tags_json=?,enabled=?,updated_at=? WHERE id=?`
	if create {
		s.CreatedAt = s.UpdatedAt
		values = append(values, s.WorkspaceID, s.CreatedAt.Format(time.RFC3339Nano), s.Key)
		query = `INSERT INTO services(name,name_key,description,category,project_type,execution_mode,working_directory,executable,arguments_json,browser_url,tags_json,enabled,updated_at,id,workspace_id,created_at,service_key)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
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
		_, err := tx.ExecContext(ctx, `INSERT INTO service_endpoints(id,service_id,position,name,name_key,protocol,host,port,path,is_primary,container_port,endpoint_key)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, e.ID, s.ID, i, e.Name, fold(e.Name), e.Protocol, e.Host, e.Port, e.Path, e.Primary, e.Container, e.Key)
		if err != nil {
			return err
		}
	}
	refs := make([]Reference, 0, len(s.EnvironmentFiles))
	for i, path := range s.EnvironmentFiles {
		ref := Reference{ID: rand.Text(), Path: path, Required: slices.Contains(s.RequiredFiles, path)}
		if !create {
			for _, old := range s.References {
				if old.Path == path {
					ref.ID = old.ID
					break
				}
			}
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO service_environment_files(id,service_id,position,path,required) VALUES(?,?,?,?,?)", ref.ID, s.ID, i, path, ref.Required)
		if err != nil {
			return err
		}
		refs = append(refs, ref)
	}
	s.References = refs
	return saveDocker(ctx, tx, s)
}

// assignKeys derives missing reference keys. Existing keys never change here.
func assignKeys(ctx context.Context, tx *sql.Tx, s *Service, create bool) error {
	used := map[string]bool{}
	for _, e := range s.Endpoints {
		used[e.Key] = e.Key != ""
	}
	for i := range s.Endpoints {
		if e := &s.Endpoints[i]; e.Key == "" {
			e.Key = free(endpoint.Key(e.Name, "endpoint"), used)
		}
	}
	if !create || s.Key != "" {
		return nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT service_key FROM services WHERE workspace_id=?", s.WorkspaceID)
	if err != nil {
		return err
	}
	defer rows.Close()
	taken := map[string]bool{}
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			return err
		}
		taken[key] = true
	}
	s.Key = free(endpoint.Key(s.Name, "service"), taken)
	return rows.Err()
}

func free(base string, used map[string]bool) string {
	key := base
	for n := 2; used[key]; n++ {
		key = fmt.Sprintf("%s-%d", base, n)
	}
	used[key] = true
	return key
}

// CopyWorkspace uses the transaction that created the destination workspace.
func CopyWorkspace(ctx context.Context, tx *sql.Tx, source, target string) error {
	items, err := list(ctx, tx, source)
	if err != nil {
		return err
	}
	ids := map[string]string{}
	for _, s := range items {
		old, endpoints := s.ID, slices.Clone(s.Endpoints)
		s.ID = rand.Text()
		s.WorkspaceID = target
		if s.Docker != nil {
			// Like command approval, lifecycle permission needs a new decision.
			s.Docker.Management, s.Docker.AutoStart, s.Docker.AutoStop = "monitor", false, false
		}
		if err := save(ctx, tx, &s, true); err != nil {
			return err
		}
		ids[old] = s.ID
		for i, ep := range s.Endpoints {
			ids[endpoints[i].ID] = ep.ID
		}
	}
	// Matching by workspace-local name and position is unambiguous inside this copy transaction.
	_, err = tx.ExecContext(ctx, `INSERT INTO health_checks
 SELECT lower(hex(randomblob(16))),dst.id,ep.id,h.configuration,dst.created_at,dst.updated_at
 FROM health_checks h JOIN services src ON src.id=h.service_id
 JOIN services dst ON dst.workspace_id=? AND dst.name_key=src.name_key
 JOIN service_endpoints old ON old.id=h.endpoint_id
 JOIN service_endpoints ep ON ep.service_id=dst.id AND ep.position=old.position WHERE src.workspace_id=?`, target, source)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO service_dependencies
 SELECT lower(hex(randomblob(16))),a.workspace_id,a.id,b.id,ep.id,d.relationship_type,d.startup_condition,
 d.auto_start,d.startup_timeout_ms,d.enabled,a.created_at,a.updated_at
 FROM service_dependencies d JOIN services src ON src.id=d.source_service_id JOIN services dest ON dest.id=d.target_service_id
 JOIN services a ON a.workspace_id=? AND a.name_key=src.name_key
 JOIN services b ON b.workspace_id=a.workspace_id AND b.name_key=dest.name_key
 LEFT JOIN service_endpoints old ON old.id=d.target_endpoint_id
 LEFT JOIN service_endpoints ep ON ep.service_id=b.id AND ep.position=old.position WHERE d.workspace_id=?`, target, source)
	if err != nil {
		return err
	}
	return copyConfiguration(ctx, tx, source, target, ids)
}

// Inventory reads all services and endpoints in the caller's graph transaction.
func Inventory(ctx context.Context, tx *sql.Tx, workspace string) ([]Service, error) {
	if err := exists(ctx, tx, workspace); err != nil {
		return nil, err
	}
	return list(ctx, tx, workspace)
}
