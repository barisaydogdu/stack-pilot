package portable

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"stackpilot/internal/endpoint"
	"stackpilot/internal/environment"
	"stackpilot/internal/health"
	"stackpilot/internal/orchestrator"
	"stackpilot/internal/profile"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
)

type Porter struct {
	Services   *service.Manager
	Workspaces *workspace.Service
}

type Export struct {
	Filename string   `json:"filename"`
	Content  string   `json:"content"`
	Warnings []string `json:"warnings"`
}

var unsafe = regexp.MustCompile(`[^a-z0-9]+`)

// keys returns the stored reference keys, which survive a rename.
func keys(items []service.Service) map[string]string {
	result := map[string]string{}
	for _, s := range items {
		result[s.ID] = s.Key
	}
	return result
}

func unused(base string, used map[string]bool) string {
	key := base
	for n := 2; used[key]; n++ {
		key = fmt.Sprintf("%s-%d", base, n)
	}
	used[key] = true
	return key
}

func slug(name, fallback string) string {
	s := strings.Trim(unsafe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if s == "" {
		return fallback
	}
	return s[:min(len(s), 60)]
}

type exporter struct {
	config   service.Configuration
	keys     map[string]string
	secrets  map[string]Secret
	names    map[string]string // secret ID to portable name
	remote   map[string]string // remote environment ID to portable key
	warnings []string
}

func (e *exporter) warn(format string, args ...any) {
	e.warnings = append(e.warnings, fmt.Sprintf(format, args...))
}

func (e *exporter) variables(list []environment.Variable, where string) map[string]Var {
	result := map[string]Var{}
	for _, v := range list {
		x := Var{Type: v.Type, Value: v.Value, Description: v.Description, Required: v.Required, Disabled: !v.Enabled}
		if v.Type == environment.Secret {
			x.Secret = e.names[v.Secret]
		} else if v.Value != nil && environment.LooksSensitive(v.Key, *v.Value) {
			// A reviewed value can still be unsafe to share.
			e.warn("%s in %s resembles a credential. The export contains a secret placeholder instead", v.Key, where)
			x.Type, x.Value, x.Secret = environment.Secret, nil, v.Key
			if _, ok := e.secrets[v.Key]; !ok {
				e.secrets[v.Key] = Secret{}
			}
		}
		result[v.Key] = x
	}
	return result
}

func (e *exporter) profile(p profile.Profile, s orchestrator.Snapshot) Profile {
	x := Profile{Name: p.Name, Description: p.Description, Icon: p.Icon, Color: p.Color, Default: p.Default, Remote: e.remote[p.Remote], Environment: e.variables(p.Variables, "profile "+p.Name), Services: map[string]Override{}}
	for _, o := range p.Services {
		key := e.keys[o.ID]
		switch o.Participation {
		case profile.Root:
			x.Roots = append(x.Roots, key)
		case profile.Available:
			x.Available = append(x.Available, key)
		case profile.Excluded:
			x.Excluded = append(x.Excluded, key)
		}
		override := Override{Mode: o.Mode, Condition: o.Condition, Environment: e.variables(o.Variables, "profile "+p.Name)}
		for _, ep := range o.Endpoints {
			if name := s.Endpoints[ep.ID].Name; name != "" {
				override.Endpoints = append(override.Endpoints, Address{name, ep.Host, ep.Port})
			}
		}
		if override.Mode != "" || override.Condition != "" || len(override.Endpoints)+len(override.Environment) > 0 {
			x.Services[key] = override
		}
	}
	return x
}

func directory(root, path string) (string, bool) {
	if root == "" || path == "" {
		return "", false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	if rel == "." {
		return ".", true
	}
	return "./" + rel, true
}

func (p *Porter) read(ctx context.Context, id string) (orchestrator.Snapshot, *exporter, error) {
	tx, err := p.Services.Database().BeginTx(ctx, nil)
	if err != nil {
		return orchestrator.Snapshot{}, nil, err
	}
	defer tx.Rollback()
	return snapshot(ctx, tx, id)
}

func snapshot(ctx context.Context, tx *sql.Tx, id string) (orchestrator.Snapshot, *exporter, error) {
	s, err := orchestrator.Load(ctx, tx, id)
	if err != nil {
		return s, nil, err
	}
	c, err := service.LoadConfiguration(ctx, tx, id, service.Base)
	if err != nil {
		return s, nil, err
	}
	items := []service.Service{}
	for _, id := range s.IDs {
		items = append(items, s.Nodes[id])
	}
	e := &exporter{config: c, keys: keys(items), secrets: map[string]Secret{}, names: map[string]string{}, remote: map[string]string{}, warnings: []string{}}
	used := map[string]bool{}
	for _, env := range c.Environments {
		e.remote[env.ID] = unused(slug(env.Name, "environment"), used)
	}
	for _, r := range c.Secrets {
		e.names[r.ID] = r.Name
		e.secrets[r.Name] = Secret{Description: r.Description}
	}
	return s, e, nil
}

// environments writes remote endpoints without approvals or certificates.
func (e *exporter) environments(hidden bool) map[string]RemoteEnvironment {
	result := map[string]RemoteEnvironment{}
	exposed := false
	for _, env := range e.config.Environments {
		x := RemoteEnvironment{Name: env.Name, Description: env.Description, Color: env.Color, Default: env.Default, Services: map[string]RemoteService{}}
		if env.CA != "" {
			e.warn("The development CA of %s is not included. Add it again after import", env.Name)
		}
		for _, ep := range env.Endpoints {
			y := RemoteEndpoint{Name: ep.Name, Protocol: ep.Protocol, Host: ep.Host, Port: ep.Port, Path: ep.Path, Primary: ep.Primary}
			if ep.Key != endpoint.Key(ep.Name, "endpoint") {
				y.Key = ep.Key
			}
			y.TLS = ep.TLS && !endpoint.Secure(ep.Protocol, false)
			if !ep.Enabled {
				y.Enabled = new(bool)
			}
			if ep.Network != endpoint.Public {
				y.Network = ep.Network
			}
			key := e.keys[ep.Service]
			if hidden {
				y.Host = strings.ReplaceAll(key, ".", "-") + "." + e.remote[env.ID] + placeholder
			} else {
				exposed = true
			}
			if ep.Auth != "" {
				y.Auth = &Auth{ep.Auth, ep.AuthName, e.names[ep.Secret]}
			}
			if check, ok := health.RemoteCheck(ep); ok {
				y.Health = checkDocument(check.Config, health.RemoteDefaults())
				delete(y.Health, "tls") // Follows from the endpoint.
			}
			s := x.Services[key]
			s.Endpoints = append(s.Endpoints, y)
			x.Services[key] = s
		}
		result[e.remote[env.ID]] = x
	}
	if exposed {
		e.warn("Remote host names are included. Export placeholders instead if they are confidential")
	}
	return result
}

// placeholder marks hosts that an export left out. The domain never resolves.
const placeholder = ".placeholder.invalid"

// Export writes configuration only. Runtime state, approvals, container
// permissions and secret values have no field in the schema.
func (p *Porter) Export(ctx context.Context, id string, hidden bool) (Export, error) {
	w, err := p.Workspaces.Get(ctx, id)
	if err != nil {
		return Export{}, err
	}
	s, e, err := p.read(ctx, id)
	if err != nil {
		return Export{}, err
	}
	d := Document{Version: Version, Workspace: &Workspace{Name: w.Name, Description: w.Description, Icon: w.Icon, Color: w.Color, Inheritance: e.config.Inheritance},
		Environment: e.variables(e.config.Scope("", ""), "the workspace"), Services: map[string]Service{}, Remote: e.environments(hidden), Profiles: map[string]Profile{}}
	root := w.RootDirectory
	if root != "" {
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
	}
	for _, id := range s.IDs {
		n := s.Nodes[id]
		x := Service{Name: n.Name, Description: n.Description, Category: n.Category, ProjectType: n.ProjectType, Mode: n.Mode, Executable: n.Executable, BrowserURL: n.BrowserURL, Tags: n.Tags,
			Environment: e.variables(e.config.Scope("", id), n.Name)}
		if !n.Enabled {
			x.Enabled = new(bool)
		}
		if n.Directory != "" {
			var ok bool
			if x.Directory, ok = directory(root, n.Directory); !ok {
				e.warn("The directory of %s is outside the workspace root and was left out. Map it during import", n.Name)
			}
		}
		if filepath.IsAbs(n.Executable) {
			e.warn("%s uses an executable path from this computer", n.Name)
		}
		for i, arg := range n.Arguments {
			key, value, ok := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			if !ok && i > 0 {
				key, value = strings.TrimLeft(n.Arguments[i-1], "-"), arg
			}
			if environment.LooksSensitive("", arg) || value != "" && environment.LooksSensitive(key, value) {
				e.warn("An argument of %s resembles a credential and was replaced", n.Name)
				arg = "REDACTED"
			} else if filepath.IsAbs(value) || filepath.IsAbs(arg) {
				e.warn("An argument of %s contains a path from this computer", n.Name)
			}
			x.Arguments = append(x.Arguments, arg)
		}
		for _, ref := range n.References {
			x.Files = append(x.Files, File{ref.Path, ref.Required})
		}
		if n.Docker != nil {
			x.Container = &Container{n.Docker.Name, n.Docker.Image}
			e.warn("%s needs to be linked to a container on the other computer", n.Name)
		}
		for _, ep := range n.Endpoints {
			y := Endpoint{Name: ep.Name, Protocol: ep.Protocol, Host: ep.Host, Port: ep.Port, Path: ep.Path, Primary: ep.Primary, Container: ep.Container}
			if ep.Key != endpoint.Key(ep.Name, "endpoint") {
				y.Key = ep.Key
			}
			if c, ok := s.Checks[ep.ID]; ok {
				y.Health = checkDocument(c.Config, health.Defaults())
			}
			x.Endpoints = append(x.Endpoints, y)
		}
		for _, link := range s.Out[id] {
			y := Dependency{Service: e.keys[link.Target], Endpoint: s.Endpoints[link.Endpoint].Name, Type: link.Kind, Condition: link.Condition, AutoStart: &link.Auto, Timeout: link.Timeout}
			if !link.Enabled {
				y.Enabled = &link.Enabled
			}
			x.Dependencies = append(x.Dependencies, y)
		}
		slices.SortFunc(x.Dependencies, func(a, b Dependency) int {
			return strings.Compare(a.Service+"\x00"+a.Endpoint, b.Service+"\x00"+b.Endpoint)
		})
		d.Services[e.keys[id]] = x
	}
	used := map[string]bool{}
	for _, item := range e.config.Profiles {
		d.Profiles[unused(slug(item.Name, "profile"), used)] = e.profile(item, s)
	}
	d.Secrets = e.secrets
	if len(d.Secrets) > 0 {
		e.warn("Secret values are not included. Set them again after import")
	}
	content, err := encode(d)
	slices.Sort(e.warnings)
	return Export{"stackpilot.yaml", content, slices.Compact(e.warnings)}, err
}

// ProfileDocument carries one profile between workspaces with the same
// service keys.
type ProfileDocument struct {
	Version int               `yaml:"version"`
	Profile *Profile          `yaml:"profile"`
	Secrets map[string]Secret `yaml:"secrets,omitempty"`
}

func (p *Porter) ExportProfile(ctx context.Context, id string) (Export, error) {
	owner, err := p.Services.ProfileOwner(ctx, id)
	if err != nil {
		return Export{}, err
	}
	s, e, err := p.read(ctx, owner)
	if err != nil {
		return Export{}, err
	}
	e.secrets = map[string]Secret{}
	for _, item := range e.config.Profiles {
		if item.ID == id {
			x := e.profile(item, s)
			x.Default = false
			for _, name := range referenced(x) {
				if _, ok := e.secrets[name]; !ok {
					e.secrets[name] = Secret{}
				}
			}
			content, err := encode(ProfileDocument{Version, &x, e.secrets})
			return Export{slug(item.Name, "profile") + ".profile.yaml", content, e.warnings}, err
		}
	}
	return Export{}, profile.ErrMissing
}

var embedded = regexp.MustCompile(`\$\{secret\.([A-Za-z_][A-Za-z0-9_]*)\}`)

// referenced lists secret names used by a profile.
func referenced(p Profile) []string {
	names := []string{}
	collect := func(m map[string]Var) {
		for _, v := range m {
			names = append(names, v.references()...)
		}
	}
	collect(p.Environment)
	for _, s := range p.Services {
		collect(s.Environment)
	}
	return names
}

func (v Var) references() []string {
	if v.Secret != "" {
		return []string{v.Secret}
	}
	names := []string{}
	if v.Type == environment.Interpolated && v.Value != nil {
		for _, m := range embedded.FindAllStringSubmatch(*v.Value, -1) {
			names = append(names, m[1])
		}
	}
	return names
}
