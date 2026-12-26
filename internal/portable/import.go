package portable

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"go.yaml.in/yaml/v3"

	"stackpilot/internal/dependency"
	"stackpilot/internal/endpoint"
	"stackpilot/internal/environment"
	"stackpilot/internal/events"
	"stackpilot/internal/health"
	"stackpilot/internal/httpapi"
	"stackpilot/internal/orchestrator"
	"stackpilot/internal/profile"
	"stackpilot/internal/secrets"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
)

// Request maps machine-specific resources. Nothing in the document itself can
// approve a directory or a container.
type Request struct {
	Content     string            `json:"content"`
	Name        string            `json:"name"`
	Root        string            `json:"root_directory"`
	Directories map[string]string `json:"directories"`
	Containers  map[string]string `json:"containers"` // container ID, or "external"
}

type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

type ServiceReport struct {
	Key          string     `json:"key"`
	Name         string     `json:"name"`
	Mode         string     `json:"execution_mode"`
	Category     string     `json:"category"`
	Executable   string     `json:"executable"`
	Arguments    []string   `json:"arguments"`
	Directory    string     `json:"directory"`
	Resolved     string     `json:"resolved_directory"`
	Files        []string   `json:"environment_files"`
	Variables    []string   `json:"variables"`
	Dependencies []string   `json:"dependencies"`
	Container    *Container `json:"container,omitempty"`
	Needs        string     `json:"needs,omitempty"` // directory or container
}

// RemoteReport is one remote endpoint that needs a review after the import.
type RemoteReport struct {
	Environment string `json:"environment"`
	Service     string `json:"service"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Network     string `json:"network_access"`
	Auth        string `json:"auth_type"`
	Placeholder bool   `json:"placeholder"`
}

type ProfileReport struct {
	Name     string   `json:"name"`
	Roots    []string `json:"roots"`
	Excluded []string `json:"excluded"`
}

type Report struct {
	Valid     bool            `json:"valid"`
	Workspace string          `json:"workspace_id,omitempty"`
	Name      string          `json:"name"`
	Services  []ServiceReport `json:"services"`
	Remote    []RemoteReport  `json:"remote_endpoints"`
	Profiles  []ProfileReport `json:"profiles"`
	Secrets   []string        `json:"secrets"`
	Missing   []Problem       `json:"missing"`
	Warnings  []string        `json:"warnings"`
	Errors    []Problem       `json:"errors"`
}

func (r *Report) fail(path, format string, args ...any) {
	r.Errors = append(r.Errors, Problem{path, fmt.Sprintf(format, args...)})
}

func (r *Report) miss(path, format string, args ...any) {
	r.Missing = append(r.Missing, Problem{path, fmt.Sprintf(format, args...)})
}

// explain turns nested validation errors into document paths.
func (r *Report) explain(path string, err error) {
	var fields service.Fields
	var profiles profile.Fields
	var variables environment.Fields
	var workspaces workspace.ValidationError
	var list map[string]string
	switch {
	case errors.As(err, &fields):
		list = fields
	case errors.As(err, &profiles):
		list = profiles
	case errors.As(err, &variables):
		list = variables
	case errors.As(err, &workspaces):
		list = workspaces
	default:
		r.fail(path, "%s", err.Error())
		return
	}
	for _, k := range slices.Sorted(maps.Keys(list)) {
		r.fail(path+"."+k, "%s", list[k])
	}
}

var portableKey = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,79}$`)

func parseError(r *Report, err error) {
	var typed *yaml.TypeError
	if errors.As(err, &typed) {
		for _, message := range typed.Errors {
			r.fail("document", "%s", message)
		}
		return
	}
	r.fail("document", "%s", strings.TrimPrefix(err.Error(), "yaml: "))
}

func report() Report {
	return Report{Services: []ServiceReport{}, Remote: []RemoteReport{}, Profiles: []ProfileReport{}, Secrets: []string{}, Missing: []Problem{}, Warnings: []string{}, Errors: []Problem{}}
}

// influential variables can change which code a trusted command runs.
var influential = []string{"PATH", "LD_PRELOAD", "LD_LIBRARY_PATH", "NODE_OPTIONS", "PYTHONPATH", "PYTHONSTARTUP", "BASH_ENV", "ENV", "JAVA_TOOL_OPTIONS", "GOFLAGS", "RUBYOPT", "PERL5OPT", "GIT_SSH_COMMAND"}

