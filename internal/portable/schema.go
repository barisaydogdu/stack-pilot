// Package portable reads and writes stackpilot.yaml. Documents are untrusted
// input: importing one never starts, trusts or modifies anything outside
// StackPilot's own database.
package portable

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"stackpilot/internal/environment"
	"stackpilot/internal/health"
)

const (
	Version     = 1
	maxDocument = 256 << 10
	maxDepth    = 16
	maxNodes    = 20000
	maxServices = 200
	maxProfiles = 50
	// The service package enforces the same limits for interactive changes.
	maxEnvironments = 20
	maxRemote       = 1000
)

type Document struct {
	Version     int                          `yaml:"version"`
	Workspace   *Workspace                   `yaml:"workspace,omitempty"`
	Environment map[string]Var               `yaml:"environment,omitempty"`
	Secrets     map[string]Secret            `yaml:"secrets,omitempty"`
	Services    map[string]Service           `yaml:"services,omitempty"`
	Remote      map[string]RemoteEnvironment `yaml:"remote_environments,omitempty"`
	Profiles    map[string]Profile           `yaml:"profiles,omitempty"`
}

type Workspace struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description,omitempty"`
	Icon        string `yaml:"icon,omitempty"`
	Color       string `yaml:"color,omitempty"`
	Inheritance string `yaml:"inheritance,omitempty"`
}

// Secret declares a placeholder. It never carries a value.
type Secret struct {
	Description string `yaml:"description,omitempty"`
}

type Service struct {
	Name         string         `yaml:"name,omitempty"`
	Description  string         `yaml:"description,omitempty"`
	Category     string         `yaml:"category"`
	ProjectType  string         `yaml:"project_type,omitempty"`
	Mode         string         `yaml:"mode"`
	Directory    string         `yaml:"directory,omitempty"`
	Executable   string         `yaml:"executable,omitempty"`
	Arguments    []string       `yaml:"arguments,omitempty"`
	Files        []File         `yaml:"environment_files,omitempty"`
	Environment  map[string]Var `yaml:"environment,omitempty"`
	Endpoints    []Endpoint     `yaml:"endpoints,omitempty"`
	Dependencies []Dependency   `yaml:"dependencies,omitempty"`
	BrowserURL   string         `yaml:"browser_url,omitempty"`
	Tags         []string       `yaml:"tags,omitempty"`
	Enabled      *bool          `yaml:"enabled,omitempty"`
	Container    *Container     `yaml:"container,omitempty"`
}

// Container describes a container for a person who rebinds it.
type Container struct {
	Name  string `yaml:"name,omitempty"`
	Image string `yaml:"image,omitempty"`
}

type Endpoint struct {
	Key       string         `yaml:"key,omitempty"` // omitted when it follows from the name
	Name      string         `yaml:"name"`
	Protocol  string         `yaml:"protocol"`
	Host      string         `yaml:"host"`
	Port      int            `yaml:"port"`
	Path      string         `yaml:"path,omitempty"`
	Primary   bool           `yaml:"primary,omitempty"`
	Container string         `yaml:"container_port,omitempty"`
	Health    map[string]any `yaml:"health,omitempty"`
}

// RemoteEnvironment lists remote endpoints by service key.
type RemoteEnvironment struct {
	Name        string                   `yaml:"name,omitempty"`
	Description string                   `yaml:"description,omitempty"`
	Color       string                   `yaml:"color,omitempty"`
	Default     bool                     `yaml:"default,omitempty"`
	Services    map[string]RemoteService `yaml:"services,omitempty"`
}

type RemoteService struct {
	Endpoints []RemoteEndpoint `yaml:"endpoints"`
}

