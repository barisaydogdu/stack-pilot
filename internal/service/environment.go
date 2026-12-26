package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"stackpilot/internal/environment"
	"stackpilot/internal/events"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/profile"
	"stackpilot/internal/secrets"
)

var errRevision = InUse("The environment changed in another window. Reload it and try again")

// configure runs one configuration change in a transaction and reports which
// running services it affects.
func (m *Manager) configure(ctx context.Context, workspace, kind string, data map[string]any, change func(*sql.Tx, Configuration) error) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	c, err := LoadConfiguration(ctx, tx, workspace, Base)
	if err != nil {
		return err
	}
	if err = change(tx, c); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	m.announce(context.WithoutCancel(ctx), workspace, kind, data)
	return nil
}

// announce publishes safe metadata only, never a value.
func (m *Manager) announce(ctx context.Context, workspace, kind string, data map[string]any) {
	m.Logs().Hub.Publish(events.Identity{Workspace: workspace}, kind, data, 1024)
	items, c, err := m.current(ctx, workspace)
	if err != nil {
		return
	}
	for _, s := range items {
		if d := m.Drift(ctx, c, s); d.Required() {
			m.Logs().Hub.Publish(events.Identity{Workspace: workspace, Service: s.ID, Execution: d.Execution}, "service.restart.required", map[string]any{"changed_keys": d.Keys, "command_changed": d.Command, "mode_changed": d.Mode}, 1024)
		}
	}
}

func revision(list []environment.Variable) string {
	last := ""
	for _, v := range list {
		last = max(last, v.Updated)
	}
	return fmt.Sprintf("%d-%s", len(list), last)
}

type environmentUpdate struct {
	Variables   *[]environment.Variable `json:"variables"`
	Inheritance *string                 `json:"inheritance"`
	Revision    string                  `json:"revision"`
}

