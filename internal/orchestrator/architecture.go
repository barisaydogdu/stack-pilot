package orchestrator

import (
	"context"

	"stackpilot/internal/dependency"
	"stackpilot/internal/service"
)

// Node is one service as the selected profile shapes it.
type Node struct {
	ID        string             `json:"service_id"`
	Name      string             `json:"name"`
	Category  string             `json:"category"`
	Type      string             `json:"project_type"`
	Mode      string             `json:"execution_mode"`
	Enabled   bool               `json:"enabled"`
	Endpoints []service.Endpoint `json:"endpoints"`
}

// Architecture combines saved links with links that variables imply. The
// implied ones never influence a startup plan.
type Architecture struct {
	Profile      string               `json:"profile_id"`
	Services     []Node               `json:"services"`
	Dependencies []dependency.Edge    `json:"dependencies"`
	Connections  []service.Connection `json:"connections"`
}

func (m *Engine) architecture(ctx context.Context, w, profileID string) (Architecture, error) {
	s, err := m.under(ctx, w, profileID)
	if err != nil {
		return Architecture{}, err
	}
	a := Architecture{Services: []Node{}, Dependencies: append([]dependency.Edge{}, s.Edges...), Connections: m.services.Connections(ctx, s.config)}
	if s.config.Profile != nil {
		a.Profile = s.config.Profile.ID
	}
	for _, id := range s.IDs {
		n := s.Nodes[id]
		endpoints := append([]service.Endpoint{}, n.Endpoints...)
		if n.Docker != nil {
			for i, ep := range endpoints {
				if live, ok := m.services.Address(n, ep); ok {
					endpoints[i] = live
				}
			}
		}
		a.Services = append(a.Services, Node{n.ID, n.Name, n.Category, n.ProjectType, n.Mode, n.Enabled, endpoints})
	}
	return a, nil
}
