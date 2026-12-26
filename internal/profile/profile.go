// Package profile stores development profiles. A profile references existing
// services and keeps only its differences from the base configuration.
package profile

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"stackpilot/internal/environment"
)

const (
	Inherit   = "inherit"
	Root      = "root"
	Available = "available"
	Excluded  = "excluded"
)

var (
	ErrMissing   = errors.New("Profile not found")
	ErrDuplicate = errors.New("A profile with this name already exists in this workspace")
)

type Fields map[string]string

func (Fields) Error() string { return "Profile validation failed" }

// Endpoint tells StackPilot where to observe an application under this
// profile. It does not change where the application listens.
type Endpoint struct {
	ID   string `json:"endpoint_id"`
	Host string `json:"host"`
	Port int    `json:"port"`
}

type Service struct {
	ID            string                 `json:"service_id"`
	Participation string                 `json:"participation"`
	Mode          string                 `json:"execution_mode"`
	Condition     string                 `json:"startup_condition"`
	Endpoints     []Endpoint             `json:"endpoints"`
	Variables     []environment.Variable `json:"variables"`
}

type Profile struct {
	ID          string `json:"id"`
	Workspace   string `json:"workspace_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Color       string `json:"color"`
	Default     bool   `json:"is_default"`
	// Remote names the remote environment. Empty means none.
	Remote    string                 `json:"remote_environment_id"`
	Services  []Service              `json:"services"`
	Variables []environment.Variable `json:"variables"`
	Created   string                 `json:"created_at"`
	Updated   string                 `json:"updated_at"`
}

type Changes struct {
	Name        *string                 `json:"name"`
	Description *string                 `json:"description"`
	Icon        *string                 `json:"icon"`
	Color       *string                 `json:"color"`
	Default     *bool                   `json:"is_default"`
	Remote      *string                 `json:"remote_environment_id"`
	Services    *[]Service              `json:"services"`
	Variables   *[]environment.Variable `json:"variables"`
}

// Service returns the override of one service, or its inherited default.
func (p *Profile) Service(id string) Service {
	if p != nil {
		for _, s := range p.Services {
			if s.ID == id {
				return s
			}
		}
	}
	return Service{ID: id, Participation: Inherit}
}

func (p *Profile) Roots() []string {
	ids := []string{}
	for _, s := range p.Services {
		if s.Participation == Root {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

func (p *Profile) apply(c Changes) {
	if c.Name != nil {
		p.Name = *c.Name
	}
	if c.Description != nil {
		p.Description = *c.Description
	}
	if c.Icon != nil {
		p.Icon = *c.Icon
	}
	if c.Color != nil {
		p.Color = *c.Color
	}
	if c.Default != nil {
		p.Default = *c.Default
	}
	if c.Remote != nil {
		p.Remote = *c.Remote
	}
	if c.Services != nil {
		p.Services = *c.Services
	}
	if c.Variables != nil {
		p.Variables = *c.Variables
	}
}

// Known is what validation needs to know about a workspace service.
type Known struct {
	Name      string
	Local     bool // a directory and an executable are configured
	Docker    bool // an approved container registration exists
	Endpoints map[string]bool
}

type Context struct {
	Services map[string]Known
	Secrets  map[string]bool
	Remote   map[string]bool
	Host     func(string) bool
}

var color = regexp.MustCompile("^#[a-fA-F0-9]{6}$")

func text(s string, limit int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit && !strings.ContainsRune(s, 0)
}

func (p *Profile) validate(c Context, previous *Profile, services bool) error {
	fields := Fields{}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || !text(p.Name, 80) {
		fields["name"] = "Enter a name of 1–80 characters"
	}
	if !text(p.Description, 500) {
		fields["description"] = "Description cannot exceed 500 characters"
	}
	if !slices.Contains([]string{"layers", "code", "box", "globe", "database", "terminal", "rocket", "folder"}, p.Icon) {
		fields["icon"] = "Select a profile icon"
	}
	if !color.MatchString(p.Color) {
		fields["color"] = "Use a six-digit hex color"
	}
	if p.Remote != "" && !c.Remote[p.Remote] {
		fields["remote_environment_id"] = "Choose a remote environment of this workspace"
	}
	variables := func(prefix string, list, old []environment.Variable) {
		var problems environment.Fields
		if errors.As(environment.Validate(list, old, c.Secrets), &problems) {
			for k, v := range problems {
				fields[prefix+k] = v
			}
		}
	}
	variables("", p.Variables, previous.Variables)
	seen := map[string]bool{}
	for i := range p.Services {
		if !services {
			break // Saved overrides may outlive an edited service. The plan reports them.
		}
		s := &p.Services[i]
		at := fmt.Sprintf("services.%d.", i)
		known, ok := c.Services[s.ID]
		if !ok || seen[s.ID] {
			fields[at+"service_id"] = "Choose distinct services from this workspace"
			continue
		}
		seen[s.ID] = true
		if s.Participation == "" {
			s.Participation = Inherit
		}
		if !slices.Contains([]string{Inherit, Root, Available, Excluded}, s.Participation) {
			fields[at+"participation"] = "Choose inherit, root, available or excluded"
		}
		switch s.Mode {
		case "", "external", "remote": // The plan reports missing remote endpoints.
		case "local":
			if !known.Local {
				fields[at+"execution_mode"] = known.Name + " needs a working directory and executable for Local"
			}
		case "docker":
			if !known.Docker {
				fields[at+"execution_mode"] = known.Name + " has no registered container"
			}
		default:
			fields[at+"execution_mode"] = "Choose local, docker, external or remote"
		}
		if !slices.Contains([]string{"", "running", "ready"}, s.Condition) {
			fields[at+"startup_condition"] = "Choose running or ready"
		}
		used := map[string]bool{}
		for j, ep := range s.Endpoints {
			if !known.Endpoints[ep.ID] || used[ep.ID] {
				fields[fmt.Sprintf("%sendpoints.%d.endpoint_id", at, j)] = "Choose distinct endpoints of " + known.Name
			}
			used[ep.ID] = true
			if ep.Port < 1 || ep.Port > 65535 || c.Host != nil && !c.Host(ep.Host) {
				fields[fmt.Sprintf("%sendpoints.%d.host", at, j)] = "Enter a valid host and port"
			}
		}
		if s.Endpoints == nil {
			s.Endpoints = []Endpoint{}
		}
		if s.Variables == nil {
			s.Variables = []environment.Variable{}
		}
		variables(at, s.Variables, previous.Service(s.ID).Variables)
	}
	if len(fields) > 0 {
		return fields
	}
	return nil
}

// List reads all profiles of a workspace, ordered by name.
func List(ctx context.Context, tx *sql.Tx, workspace string, variables []environment.Variable) ([]Profile, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,workspace_id,name,description,icon,color,is_default,ifnull(remote_environment_id,''),created_at,updated_at FROM profiles WHERE workspace_id=? ORDER BY name_key", workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Profile{}
	index := map[string]int{}
	for rows.Next() {
		p := Profile{Services: []Service{}}
		if err = rows.Scan(&p.ID, &p.Workspace, &p.Name, &p.Description, &p.Icon, &p.Color, &p.Default, &p.Remote, &p.Created, &p.Updated); err != nil {
			return nil, err
		}
		p.Variables = environment.Select(variables, environment.Owner{Workspace: workspace, Profile: p.ID})
		index[p.ID] = len(list)
		list = append(list, p)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT p.profile_id,p.service_id,p.participation,p.execution_mode,p.startup_condition,p.endpoints_json
 FROM profile_services p JOIN services s ON s.id=p.service_id WHERE p.workspace_id=? ORDER BY s.name_key`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var owner, raw string
		var s Service
		if err = rows.Scan(&owner, &s.ID, &s.Participation, &s.Mode, &s.Condition, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &s.Endpoints); err != nil {
			return nil, err
		}
		s.Variables = environment.Select(variables, environment.Owner{Workspace: workspace, Profile: owner, Service: s.ID})
		p := &list[index[owner]]
		p.Services = append(p.Services, s)
	}
	return list, rows.Err()
}

