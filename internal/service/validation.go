package service

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"stackpilot/internal/command"
	"stackpilot/internal/endpoint"
	"stackpilot/internal/filesystem"
)

func fold(s string) string { return cases.Fold().String(s) }
func validText(s string, max int) bool {
	return utf8.RuneCountInString(s) <= max && !strings.ContainsRune(s, 0)
}
func oneOf(value, choices string) bool { return slices.Contains(strings.Fields(choices), value) }

var hostLabel = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func hostValid(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	if len(host) > 253 || strings.Trim(host, ".0123456789") == "" {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

var containerPort = regexp.MustCompile(`^[1-9][0-9]{0,4}/(tcp|udp|sctp)$`)

func validateEndpoints(endpoints []Endpoint, docker bool, err Fields) {
	primary := false
	names, keys := map[string]bool{}, map[string]bool{}
	for i := range endpoints {
		e := &endpoints[i]
		e.Name = strings.TrimSpace(e.Name)
		e.Host = strings.TrimSpace(e.Host)
		prefix := fmt.Sprintf("endpoints.%d.", i)
		if e.Name == "" || !validText(e.Name, 80) || names[fold(e.Name)] {
			err[prefix+"name"] = "Use a unique endpoint name of 1–80 characters"
		}
		names[fold(e.Name)] = true
		if e.Key != "" && (!endpoint.ValidKey(e.Key) || keys[e.Key]) {
			err[prefix+"key"] = "Use a unique key of lowercase letters, digits, dashes and underscores"
		}
		keys[e.Key] = true
		if !oneOf(e.Protocol, "http https grpc grpc_tls ws wss tcp udp amqp amqps postgresql redis valkey kafka custom") {
			err[prefix+"protocol"] = "Choose a supported protocol"
		}
		if !hostValid(e.Host) {
			err[prefix+"host"] = "Enter a hostname or IP address"
		}
		if e.Port < 1 || e.Port > 65535 {
			err[prefix+"port"] = "Use a port from 1 to 65535"
		}
		if e.Path != "" && (!strings.HasPrefix(e.Path, "/") || strings.ContainsAny(e.Path, "\x00\r\n")) {
			err[prefix+"path"] = "Endpoint paths must begin with /"
		}
		if e.Container != "" && (!docker || !containerPort.MatchString(e.Container)) {
			err[prefix+"container_port"] = "Use a published container port such as 5432/tcp"
		}
		if e.Primary && primary {
			err[prefix+"is_primary"] = "Choose only one primary endpoint"
		}
		primary = primary || e.Primary
	}
}

// previousMode is "docker" only for an existing or newly verified container.
func (m *Manager) validate(c *Config, previous, previousMode string) error {
	fields := Fields{}
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || !validText(c.Name, 80) {
		fields["name"] = "Enter a name of 1–80 characters"
	}
	if !validText(c.Description, 500) {
		fields["description"] = "Description cannot exceed 500 characters"
	}
	if !oneOf(c.Category, "frontend backend worker consumer scheduler database cache message_broker gateway infrastructure custom") {
		fields["category"] = "Select a service category"
	}
	if !oneOf(c.ProjectType, "go node react vue next nuxt python java dotnet rust docker compose shell custom") {
		fields["project_type"] = "Select a project type"
	}
	docker := c.Mode == "docker" && previousMode == "docker"
	if !oneOf(c.Mode, "local external remote") && !docker {
		fields["execution_mode"] = "Choose Local, External or Remote. Register containers from Docker discovery"
	}
	if previousMode == "docker" && !docker {
		fields["execution_mode"] = "Remove this container registration to use another mode"
	}
	if docker && (c.Directory != "" || c.Executable != "" || len(c.Arguments)+len(c.EnvironmentFiles) > 0) {
		fields["executable"] = "Docker services have no command, directory or environment files"
	}
	if c.Directory == "" {
		if c.Mode == "local" || len(c.EnvironmentFiles) > 0 {
			fields["working_directory"] = "Provide a working directory"
		}
	} else if c.Directory != previous {
		root, path, err := m.roots.Open(c.Directory)
		if err != nil {
			fields["working_directory"] = err.Error()
		} else {
			root.Close()
			c.Directory = path
		}
	}
	if (c.Mode == "local" || c.Executable != "" || len(c.Arguments) > 0) && !command.ValidExecutable(c.Executable) {
		fields["executable"] = "Provide a valid executable"
	}
	for _, arg := range c.Arguments {
		if strings.ContainsAny(arg, "\x00\r\n") {
			fields["arguments"] = "Arguments must be single-line values"
		}
	}
	for _, tag := range c.Tags {
		if strings.TrimSpace(tag) == "" || !validText(tag, 80) {
			fields["tags"] = "Use nonempty tags of up to 80 characters"
		}
	}
	if c.BrowserURL != "" {
		u, err := url.Parse(c.BrowserURL)
		if err != nil || u.User != nil || !hostValid(u.Hostname()) || !oneOf(u.Scheme, "http https") {
			fields["browser_url"] = "Use an HTTP or HTTPS URL without credentials"
		}
	}
	seen := map[string]bool{}
	for _, path := range c.EnvironmentFiles {
		if !filesystem.ValidReference(path) || seen[path] {
			fields["environment_files"] = "Use unique relative file paths without traversal"
		}
		seen[path] = true
	}
	required := map[string]bool{}
	for _, path := range c.RequiredFiles {
		if !seen[path] || required[path] {
			fields["required_environment_files"] = "Choose distinct files from the environment file list"
		}
		required[path] = true
	}
	validateEndpoints(c.Endpoints, docker, fields)
	if len(fields) > 0 {
		return fields
	}
	return nil
}

func (m *Manager) inspect(s *Service) {
	m.resolve(s)
	if s.Directory == "" {
		return
	}
	root, _, err := m.roots.Open(s.Directory)
	s.DirectoryMissing = err != nil
	if err == nil {
		defer root.Close()
	}
	for i := range s.References {
		s.References[i].Exists = filesystem.Exists(root, s.References[i].Path)
	}
}
