package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"stackpilot/internal/docker"
	"stackpilot/internal/process"
)

const errRegistered = InUse("This container is already registered in this workspace")

// AttachDocker wires the optional container runtime at the composition root.
func (m *Manager) AttachDocker(d *docker.Manager) { m.docker = d; d.Start(m) }

func (s Service) target() docker.Target {
	c := s.Docker
	return docker.Target{Service: s.ID, Workspace: s.WorkspaceID, Name: s.Name, Engine: c.Engine, Container: c.Container, LastName: c.Name, Image: c.Image,
		Enabled: s.Enabled, Managed: c.Managed(), NativeHealth: c.NativeHealth, Logs: c.Logs, StopTimeout: c.StopTimeout}
}

func (m *Manager) status(s Service, details bool) process.Status {
	if s.Docker != nil {
		return m.docker.Status(s.target())
	}
	c := s.launchConfig()
	if _, _, live := m.runtime.Launched(s.ID); live && (s.Mode == "external" || s.Mode == "remote") {
		// A profile changed the mode while StackPilot still owns the process.
		c.Mode = "local"
		r := m.runtime.Status(c, details)
		r.Mode, r.RestartRequired = "local", true
		return r
	}
	r := m.runtime.Status(c, details)
	r.Mode = s.Mode
	return r
}

func (m *Manager) container(ctx context.Context, s Service, action, execution string) (string, error) {
	return m.docker.Do(ctx, s.target(), action, execution, func(ctx context.Context) (docker.Target, error) {
		fresh, err := m.record(ctx, s.ID)
		if err != nil {
			return docker.Target{}, err
		}
		if fresh.Docker == nil || !fresh.UpdatedAt.Equal(s.UpdatedAt) {
			return docker.Target{}, InUse("Configuration changed. Review the service and retry")
		}
		return fresh.target(), nil
	})
}

// Release stops a container during automatic cleanup. It applies only to the
// execution that the cleanup plan verified.
func (m *Manager) Release(ctx context.Context, s Service, execution string) (string, error) {
	if s.Docker == nil {
		return m.Execute(ctx, s, "stop")
	}
	if execution == "" {
		return "", docker.ErrChanged
	}
	return m.container(ctx, s, "stop", execution)
}

// Address returns the endpoint that local applications can reach now.
func (m *Manager) Address(s Service, ep Endpoint) (Endpoint, bool) {
	if s.Docker == nil {
		return ep, true
	}
	var ok bool
	ep.Host, ep.Port, ok = m.docker.Address(s.target(), ep.Container, ep.Host, ep.Port)
	return ep, ok
}

func (m *Manager) resolve(s *Service) {
	for i, ep := range s.Endpoints {
		s.Endpoints[i], _ = m.Address(*s, ep)
	}
}

func (m *Manager) track(ctx context.Context, s Service) {
	if s.Docker != nil {
		// The commit already succeeded. A failed read is retried by monitoring.
		_ = m.docker.Track(context.WithoutCancel(ctx))
	}
}

// Registrations implements docker.Store.
func (m *Manager) Registrations(ctx context.Context) ([]docker.Target, error) {
	rows, err := m.db.QueryContext(ctx, selection+"WHERE execution_mode='docker' ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var targets []docker.Target
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, err
		}
		if s.Docker != nil {
			targets = append(targets, s.target())
		}
	}
	return targets, rows.Err()
}

// Observed refreshes display metadata. It leaves the reviewed configuration
// revision unchanged.
func (m *Manager) Observed(ctx context.Context, engine, container, name, image string) error {
	_, err := m.db.ExecContext(ctx, "UPDATE docker_services SET container_name=?,image_reference=? WHERE engine_id=? AND container_id=?", name, image, engine, container)
	return err
}

func saveDocker(ctx context.Context, tx *sql.Tx, s *Service) error {
	c := s.Docker
	if c == nil {
		return nil
	}
	now := s.UpdatedAt.Format(time.RFC3339Nano)
	_, err := tx.ExecContext(ctx, `INSERT INTO docker_services(service_id,workspace_id,engine_id,container_id,container_name,image_reference,management_mode,auto_start,auto_stop,stop_timeout_seconds,collect_logs,native_health,created_at,updated_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(service_id) DO UPDATE SET engine_id=excluded.engine_id,container_id=excluded.container_id,
 container_name=excluded.container_name,image_reference=excluded.image_reference,management_mode=excluded.management_mode,auto_start=excluded.auto_start,
 auto_stop=excluded.auto_stop,stop_timeout_seconds=excluded.stop_timeout_seconds,collect_logs=excluded.collect_logs,native_health=excluded.native_health,updated_at=excluded.updated_at`,
		s.ID, s.WorkspaceID, c.Engine, c.Container, c.Name, c.Image, c.Management, c.AutoStart, c.AutoStop, c.StopTimeout, c.Logs, c.NativeHealth, now, now)
	var dbErr *sqlite.Error
	if errors.As(err, &dbErr) && dbErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
		return errRegistered
	}
	return err
}