func changedKeys(a, b []environment.Variable) []string {
	index := map[string]environment.Variable{}
	for _, v := range a {
		index[v.Key] = v
	}
	keys := []string{}
	for _, v := range b {
		old, ok := index[v.Key]
		delete(index, v.Key)
		if !ok || old.Type != v.Type || old.Secret != v.Secret || old.Enabled != v.Enabled || (old.Value == nil) != (v.Value == nil) || old.Value != nil && *old.Value != *v.Value {
			keys = append(keys, v.Key)
		}
	}
	for k := range index {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func (m *Manager) saveEnvironment(ctx context.Context, workspace, service string, u environmentUpdate) error {
	data := map[string]any{"scope": environment.Workspace}
	if service != "" {
		data["scope"], data["service_id"] = environment.Service, service
	}
	return m.configure(ctx, workspace, "environment.updated", data, func(tx *sql.Tx, c Configuration) error {
		if u.Inheritance != nil {
			if !oneOf(*u.Inheritance, "developer minimal") {
				return Fields{"inheritance": "Choose developer or minimal"}
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO workspace_settings(workspace_id,inheritance) VALUES(?,?) ON CONFLICT(workspace_id) DO UPDATE SET inheritance=excluded.inheritance", workspace, *u.Inheritance); err != nil {
				return err
			}
		}
		if u.Variables == nil {
			return nil
		}
		previous := c.scope("", service)
		if u.Revision != "" && u.Revision != revision(previous) {
			return errRevision
		}
		if err := environment.Validate(*u.Variables, previous, c.secretIDs()); err != nil {
			return err
		}
		data["keys"] = changedKeys(previous, *u.Variables)
		return environment.Replace(ctx, tx, environment.Owner{Workspace: workspace, Service: service}, previous, *u.Variables)
	})
}

type secretView struct {
	secrets.Reference
	Status string   `json:"status"`
	Users  []string `json:"used_by"`
}

func (m *Manager) secretViews(c Configuration) []secretView {
	list := []secretView{}
	for _, r := range c.Secrets {
		list = append(list, secretView{r, m.Secrets.Status(r), users(c, r)})
	}
	return list
}

// users lists keys that reference a secret in any scope.
func users(c Configuration, r secrets.Reference) []string {
	keys := []string{}
	for _, v := range c.Variables {
		if (v.Secret == r.ID || v.Value != nil && v.Type == environment.Interpolated && strings.Contains(*v.Value, "${secret."+r.Name+"}")) && !slices.Contains(keys, v.Key) {
			keys = append(keys, v.Key)
		}
	}
	return append(keys, c.usesSecret(r.ID)...)
}

type secretInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Storage     *string `json:"storage"`
	Variable    *string `json:"variable"`
	Value       *string `json:"value"`
}

func (in secretInput) apply(r *secrets.Reference) error {
	if in.Name != nil {
		r.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		r.Description = *in.Description
	}
	if in.Storage != nil {
		r.Storage = *in.Storage
	}
	if in.Variable != nil {
		r.Variable = strings.TrimSpace(*in.Variable)
	}
	if r.Storage != secrets.Environment {
		r.Variable = ""
	}
	fields := Fields{}
	if !environment.ValidName(r.Name) {
		fields["name"] = "Use letters, digits and underscores. Do not start with a digit"
	}
	if !validText(r.Description, 500) {
		fields["description"] = "Use at most 500 characters"
	}
	if !oneOf(r.Storage, "keyring session environment") {
		fields["storage"] = "Choose the system keyring, this session or a host variable"
	}
	if r.Storage == secrets.Environment && (!environment.ValidName(r.Variable) || !secrets.ValidVariable(r.Variable)) {
		fields["variable"] = "Enter a host variable name. StackPilot's own settings cannot be referenced"
	}
	if in.Value != nil && (len(*in.Value) > 64<<10 || strings.ContainsRune(*in.Value, 0) || !utf8.ValidString(*in.Value)) {
		fields["value"] = "Use UTF-8 text of at most 64 KiB"
	}
	if in.Value != nil && r.Storage == secrets.Environment {
		fields["value"] = "The value comes from the host variable"
	}
	if len(fields) > 0 {
		return fields
	}
	return nil
}

func (m *Manager) keepSecret(ctx context.Context, r secrets.Reference, value *string) error {
	if value == nil {
		return nil
	}
	if err := m.Secrets.Set(ctx, r, *value); err != nil {
		return InUse(err.Error())
	}
	m.Logs().Parser.Protect([]string{*value})
	return nil
}

func (m *Manager) createSecret(ctx context.Context, workspace string, in secretInput) (secretView, error) {
	r := secrets.Reference{Workspace: workspace, Storage: secrets.Session}
	if err := in.apply(&r); err != nil {
		return secretView{}, err
	}
	// A keyring can wait for the user. Keep that outside the transaction.
	r.ID = rand.Text()
	if err := m.keepSecret(ctx, r, in.Value); err != nil {
		return secretView{}, err
	}
	err := m.configure(ctx, workspace, "environment.updated", map[string]any{"scope": "secret"}, func(tx *sql.Tx, c Configuration) error {
		if slices.ContainsFunc(c.Secrets, func(x secrets.Reference) bool { return x.Name == r.Name }) {
			return Fields{"name": "A secret with this name already exists"}
		}
		return insertSecret(ctx, tx, &r)
	})
	if err != nil {
		if in.Value != nil {
			_ = m.Secrets.Delete(context.WithoutCancel(ctx), r)
		}
		return secretView{}, err
	}
	return secretView{r, m.Secrets.Status(r), []string{}}, nil
}

func (m *Manager) secret(ctx context.Context, id string) (secrets.Reference, Configuration, error) {
	var workspace string
	if err := m.db.QueryRowContext(ctx, "SELECT workspace_id FROM secret_references WHERE id=?", id).Scan(&workspace); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrMissing
		}
		return secrets.Reference{}, Configuration{}, err
	}
	c, err := m.Configuration(ctx, workspace, Base)
	if err != nil {
		return secrets.Reference{}, c, err
	}
	i := slices.IndexFunc(c.Secrets, func(r secrets.Reference) bool { return r.ID == id })
	if i < 0 {
		return secrets.Reference{}, c, ErrMissing
	}
	return c.Secrets[i], c, nil
}

