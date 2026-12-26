package service

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"stackpilot/internal/endpoint"
	"stackpilot/internal/environment"
	"stackpilot/internal/profile"
)

const (
	maxEnvironments    = 20
	maxRemoteEndpoints = 1000
)

var (
	ErrEnvironment = errors.New("Remote environment not found")
	ErrEndpoint    = errors.New("Remote endpoint not found")
)

// Remote carries the settings of a remote endpoint through the planner and
// the health engine. It is comparable, so any edit retires a running check.
type Remote struct {
	ID          string
	Environment string
	Name        string // display name of the environment
	Approved    bool
	Network     string
	CA          string
	Auth        string
	AuthName    string
	Secret      string
	Updated     string
}

// RemoteEndpoint is one address of a service inside a remote environment.
type RemoteEndpoint struct {
	ID          string `json:"id"`
	Workspace   string `json:"workspace_id"`
	Environment string `json:"environment_id"`
	Service     string `json:"service_id"`
	Key         string `json:"endpoint_key"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Path        string `json:"base_path"`
	TLS         bool   `json:"tls_enabled"`
	Primary     bool   `json:"is_primary"`
	Enabled     bool   `json:"enabled"`
	Approved    bool   `json:"approved"`
	Network     string `json:"network_access"`
	// Readiness holds a health configuration. Null leaves the endpoint unchecked.
	Readiness json.RawMessage `json:"readiness"`
	Auth      string          `json:"auth_type"`
	AuthName  string          `json:"auth_name"`
	Secret    string          `json:"secret_id"`
	Created   string          `json:"created_at"`
	Updated   string          `json:"updated_at"`
}

// In presents the endpoint like a local one for planning and checks.
func (e RemoteEndpoint) In(env *RemoteEnvironment) Endpoint {
	return Endpoint{ID: e.ID, Key: e.Key, Name: e.Name, Protocol: e.Protocol, Host: e.Host, Port: e.Port, Path: e.Path, Primary: e.Primary,
		Remote: Remote{ID: e.ID, Environment: env.ID, Name: env.Name, Approved: e.Approved, Network: e.Network, CA: env.CA, Auth: e.Auth, AuthName: e.AuthName, Secret: e.Secret, Updated: e.Updated}}
}

type RemoteEnvironment struct {
	ID          string           `json:"id"`
	Workspace   string           `json:"workspace_id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Color       string           `json:"color"`
	Default     bool             `json:"is_default"`
	CA          string           `json:"ca_certificates"`
	Created     string           `json:"created_at"`
	Updated     string           `json:"updated_at"`
	Endpoints   []RemoteEndpoint `json:"endpoints"`
}

// Of lists the enabled endpoints of one service.
func (e *RemoteEnvironment) Of(service string) []RemoteEndpoint {
	list := []RemoteEndpoint{}
	if e != nil {
		for _, ep := range e.Endpoints {
			if ep.Service == service && ep.Enabled {
				list = append(list, ep)
			}
		}
	}
	return list
}

func loadRemote(ctx context.Context, tx *sql.Tx, workspace string) ([]RemoteEnvironment, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,workspace_id,name,description,color,is_default,ca_certificates,created_at,updated_at FROM remote_environments WHERE workspace_id=? ORDER BY name_key", workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []RemoteEnvironment{}
	index := map[string]int{}
	for rows.Next() {
		e := RemoteEnvironment{Endpoints: []RemoteEndpoint{}}
		if err = rows.Scan(&e.ID, &e.Workspace, &e.Name, &e.Description, &e.Color, &e.Default, &e.CA, &e.Created, &e.Updated); err != nil {
			return nil, err
		}
		index[e.ID] = len(list)
		list = append(list, e)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	items, err := tx.QueryContext(ctx, `SELECT id,workspace_id,environment_id,service_id,endpoint_key,name,protocol,host,port,base_path,tls_enabled,is_primary,enabled,approved,network_access,readiness,auth_type,auth_name,ifnull(secret_id,''),created_at,updated_at
 FROM remote_endpoints WHERE workspace_id=? ORDER BY service_id,is_primary DESC,endpoint_key`, workspace)
	if err != nil {
		return nil, err
	}
	defer items.Close()
	for items.Next() {
		var e RemoteEndpoint
		var readiness *string
		if err = items.Scan(&e.ID, &e.Workspace, &e.Environment, &e.Service, &e.Key, &e.Name, &e.Protocol, &e.Host, &e.Port, &e.Path, &e.TLS, &e.Primary, &e.Enabled, &e.Approved, &e.Network, &readiness, &e.Auth, &e.AuthName, &e.Secret, &e.Created, &e.Updated); err != nil {
			return nil, err
		}
		if readiness != nil {
			e.Readiness = json.RawMessage(*readiness)
		}
		env := &list[index[e.Environment]]
		env.Endpoints = append(env.Endpoints, e)
	}
	return list, items.Err()
}

type RemoteEnvironmentInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Color       *string `json:"color"`
	Default     *bool   `json:"is_default"`
	CA          *string `json:"ca_certificates"`
}