// Permissions are the StackPilot-owned settings of a registration.
type Permissions struct {
	Management   *string `json:"management_mode"`
	AutoStart    *bool   `json:"auto_start"`
	AutoStop     *bool   `json:"auto_stop"`
	StopTimeout  *int    `json:"stop_timeout_seconds"` // zero restores the container default
	Logs         *bool   `json:"collect_logs"`
	NativeHealth *bool   `json:"native_health"`
}

func (p Permissions) apply(c *DockerConfig) error {
	if p.Management != nil {
		c.Management = *p.Management
		if !c.Managed() {
			// Monitor Only always withdraws the automatic permissions with it.
			c.AutoStart, c.AutoStop = false, false
		}
	}
	if p.AutoStart != nil {
		c.AutoStart = *p.AutoStart
	}
	if p.AutoStop != nil {
		c.AutoStop = *p.AutoStop
	}
	if p.StopTimeout != nil {
		c.StopTimeout = p.StopTimeout
		if *p.StopTimeout == 0 {
			c.StopTimeout = nil
		}
	}
	if p.Logs != nil {
		c.Logs = *p.Logs
	}
	if p.NativeHealth != nil {
		c.NativeHealth = *p.NativeHealth
	}
	fields := Fields{}
	if !oneOf(c.Management, "monitor managed") {
		fields["management_mode"] = "Choose Monitor Only or Managed"
	}
	if !c.Managed() && (c.AutoStart || c.AutoStop) {
		fields["management_mode"] = "Automatic startup and shutdown require Managed mode"
	}
	if c.StopTimeout != nil && (*c.StopTimeout < 1 || *c.StopTimeout > 120) {
		fields["stop_timeout_seconds"] = "Use 1–120 seconds or 0 for the container default"
	}
	if len(fields) > 0 {
		return fields
	}
	return nil
}

type Registration struct {
	Permissions
	Container   string      `json:"container_id"`
	Mode        string      `json:"execution_mode"`
	Name        *string     `json:"name"`
	Description string      `json:"description"`
	Category    *string     `json:"category"`
	Tags        []string    `json:"tags"`
	Endpoints   *[]Endpoint `json:"endpoints"`
}

func (m *Manager) RegisterContainer(ctx context.Context, workspace string, r Registration) (Service, error) {
	if r.Mode != "" && r.Mode != "docker" {
		return Service{}, Fields{"execution_mode": "Register containers with the docker mode"}
	}
	info, err := m.docker.Inspect(ctx, r.Container)
	if err != nil {
		return Service{}, err
	}
	s := Service{ID: rand.Text(), WorkspaceID: workspace,
		Config: Config{Name: info.Suggestion.Name, Description: r.Description, Category: info.Suggestion.Category, ProjectType: "docker", Mode: "docker", Enabled: true,
			Arguments: []string{}, EnvironmentFiles: []string{}, RequiredFiles: []string{}, Endpoints: []Endpoint{}, Tags: []string{}},
		Docker: &DockerConfig{Engine: info.Engine, Container: info.ID, Name: info.Name, Image: info.Image, Management: "monitor", Logs: true},
	}
	if r.Name != nil {
		s.Name = *r.Name
	}
	if r.Category != nil {
		s.Category = *r.Category
	}
	if r.Tags != nil {
		s.Tags = r.Tags
	}
	if r.Endpoints != nil {
		s.Endpoints = *r.Endpoints
		for i := range s.Endpoints {
			s.Endpoints[i].ID = ""
		}
	} else {
		s.Endpoints = suggested(info)
	}
	if err = r.Permissions.apply(s.Docker); err != nil {
		return Service{}, err
	}
	if s.Docker.NativeHealth && info.Health == "not_configured" {
		return Service{}, docker.ErrHealth
	}
	if err = m.validate(&s.Config, "", "docker"); err != nil {
		return Service{}, err
	}
	created, err := m.insert(ctx, s, nil, nil)
	if err == nil {
		_ = m.docker.Sync(context.WithoutCancel(ctx), created.target())
		m.resolve(&created)
	}
	return created, err
}