type importer struct {
	*Porter
	report  *Report
	secrets map[string]string // name to new ID
	ids     map[string]bool
}

func (m *importer) variables(where string, vars map[string]Var) []environment.Variable {
	list := []environment.Variable{}
	for _, key := range slices.Sorted(maps.Keys(vars)) {
		v := vars[key]
		if slices.Contains(influential, key) {
			m.report.Warnings = append(m.report.Warnings, fmt.Sprintf("%s sets %s, which can change the code that a command runs", where, key))
		}
		x := environment.Variable{Key: key, Type: v.Type, Value: v.Value, Description: v.Description, Required: v.Required, Enabled: !v.Disabled}
		if v.Secret != "" {
			x.Secret = m.secrets[v.Secret]
		}
		if v.Value == nil && v.Secret == "" && v.Required {
			m.report.miss(where+"."+key, "Set a value for %s", key)
		}
		list = append(list, x)
	}
	return list
}

func (m *importer) config(key string, x Service) service.Config {
	c := service.Config{Name: x.Name, Description: x.Description, Category: x.Category, ProjectType: x.ProjectType, Mode: x.Mode, Executable: x.Executable, Arguments: x.Arguments,
		BrowserURL: x.BrowserURL, Tags: x.Tags, Enabled: x.Enabled == nil || *x.Enabled, EnvironmentFiles: []string{}, RequiredFiles: []string{}, Endpoints: []service.Endpoint{}}
	if c.Name == "" {
		c.Name = key
	}
	if c.ProjectType == "" {
		c.ProjectType = "custom"
	}
	if c.Arguments == nil {
		c.Arguments = []string{}
	}
	if c.Tags == nil {
		c.Tags = []string{}
	}
	for _, f := range x.Files {
		c.EnvironmentFiles = append(c.EnvironmentFiles, f.Path)
		if f.Required {
			c.RequiredFiles = append(c.RequiredFiles, f.Path)
		}
	}
	for _, ep := range x.Endpoints {
		c.Endpoints = append(c.Endpoints, service.Endpoint{Key: ep.Key, Name: ep.Name, Protocol: ep.Protocol, Host: ep.Host, Port: ep.Port, Path: ep.Path, Primary: ep.Primary, Container: ep.Container})
	}
	return c
}

// locate resolves a relative directory below the approved root.
func locate(in Request, key string, x Service) (path, problem string) {
	if mapped := in.Directories[key]; mapped != "" {
		return mapped, ""
	}
	switch {
	case x.Directory == "":
		return "", "Choose the project directory"
	case filepath.IsAbs(x.Directory):
		return "", "Absolute paths from another computer are not used. Choose the project directory"
	case !filepath.IsLocal(x.Directory):
		return "", "The path leaves the workspace root. Choose the project directory"
	case in.Root == "":
		return "", "Choose the workspace root directory"
	}
	return filepath.Join(in.Root, x.Directory), ""
}