var hexColor = regexp.MustCompile("^#[a-fA-F0-9]{6}$")

func (in RemoteEnvironmentInput) apply(e *RemoteEnvironment) error {
	if in.Name != nil {
		e.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		e.Description = *in.Description
	}
	if in.Color != nil {
		e.Color = *in.Color
	}
	if in.Default != nil {
		e.Default = *in.Default
	}
	if in.CA != nil {
		e.CA = strings.TrimSpace(*in.CA)
	}
	fields := Fields{}
	if e.Name == "" || !validText(e.Name, 80) {
		fields["name"] = "Enter a name of 1–80 characters"
	}
	if !validText(e.Description, 500) {
		fields["description"] = "Description cannot exceed 500 characters"
	}
	if !hexColor.MatchString(e.Color) {
		fields["color"] = "Use a six-digit hex color"
	}
	if problem := certificates(e.CA); problem != "" {
		fields["ca_certificates"] = problem
	}
	if len(fields) > 0 {
		return fields
	}
	return nil
}

// certificates accepts public certificates only, never a private key.
func certificates(text string) string {
	if text == "" {
		return ""
	}
	if len(text) > 64<<10 {
		return "Use at most 64 KiB of certificates"
	}
	rest := []byte(text)
	for strings.TrimSpace(string(rest)) != "" {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			return "Paste certificates in PEM format"
		}
		if block.Type != "CERTIFICATE" {
			return "Paste public certificates only, not a " + strings.ToLower(block.Type)
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return "A certificate could not be parsed"
		}
	}
	return ""
}

func duplicate(err error, field, message string) error {
	var dbErr *sqlite.Error
	if errors.As(err, &dbErr) && dbErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
		return Fields{field: message}
	}
	return err
}