func (m *Manager) updateSecret(ctx context.Context, id string, in secretInput) (secretView, error) {
	previous, c, err := m.secret(ctx, id)
	if err != nil {
		return secretView{}, err
	}
	r := previous
	if err = in.apply(&r); err != nil {
		return secretView{}, err
	}
	if r.Name != previous.Name && len(users(c, previous)) > 0 {
		return secretView{}, InUse("Remove references to this secret before renaming it")
	}
	if r.Storage != previous.Storage && r.Storage != secrets.Environment && in.Value == nil {
		return secretView{}, Fields{"value": "Enter the value again to change its storage"}
	}
	if slices.ContainsFunc(c.Secrets, func(x secrets.Reference) bool { return x.Name == r.Name && x.ID != r.ID }) {
		return secretView{}, Fields{"name": "A secret with this name already exists"}
	}
	if err = m.keepSecret(ctx, r, in.Value); err != nil {
		return secretView{}, err
	}
	err = m.configure(ctx, r.Workspace, "environment.updated", map[string]any{"scope": "secret"}, func(tx *sql.Tx, c Configuration) error {
		r.Updated = time.Now().UTC().Format(time.RFC3339Nano)
		result, err := tx.ExecContext(ctx, "UPDATE secret_references SET name=?,description=?,storage=?,variable=?,updated_at=? WHERE id=?", r.Name, r.Description, r.Storage, r.Variable, r.Updated, r.ID)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, ErrMissing)
		}
		return nil
	})
	if err != nil {
		return secretView{}, err
	}
	if r.Storage != previous.Storage {
		_ = m.Secrets.Delete(context.WithoutCancel(ctx), previous)
	}
	return secretView{r, m.Secrets.Status(r), users(c, r)}, nil
}

func (m *Manager) deleteSecret(ctx context.Context, id string) error {
	r, _, err := m.secret(ctx, id)
	if err != nil {
		return err
	}
	err = m.configure(ctx, r.Workspace, "environment.updated", map[string]any{"scope": "secret"}, func(tx *sql.Tx, c Configuration) error {
		if keys := users(c, r); len(keys) > 0 {
			return InUse("Still used by " + strings.Join(keys, ", ") + ". Remove those references first")
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM secret_references WHERE id=?", id)
		return err
	})
	if err == nil {
		err = m.Secrets.Delete(context.WithoutCancel(ctx), r)
	}
	return err
}

// ForgetSecrets prepares cleanup of stored values before a workspace is
// removed. Call the result after the removal has committed.
func (m *Manager) ForgetSecrets(ctx context.Context, workspace string) func() {
	c, err := m.Configuration(ctx, workspace, Base)
	if err != nil {
		return func() {}
	}
	return func() {
		for _, r := range c.Secrets {
			_ = m.Secrets.Delete(context.WithoutCancel(ctx), r)
		}
	}
}

// Overview is the resolved environment of one service for the workspace page.
type Overview struct {
	ID          string                  `json:"service_id"`
	Name        string                  `json:"name"`
	Mode        string                  `json:"execution_mode"`
	Eligible    bool                    `json:"eligible"`
	Changes     []string                `json:"changed_keys"`
	Restart     bool                    `json:"restart_required"`
	Environment *environment.Resolution `json:"environment,omitempty"`
	// Definitions are the saved service variables, including disabled ones.
	Definitions []environment.Variable `json:"definitions"`
	Revision    string                 `json:"revision"`
}

func (m *Manager) overview(ctx context.Context, workspace, profileID string) ([]Overview, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	c, err := LoadConfiguration(ctx, tx, workspace, profileID)
	if err != nil {
		return nil, err
	}
	items, err := list(ctx, tx, workspace)
	if err != nil {
		return nil, err
	}
	tx.Rollback()
	result := []Overview{}
	for _, s := range items {
		s = c.Overlay(s)
		own := c.scope("", s.ID)
		o := Overview{ID: s.ID, Name: s.Name, Mode: s.Mode, Eligible: s.Mode == "local", Changes: []string{}, Definitions: own, Revision: revision(own)}
		if o.Eligible {
			d := m.Drift(ctx, c, s)
			o.Restart = d.Required()
			if d.Keys != nil {
				o.Changes = d.Keys
			}
			if o.Environment = d.Target; o.Environment == nil {
				o.Environment = m.Environment(ctx, c, s, Draft{})
			}
		}
		result = append(result, o)
	}
	return result, nil
}

type effective struct {
	Service  string                   `json:"service_id"`
	Mode     string                   `json:"execution_mode"`
	Profile  string                   `json:"profile_id"`
	Eligible bool                     `json:"eligible"`
	Note     string                   `json:"note,omitempty"`
	Valid    bool                     `json:"valid"`
	Error    string                   `json:"error,omitempty"`
	Changes  []environment.Difference `json:"changes,omitempty"`
	*environment.Resolution
}

// ModeNote explains why StackPilot cannot change an environment.
func ModeNote(mode string) string { return modeNotes[mode] }

var modeNotes = map[string]string{
	"docker":   "StackPilot does not change the environment of an existing container. These settings configure connections and health checks only.",
	"remote":   "Remote applications are managed outside StackPilot. These settings do not reach them.",
	"external": "This application is started outside StackPilot. Configure its environment in your IDE or terminal.",
}

// effective resolves saved configuration, or a draft that is never stored.
func (m *Manager) effective(ctx context.Context, id, profileID string, d *Draft) (effective, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return effective{}, err
	}
	defer tx.Rollback()
	s, err := scan(tx.QueryRowContext(ctx, selection+"WHERE id=?", id))
	if err != nil {
		return effective{}, err
	}
	c, err := LoadConfiguration(ctx, tx, s.WorkspaceID, profileID)
	if err != nil {
		return effective{}, err
	}
	tx.Rollback()
	s = c.Overlay(s)
	e := effective{Service: id, Mode: s.Mode, Eligible: s.Mode == "local", Note: modeNotes[s.Mode], Valid: true}
	if c.Profile != nil {
		e.Profile = c.Profile.ID
	}
	if d == nil {
		e.Resolution = m.Environment(ctx, c, s, Draft{})
	} else {
		if d.Service != nil {
			if err = environment.Validate(*d.Service, c.scope("", id), c.secretIDs()); err != nil {
				return effective{}, err
			}
		}
		e.Resolution = m.Environment(ctx, c, s, *d)
		e.Changes = environment.Compare(m.Environment(ctx, c, s, Draft{}), e.Resolution)
	}
	if err := e.Resolution.Err(s.Name); err != nil && e.Eligible {
		e.Valid, e.Error = false, err.Error()
	}
	return e, nil
}

