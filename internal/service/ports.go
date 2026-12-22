package service

import (
	"context"
	"regexp"
	"slices"
	"strconv"

	"stackpilot/internal/environment"
	"stackpilot/internal/profile"
)

// PortImpact explains what follows a new port in the StackPilot configuration
// and what stays the developer's task.
type PortImpact struct {
	// Linked variables of this service refer to the endpoint and follow it.
	Linked []string `json:"linked_variables"`
	// Literal variables of this service repeat the old number.
	Literal []string `json:"literal_variables"`
	// Consumers receive a new address at their next start.
	Consumers []PortConsumer `json:"consumers"`
	// Manual means that no variable passes the port to the application.
	Manual bool `json:"manual_configuration_required"`
	// Running services keep the old value until they restart.
	Running bool `json:"restart_required"`
	// Profile overrides this endpoint, so the saved port has no effect.
	Profile string `json:"profile_override,omitempty"`
}

type PortConsumer struct {
	ID        string   `json:"service_id"`
	Name      string   `json:"name"`
	Variables []string `json:"variables"`
	Running   bool     `json:"restart_required"`
}

func (m *Manager) PortImpact(ctx context.Context, s Service, ep Endpoint) (PortImpact, error) {
	impact := PortImpact{Linked: []string{}, Literal: []string{}, Consumers: []PortConsumer{}, Running: m.Status(s).Active()}
	c, err := m.Configuration(ctx, s.WorkspaceID, Active)
	if err != nil {
		return impact, err
	}
	refers := func(value string) bool {
		for _, ref := range environment.ServiceReferences(value) {
			if ref.Service == s.Key && (ref.Endpoint == ep.Key || ref.Endpoint == "" && (ep.Primary || len(s.Endpoints) == 1)) {
				return true
			}
		}
		return false
	}
	number := regexp.MustCompile(`(^|\D)` + strconv.Itoa(ep.Port) + `($|\D)`)
	for _, target := range c.Services {
		variables := slices.Concat(c.scope("", ""), c.scope("", target.ID))
		if c.Profile != nil {
			variables = slices.Concat(variables, c.Profile.Variables, c.Profile.Service(target.ID).Variables)
		}
		keys := []string{}
		for _, v := range variables {
			if !v.Enabled || v.Value == nil {
				continue
			}
			switch {
			case refers(*v.Value):
				if !slices.Contains(keys, v.Key) {
					keys = append(keys, v.Key)
				}
			case target.ID == s.ID && number.MatchString(*v.Value) && !slices.Contains(impact.Literal, v.Key):
				impact.Literal = append(impact.Literal, v.Key)
			}
		}
		if target.ID == s.ID {
			impact.Linked = keys
		} else if len(keys) > 0 {
			impact.Consumers = append(impact.Consumers, PortConsumer{target.ID, target.Name, keys, m.Status(c.Overlay(target)).Active()})
		}
	}
	impact.Manual = len(impact.Linked) == 0
	if c.Profile != nil && slices.ContainsFunc(c.Profile.Service(s.ID).Endpoints, func(o profile.Endpoint) bool { return o.ID == ep.ID }) {
		impact.Profile = c.Profile.Name
	}
	return impact, nil
}

// MovePort changes one saved endpoint and nothing in the project.
func (m *Manager) MovePort(ctx context.Context, s Service, endpoint string, port int) (Service, error) {
	saved, err := m.record(ctx, s.ID)
	if err != nil {
		return Service{}, err
	}
	list := slices.Clone(saved.Endpoints)
	i := slices.IndexFunc(list, func(e Endpoint) bool { return e.ID == endpoint })
	if i < 0 {
		return Service{}, ErrEndpoint
	}
	list[i].Port = port
	return m.Update(ctx, s.ID, Changes{Endpoints: &list})
}
