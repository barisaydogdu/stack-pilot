package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"stackpilot/internal/endpoint"
	"stackpilot/internal/environment"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/process"
	"stackpilot/internal/profile"
	"stackpilot/internal/secrets"
)

// Active selects the applied profile. Base selects the workspace without one.
const (
	Active = "active"
	Base   = ""
)

// Settings hold the profile choices of one workspace.
type Settings struct {
	Inheritance string `json:"inheritance"`
	Selected    string `json:"selected_profile_id"`
	Applied     string `json:"applied_profile_id"`
	State       string `json:"applied_state"`
}

// Configuration is one consistent read of everything that shapes a launch
// besides the service record itself.
type Configuration struct {
	Settings
	Workspace string
	// Services are the saved records without an overlay.
	Services     []Service
	Environments []RemoteEnvironment
	Variables    []environment.Variable
	Secrets      []secrets.Reference
	Profiles     []profile.Profile
	Profile      *profile.Profile // nil for the base configuration
}

func settings(ctx context.Context, tx *sql.Tx, workspace string) (Settings, error) {
	s := Settings{Inheritance: "developer"}
	err := tx.QueryRowContext(ctx, "SELECT inheritance,ifnull(selected_profile_id,''),ifnull(applied_profile_id,''),applied_state FROM workspace_settings WHERE workspace_id=?", workspace).Scan(&s.Inheritance, &s.Selected, &s.Applied, &s.State)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return s, err
}