// source selects dotenv text from a service directory or from a paste.
type source struct {
	Service string  `json:"service_id"`
	Path    string  `json:"path"`
	Content *string `json:"content"`
}

type parsed struct {
	Key       string  `json:"key"`
	Value     *string `json:"value"`
	Line      int     `json:"line"`
	Sensitive bool    `json:"sensitive"`
	Type      string  `json:"type"`
}

func (m *Manager) read(ctx context.Context, workspace string, in source) ([]environment.Pair, []environment.Diagnostic, error) {
	data := []byte{}
	if in.Content != nil {
		data = []byte(*in.Content)
	} else {
		s, err := m.record(ctx, in.Service)
		if err != nil {
			return nil, nil, err
		}
		if s.WorkspaceID != workspace {
			return nil, nil, ErrMissing
		}
		if data, err = m.roots.ReadFile(s.Directory, in.Path, environment.MaxFile); err != nil {
			if errors.Is(err, filesystem.ErrFileMissing) || errors.Is(err, filesystem.ErrFileDenied) || errors.Is(err, filesystem.ErrFileSize) {
				return nil, nil, Fields{"path": err.Error()}
			}
			return nil, nil, err
		}
	}
	pairs, notes := environment.Parse(data)
	if notes == nil {
		notes = []environment.Diagnostic{}
	}
	return pairs, notes, nil
}

func describePairs(pairs []environment.Pair) []parsed {
	list := []parsed{}
	for _, p := range pairs {
		value := environment.FileValues([]environment.Pair{p})[0]
		item := parsed{Key: p.Key, Line: p.Line, Type: value.Type, Sensitive: environment.LooksSensitive(p.Key, p.Value)}
		if !item.Sensitive {
			item.Value = &p.Value
		}
		list = append(list, item)
	}
	return list
}