// Import validates a document by building it inside a transaction. A preview
// rolls the same transaction back, so both report identical problems.
func (p *Porter) Import(ctx context.Context, in Request, commit bool) (Report, error) {
	r := report()
	var d Document
	if err := decode(in.Content, &d); err != nil {
		parseError(&r, err)
		return r, nil
	}
	if d.Version != Version {
		r.fail("version", "Version %d is not supported. Use version %d", d.Version, Version)
		return r, nil
	}
	if d.Workspace == nil {
		r.fail("workspace", "Add a workspace section")
		return r, nil
	}
	if in.Name != "" {
		d.Workspace.Name = in.Name
	}
	r.Name = d.Workspace.Name
	if len(d.Services) > maxServices || len(d.Profiles) > maxProfiles {
		r.fail("services", "Use at most %d services and %d profiles", maxServices, maxProfiles)
		return r, nil
	}
	remote := 0
	for _, env := range d.Remote {
		for _, s := range env.Services {
			remote += len(s.Endpoints)
		}
	}
	if len(d.Remote) > maxEnvironments || remote > maxRemote {
		r.fail("remote_environments", "Use at most %d remote environments and %d remote endpoints", maxEnvironments, maxRemote)
		return r, nil
	}
	if in.Root != "" {
		root, canonical, err := p.Services.Roots().Open(in.Root)
		if err != nil {
			r.fail("root_directory", "%s", err.Error())
			return r, nil
		}
		root.Close()
		in.Root = canonical
	}
	m := &importer{Porter: p, report: &r, secrets: map[string]string{}, ids: map[string]bool{}}
	order := slices.Sorted(maps.Keys(d.Services))
	prepared := map[string]service.Service{}
	commands := 0
	for _, key := range order {
		x := d.Services[key]
		at := "services." + key
		if !portableKey.MatchString(key) {
			r.fail(at, "Use lowercase letters, digits, dots, dashes and underscores in service keys")
		} else if strings.Contains(key+".", ".endpoints.") {
			r.fail(at, "A service key cannot contain .endpoints, which references use")
		}
		item := ServiceReport{Key: key, Name: x.Name, Mode: x.Mode, Category: x.Category, Executable: x.Executable, Arguments: x.Arguments, Directory: x.Directory, Files: []string{}, Variables: slices.Sorted(maps.Keys(x.Environment)), Dependencies: []string{}, Container: x.Container}
		if item.Name == "" {
			item.Name = key
		}
		if item.Arguments == nil {
			item.Arguments = []string{}
		}
		if item.Variables == nil {
			item.Variables = []string{}
		}
		for _, f := range x.Files {
			item.Files = append(item.Files, f.Path)
		}
		for _, link := range x.Dependencies {
			item.Dependencies = append(item.Dependencies, link.Service)
		}
		container := ""
		if x.Mode == "docker" {
			switch container = in.Containers[key]; container {
			case "":
				item.Needs = "container"
				r.miss(at+".container", "Link %s to a local container or import it as External", item.Name)
			case "external":
				container, x.Mode, item.Mode = "", "external", "external"
				r.Warnings = append(r.Warnings, item.Name+" is imported as External. Links that waited for its container become informational")
				for i := range x.Endpoints {
					x.Endpoints[i].Container = ""
				}
				d.Services[key] = x
			}
		} else if !slices.Contains([]string{"local", "external", "remote"}, x.Mode) {
			r.fail(at+".mode", "Execution mode %q is not supported. Use local, docker, external or remote", x.Mode)
		}
		c := m.config(key, x)
		if x.Mode == "local" || x.Mode != "docker" && (x.Directory != "" || len(x.Files) > 0) {
			path, problem := locate(in, key, x)
			if problem != "" {
				item.Needs = "directory"
				r.miss(at+".directory", "%s", problem)
			}
			c.Directory, item.Resolved = path, path
		}
		if x.Executable != "" {
			commands++
			if filepath.IsAbs(x.Executable) {
				r.Warnings = append(r.Warnings, item.Name+" runs an absolute path: "+x.Executable)
			}
			if slices.Contains([]string{"sh", "bash", "zsh", "dash", "fish"}, filepath.Base(x.Executable)) && slices.Contains(x.Arguments, "-c") {
				r.Warnings = append(r.Warnings, item.Name+" runs an inline shell script")
			}
		}
		if item.Needs == "" {
			s, err := p.Services.Prepare(ctx, "", c, container)
			if err != nil {
				r.explain(at, err)
			}
			prepared[key] = s
		}
		r.Services = append(r.Services, item)
	}
	if commands > 0 {
		r.Warnings = append([]string{fmt.Sprintf("Imported commands need your review before their first start: %d", commands)}, r.Warnings...)
	}
	for _, key := range slices.Sorted(maps.Keys(d.Profiles)) {
		x := d.Profiles[key]
		item := ProfileReport{Name: x.Name, Roots: x.Roots, Excluded: x.Excluded}
		if item.Name == "" {
			item.Name = key
		}
		if item.Roots == nil {
			item.Roots = []string{}
		}
		if item.Excluded == nil {
			item.Excluded = []string{}
		}
		r.Profiles = append(r.Profiles, item)
	}
	m.endpoints(d)
	names := m.collect(d)
	r.Secrets = names
	if len(names) > 0 {
		r.Warnings = append(r.Warnings, "Enter secret values after import: "+strings.Join(names, ", "))
	}
	unresolved := slices.ContainsFunc(r.Services, func(s ServiceReport) bool { return s.Needs != "" })
	if len(r.Errors) > 0 || unresolved {
		m.references(d)
		return r, nil
	}

	tx, err := p.Services.Database().BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	items, err := m.build(ctx, tx, in, d, order, prepared, names)
	if err != nil {
		return r, err
	}
	if r.Valid = len(r.Errors) == 0; !r.Valid || !commit {
		return r, nil
	}
	if err = tx.Commit(); err != nil {
		return r, err
	}
	p.Services.Added(ctx, items)
	return r, nil
}