func loadSecrets(ctx context.Context, tx *sql.Tx, workspace string) ([]secrets.Reference, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,workspace_id,name,description,storage,variable,created_at,updated_at FROM secret_references WHERE workspace_id=? ORDER BY name", workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []secrets.Reference{}
	for rows.Next() {
		var r secrets.Reference
		if err = rows.Scan(&r.ID, &r.Workspace, &r.Name, &r.Description, &r.Storage, &r.Variable, &r.Created, &r.Updated); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

// LoadConfiguration reads inside the caller's transaction.
func LoadConfiguration(ctx context.Context, tx *sql.Tx, workspace, profileID string) (Configuration, error) {
	c := Configuration{Workspace: workspace}
	if err := exists(ctx, tx, workspace); err != nil {
		return c, err
	}
	var err error
	if c.Settings, err = settings(ctx, tx, workspace); err != nil {
		return c, err
	}
	if c.Variables, err = environment.Load(ctx, tx, workspace); err != nil {
		return c, err
	}
	if c.Secrets, err = loadSecrets(ctx, tx, workspace); err != nil {
		return c, err
	}
	if c.Environments, err = loadRemote(ctx, tx, workspace); err != nil {
		return c, err
	}
	if c.Services, err = list(ctx, tx, workspace); err != nil {
		return c, err
	}
	if c.Profiles, err = profile.List(ctx, tx, workspace, c.Variables); err != nil {
		return c, err
	}
	if profileID == Active {
		profileID = c.Applied
	}
	if profileID == Base {
		return c, nil
	}
	i := slices.IndexFunc(c.Profiles, func(p profile.Profile) bool { return p.ID == profileID })
	if i < 0 {
		return c, profile.ErrMissing
	}
	c.Profile = &c.Profiles[i]
	return c, nil
}

func (m *Manager) Configuration(ctx context.Context, workspace, profileID string) (Configuration, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Configuration{}, err
	}
	defer tx.Rollback()
	return LoadConfiguration(ctx, tx, workspace, profileID)
}

func (c Configuration) scope(profileID, service string) []environment.Variable {
	return environment.Select(c.Variables, environment.Owner{Workspace: c.Workspace, Profile: profileID, Service: service})
}

func (c Configuration) secretIDs() map[string]bool {
	ids := map[string]bool{}
	for _, r := range c.Secrets {
		ids[r.ID] = true
	}
	return ids
}

// Digest identifies configuration that a reviewed plan depends on. It holds
// no secret value, only the time a reference last changed.
func (c Configuration) Digest(w io.Writer) {
	e := json.NewEncoder(w)
	_ = e.Encode(c.Inheritance)
	_ = e.Encode(c.scope("", ""))
	for _, v := range c.Variables {
		if v.Scope == environment.Service {
			_ = e.Encode(v)
		}
	}
	for _, r := range c.Secrets {
		fmt.Fprintln(w, r.ID, r.Updated)
	}
	if c.Profile != nil {
		_ = e.Encode(c.Profile)
	}
	if env := c.Remote(); env != nil {
		_ = e.Encode(env)
	}
}

// Overlay applies the profile to a copy of the service. Persisted
// configuration never changes.
func (c Configuration) Overlay(s Service) Service {
	if s.base == "" {
		s.base = s.Mode
	}
	if c.Profile == nil {
		if s.Mode == "remote" {
			return c.remote(s)
		}
		return s
	}
	o := c.Profile.Service(s.ID)
	if o.Mode != "" && o.Mode != "docker" && !(o.Mode == "local" && s.Docker != nil) {
		s.Mode = o.Mode
	}
	switch o.Participation {
	case profile.Root, profile.Available:
		s.Enabled = true
	case profile.Excluded:
		s.Enabled = false
		s.Excluded = c.Profile.Name
	}
	if s.Mode == "remote" {
		return c.remote(s)
	}
	if s.Mode == "external" {
		s.Docker = nil
	}
	if len(o.Endpoints) > 0 {
		s.Endpoints = slices.Clone(s.Endpoints)
		for i := range s.Endpoints {
			for _, ep := range o.Endpoints {
				if ep.ID == s.Endpoints[i].ID {
					s.Endpoints[i].Host, s.Endpoints[i].Port = ep.Host, ep.Port
				}
			}
		}
	}
	return s
}

// BaseMode is the saved execution mode of an overlaid service.
func (s Service) BaseMode() string {
	if s.base == "" {
		return s.Mode
	}
	return s.base
}

// overrides are explicit runtime values. They last until StackPilot stops.
type overrides struct {
	sync.Mutex
	values map[string]map[string]string
}

func (o *overrides) get(id string) map[string]string {
	o.Lock()
	defer o.Unlock()
	return maps.Clone(o.values[id])
}

func (o *overrides) set(id string, values map[string]string) {
	o.Lock()
	defer o.Unlock()
	if len(values) == 0 {
		delete(o.values, id)
		return
	}
	o.values[id] = maps.Clone(values)
}

type vault struct {
	Resolver
	ctx   context.Context
	store *secrets.Store
	refs  []secrets.Reference
	fresh bool
}

func (v vault) Service(ref endpoint.Reference) (string, *environment.Problem) {
	return v.Reference(v.ctx, ref)
}

func (v vault) Named(name string) (string, bool) {
	for _, r := range v.refs {
		if r.Name == name {
			return r.ID, true
		}
	}
	return "", false
}

func (v vault) Secret(id string) (string, error) {
	for _, r := range v.refs {
		if r.ID == id {
			value, err := v.store.Get(v.ctx, r, v.fresh)
			if err != nil {
				return "", fmt.Errorf("Secret %s: %w", r.Name, err)
			}
			return value, nil
		}
	}
	return "", errors.New("Secret reference no longer exists")
}

// Draft replaces the service scope during a preview without saving it.
type Draft struct {
	Service *[]environment.Variable
	Runtime map[string]string
	fresh   bool
}

func (m *Manager) files(s Service) ([]environment.Layer, []environment.Source) {
	var layers []environment.Layer
	var reports []environment.Source
	for _, ref := range s.References {
		report := environment.Source{Path: ref.Path, Required: ref.Required, State: "loaded", Diagnostics: []environment.Diagnostic{}}
		data, err := m.roots.ReadFile(s.Directory, ref.Path, environment.MaxFile)
		switch {
		case errors.Is(err, filesystem.ErrFileMissing):
			report.State = "missing"
		case errors.Is(err, filesystem.ErrFileSize):
			report.State = "too_large"
		case err != nil:
			report.State = "denied"
		default:
			pairs, notes := environment.Parse(data)
			if notes != nil {
				report.Diagnostics = notes
			}
			if len(notes) == 1 && notes[0].Line == 0 {
				report.State = "invalid"
				break
			}
			report.Count = len(pairs)
			layers = append(layers, environment.Layer{Source: environment.File, Detail: ref.Path, Values: environment.FileValues(pairs)})
		}
		reports = append(reports, report)
	}
	return layers, reports
}

// Environment resolves one service from lowest to highest precedence. Files
// are read on every call and never cached.
func (m *Manager) Environment(ctx context.Context, c Configuration, s Service, d Draft) *environment.Resolution {
	host := environment.Inherit(os.Environ(), c.Inheritance)
	layers := []environment.Layer{
		{Source: environment.System, Values: environment.HostValues(host)},
		{Source: environment.Workspace, Values: environment.Values(c.scope("", ""))},
	}
	files, reports := m.files(s)
	layers = append(layers, files...)
	own := c.scope("", s.ID)
	if d.Service != nil {
		own = *d.Service
	}
	layers = append(layers, environment.Layer{Source: environment.Service, Values: environment.Values(own)})
	if p := c.Profile; p != nil {
		layers = append(layers,
			environment.Layer{Source: environment.Profile, Detail: p.Name, Values: environment.Values(p.Variables)},
			environment.Layer{Source: environment.ProfileService, Detail: p.Name, Values: environment.Values(p.Service(s.ID).Variables)})
	}
	runtime := d.Runtime
	if runtime == nil {
		runtime = m.overrides.get(s.ID)
	}
	layers = append(layers, environment.Layer{Source: environment.Runtime, Values: environment.HostValues(runtime)})
	r := environment.Resolve(layers, vault{m.Resolver(c), ctx, m.Secrets, c.Secrets, d.fresh})
	r.AddFiles(reports)
	return r
}

// launching resolves the environment of one execution right before it starts.
func (m *Manager) launching(s Service, c Configuration) process.Config {
	config := s.launchConfig()
	config.Resolve = func(ctx context.Context, target *process.Config) error {
		r := m.Environment(ctx, c, s, Draft{fresh: true})
		if err := r.Err(s.Name); err != nil {
			return err
		}
		m.Logs().Parser.Protect(r.Redact())
		target.Environment, target.Resolved = r.Environ(), r
		return nil
	}
	return config
}

// Drift compares a live native execution with the configuration that its
// next execution would use.
type Drift struct {
	Live      bool
	Execution string
	Command   bool
	Mode      bool
	Keys      []string
	State     string
	Launched  *environment.Resolution
	Target    *environment.Resolution
}

func (d Drift) Required() bool { return d.Live && (d.Command || d.Mode || len(d.Keys) > 0) }

func (m *Manager) Drift(ctx context.Context, c Configuration, s Service) Drift {
	config, execution, live := m.runtime.Launched(s.ID)
	d := Drift{Live: live, Execution: execution}
	if !live {
		return d
	}
	d.Launched, _ = config.Resolved.(*environment.Resolution)
	d.State = "up_to_date"
	if s.Mode != "local" {
		d.Mode, d.State = true, "restart_required"
		return d
	}
	d.Command = !config.SameCommand(s.launchConfig())
	d.Target = m.Environment(ctx, c, s, Draft{})
	if d.Launched != nil {
		d.Keys = environment.Changed(d.Launched, d.Target)
	}
	if d.Required() {
		d.State = "restart_required"
	}
	for _, p := range d.Target.Problems {
		if p.Code == "environment_file_unavailable" {
			d.State = "file_unavailable"
		}
	}
	if d.Target.Err(s.Name) != nil && d.State != "file_unavailable" {
		d.State = "missing_configuration"
	}
	return d
}

// describe adds the configuration comparison to a runtime snapshot.
func (m *Manager) describe(ctx context.Context, c Configuration, s Service, r process.Status) process.Status {
	d := m.Drift(ctx, c, s)
	if d.Live && d.Execution == r.Execution {
		r.Changes, r.Configuration = d.Keys, d.State
		r.RestartRequired = r.RestartRequired || d.Required()
	}
	return r
}

// Reload returns the saved service with the applied profile on top.
func (m *Manager) reload(ctx context.Context, id string) (Service, Configuration, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Service{}, Configuration{}, err
	}
	defer tx.Rollback()
	s, err := scan(tx.QueryRowContext(ctx, selection+"WHERE id=?", id))
	if err != nil {
		return Service{}, Configuration{}, err
	}
	c, err := LoadConfiguration(ctx, tx, s.WorkspaceID, Active)
	return c.Overlay(s), c, err
}