func writeEnvironment(ctx context.Context, tx *sql.Tx, e *RemoteEnvironment) error {
	e.Updated = time.Now().UTC().Format(time.RFC3339Nano)
	if e.Created == "" {
		e.Created = e.Updated
	}
	if e.Default {
		if _, err := tx.ExecContext(ctx, "UPDATE remote_environments SET is_default=0 WHERE workspace_id=? AND id<>?", e.Workspace, e.ID); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO remote_environments(id,workspace_id,name,name_key,description,color,is_default,ca_certificates,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET name=excluded.name,name_key=excluded.name_key,description=excluded.description,color=excluded.color,is_default=excluded.is_default,ca_certificates=excluded.ca_certificates,updated_at=excluded.updated_at`,
		e.ID, e.Workspace, e.Name, fold(e.Name), e.Description, e.Color, e.Default, e.CA, e.Created, e.Updated)
	return duplicate(err, "name", "A remote environment with this name already exists")
}

// InsertEnvironment validates and creates an environment without endpoints.
func InsertEnvironment(ctx context.Context, tx *sql.Tx, workspace string, in RemoteEnvironmentInput) (RemoteEnvironment, error) {
	e := RemoteEnvironment{ID: rand.Text(), Workspace: workspace, Color: "#38BDF8", Endpoints: []RemoteEndpoint{}}
	if err := in.apply(&e); err != nil {
		return e, err
	}
	return e, writeEnvironment(ctx, tx, &e)
}

// RemoteEnvironments reads every environment of one workspace.
func (m *Manager) RemoteEnvironments(ctx context.Context, workspace string) ([]RemoteEnvironment, error) {
	c, err := m.Configuration(ctx, workspace, Base)
	return c.Environments, err
}

func (m *Manager) CreateEnvironment(ctx context.Context, workspace string, in RemoteEnvironmentInput) (RemoteEnvironment, error) {
	var e RemoteEnvironment
	data := map[string]any{}
	err := m.configure(ctx, workspace, "remote.environment.updated", data, func(tx *sql.Tx, c Configuration) (err error) {
		if len(c.Environments) >= maxEnvironments {
			return InUse(fmt.Sprintf("Use at most %d remote environments per workspace", maxEnvironments))
		}
		e, err = InsertEnvironment(ctx, tx, workspace, in)
		data["environment_id"] = e.ID
		return err
	})
	return e, err
}

func (m *Manager) owner(ctx context.Context, table, id string, missing error) (string, error) {
	var workspace string
	err := m.db.QueryRowContext(ctx, "SELECT workspace_id FROM "+table+" WHERE id=?", id).Scan(&workspace)
	if errors.Is(err, sql.ErrNoRows) {
		err = missing
	}
	return workspace, err
}

func (m *Manager) RemoteEnvironment(ctx context.Context, id string) (RemoteEnvironment, error) {
	workspace, err := m.owner(ctx, "remote_environments", id, ErrEnvironment)
	if err != nil {
		return RemoteEnvironment{}, err
	}
	list, err := m.RemoteEnvironments(ctx, workspace)
	if err != nil {
		return RemoteEnvironment{}, err
	}
	i := slices.IndexFunc(list, func(e RemoteEnvironment) bool { return e.ID == id })
	if i < 0 {
		return RemoteEnvironment{}, ErrEnvironment
	}
	return list[i], nil
}

func (m *Manager) changeEnvironment(ctx context.Context, id string, change func(*sql.Tx, Configuration, *RemoteEnvironment) error) (RemoteEnvironment, error) {
	var e RemoteEnvironment
	workspace, err := m.owner(ctx, "remote_environments", id, ErrEnvironment)
	if err != nil {
		return e, err
	}
	err = m.configure(ctx, workspace, "remote.environment.updated", map[string]any{"environment_id": id}, func(tx *sql.Tx, c Configuration) error {
		found := c.environment(id)
		if found == nil {
			return ErrEnvironment
		}
		e = *found
		return change(tx, c, &e)
	})
	return e, err
}

func (m *Manager) UpdateEnvironment(ctx context.Context, id string, in RemoteEnvironmentInput) (RemoteEnvironment, error) {
	return m.changeEnvironment(ctx, id, func(tx *sql.Tx, c Configuration, e *RemoteEnvironment) error {
		if err := in.apply(e); err != nil {
			return err
		}
		return writeEnvironment(ctx, tx, e)
	})
}

// DuplicateEnvironment copies the endpoints with their approvals. The
// destinations are identical and belong to the same workspace.
func (m *Manager) DuplicateEnvironment(ctx context.Context, id string) (RemoteEnvironment, error) {
	return m.changeEnvironment(ctx, id, func(tx *sql.Tx, c Configuration, e *RemoteEnvironment) error {
		if len(c.Environments) >= maxEnvironments {
			return InUse(fmt.Sprintf("Use at most %d remote environments per workspace", maxEnvironments))
		}
		base := []rune(e.Name)
		for n := 1; ; n++ {
			suffix := " Copy"
			if n > 1 {
				suffix = fmt.Sprintf(" Copy %d", n)
			}
			e.Name = string(base[:min(len(base), 80-len(suffix))]) + suffix
			if !slices.ContainsFunc(c.Environments, func(x RemoteEnvironment) bool { return fold(x.Name) == fold(e.Name) }) {
				break
			}
		}
		return copyEnvironment(ctx, tx, e, e.Workspace, func(id string) string { return id }, true)
	})
}

// copyEnvironment writes an independent environment. remap translates service
// and secret IDs when the copy belongs to another workspace.
func copyEnvironment(ctx context.Context, tx *sql.Tx, e *RemoteEnvironment, workspace string, remap func(string) string, approved bool) error {
	e.ID, e.Workspace, e.Created = rand.Text(), workspace, ""
	if approved {
		e.Default = false
	}
	if err := writeEnvironment(ctx, tx, e); err != nil {
		return err
	}
	e.Endpoints = slices.Clone(e.Endpoints)
	for i := range e.Endpoints {
		ep := &e.Endpoints[i]
		ep.ID, ep.Workspace, ep.Environment, ep.Service, ep.Created = rand.Text(), workspace, e.ID, remap(ep.Service), ""
		ep.Approved = ep.Approved && approved
		if ep.Secret != "" {
			ep.Secret = remap(ep.Secret)
		}
		if err := writeRemote(ctx, tx, ep); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) DeleteEnvironment(ctx context.Context, id string) error {
	_, err := m.changeEnvironment(ctx, id, func(tx *sql.Tx, c Configuration, e *RemoteEnvironment) error {
		var names []string
		for _, p := range c.Profiles {
			if p.Remote == id {
				names = append(names, "the profile "+p.Name)
			}
		}
		if e.Default {
			for _, s := range c.Services {
				if s.Mode == "remote" {
					names = append(names, s.Name+" in the base workspace")
				}
			}
		}
		if len(names) > 0 {
			return InUse(e.Name + " is used by " + strings.Join(names, ", ") + ". Choose another remote environment there first")
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM remote_environments WHERE id=?", id)
		return err
	})
	return err
}

// RemoteInput changes an endpoint. Approval is a separate, explicit decision
// that any change of the destination withdraws.
type RemoteInput struct {
	Environment *string          `json:"environment_id"`
	Key         *string          `json:"endpoint_key"`
	Name        *string          `json:"name"`
	Protocol    *string          `json:"protocol"`
	Host        *string          `json:"host"`
	Port        *int             `json:"port"`
	Path        *string          `json:"base_path"`
	TLS         *bool            `json:"tls_enabled"`
	Primary     *bool            `json:"is_primary"`
	Enabled     *bool            `json:"enabled"`
	Network     *string          `json:"network_access"`
	Readiness   *json.RawMessage `json:"readiness"`
	Auth        *string          `json:"auth_type"`
	AuthName    *string          `json:"auth_name"`
	Secret      *string          `json:"secret_id"`
	Approved    *bool            `json:"approved"`
}

func assign[T any](target *T, value *T) {
	if value != nil {
		*target = *value
	}
}

var headerName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)

// apply validates everything except the readiness settings.
func (in RemoteInput) apply(e *RemoteEndpoint, secrets map[string]bool) error {
	before := *e
	assign(&e.Key, in.Key)
	assign(&e.Name, in.Name)
	assign(&e.Protocol, in.Protocol)
	assign(&e.Host, in.Host)
	assign(&e.Port, in.Port)
	assign(&e.Path, in.Path)
	assign(&e.TLS, in.TLS)
	assign(&e.Primary, in.Primary)
	assign(&e.Enabled, in.Enabled)
	assign(&e.Network, in.Network)
	assign(&e.Auth, in.Auth)
	assign(&e.AuthName, in.AuthName)
	assign(&e.Secret, in.Secret)
	if in.Readiness != nil {
		e.Readiness = *in.Readiness
	}
	if string(e.Readiness) == "null" {
		e.Readiness = nil
	}
	e.Host, e.Name, e.Path = strings.ToLower(strings.Trim(strings.TrimSpace(e.Host), "[]")), strings.TrimSpace(e.Name), strings.TrimSuffix(strings.TrimSpace(e.Path), "/")
	fields := Fields{}
	if e.Name == "" {
		e.Name = strings.ToUpper(strings.ReplaceAll(e.Protocol, "_", " "))
	}
	if e.Key == "" {
		e.Key = endpoint.Key(e.Name, "endpoint")
	}
	if !validText(e.Name, 80) {
		fields["name"] = "Use a name of at most 80 characters"
	}
	if !endpoint.ValidKey(e.Key) {
		fields["endpoint_key"] = "Use lowercase letters, digits, dashes and underscores"
	}
	if !endpoint.Remote(e.Protocol) {
		fields["protocol"] = "Choose a supported protocol"
	}
	e.TLS = endpoint.Secure(e.Protocol, e.TLS)
	if e.Port == 0 {
		e.Port = endpoint.DefaultPort(e.Protocol)
	}
	if e.Port < 1 || e.Port > 65535 {
		fields["port"] = "Use a port from 1 to 65535"
	}
	if !hostValid(e.Host) {
		fields["host"] = "Enter only a hostname or IP address, without a scheme, path or credentials"
	}
	if e.Path != "" && (!endpoint.Paths(e.Protocol) || !strings.HasPrefix(e.Path, "/") || !validText(e.Path, 500) || strings.ContainsAny(e.Path, "?#\r\n") || slices.Contains(strings.Split(e.Path, "/"), "..")) {
		fields["base_path"] = "HTTP and WebSocket endpoints accept a path that begins with / and has no query"
	}
	if !endpoint.ValidNetwork(e.Network) {
		fields["network_access"] = "Choose public, private or loopback"
	} else if class, known := endpoint.Literal(e.Host); known && !endpoint.Allows(e.Network, class) {
		fields["network_access"] = "This address belongs to a " + class + " network. Approve " + class + " network access"
		if class == "" {
			delete(fields, "network_access")
			fields["host"] = "Link-local, metadata and reserved addresses cannot be used"
		}
	}
	if e.Auth == "" {
		e.AuthName, e.Secret = "", ""
	} else {
		if !secrets[e.Secret] {
			fields["secret_id"] = "Choose a secret from this workspace"
		}
		allowed := "password"
		switch e.Protocol {
		case "http", "https", "ws", "wss":
			allowed = "bearer header basic"
		case "grpc", "grpc_tls":
			allowed = "bearer"
		case "tcp":
			allowed = ""
		}
		if !oneOf(e.Auth, allowed) {
			fields["auth_type"] = "This protocol does not support the selected authentication"
		} else if e.Auth == "header" && (!headerName.MatchString(e.AuthName) || oneOf(strings.ToLower(e.AuthName), "host connection upgrade content-length transfer-encoding")) {
			fields["auth_name"] = "Enter a header name such as X-API-Key"
		} else if e.Auth == "basic" && (e.AuthName == "" || !validText(e.AuthName, 200) || strings.ContainsAny(e.AuthName, ":\r\n")) {
			fields["auth_name"] = "Enter the username"
		}
		if e.Auth == "bearer" || e.Auth == "password" {
			e.AuthName = ""
		}
		if !e.TLS && e.Network == endpoint.Public {
			fields["auth_type"] = "Use a TLS protocol before sending credentials to a public host"
		}
	}
	if len(fields) > 0 {
		return fields
	}
	same := before.Protocol == e.Protocol && before.Host == e.Host && before.Port == e.Port && before.TLS == e.TLS && before.Network == e.Network && before.Auth == e.Auth && before.Secret == e.Secret
	e.Approved = e.Approved && same
	assign(&e.Approved, in.Approved)
	return nil
}

func writeRemote(ctx context.Context, tx *sql.Tx, e *RemoteEndpoint) error {
	e.Updated = time.Now().UTC().Format(time.RFC3339Nano)
	if e.Created == "" {
		e.Created = e.Updated
	}
	if e.Primary {
		if _, err := tx.ExecContext(ctx, "UPDATE remote_endpoints SET is_primary=0 WHERE environment_id=? AND service_id=? AND id<>?", e.Environment, e.Service, e.ID); err != nil {
			return err
		}
	}
	var readiness *string
	if e.Readiness != nil {
		text := string(e.Readiness)
		readiness = &text
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO remote_endpoints(id,workspace_id,environment_id,service_id,endpoint_key,name,protocol,host,port,base_path,tls_enabled,is_primary,enabled,approved,network_access,readiness,auth_type,auth_name,secret_id,created_at,updated_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,nullif(?,''),?,?) ON CONFLICT(id) DO UPDATE SET environment_id=excluded.environment_id,endpoint_key=excluded.endpoint_key,name=excluded.name,protocol=excluded.protocol,host=excluded.host,port=excluded.port,
 base_path=excluded.base_path,tls_enabled=excluded.tls_enabled,is_primary=excluded.is_primary,enabled=excluded.enabled,approved=excluded.approved,network_access=excluded.network_access,readiness=excluded.readiness,
 auth_type=excluded.auth_type,auth_name=excluded.auth_name,secret_id=excluded.secret_id,updated_at=excluded.updated_at`,
		e.ID, e.Workspace, e.Environment, e.Service, e.Key, e.Name, e.Protocol, e.Host, e.Port, e.Path, e.TLS, e.Primary, e.Enabled, e.Approved, e.Network, readiness, e.Auth, e.AuthName, e.Secret, e.Created, e.Updated)
	return duplicate(err, "endpoint_key", "This service already has an endpoint with this key in the environment")
}

// InsertRemote validates and stores one endpoint inside the caller's
// transaction. The configuration must come from the same transaction.
func (m *Manager) InsertRemote(ctx context.Context, tx *sql.Tx, c Configuration, service string, in RemoteInput) (RemoteEndpoint, error) {
	e := RemoteEndpoint{ID: rand.Text(), Workspace: c.Workspace, Service: service, Enabled: true, Network: endpoint.Public}
	assign(&e.Environment, in.Environment)
	env := c.environment(e.Environment)
	if env == nil {
		return e, Fields{"environment_id": "Choose a remote environment of this workspace"}
	}
	total := 0
	for _, x := range c.Environments {
		total += len(x.Endpoints)
	}
	if total >= maxRemoteEndpoints {
		return e, InUse(fmt.Sprintf("Use at most %d remote endpoints per workspace", maxRemoteEndpoints))
	}
	// The first endpoint of a service is its primary one unless stated.
	e.Primary = len(env.Of(service)) == 0
	if err := m.checkRemote(&e, c, in); err != nil {
		return e, err
	}
	return e, writeRemote(ctx, tx, &e)
}

func (m *Manager) checkRemote(e *RemoteEndpoint, c Configuration, in RemoteInput) error {
	if err := in.apply(e, c.secretIDs()); err != nil {
		return err
	}
	if e.Readiness != nil {
		if m.Readiness == nil {
			return Fields{"readiness": "Unavailable"}
		}
		if err := m.Readiness(e); err != nil {
			return Fields{"readiness": err.Error()}
		}
	}
	return nil
}

func (m *Manager) CreateRemote(ctx context.Context, service string, in RemoteInput) (RemoteEndpoint, error) {
	var e RemoteEndpoint
	s, err := m.record(ctx, service)
	if err != nil {
		return e, err
	}
	data := map[string]any{"service_id": service}
	err = m.configure(ctx, s.WorkspaceID, "remote.endpoint.updated", data, func(tx *sql.Tx, c Configuration) (err error) {
		e, err = m.InsertRemote(ctx, tx, c, service, in)
		data["endpoint_id"] = e.ID
		return err
	})
	return e, err
}

// RemoteEndpoint returns one saved endpoint with its environment.
func (m *Manager) RemoteEndpoint(ctx context.Context, id string) (RemoteEndpoint, RemoteEnvironment, error) {
	workspace, err := m.owner(ctx, "remote_endpoints", id, ErrEndpoint)
	if err != nil {
		return RemoteEndpoint{}, RemoteEnvironment{}, err
	}
	list, err := m.RemoteEnvironments(ctx, workspace)
	for _, env := range list {
		for _, e := range env.Endpoints {
			if e.ID == id {
				return e, env, nil
			}
		}
	}
	return RemoteEndpoint{}, RemoteEnvironment{}, errors.Join(err, ErrEndpoint)
}

func (m *Manager) changeRemote(ctx context.Context, id string, change func(*sql.Tx, Configuration, *RemoteEndpoint) error) (RemoteEndpoint, error) {
	e, _, err := m.RemoteEndpoint(ctx, id)
	if err != nil {
		return e, err
	}
	data := map[string]any{"endpoint_id": id, "service_id": e.Service}
	err = m.configure(ctx, e.Workspace, "remote.endpoint.updated", data, func(tx *sql.Tx, c Configuration) error {
		for _, env := range c.Environments {
			for _, fresh := range env.Endpoints {
				if fresh.ID == id {
					e = fresh
					return change(tx, c, &e)
				}
			}
		}
		return ErrEndpoint
	})
	return e, err
}

func (m *Manager) UpdateRemote(ctx context.Context, id string, in RemoteInput) (RemoteEndpoint, error) {
	return m.changeRemote(ctx, id, func(tx *sql.Tx, c Configuration, e *RemoteEndpoint) error {
		if in.Environment != nil && *in.Environment != e.Environment {
			return Fields{"environment_id": "Add the endpoint to the other environment instead"}
		}
		if err := m.checkRemote(e, c, in); err != nil {
			return err
		}
		return writeRemote(ctx, tx, e)
	})
}

func (m *Manager) DeleteRemote(ctx context.Context, id string) error {
	_, err := m.changeRemote(ctx, id, func(tx *sql.Tx, c Configuration, e *RemoteEndpoint) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM remote_endpoints WHERE id=?", id)
		return err
	})
	return err
}