// references reports broken links even before directories are mapped.
func (m *importer) references(d Document) {
	for _, key := range slices.Sorted(maps.Keys(d.Services)) {
		for i, link := range d.Services[key].Dependencies {
			if _, ok := d.Services[link.Service]; !ok {
				m.report.fail(fmt.Sprintf("services.%s.dependencies.%d", key, i), "Unknown service %s", link.Service)
			}
		}
	}
}

// endpoints lists the destinations that the document introduces.
func (m *importer) endpoints(d Document) {
	r := m.report
	for _, key := range slices.Sorted(maps.Keys(d.Remote)) {
		env := d.Remote[key]
		if env.Name == "" {
			env.Name = key
		}
		for _, name := range slices.Sorted(maps.Keys(env.Services)) {
			at := "remote_environments." + key + ".services." + name
			target, ok := d.Services[name]
			if !ok {
				r.fail(at, "Unknown service %s", name)
			}
			if target.Name == "" {
				target.Name = name
			}
			for i, ep := range env.Services[name].Endpoints {
				item := RemoteReport{Environment: env.Name, Service: target.Name, Name: ep.Name, Protocol: ep.Protocol, Host: ep.Host, Port: ep.Port, Network: network(ep), Placeholder: strings.HasSuffix(ep.Host, placeholder)}
				if ep.Auth != nil {
					item.Auth = ep.Auth.Type
				}
				if item.Port == 0 {
					item.Port = endpoint.DefaultPort(ep.Protocol)
				}
				r.Remote = append(r.Remote, item)
				if item.Placeholder {
					r.miss(fmt.Sprintf("%s.endpoints.%d.host", at, i), "Enter the real host of %s", target.Name)
				}
			}
		}
	}
	if len(r.Remote) > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("Imported remote endpoints stay inactive until you review and approve them: %d", len(r.Remote)))
	}
}

// network proposes the access that an approval would grant. It approves nothing.
func network(ep RemoteEndpoint) string {
	if ep.Network != "" {
		return ep.Network
	}
	if class, known := endpoint.Literal(ep.Host); known && class != "" {
		return class
	}
	return endpoint.Public
}

// remote stores environments and returns their IDs by document key.
func (m *importer) remote(ctx context.Context, tx *sql.Tx, workspace string, d Document, index map[string]service.Service) (map[string]string, error) {
	r := m.report
	ids := map[string]string{}
	defaults := 0
	for _, key := range slices.Sorted(maps.Keys(d.Remote)) {
		x := d.Remote[key]
		if x.Name == "" {
			x.Name = key
		}
		if x.Default {
			defaults++
		}
		in := service.RemoteEnvironmentInput{Name: &x.Name, Description: &x.Description, Default: &x.Default}
		if x.Color != "" {
			in.Color = &x.Color
		}
		env, err := service.InsertEnvironment(ctx, tx, workspace, in)
		if err != nil {
			r.explain("remote_environments."+key, err)
			continue
		}
		ids[key] = env.ID
	}
	if defaults > 1 {
		r.fail("remote_environments", "Choose only one default remote environment")
	}
	if len(r.Errors) > 0 {
		return ids, nil
	}
	c, err := service.LoadConfiguration(ctx, tx, workspace, service.Base)
	if err != nil {
		return ids, err
	}
	for _, key := range slices.Sorted(maps.Keys(d.Remote)) {
		for _, name := range slices.Sorted(maps.Keys(d.Remote[key].Services)) {
			list := d.Remote[key].Services[name].Endpoints
			for i, ep := range list {
				at := fmt.Sprintf("remote_environments.%s.services.%s.endpoints.%d", key, name, i)
				in, err := m.endpoint(ep)
				if err != nil {
					r.fail(at+".health", "%s", err.Error())
					continue
				}
				environment, primary := ids[key], ep.Primary || len(list) == 1
				in.Environment, in.Primary = &environment, &primary
				if _, err = m.Services.InsertRemote(ctx, tx, c, index[name].ID, in); err != nil {
					r.explain(at, err)
				}
			}
		}
	}
	return ids, nil
}

