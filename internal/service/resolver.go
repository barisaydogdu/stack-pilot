package service

import (
	"context"
	"slices"

	"stackpilot/internal/endpoint"
	"stackpilot/internal/environment"
)

// ResolveRequest selects a service by ID or reference key. An empty endpoint
// key selects the primary endpoint.
type ResolveRequest struct {
	Service  string
	Endpoint string
}

// Resolved is the address that a local consumer should use now. It never
// contains credentials.
type Resolved struct {
	Service     string `json:"service_id"`
	ID          string `json:"endpoint_id"`
	Key         string `json:"endpoint_key"`
	Name        string `json:"name"`
	Mode        string `json:"execution_mode"`
	Protocol    string `json:"protocol"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Address     string `json:"address"`
	URL         string `json:"url,omitempty"`
	Path        string `json:"base_path"`
	TLS         bool   `json:"tls_enabled"`
	Primary     bool   `json:"is_primary"`
	Source      string `json:"source"`
	Environment string `json:"remote_environment_id,omitempty"`
	target      endpoint.Address
}

// EndpointError is a configuration problem with a stable code.
type EndpointError struct{ Code, Message string }

func (e *EndpointError) Error() string { return e.Message }

func unresolved(code, message string) error { return &EndpointError{code, message} }

// Resolver finds effective endpoints for one configuration. It reads and
// changes nothing, and it never falls back to another execution mode.
type Resolver struct {
	config Configuration
	// live translates a container port into its published host address.
	live func(Service, Endpoint) (Endpoint, bool)
}

func (m *Manager) Resolver(c Configuration) Resolver { return Resolver{c, m.Address} }

func (r Resolver) Resolve(ctx context.Context, q ResolveRequest) (Resolved, error) {
	if err := ctx.Err(); err != nil {
		return Resolved{}, err
	}
	i := slices.IndexFunc(r.config.Services, func(s Service) bool { return s.ID == q.Service || s.Key == q.Service })
	if i < 0 {
		return Resolved{}, unresolved("unknown_service", "Unknown service "+q.Service)
	}
	s := r.config.Overlay(r.config.Services[i])
	if s.Mode == "remote" && (r.config.Remote() == nil || len(s.Endpoints) == 0) {
		code := "missing_remote_endpoint"
		if r.config.Remote() == nil {
			code = "missing_remote_environment"
		}
		return Resolved{}, unresolved(code, r.config.RemoteProblem(s))
	}
	ep, err := r.choose(s, q.Endpoint)
	if err != nil {
		return Resolved{}, err
	}
	return r.describe(s, ep)
}

func (r Resolver) choose(s Service, key string) (Endpoint, error) {
	if key != "" {
		for _, ep := range s.Endpoints {
			if ep.Key == key {
				return ep, nil
			}
		}
		if env := r.config.Remote(); s.Mode == "remote" {
			return Endpoint{}, unresolved("missing_remote_endpoint", "The "+env.Name+" environment does not define the endpoint "+key+" for "+s.Name)
		}
		return Endpoint{}, unresolved("unknown_endpoint", s.Name+" has no endpoint "+key)
	}
	for _, ep := range s.Endpoints {
		if ep.Primary {
			return ep, nil
		}
	}
	switch len(s.Endpoints) {
	case 0:
		return Endpoint{}, unresolved("unknown_endpoint", s.Name+" has no configured endpoint")
	case 1:
		return s.Endpoints[0], nil
	}
	return Endpoint{}, unresolved("ambiguous_endpoint", s.Name+" has several endpoints. Mark one as primary or name it in the reference")
}

func (r Resolver) describe(s Service, ep Endpoint) (Resolved, error) {
	result := Resolved{Service: s.ID, ID: ep.ID, Key: ep.Key, Name: ep.Name, Mode: s.Mode, Primary: ep.Primary, Source: "service"}
	switch {
	case s.Mode == "remote":
		if !ep.Remote.Approved {
			return Resolved{}, unresolved("endpoint_not_approved", "Review and approve the "+ep.Remote.Name+" endpoint "+ep.Name+" of "+s.Name+" first")
		}
		result.Source, result.Environment = "remote_environment", ep.Remote.Environment
	case s.Docker != nil:
		var ok bool
		if ep, ok = r.live(s, ep); !ok {
			return Resolved{}, unresolved("unpublished_port", "Container port "+ep.Container+" of "+s.Name+" has no published host port")
		}
		result.Source = "container"
	}
	if c := r.config; result.Source == "service" && c.Profile != nil {
		for _, o := range c.Profile.Service(s.ID).Endpoints {
			if o.ID == ep.ID {
				result.Source = "profile"
			}
		}
	}
	a := endpoint.Address{Protocol: ep.Protocol, Host: endpoint.Reachable(ep.Host), Port: ep.Port, Path: ep.Path}
	result.target, result.Protocol, result.Host, result.Port, result.Path, result.Address = a, a.Protocol, a.Host, a.Port, a.Path, a.HostPort()
	result.URL, _ = a.URL()
	result.TLS = endpoint.Secure(a.Protocol, false)
	if s.Mode == "remote" {
		for _, e := range r.config.Remote().Of(s.ID) {
			if e.ID == ep.ID {
				result.TLS = e.TLS
			}
		}
	}
	return result, nil
}

// All resolves every endpoint of a service. Problems are listed separately.
func (r Resolver) All(ctx context.Context, id string) ([]Resolved, []string) {
	list, problems := []Resolved{}, []string{}
	i := slices.IndexFunc(r.config.Services, func(s Service) bool { return s.ID == id })
	if i < 0 {
		return list, problems
	}
	s := r.config.Overlay(r.config.Services[i])
	if p := r.config.RemoteProblem(s); p != "" {
		problems = append(problems, p)
	}
	for _, ep := range s.Endpoints {
		found, err := r.describe(s, ep)
		if err == nil {
			list = append(list, found)
		} else if len(problems) == 0 {
			problems = append(problems, err.Error())
		}
	}
	return list, problems
}

// Reference implements environment.Vault for service references.
func (r Resolver) Reference(ctx context.Context, ref endpoint.Reference) (string, *environment.Problem) {
	fail := func(code, message string) (string, *environment.Problem) {
		return "", &environment.Problem{Code: code, Message: message, Blocking: true}
	}
	found, err := r.Resolve(ctx, ResolveRequest{ref.Service, ref.Endpoint})
	if err != nil {
		code := "endpoint_unresolved"
		if e, ok := err.(*EndpointError); ok {
			code = e.Code
		}
		return fail(code, err.Error())
	}
	text, err := found.target.Field(ref.Field)
	if err != nil {
		return fail("unsupported_field", "Reference "+ref.String()+": "+err.Error())
	}
	return text, nil
}