// SetApplied records which profile shapes launches. It starts nothing.
func (m *Manager) SetApplied(ctx context.Context, workspace, id, state string) error {
	_, err := m.db.ExecContext(ctx, `INSERT INTO workspace_settings(workspace_id,selected_profile_id,applied_profile_id,applied_state) VALUES(?1,nullif(?2,''),nullif(?2,''),?3)
 ON CONFLICT(workspace_id) DO UPDATE SET selected_profile_id=excluded.selected_profile_id,applied_profile_id=excluded.applied_profile_id,applied_state=excluded.applied_state`, workspace, id, state)
	return err
}

// FinishApplied changes the state only while the same profile is applied.
func (m *Manager) FinishApplied(ctx context.Context, workspace, id, state string) error {
	_, err := m.db.ExecContext(ctx, "UPDATE workspace_settings SET applied_state=? WHERE workspace_id=? AND ifnull(applied_profile_id,'')=?", state, workspace, id)
	return err
}

// RestoreApplied returns to the previous profile after a transition that
// changed nothing. The selection stays with the user.
func (m *Manager) RestoreApplied(ctx context.Context, workspace, id, previous, state string) error {
	_, err := m.db.ExecContext(ctx, "UPDATE workspace_settings SET applied_profile_id=nullif(?,''),applied_state=? WHERE workspace_id=? AND ifnull(applied_profile_id,'')=?", previous, state, workspace, id)
	return err
}