type importRequest struct {
	source
	Target string `json:"target_service_id"`
	Items  []struct {
		Key      string `json:"key"`
		As       string `json:"as"` // plain or secret
		Storage  string `json:"storage"`
		Reviewed bool   `json:"not_sensitive"`
	} `json:"items"`
}

// importVariables copies only reviewed keys. Values read from a file never
// travel through the browser.
func (m *Manager) importVariables(ctx context.Context, workspace string, in importRequest) error {
	pairs, _, err := m.read(ctx, workspace, in.source)
	if err != nil {
		return err
	}
	if len(in.Items) == 0 {
		return Fields{"items": "Select at least one variable"}
	}
	current, err := m.Configuration(ctx, workspace, Base)
	if err != nil {
		return err
	}
	// Store values first, so a waiting keyring cannot hold the transaction.
	var stored []secrets.Reference
	discard := func() {
		for _, r := range stored {
			_ = m.Secrets.Delete(context.WithoutCancel(ctx), r)
		}
	}
	for _, item := range in.Items {
		if item.As != environment.Secret {
			continue
		}
		i := slices.IndexFunc(pairs, func(p environment.Pair) bool { return p.Key == item.Key })
		if i < 0 || !oneOf(item.Storage, "keyring session") {
			discard()
			return Fields{"items": "Choose reviewed variables and where to store secret values"}
		}
		r := secrets.Reference{ID: rand.Text(), Workspace: workspace, Name: item.Key, Storage: item.Storage, Description: "Imported"}
		for n := 2; slices.ContainsFunc(current.Secrets, func(x secrets.Reference) bool { return x.Name == r.Name }); n++ {
			r.Name = fmt.Sprintf("%s_%d", item.Key, n)
		}
		current.Secrets = append(current.Secrets, r)
		stored = append(stored, r)
		if err = m.keepSecret(ctx, r, &pairs[i].Value); err != nil {
			discard()
			return err
		}
	}
	data := map[string]any{"scope": environment.Workspace}
	if in.Target != "" {
		data["scope"], data["service_id"] = environment.Service, in.Target
	}
	err = m.configure(ctx, workspace, "environment.updated", data, func(tx *sql.Tx, c Configuration) error {
		if in.Target != "" {
			var owner string
			if tx.QueryRowContext(ctx, "SELECT workspace_id FROM services WHERE id=?", in.Target).Scan(&owner) != nil || owner != workspace {
				return ErrMissing
			}
		}
		previous := c.scope("", in.Target)
		list := slices.Clone(previous)
		ids := c.secretIDs()
		keys := []string{}
		next := 0
		for _, item := range in.Items {
			i := slices.IndexFunc(pairs, func(p environment.Pair) bool { return p.Key == item.Key })
			if i < 0 || slices.Contains(keys, item.Key) {
				return Fields{"items": "Choose distinct variables from the reviewed text"}
			}
			keys = append(keys, item.Key)
			p := pairs[i]
			v := environment.Variable{Key: p.Key, Type: environment.FileValues([]environment.Pair{p})[0].Type, Value: &p.Value, Enabled: true, Reviewed: item.Reviewed}
			at := slices.IndexFunc(list, func(x environment.Variable) bool { return x.Key == p.Key })
			if at >= 0 {
				v.Required, v.Description, v.Enabled = list[at].Required, list[at].Description, list[at].Enabled
			}
			if item.As == environment.Secret {
				r := stored[next]
				next++
				if err := insertSecret(ctx, tx, &r); err != nil {
					return err
				}
				ids[r.ID] = true
				v.Type, v.Value, v.Secret = environment.Secret, nil, r.ID
			}
			if at >= 0 {
				list[at] = v
			} else {
				list = append(list, v)
			}
		}
		data["keys"] = keys
		if err := environment.Validate(list, previous, ids); err != nil {
			return err
		}
		return environment.Replace(ctx, tx, environment.Owner{Workspace: workspace, Service: in.Target}, previous, list)
	})
	if err != nil {
		discard()
	}
	return err
}

// Profile management. Runtime behavior belongs to the orchestrator.