// RemoteEndpoint has no field for approval. An import always needs a review.
type RemoteEndpoint struct {
	Key      string         `yaml:"key,omitempty"`
	Name     string         `yaml:"name,omitempty"`
	Protocol string         `yaml:"protocol"`
	Host     string         `yaml:"host"`
	Port     int            `yaml:"port,omitempty"`
	Path     string         `yaml:"path,omitempty"`
	TLS      bool           `yaml:"tls,omitempty"`
	Primary  bool           `yaml:"primary,omitempty"`
	Enabled  *bool          `yaml:"enabled,omitempty"`
	Network  string         `yaml:"network,omitempty"`
	Health   map[string]any `yaml:"health,omitempty"`
	Auth     *Auth          `yaml:"auth,omitempty"`
}

// Auth names a secret. It never carries a value.
type Auth struct {
	Type   string `yaml:"type"`
	Name   string `yaml:"name,omitempty"`
	Secret string `yaml:"secret"`
}

type Dependency struct {
	Service   string `yaml:"service"`
	Endpoint  string `yaml:"endpoint,omitempty"`
	Required  *bool  `yaml:"required,omitempty"`
	Type      string `yaml:"type,omitempty"`
	Condition string `yaml:"condition,omitempty"`
	AutoStart *bool  `yaml:"auto_start,omitempty"`
	Timeout   int    `yaml:"timeout_ms,omitempty"`
	Enabled   *bool  `yaml:"enabled,omitempty"`
}

type Profile struct {
	Name        string              `yaml:"name,omitempty"`
	Description string              `yaml:"description,omitempty"`
	Icon        string              `yaml:"icon,omitempty"`
	Color       string              `yaml:"color,omitempty"`
	Default     bool                `yaml:"default,omitempty"`
	Remote      string              `yaml:"remote_environment,omitempty"`
	Roots       []string            `yaml:"roots,omitempty"`
	Available   []string            `yaml:"available,omitempty"`
	Excluded    []string            `yaml:"excluded,omitempty"`
	Environment map[string]Var      `yaml:"environment,omitempty"`
	Services    map[string]Override `yaml:"services,omitempty"`
}

type Override struct {
	Mode        string         `yaml:"mode,omitempty"`
	Condition   string         `yaml:"condition,omitempty"`
	Endpoints   []Address      `yaml:"endpoints,omitempty"`
	Environment map[string]Var `yaml:"environment,omitempty"`
}

type Address struct {
	Name string `yaml:"name"`
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
}

// File is a path, or a mapping when the file is required.
type File struct {
	Path     string
	Required bool
}

func (f File) MarshalYAML() (any, error) {
	if !f.Required {
		return f.Path, nil
	}
	return map[string]any{"path": f.Path, "required": true}, nil
}

func fields(n *yaml.Node, allowed ...string) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected a value or a mapping", n.Line)
	}
	for i := 0; i < len(n.Content); i += 2 {
		if !slices.Contains(allowed, n.Content[i].Value) {
			return fmt.Errorf("line %d: field %s is not supported", n.Content[i].Line, n.Content[i].Value)
		}
	}
	return nil
}

func (f *File) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		f.Path = n.Value
		return nil
	}
	if err := fields(n, "path", "required"); err != nil {
		return err
	}
	var x struct {
		Path     string `yaml:"path"`
		Required bool   `yaml:"required"`
	}
	err := n.Decode(&x)
	f.Path, f.Required = x.Path, x.Required
	return err
}

// Var is a scalar for the common case. ${NAME} interpolates and
// ${secret.NAME} alone references a secret. The mapping form carries
// metadata, and a missing value declares the variable without defining it.
type Var struct {
	Type        string
	Value       *string
	Secret      string
	Description string
	Required    bool
	Disabled    bool
}

var secretOnly = regexp.MustCompile(`^\$\{secret\.([A-Za-z_][A-Za-z0-9_]*)\}$`)

func (v *Var) classify(literal bool) {
	v.Type = environment.Plain
	if v.Value == nil || literal {
		return
	}
	if m := secretOnly.FindStringSubmatch(*v.Value); m != nil {
		v.Type, v.Secret, v.Value = environment.Secret, m[1], nil
	} else if strings.Contains(*v.Value, "${") {
		v.Type = environment.Interpolated
	}
}

