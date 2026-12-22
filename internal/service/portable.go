package service

import (
	"context"
	"database/sql"
	"os"
	"slices"

	"stackpilot/internal/endpoint"
	"stackpilot/internal/environment"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/secrets"
)

// Roots exposes the permitted project roots to importers.
func (m *Manager) Roots() filesystem.Roots { return m.roots }

// Prepare validates an imported service without persisting it. Imported
// commands are never trusted, and containers start as Monitor Only.
func (m *Manager) Prepare(ctx context.Context, workspace string, c Config, container string) (Service, error) {
	s := Service{Config: c, WorkspaceID: workspace}
	mode := ""
	if container != "" {
		info, err := m.docker.Inspect(ctx, container)
		if err != nil {
			return s, err
		}
		mode = "docker"
		s.Mode, s.ProjectType = "docker", "docker"
		s.Docker = &DockerConfig{Engine: info.Engine, Container: info.ID, Name: info.Name, Image: info.Image, Management: "monitor", Logs: true}
	}
	return s, m.validate(&s.Config, "", mode)
}

// Insert writes a prepared service inside the caller's transaction.
func Insert(ctx context.Context, tx *sql.Tx, s *Service) error { return save(ctx, tx, s, true) }

// InsertSecret writes reference metadata inside the caller's transaction.
func InsertSecret(ctx context.Context, tx *sql.Tx, r *secrets.Reference) error {
	return insertSecret(ctx, tx, r)
}

// InsertVariables validates and writes one scope of a new workspace.
func InsertVariables(ctx context.Context, tx *sql.Tx, workspace, service string, list []environment.Variable, secrets map[string]bool) error {
	if err := environment.Validate(list, nil, secrets); err != nil {
		return err
	}
	return environment.Replace(ctx, tx, environment.Owner{Workspace: workspace, Service: service}, nil, list)
}

// Scope returns the saved variables of one scope.
func (c Configuration) Scope(profileID, service string) []environment.Variable {
	return c.scope(profileID, service)
}

type placeholder struct{ vault }

func saved(_ Service, ep Endpoint) (Endpoint, bool) { return ep, true }

// Service reports unknown names. Missing environments and approvals are
// expected right after an import.
func (p placeholder) Service(ref endpoint.Reference) (string, *environment.Problem) {
	text, problem := p.vault.Service(ref)
	if problem != nil && !slices.Contains([]string{"unknown_service", "unknown_endpoint", "ambiguous_endpoint", "unsupported_field"}, problem.Code) {
		return "placeholder", nil
	}
	return text, problem
}

func (placeholder) Secret(string) (string, error) { return "placeholder", nil }

// Structure resolves configured variables without reading project files or
// secret values. It finds cycles and invalid expressions in untrusted input.
func Structure(c Configuration, s Service) []environment.Problem {
	host := environment.Inherit(os.Environ(), c.Inheritance)
	for key := range host {
		host[key] = ""
	}
	layers := []environment.Layer{
		{Source: environment.System, Values: environment.HostValues(host)},
		{Source: environment.Workspace, Values: environment.Values(c.scope("", ""))},
		{Source: environment.Service, Values: environment.Values(c.scope("", s.ID))},
	}
	if p := c.Profile; p != nil {
		layers = append(layers,
			environment.Layer{Source: environment.Profile, Values: environment.Values(p.Variables)},
			environment.Layer{Source: environment.ProfileService, Values: environment.Values(p.Service(s.ID).Variables)})
	}
	return environment.Resolve(layers, placeholder{vault{Resolver: Resolver{c, saved}, ctx: context.Background(), refs: c.Secrets}}).Problems
}

// Added finishes an import after its transaction has committed.
func (m *Manager) Added(ctx context.Context, items []Service) {
	for _, s := range items {
		if s.Docker != nil {
			_ = m.docker.Sync(context.WithoutCancel(ctx), s.target())
		}
	}
}