func (c Configuration) known(items []Service) profile.Context {
	k := profileRemote(c)
	k.Services, k.Secrets, k.Host = map[string]profile.Known{}, c.secretIDs(), hostValid
	for _, s := range items {
		eps := map[string]bool{}
		for _, ep := range s.Endpoints {
			eps[ep.ID] = true
		}
		k.Services[s.ID] = profile.Known{Name: s.Name, Local: s.Docker == nil && s.Directory != "" && s.Executable != "", Docker: s.Docker != nil, Endpoints: eps}
	}
	return k
}

// InsertProfile creates a profile inside the caller's transaction.
func InsertProfile(ctx context.Context, tx *sql.Tx, workspace string, changes profile.Changes) (*profile.Profile, error) {
	c, err := LoadConfiguration(ctx, tx, workspace, Base)
	if err != nil {
		return nil, err
	}
	items, err := list(ctx, tx, workspace)
	if err != nil {
		return nil, err
	}
	return profile.Create(ctx, tx, workspace, changes, c.known(items))
}

func (m *Manager) CreateProfile(ctx context.Context, workspace string, changes profile.Changes) (*profile.Profile, error) {
	var p *profile.Profile
	data := map[string]any{}
	err := m.configure(ctx, workspace, "profile.created", data, func(tx *sql.Tx, c Configuration) (err error) {
		if p, err = InsertProfile(ctx, tx, workspace, changes); err == nil {
			data["profile_id"] = p.ID
		}
		return err
	})
	return p, err
}

// ProfileOwner finds the workspace of a profile.
func (m *Manager) ProfileOwner(ctx context.Context, id string) (string, error) {
	var workspace string
	err := m.db.QueryRowContext(ctx, "SELECT workspace_id FROM profiles WHERE id=?", id).Scan(&workspace)
	if errors.Is(err, sql.ErrNoRows) {
		err = profile.ErrMissing
	}
	return workspace, err
}

func (m *Manager) changeProfile(ctx context.Context, id, kind string, change func(*sql.Tx, Configuration, profile.Profile) error) error {
	workspace, err := m.ProfileOwner(ctx, id)
	if err != nil {
		return err
	}
	return m.configure(ctx, workspace, kind, map[string]any{"profile_id": id}, func(tx *sql.Tx, c Configuration) error {
		i := slices.IndexFunc(c.Profiles, func(p profile.Profile) bool { return p.ID == id })
		if i < 0 {
			return profile.ErrMissing
		}
		return change(tx, c, c.Profiles[i])
	})
}

func (m *Manager) UpdateProfile(ctx context.Context, id string, changes profile.Changes) (*profile.Profile, error) {
	var p *profile.Profile
	err := m.changeProfile(ctx, id, "profile.updated", func(tx *sql.Tx, c Configuration, old profile.Profile) error {
		items, err := list(ctx, tx, c.Workspace)
		if err == nil {
			p, err = profile.Update(ctx, tx, old, changes, c.known(items))
		}
		return err
	})
	return p, err
}

func (m *Manager) DuplicateProfile(ctx context.Context, id string) (*profile.Profile, error) {
	var p *profile.Profile
	err := m.changeProfile(ctx, id, "profile.created", func(tx *sql.Tx, c Configuration, old profile.Profile) (err error) {
		p, err = profile.Copy(ctx, tx, old, c.Workspace, func(id string) string { return id })
		return err
	})
	return p, err
}

func (m *Manager) DeleteProfile(ctx context.Context, id string) error {
	return m.changeProfile(ctx, id, "profile.deleted", func(tx *sql.Tx, c Configuration, p profile.Profile) error {
		return profile.Delete(ctx, tx, id)
	})
}

// SelectProfile stores the choice shown in the workspace header. It never
// changes a running service.
func (m *Manager) SelectProfile(ctx context.Context, workspace, id string) error {
	return m.configure(ctx, workspace, "profile.selected", map[string]any{"profile_id": id}, func(tx *sql.Tx, c Configuration) error {
		if id != "" && !slices.ContainsFunc(c.Profiles, func(p profile.Profile) bool { return p.ID == id }) {
			return profile.ErrMissing
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO workspace_settings(workspace_id,selected_profile_id) VALUES(?,nullif(?,'')) ON CONFLICT(workspace_id) DO UPDATE SET selected_profile_id=excluded.selected_profile_id", workspace, id)
		return err
	})
}