func (c Configuration) environment(id string) *RemoteEnvironment {
	for i := range c.Environments {
		if c.Environments[i].ID == id {
			return &c.Environments[i]
		}
	}
	return nil
}

// Remote selects the environment that remote services use. A profile names its
// own. The base workspace uses the default one. Nothing falls back silently.
func (c Configuration) Remote() *RemoteEnvironment {
	if c.Profile != nil {
		return c.environment(c.Profile.Remote)
	}
	for i := range c.Environments {
		if c.Environments[i].Default {
			return &c.Environments[i]
		}
	}
	return nil
}

// remote replaces local endpoints with those of the selected environment.
func (c Configuration) remote(s Service) Service {
	env := c.Remote()
	s.Docker = nil
	s.Endpoints = []Endpoint{}
	for _, e := range env.Of(s.ID) {
		s.Endpoints = append(s.Endpoints, e.In(env))
	}
	return s
}

// RemoteProblem explains why a remote service cannot be used yet.
func (c Configuration) RemoteProblem(s Service) string {
	env := c.Remote()
	switch {
	case s.Mode != "remote":
		return ""
	case env == nil:
		return s.Name + " is configured as Remote but no remote environment has been selected"
	case len(s.Endpoints) == 0:
		return "The " + env.Name + " environment does not define an endpoint for " + s.Name
	}
	for _, ep := range s.Endpoints {
		if ep.Remote.Approved {
			return ""
		}
	}
	return "Review and approve the " + env.Name + " endpoint of " + s.Name + " first"
}

