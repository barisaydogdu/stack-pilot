package service

import (
	"errors"
	"slices"
	"time"
)

var (
	ErrMissing   = errors.New("Service not found")
	ErrWorkspace = errors.New("Workspace not found")
	ErrDuplicate = errors.New("A service with this name already exists in this workspace")
)

type Fields map[string]string

func (Fields) Error() string { return "Service validation failed" }

type Endpoint struct {
	ID string `json:"id,omitempty"`
	// Key names the endpoint in references and matches remote endpoints.
	Key      string `json:"key"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Path     string `json:"path"`
	Primary  bool   `json:"is_primary"`
	// Container links a Docker endpoint such as 5432/tcp to its live host port.
	Container string `json:"container_port,omitempty"`
	// Remote is set only on endpoints of an overlaid remote service.
	Remote Remote `json:"-"`
}

type Reference struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Required bool   `json:"required"`
	Exists   bool   `json:"exists"`
}

type Config struct {
	Name             string     `json:"name"`
	Description      string     `json:"description"`
	Category         string     `json:"category"`
	ProjectType      string     `json:"project_type"`
	Mode             string     `json:"execution_mode"`
	Directory        string     `json:"working_directory"`
	Executable       string     `json:"executable"`
	Arguments        []string   `json:"arguments"`
	EnvironmentFiles []string   `json:"environment_files"`
	RequiredFiles    []string   `json:"required_environment_files"`
	Endpoints        []Endpoint `json:"endpoints"`
	BrowserURL       string     `json:"browser_url"`
	Tags             []string   `json:"tags"`
	Enabled          bool       `json:"enabled"`
}

// DockerConfig stores permissions and identity, never observed runtime state.
type DockerConfig struct {
	Engine       string `json:"engine_id"`
	Container    string `json:"container_id"`
	Name         string `json:"container_name"`
	Image        string `json:"image_reference"`
	Management   string `json:"management_mode"`
	AutoStart    bool   `json:"auto_start"`
	AutoStop     bool   `json:"auto_stop"`
	StopTimeout  *int   `json:"stop_timeout_seconds"`
	Logs         bool   `json:"collect_logs"`
	NativeHealth bool   `json:"native_health"`
}

func (c *DockerConfig) Managed() bool { return c.Management == "managed" }

type Service struct {
	Config
	// Key is derived once and never follows a rename.
	Key              string        `json:"key"`
	Docker           *DockerConfig `json:"docker,omitempty"`
	Trusted          bool          `json:"trusted"`
	ID               string        `json:"id"`
	WorkspaceID      string        `json:"workspace_id"`
	CreatedAt        time.Time     `json:"created_at"`
	UpdatedAt        time.Time     `json:"updated_at"`
	DirectoryMissing bool          `json:"directory_missing"`
	References       []Reference   `json:"environment_references"`
	// Excluded names the profile that disables this service in an overlay.
	Excluded string `json:"-"`
	base     string // execution mode before an overlay
}

type Changes struct {
	Dependencies     *[]Relationship `json:"dependencies"`
	Name             *string         `json:"name"`
	Description      *string         `json:"description"`
	Category         *string         `json:"category"`
	ProjectType      *string         `json:"project_type"`
	Mode             *string         `json:"execution_mode"`
	Directory        *string         `json:"working_directory"`
	Executable       *string         `json:"executable"`
	Arguments        *[]string       `json:"arguments"`
	EnvironmentFiles *[]string       `json:"environment_files"`
	RequiredFiles    *[]string       `json:"required_environment_files"`
	Endpoints        *[]Endpoint     `json:"endpoints"`
	BrowserURL       *string         `json:"browser_url"`
	Tags             *[]string       `json:"tags"`
	Enabled          *bool           `json:"enabled"`
	// Remote endpoints can be added together with a new service.
	Remote *[]RemoteInput `json:"remote_endpoints"`
}

func (c Changes) apply(s *Config) {
	if c.Name != nil {
		s.Name = *c.Name
	}
	if c.Description != nil {
		s.Description = *c.Description
	}
	if c.Category != nil {
		s.Category = *c.Category
	}
	if c.ProjectType != nil {
		s.ProjectType = *c.ProjectType
	}
	if c.Mode != nil {
		s.Mode = *c.Mode
	}
	if c.Directory != nil {
		s.Directory = *c.Directory
	}
	if c.Executable != nil {
		s.Executable = *c.Executable
	}
	if c.Arguments != nil {
		s.Arguments = *c.Arguments
	}
	if c.EnvironmentFiles != nil {
		s.EnvironmentFiles = *c.EnvironmentFiles
	}
	if c.RequiredFiles != nil {
		s.RequiredFiles = *c.RequiredFiles
	} else if c.EnvironmentFiles != nil {
		s.RequiredFiles = slices.DeleteFunc(slices.Clone(s.RequiredFiles), func(path string) bool { return !slices.Contains(s.EnvironmentFiles, path) })
	}
	if c.Endpoints != nil {
		s.Endpoints = *c.Endpoints
	}
	if c.BrowserURL != nil {
		s.BrowserURL = *c.BrowserURL
	}
	if c.Tags != nil {
		s.Tags = *c.Tags
	}
	if c.Enabled != nil {
		s.Enabled = *c.Enabled
	}
}

type Relationship struct {
	ID        string `json:"id"`
	Workspace string `json:"workspace_id"`
	Source    string `json:"source_service_id"`
	Target    string `json:"target_service_id"`
	Endpoint  string `json:"target_endpoint_id"`
	Kind      string `json:"relationship_type"`
	Condition string `json:"startup_condition"`
	Auto      bool   `json:"auto_start"`
	Timeout   int    `json:"startup_timeout_ms"`
	Enabled   bool   `json:"enabled"`
	Created   string `json:"created_at"`
	Updated   string `json:"updated_at"`
}

func (e Relationship) Blocking() bool { return e.Enabled && e.Kind == "required" }