func (v *Var) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		if n.Tag != "!!null" {
			v.Value = &n.Value
		}
		v.classify(false)
		return nil
	}
	if err := fields(n, "value", "literal", "description", "required", "enabled"); err != nil {
		return err
	}
	var x struct {
		Value       yaml.Node `yaml:"value"`
		Literal     bool      `yaml:"literal"`
		Description string    `yaml:"description"`
		Required    bool      `yaml:"required"`
		Enabled     *bool     `yaml:"enabled"`
	}
	if err := n.Decode(&x); err != nil {
		return err
	}
	if x.Value.Kind != 0 && x.Value.Tag != "!!null" {
		if x.Value.Kind != yaml.ScalarNode {
			return fmt.Errorf("line %d: use a scalar value", x.Value.Line)
		}
		v.Value = &x.Value.Value
	}
	v.Description, v.Required = x.Description, x.Required
	v.Disabled = x.Enabled != nil && !*x.Enabled
	v.classify(x.Literal)
	return nil
}

func (v Var) MarshalYAML() (any, error) {
	value := v.Value
	if v.Type == environment.Secret {
		text := "${secret." + v.Secret + "}"
		value = &text
	}
	literal := v.Type == environment.Plain && value != nil && strings.Contains(*value, "${")
	if value != nil && !literal && v.Description == "" && !v.Required && !v.Disabled {
		return *value, nil
	}
	m := map[string]any{}
	if value != nil {
		m["value"] = *value
	}
	if literal {
		m["literal"] = true
	}
	if v.Description != "" {
		m["description"] = v.Description
	}
	if v.Required {
		m["required"] = true
	}
	if v.Disabled {
		m["enabled"] = false
	}
	return m, nil
}

// decode applies limits before any typed decoding.
func decode(content string, target any) error {
	if len(content) > maxDocument {
		return fmt.Errorf("The document exceeds %d KiB", maxDocument>>10)
	}
	var root yaml.Node
	d := yaml.NewDecoder(strings.NewReader(content))
	if err := d.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("The document is empty")
		}
		return err
	}
	if err := d.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return errors.New("Use a single YAML document")
	}
	count := 0
	var walk func(*yaml.Node, int) error
	walk = func(n *yaml.Node, depth int) error {
		if count++; count > maxNodes || depth > maxDepth {
			return errors.New("The document is nested too deeply or has too many values")
		}
		if n.Kind == yaml.AliasNode || n.Anchor != "" || n.Tag == "!!merge" {
			return fmt.Errorf("line %d: anchors, aliases and merge keys are not supported", n.Line)
		}
		for _, child := range n.Content {
			if err := walk(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(&root, 0); err != nil {
		return err
	}
	strict := yaml.NewDecoder(strings.NewReader(content))
	strict.KnownFields(true)
	return strict.Decode(target)
}

func encode(v any) (string, error) {
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	if err := e.Encode(v); err != nil {
		return "", err
	}
	return b.String(), e.Close()
}

func plain(v any) map[string]any {
	raw, _ := json.Marshal(v)
	result := map[string]any{}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	_ = d.Decode(&result)
	return result
}

// checkDocument omits defaults so that readiness definitions stay readable.
func checkDocument(c, base health.Config) map[string]any {
	result := plain(c)
	defaults := plain(base)
	for k, v := range result {
		if k != "type" && defaults[k] == v {
			delete(result, k)
		} else if n, ok := v.(json.Number); ok {
			if i, err := n.Int64(); err == nil {
				result[k] = i
			}
		}
	}
	return result
}

func parseCheck(m map[string]any, c health.Config) (health.Config, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return c, errors.New("Use plain values in health settings")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err = d.Decode(&c); err != nil {
		return c, errors.New("Unsupported health setting. " + strings.TrimPrefix(err.Error(), "json: "))
	}
	return c, nil
}