func unique(err error) error {
	var dbErr *sqlite.Error
	if errors.As(err, &dbErr) && dbErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
		return ErrDuplicate
	}
	return err
}

func write(ctx context.Context, tx *sql.Tx, p *Profile, previous *Profile) error {
	p.Updated = time.Now().UTC().Format(time.RFC3339Nano)
	if p.Default {
		if _, err := tx.ExecContext(ctx, "UPDATE profiles SET is_default=0 WHERE workspace_id=? AND id<>?", p.Workspace, p.ID); err != nil {
			return err
		}
	}
	key := cases.Fold().String(p.Name)
	_, err := tx.ExecContext(ctx, `INSERT INTO profiles(id,workspace_id,name,name_key,description,icon,color,is_default,remote_environment_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,nullif(?,''),?,?)
 ON CONFLICT(id) DO UPDATE SET name=excluded.name,name_key=excluded.name_key,description=excluded.description,icon=excluded.icon,color=excluded.color,is_default=excluded.is_default,remote_environment_id=excluded.remote_environment_id,updated_at=excluded.updated_at`,
		p.ID, p.Workspace, p.Name, key, p.Description, p.Icon, p.Color, p.Default, p.Remote, p.Created, p.Updated)
	if err != nil {
		return unique(err)
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM profile_services WHERE profile_id=?", p.ID); err != nil {
		return err
	}
	for _, s := range previous.Services {
		if err = environment.Replace(ctx, tx, environment.Owner{Workspace: p.Workspace, Profile: p.ID, Service: s.ID}, s.Variables, nil); err != nil {
			return err
		}
	}
	kept := []Service{}
	for _, s := range p.Services {
		if s.Participation == Inherit && s.Mode == "" && s.Condition == "" && len(s.Endpoints)+len(s.Variables) == 0 {
			continue // Nothing differs from the base configuration.
		}
		raw, err := json.Marshal(s.Endpoints)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO profile_services(profile_id,service_id,workspace_id,participation,execution_mode,startup_condition,endpoints_json) VALUES(?,?,?,?,?,?,?)`,
			p.ID, s.ID, p.Workspace, s.Participation, s.Mode, s.Condition, string(raw)); err != nil {
			return err
		}
		if err = environment.Replace(ctx, tx, environment.Owner{Workspace: p.Workspace, Profile: p.ID, Service: s.ID}, previous.Service(s.ID).Variables, s.Variables); err != nil {
			return err
		}
		kept = append(kept, s)
	}
	p.Services = kept
	return environment.Replace(ctx, tx, environment.Owner{Workspace: p.Workspace, Profile: p.ID}, previous.Variables, p.Variables)
}

func Create(ctx context.Context, tx *sql.Tx, workspace string, c Changes, known Context) (*Profile, error) {
	p := &Profile{ID: rand.Text(), Workspace: workspace, Icon: "layers", Color: "#818CF8", Services: []Service{}, Variables: []environment.Variable{}, Created: time.Now().UTC().Format(time.RFC3339Nano)}
	p.apply(c)
	if err := p.validate(known, &Profile{}, true); err != nil {
		return nil, err
	}
	if err := write(ctx, tx, p, &Profile{}); err != nil {
		return nil, err
	}
	return p, preselect(ctx, tx, p, false)
}

// preselect shows a new default profile in a workspace that has not chosen
// one. It applies nothing.
func preselect(ctx context.Context, tx *sql.Tx, p *Profile, before bool) error {
	if !p.Default || before {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO workspace_settings(workspace_id,selected_profile_id) VALUES(?,?)
 ON CONFLICT(workspace_id) DO UPDATE SET selected_profile_id=excluded.selected_profile_id WHERE selected_profile_id IS NULL AND applied_profile_id IS NULL`, p.Workspace, p.ID)
	return err
}