func (m *importer) endpoint(ep RemoteEndpoint) (service.RemoteInput, error) {
	access := network(ep)
	in := service.RemoteInput{Key: &ep.Key, Name: &ep.Name, Protocol: &ep.Protocol, Host: &ep.Host, Port: &ep.Port, Path: &ep.Path, TLS: &ep.TLS, Enabled: ep.Enabled, Network: &access}
	if ep.Auth != nil {
		secret := m.secrets[ep.Auth.Secret]
		in.Auth, in.AuthName, in.Secret = &ep.Auth.Type, &ep.Auth.Name, &secret
	}
	if ep.Health != nil {
		c, err := parseCheck(ep.Health, health.RemoteDefaults())
		if err != nil {
			return in, err
		}
		raw, err := json.Marshal(c)
		if err != nil {
			return in, err
		}
		readiness := json.RawMessage(raw)
		in.Readiness = &readiness
	}
	return in, nil
}

// collect registers every declared or used secret name.
func (m *importer) collect(d Document) []string {
	names := slices.Collect(maps.Keys(d.Secrets))
	add := func(vars map[string]Var) {
		for _, v := range vars {
			names = append(names, v.references()...)
		}
	}
	add(d.Environment)
	for _, s := range d.Services {
		add(s.Environment)
	}
	for _, env := range d.Remote {
		for _, s := range env.Services {
			for _, ep := range s.Endpoints {
				if ep.Auth != nil {
					names = append(names, ep.Auth.Secret)
				}
			}
		}
	}
	for _, p := range d.Profiles {
		names = append(names, referenced(p)...)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if names == nil {
		names = []string{}
	}
	for _, name := range names {
		if !environment.ValidName(name) {
			m.report.fail("secrets."+name, "Use letters, digits and underscores in secret names")
		}
	}
	return names
}

func (m *importer) keep(ctx context.Context, tx *sql.Tx, workspace string, names []string, described map[string]Secret) error {
	for _, name := range names {
		ref := secrets.Reference{ID: rand.Text(), Workspace: workspace, Name: name, Description: described[name].Description, Storage: secrets.Session}
		if err := service.InsertSecret(ctx, tx, &ref); err != nil {
			return err
		}
		m.secrets[name], m.ids[ref.ID] = ref.ID, true
	}
	return nil
}

// build returns an error only for infrastructure failures. Invalid documents
// are described in the report.
func (m *importer) build(ctx context.Context, tx *sql.Tx, in Request, d Document, order []string, prepared map[string]service.Service, names []string) ([]service.Service, error) {
	r := m.report
	changes := workspace.Changes{Name: &d.Workspace.Name, Description: &d.Workspace.Description, RootDirectory: &in.Root}
	if d.Workspace.Icon != "" {
		changes.Icon = &d.Workspace.Icon
	}
	if d.Workspace.Color != "" {
		changes.Color = &d.Workspace.Color
	}
	w, err := workspace.Insert(ctx, tx, changes)
	if errors.Is(err, workspace.ErrDuplicate) {
		r.fail("workspace.name", "A workspace with this name already exists. Enter another name")
		return nil, nil
	}
	if err != nil {
		r.explain("workspace", err)
		return nil, nil
	}
	r.Workspace = w.ID
	if inheritance := d.Workspace.Inheritance; inheritance != "" {
		if inheritance != "developer" && inheritance != "minimal" {
			r.fail("workspace.inheritance", "Choose developer or minimal")
			return nil, nil
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO workspace_settings(workspace_id,inheritance) VALUES(?,?)", w.ID, inheritance); err != nil {
			return nil, err
		}
	}
	if err = m.keep(ctx, tx, w.ID, names, d.Secrets); err != nil {
		return nil, err
	}
	if err = service.InsertVariables(ctx, tx, w.ID, "", m.variables("environment", d.Environment), m.ids); err != nil {
		r.explain("environment", err)
		return nil, nil
	}
	index := map[string]service.Service{}
	var items []service.Service
	for _, key := range order {
		s := prepared[key]
		s.ID, s.WorkspaceID, s.Key = rand.Text(), w.ID, key
		if err = service.Insert(ctx, tx, &s); err != nil {
			r.explain("services."+key, err)
			return nil, nil
		}
		index[key] = s
		items = append(items, s)
		if err = service.InsertVariables(ctx, tx, w.ID, s.ID, m.variables("services."+key+".environment", d.Services[key].Environment), m.ids); err != nil {
			r.explain("services."+key+".environment", err)
		}
	}
	checked := map[string]string{} // service key to its preferred checked endpoint
	for _, key := range order {
		var checks []health.Check
		for i, ep := range d.Services[key].Endpoints {
			if ep.Health == nil {
				continue
			}
			c, err := parseCheck(ep.Health, health.Defaults())
			if err != nil {
				r.fail(fmt.Sprintf("services.%s.endpoints.%d.health", key, i), "%s", err.Error())
				continue
			}
			id := index[key].Endpoints[i].ID
			checks = append(checks, health.Check{Config: c, Endpoint: id})
			if c.Enabled && (checked[key] == "" || ep.Primary) {
				checked[key] = id
			}
		}
		if err = orchestrator.Link(ctx, tx, w.ID, index[key].ID, checks, nil); err != nil {
			r.explain("services."+key+".endpoints", err)
		}
	}
	if len(r.Errors) > 0 {
		return nil, nil
	}
	for _, key := range order {
		edges := []dependency.Edge{}
		for i, link := range d.Services[key].Dependencies {
			edge, problem := connect(d, index, checked, link)
			if problem != "" {
				r.fail(fmt.Sprintf("services.%s.dependencies.%d", key, i), "%s", problem)
				continue
			}
			edges = append(edges, edge)
		}
		if err = orchestrator.Link(ctx, tx, w.ID, index[key].ID, nil, edges); err != nil {
			r.explain("services."+key+".dependencies", err)
			return nil, nil
		}
	}
	remote, err := m.remote(ctx, tx, w.ID, d, index)
	if err != nil {
		return nil, err
	}
	defaults := 0
	for _, key := range slices.Sorted(maps.Keys(d.Profiles)) {
		x := d.Profiles[key]
		if x.Name == "" {
			x.Name = key
		}
		if x.Default {
			defaults++
		}
		changes, ok := m.profile("profiles."+key, x, index, remote)
		if !ok {
			continue
		}
		if _, err = service.InsertProfile(ctx, tx, w.ID, changes); err != nil {
			r.explain("profiles."+key, err)
		}
	}
	if defaults > 1 {
		r.fail("profiles", "Choose only one default profile")
	}
	if len(r.Errors) > 0 {
		return nil, nil
	}
	return items, m.structure(ctx, tx, w.ID, items)
}

// structure finds cycles and invalid expressions under every profile.
func (m *importer) structure(ctx context.Context, tx *sql.Tx, workspace string, items []service.Service) error {
	base, err := service.LoadConfiguration(ctx, tx, workspace, service.Base)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	contexts := []service.Configuration{base}
	for i := range base.Profiles {
		c := base
		c.Profile = &base.Profiles[i]
		contexts = append(contexts, c)
	}
	for _, c := range contexts {
		for _, s := range items {
			for _, p := range service.Structure(c, s) {
				path := s.Name + "." + p.Key
				if seen[path+p.Code] {
					continue
				}
				seen[path+p.Code] = true
				switch p.Code {
				case "circular_reference", "invalid_expression", "expansion_limit":
					m.report.fail(path, "%s", p.Message)
				case "undefined_reference":
					// A referenced file or this computer may define it later.
					m.report.miss(path, "%s", p.Message)
				}
			}
		}
	}
	return nil
}

func connect(d Document, index map[string]service.Service, checked map[string]string, link Dependency) (dependency.Edge, string) {
	target, ok := index[link.Service]
	if !ok {
		return dependency.Edge{}, "Unknown service " + link.Service
	}
	e := dependency.Edge{Target: target.ID, Kind: link.Type, Condition: link.Condition, Timeout: link.Timeout, Enabled: link.Enabled == nil || *link.Enabled}
	if e.Kind == "" {
		e.Kind = "required"
		if link.Required != nil && !*link.Required {
			e.Kind = "optional"
		}
	} else if link.Required != nil && *link.Required != (e.Kind == "required") {
		return e, "type and required contradict each other"
	}
	if e.Condition == "" {
		e.Condition = "running"
	}
	if e.Timeout == 0 {
		e.Timeout = 30000
	}
	if link.Endpoint != "" {
		i := slices.IndexFunc(target.Endpoints, func(ep service.Endpoint) bool { return ep.Name == link.Endpoint })
		if i < 0 {
			return e, link.Service + " has no endpoint named " + link.Endpoint
		}
		e.Endpoint = target.Endpoints[i].ID
	} else if e.Condition == "ready" {
		if e.Endpoint = checked[link.Service]; e.Endpoint == "" {
			return e, "Ready needs a health definition on an endpoint of " + link.Service
		}
	}
	if target.Mode == "external" && d.Services[link.Service].Container != nil && e.Condition == "running" {
		e.Kind = "informational" // Converted from a container without a health check.
	}
	e.Auto = target.Mode != "external" && e.Kind != "informational"
	if link.AutoStart != nil {
		e.Auto = e.Auto && *link.AutoStart
	}
	return e, ""
}

func (m *importer) profile(path string, x Profile, index map[string]service.Service, remote map[string]string) (profile.Changes, bool) {
	variables := m.variables(path+".environment", x.Environment)
	c := profile.Changes{Name: &x.Name, Description: &x.Description, Default: &x.Default, Variables: &variables}
	if x.Icon != "" {
		c.Icon = &x.Icon
	}
	if x.Color != "" {
		c.Color = &x.Color
	}
	services := map[string]*profile.Service{}
	valid := true
	if x.Remote != "" {
		if id, ok := remote[x.Remote]; ok {
			c.Remote = &id
		} else {
			m.report.fail(path+".remote_environment", "Unknown remote environment %s", x.Remote)
			valid = false
		}
	}
	entry := func(key string) *profile.Service {
		s, ok := index[key]
		if !ok {
			m.report.fail(path, "Unknown service %s", key)
			valid = false
			return &profile.Service{}
		}
		if services[key] == nil {
			services[key] = &profile.Service{ID: s.ID, Participation: profile.Inherit}
		}
		return services[key]
	}
	for participation, list := range map[string][]string{profile.Root: x.Roots, profile.Available: x.Available, profile.Excluded: x.Excluded} {
		for _, key := range list {
			s := entry(key)
			if s.Participation != profile.Inherit && s.ID != "" {
				m.report.fail(path, "%s appears more than once in roots, available and excluded", key)
				valid = false
			}
			s.Participation = participation
		}
	}
	for _, key := range slices.Sorted(maps.Keys(x.Services)) {
		o := x.Services[key]
		s := entry(key)
		s.Mode, s.Condition = o.Mode, o.Condition
		s.Variables = m.variables(path+".services."+key+".environment", o.Environment)
		for _, ep := range o.Endpoints {
			i := slices.IndexFunc(index[key].Endpoints, func(e service.Endpoint) bool { return e.Name == ep.Name })
			if i < 0 {
				m.report.fail(path+".services."+key, "Unknown endpoint %s", ep.Name)
				valid = false
				continue
			}
			s.Endpoints = append(s.Endpoints, profile.Endpoint{ID: index[key].Endpoints[i].ID, Host: ep.Host, Port: ep.Port})
		}
	}
	list := []profile.Service{}
	for _, key := range slices.Sorted(maps.Keys(services)) {
		list = append(list, *services[key])
	}
	c.Services = &list
	return c, valid
}

// ImportProfile adds one profile to an existing workspace.
func (p *Porter) ImportProfile(ctx context.Context, id, content string, commit bool) (Report, error) {
	r := report()
	var d ProfileDocument
	if err := decode(content, &d); err != nil {
		parseError(&r, err)
		return r, nil
	}
	if d.Version != Version || d.Profile == nil || d.Profile.Name == "" {
		r.fail("version", "Use version %d with a named profile", Version)
		return r, nil
	}
	r.Name = d.Profile.Name
	tx, err := p.Services.Database().BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	s, e, err := snapshot(ctx, tx, id)
	if err != nil {
		return r, err
	}
	m := &importer{Porter: p, report: &r, secrets: map[string]string{}, ids: map[string]bool{}}
	for _, ref := range e.config.Secrets {
		m.secrets[ref.Name], m.ids[ref.ID] = ref.ID, true
	}
	names := slices.DeleteFunc(m.collect(Document{Secrets: d.Secrets, Profiles: map[string]Profile{"profile": *d.Profile}}), func(name string) bool { return m.secrets[name] != "" })
	r.Secrets = names
	if len(r.Errors) > 0 {
		return r, nil
	}
	if err = m.keep(ctx, tx, id, names, d.Secrets); err != nil {
		return r, err
	}
	index := map[string]service.Service{}
	for id, key := range e.keys {
		index[key] = s.Nodes[id]
	}
	d.Profile.Default = false
	remote := map[string]string{}
	for id, key := range e.remote {
		remote[key] = id
	}
	changes, ok := m.profile("profile", *d.Profile, index, remote)
	item := ProfileReport{Name: r.Name, Roots: d.Profile.Roots, Excluded: d.Profile.Excluded}
	r.Profiles = append(r.Profiles, item)
	created := ""
	if ok {
		result, err := service.InsertProfile(ctx, tx, id, changes)
		if err != nil {
			r.explain("profile", err)
		} else {
			created = result.ID
			if err = m.structure(ctx, tx, id, slices.Collect(maps.Values(index))); err != nil {
				return r, err
			}
		}
	}
	if r.Valid = len(r.Errors) == 0; !r.Valid || !commit {
		return r, nil
	}
	if err = tx.Commit(); err != nil {
		return r, err
	}
	p.Services.Logs().Hub.Publish(events.Identity{Workspace: id}, "profile.created", map[string]string{"profile_id": created}, 128)
	return r, nil
}

func (p *Porter) Register(r chi.Router) {
	reply := func(w http.ResponseWriter, status int, data any, err error) {
		switch {
		case err == nil:
			httpapi.JSON(w, status, data)
		case errors.Is(err, workspace.ErrNotFound), errors.Is(err, service.ErrWorkspace):
			httpapi.Error(w, 404, "workspace_not_found", "Workspace not found", nil)
		case errors.Is(err, profile.ErrMissing):
			httpapi.Error(w, 404, "profile_not_found", err.Error(), nil)
		default:
			httpapi.Error(w, 500, "internal_error", "Could not process the configuration", nil)
		}
	}
	done := func(w http.ResponseWriter, commit bool, result Report, err error) {
		status := 200
		if commit {
			status = 201
			if err == nil && !result.Valid {
				status = 422
				message := "Review the reported problems before importing"
				if len(result.Errors) > 0 {
					message = result.Errors[0].Path + ": " + result.Errors[0].Message
				}
				httpapi.JSON(w, status, map[string]any{"error": map[string]any{"code": "import_invalid", "message": message}, "report": result})
				return
			}
		}
		if !commit {
			result.Workspace = "" // Rolled back and never visible.
		}
		reply(w, status, result, err)
	}
	for _, commit := range []bool{false, true} {
		path := "/api/v1/workspaces/import"
		if !commit {
			path += "/preview"
		}
		r.Post(path, func(w http.ResponseWriter, r *http.Request) {
			var in Request
			if !httpapi.Decode(w, r, &in) {
				return
			}
			result, err := p.Import(r.Context(), in, commit)
			done(w, commit, result, err)
		})
	}
	r.Get("/api/v1/workspaces/{id}/export", func(w http.ResponseWriter, r *http.Request) {
		result, err := p.Export(r.Context(), chi.URLParam(r, "id"), r.URL.Query().Get("remote") == "placeholder")
		reply(w, 200, result, err)
	})
	r.Get("/api/v1/profiles/{id}/export", func(w http.ResponseWriter, r *http.Request) {
		result, err := p.ExportProfile(r.Context(), chi.URLParam(r, "id"))
		reply(w, 200, result, err)
	})
	r.Post("/api/v1/workspaces/{id}/profiles/import", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Content string `json:"content"`
			Preview bool   `json:"preview"`
		}
		if !httpapi.Decode(w, r, &in) {
			return
		}
		result, err := p.ImportProfile(r.Context(), chi.URLParam(r, "id"), in.Content, !in.Preview)
		done(w, !in.Preview, result, err)
	})
}