func suggested(info docker.Info) []Endpoint {
	list := []Endpoint{}
	for _, e := range info.Suggestion.Endpoints {
		list = append(list, Endpoint{Name: e.Name, Protocol: e.Protocol, Host: e.Host, Port: e.Port, Container: e.Container, Primary: e.Primary})
	}
	return list
}

func (m *Manager) modify(ctx context.Context, id string, change func(*Service) error) (Service, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Service{}, err
	}
	defer tx.Rollback()
	s, err := scan(tx.QueryRowContext(ctx, selection+"WHERE id=?", id))
	if err != nil {
		return Service{}, err
	}
	if s.Docker == nil {
		return Service{}, InUse("This is not a Docker service")
	}
	if err = m.docker.CheckIdle(s.target()); err != nil {
		return Service{}, err
	}
	if err = change(&s); err != nil {
		return Service{}, err
	}
	return m.persist(ctx, tx, s, false, nil, nil)
}

func (m *Manager) Permit(ctx context.Context, id string, p Permissions) (Service, error) {
	if p.NativeHealth != nil && *p.NativeHealth {
		s, err := m.record(ctx, id)
		if err != nil {
			return Service{}, err
		}
		if s.Docker != nil {
			info, err := m.docker.Inspect(ctx, s.Docker.Container)
			if err != nil {
				return Service{}, err
			}
			if info.Health == "not_configured" {
				return Service{}, docker.ErrHealth
			}
		}
	}
	return m.modify(ctx, id, func(s *Service) error { return p.apply(s.Docker) })
}

// Rebind points a registration at another physical container. Lifecycle
// permission never carries over unless this request grants it again.
func (m *Manager) Rebind(ctx context.Context, id string, container string, confirmed bool, p Permissions) (Service, error) {
	if !confirmed {
		return Service{}, Fields{"confirm": "Confirm that StackPilot should use this container"}
	}
	info, err := m.docker.Inspect(ctx, container)
	if err != nil {
		return Service{}, err
	}
	s, err := m.modify(ctx, id, func(s *Service) error {
		c := s.Docker
		c.Engine, c.Container, c.Name, c.Image = info.Engine, info.ID, info.Name, info.Image
		c.Management, c.AutoStart, c.AutoStop = "monitor", false, false
		if err := p.apply(c); err != nil {
			return err
		}
		if c.NativeHealth && info.Health == "not_configured" {
			return docker.ErrHealth
		}
		return nil
	})
	if err == nil {
		_ = m.docker.Sync(context.WithoutCancel(ctx), s.target())
		m.resolve(&s)
	}
	return s, err
}

type association struct {
	Workspace     string `json:"workspace_id"`
	WorkspaceName string `json:"workspace_name"`
	Service       string `json:"service_id"`
	ServiceName   string `json:"service_name"`
}

// Discovered adds existing registrations to approved container metadata.
type Discovered struct {
	docker.Info
	Registered []association `json:"registered"`
}

func (m *Manager) associate(ctx context.Context, items []docker.Info) ([]Discovered, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT d.engine_id||'/'||d.container_id,w.id,w.name,s.id,s.name FROM docker_services d
 JOIN services s ON s.id=d.service_id JOIN workspaces w ON w.id=d.workspace_id ORDER BY w.name_key,s.name_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	index := map[string][]association{}
	for rows.Next() {
		var key string
		var a association
		if err = rows.Scan(&key, &a.Workspace, &a.WorkspaceName, &a.Service, &a.ServiceName); err != nil {
			return nil, err
		}
		index[key] = append(index[key], a)
	}
	result := make([]Discovered, 0, len(items))
	for _, c := range items {
		d := Discovered{c, index[c.Engine+"/"+c.ID]}
		if d.Registered == nil {
			d.Registered = []association{}
		}
		result = append(result, d)
	}
	return result, rows.Err()
}

// Sharing lists other workspaces that register any of these containers.
func (m *Manager) Sharing(ctx context.Context, workspace string) ([]string, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT DISTINCT b.workspace_id FROM docker_services a JOIN docker_services b
 ON a.engine_id=b.engine_id AND a.container_id=b.container_id WHERE a.workspace_id=? AND b.workspace_id<>a.workspace_id`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Resource names what a lifecycle operation reserves. Services in different
// workspaces that share one container resolve to the same value.
func (s Service) Resource() string {
	if s.Docker != nil {
		return strings.Join([]string{"docker", s.Docker.Engine, s.Docker.Container}, "/")
	}
	return s.ID
}