func Update(ctx context.Context, tx *sql.Tx, previous Profile, c Changes, known Context) (*Profile, error) {
	p := previous
	p.Services = slices.Clone(previous.Services)
	p.Variables = slices.Clone(previous.Variables)
	p.apply(c)
	if err := p.validate(known, &previous, c.Services != nil); err != nil {
		return nil, err
	}
	if err := write(ctx, tx, &p, &previous); err != nil {
		return nil, err
	}
	return &p, preselect(ctx, tx, &p, previous.Default)
}

// Copy writes an independent profile. remap translates resource IDs when the
// copy belongs to another workspace.
func Copy(ctx context.Context, tx *sql.Tx, source Profile, workspace string, remap func(string) string) (*Profile, error) {
	p := source
	p.ID, p.Workspace = rand.Text(), workspace
	p.Created = time.Now().UTC().Format(time.RFC3339Nano)
	variables := func(list []environment.Variable) []environment.Variable {
		result := []environment.Variable{}
		for _, v := range list {
			if v.Secret != "" {
				v.Secret = remap(v.Secret)
			}
			result = append(result, v)
		}
		return result
	}
	if p.Remote != "" {
		p.Remote = remap(p.Remote)
	}
	p.Variables = variables(source.Variables)
	p.Services = []Service{}
	for _, s := range source.Services {
		s.ID = remap(s.ID)
		s.Variables = variables(s.Variables)
		s.Endpoints = slices.Clone(s.Endpoints)
		for i := range s.Endpoints {
			s.Endpoints[i].ID = remap(s.Endpoints[i].ID)
		}
		p.Services = append(p.Services, s)
	}
	if workspace != source.Workspace {
		return &p, write(ctx, tx, &p, &Profile{})
	}
	p.Default = false
	base := []rune(source.Name)
	for n := 1; ; n++ {
		suffix := " Copy"
		if n > 1 {
			suffix = fmt.Sprintf(" Copy %d", n)
		}
		p.Name = string(base[:min(len(base), 80-len(suffix))]) + suffix
		err := write(ctx, tx, &p, &Profile{})
		if !errors.Is(err, ErrDuplicate) {
			return &p, err
		}
	}
}

func Delete(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM profiles WHERE id=?", id)
	return err
}