// usesSecret names remote endpoints that authenticate with a secret.
func (c Configuration) usesSecret(id string) []string {
	var names []string
	for _, env := range c.Environments {
		for _, e := range env.Endpoints {
			if e.Secret == id {
				names = append(names, env.Name+" endpoint "+e.Name)
			}
		}
	}
	return names
}

// Usage is one variable of a service that references another service.
type Usage struct {
	Consumer  string
	Variable  environment.Variable
	Reference endpoint.Reference
	Exact     bool // the reference is the whole value
}

// Usages lists references in every scope that applies to a service, from the
// lowest to the highest precedence.
func (c Configuration) Usages(service string) []Usage {
	scopes := [][]environment.Variable{c.scope("", ""), c.scope("", service)}
	if c.Profile != nil {
		scopes = append(scopes, c.Profile.Variables, c.Profile.Service(service).Variables)
	}
	list := []Usage{}
	for _, scope := range scopes {
		for _, v := range scope {
			for _, ref := range References(v) {
				list = append(list, Usage{service, v, ref, *v.Value == ref.String()})
			}
		}
	}
	return list
}

// ServiceSecret reads a secret for a check that the user configured.
func (m *Manager) ServiceSecret(ctx context.Context, workspace, id string) (string, error) {
	c, err := m.Configuration(ctx, workspace, Base)
	if err != nil {
		return "", err
	}
	value, err := vault{ctx: ctx, store: m.Secrets, refs: c.Secrets}.Secret(id)
	if err == nil {
		m.Logs().Parser.Protect([]string{value})
	}
	return value, err
}

// References lists service references inside one variable.
func References(v environment.Variable) []endpoint.Reference {
	if v.Type != environment.Interpolated || v.Value == nil || !v.Enabled {
		return nil
	}
	return environment.ServiceReferences(*v.Value)
}

func profileRemote(c Configuration) profile.Context {
	k := profile.Context{Remote: map[string]bool{}}
	for _, e := range c.Environments {
		k.Remote[e.ID] = true
	}
	return k
}