func insertSecret(ctx context.Context, tx *sql.Tx, r *secrets.Reference) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if r.ID == "" {
		r.ID = rand.Text()
	}
	r.Created, r.Updated = now, now
	_, err := tx.ExecContext(ctx, "INSERT INTO secret_references(id,workspace_id,name,description,storage,variable,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)",
		r.ID, r.Workspace, r.Name, r.Description, r.Storage, r.Variable, r.Created, r.Updated)
	return err
}

// copyConfiguration duplicates variables, secret references and profiles.
// Secret values are not copied. They have to be entered again.
func copyConfiguration(ctx context.Context, tx *sql.Tx, source, target string, ids map[string]string) error {
	c, err := LoadConfiguration(ctx, tx, source, Base)
	if err != nil {
		return err
	}
	for _, r := range c.Secrets {
		old := r.ID
		r.ID, r.Workspace = "", target
		if err = insertSecret(ctx, tx, &r); err != nil {
			return err
		}
		ids[old] = r.ID
	}
	remap := func(id string) string { return ids[id] }
	translate := func(list []environment.Variable) []environment.Variable {
		for i := range list {
			if list[i].Secret != "" {
				list[i].Secret = remap(list[i].Secret)
			}
		}
		return list
	}
	if err = environment.Replace(ctx, tx, environment.Owner{Workspace: target}, nil, translate(c.scope("", ""))); err != nil {
		return err
	}
	items, err := list(ctx, tx, source)
	if err != nil {
		return err
	}
	for _, s := range items {
		if err = environment.Replace(ctx, tx, environment.Owner{Workspace: target, Service: remap(s.ID)}, nil, translate(c.scope("", s.ID))); err != nil {
			return err
		}
	}
	for _, env := range c.Environments {
		// Like command approval, outbound access needs a new decision.
		old := env.ID
		if err = copyEnvironment(ctx, tx, &env, target, remap, false); err != nil {
			return err
		}
		ids[old] = env.ID
	}
	selected := ""
	for _, p := range c.Profiles {
		created, err := profile.Copy(ctx, tx, p, target, remap)
		if err != nil {
			return err
		}
		if p.ID == c.Selected {
			selected = created.ID
		}
	}
	// Applied state describes running processes, which are never copied.
	_, err = tx.ExecContext(ctx, "INSERT INTO workspace_settings(workspace_id,inheritance,selected_profile_id) VALUES(?,?,nullif(?,''))", target, c.Inheritance, selected)
	return err
}
