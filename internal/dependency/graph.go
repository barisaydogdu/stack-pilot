// Package dependency indexes source -> prerequisite relationships.
package dependency

import (
	"fmt"
	"slices"
	"strings"

	"stackpilot/internal/service"
)

type Edge = service.Relationship

type Graph struct {
	Nodes     map[string]service.Service  `json:"-"`
	IDs       []string                    `json:"service_ids"`
	Endpoints map[string]service.Endpoint `json:"-"`
	Owners    map[string]string           `json:"-"`
	Edges     []Edge                      `json:"dependencies"`
	Out, In   map[string][]Edge           `json:"-"`
}

type Cycle struct {
	IDs   []string `json:"service_ids"`
	Names []string `json:"cycle"`
}

func (c *Cycle) Error() string {
	return "Circular startup dependency: " + strings.Join(c.Names, " → ") + ". Disable a gate or make a communication link informational."
}

// New builds an immutable snapshot. Callers supply stable node and edge order.
func New(items []service.Service, edges []Edge) (*Graph, error) {
	g := index(items, edges)
	seen := map[[3]string]bool{}
	for _, d := range edges {
		a, b := g.Nodes[d.Source], g.Nodes[d.Target]
		key := [3]string{d.Source, d.Target, d.Endpoint}
		switch {
		case a.ID == "" || b.ID == "" || a.WorkspaceID != b.WorkspaceID || a.WorkspaceID != d.Workspace:
			return nil, fmt.Errorf("Choose services from the same workspace")
		case a.ID == b.ID:
			return nil, fmt.Errorf("A service cannot depend on itself")
		case seen[key]:
			return nil, fmt.Errorf("%s already references this target and endpoint", a.Name)
		case d.Endpoint != "" && g.Owners[d.Endpoint] != b.ID:
			return nil, fmt.Errorf("Choose an endpoint belonging to %s", b.Name)
		case !slices.Contains([]string{"required", "optional", "informational"}, d.Kind) || !slices.Contains([]string{"running", "ready"}, d.Condition):
			return nil, fmt.Errorf("Invalid relationship type or startup condition")
		case d.Timeout < 100 || d.Timeout > 600000:
			return nil, fmt.Errorf("Startup timeout must be 100–600000 ms")
		case d.Auto && (!launchable(b) || d.Kind == "informational"):
			return nil, fmt.Errorf("Only local and Docker startup dependencies support auto-start")
		case d.Condition == "ready" && d.Endpoint == "":
			return nil, fmt.Errorf("Ready requires a target endpoint")
		case d.Kind != "informational" && d.Condition == "running" && (!launchable(b) || d.Endpoint != ""):
			return nil, fmt.Errorf("Running requires a local process or container without an endpoint. Use Ready for endpoints")
		}
		seen[key] = true
	}
	return g, nil
}

// launchable keeps startup links valid while a service is switched to Remote.
// The effective graph turns them into availability checks.
func launchable(s service.Service) bool {
	return s.Mode == "local" || s.Mode == "docker" || s.Mode == "remote"
}

// Overlay builds a graph from validated links that a profile has adjusted.
// The planner reports unsupported combinations per service.
func Overlay(items []service.Service, edges []Edge) *Graph { return index(items, edges) }

func index(items []service.Service, edges []Edge) *Graph {
	g := &Graph{Nodes: map[string]service.Service{}, Endpoints: map[string]service.Endpoint{}, Owners: map[string]string{}, Out: map[string][]Edge{}, In: map[string][]Edge{}, Edges: edges, IDs: []string{}}
	for _, s := range items {
		g.Nodes[s.ID] = s
		g.IDs = append(g.IDs, s.ID)
		for _, ep := range s.Endpoints {
			g.Endpoints[ep.ID] = ep
			g.Owners[ep.ID] = s.ID
		}
	}
	for _, d := range edges {
		g.Out[d.Source] = append(g.Out[d.Source], d)
		g.In[d.Target] = append(g.In[d.Target], d)
	}
	return g
}

// Order uses DFS postorder. A back edge closes the exact active stack suffix.
func (g *Graph) Order(roots []string) ([]string, error) {
	var stack, result []string
	state := map[string]int{}
	var visit func(string) error
	visit = func(id string) error {
		if g.Nodes[id].ID == "" {
			return fmt.Errorf("Unknown service")
		}
		if pos := state[id]; pos < 0 {
			return nil
		} else if pos > 0 {
			c := &Cycle{IDs: append(slices.Clone(stack[pos-1:]), id)}
			for _, key := range c.IDs {
				c.Names = append(c.Names, g.Nodes[key].Name)
			}
			return c
		}
		stack = append(stack, id)
		state[id] = len(stack)
		for _, d := range g.Out[id] {
			if d.Blocking() {
				if err := visit(d.Target); err != nil {
					return err
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[id] = -1
		result = append(result, id)
		return nil
	}
	for _, id := range roots {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (g *Graph) Closure(roots []string, reverse bool) map[string]bool {
	seen := map[string]bool{}
	queue := slices.Clone(roots)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		edges := g.Out[id]
		if reverse {
			edges = g.In[id]
		}
		for _, e := range edges {
			if e.Blocking() {
				next := e.Target
				if reverse {
					next = e.Source
				}
				queue = append(queue, next)
			}
		}
	}
	return seen
}

func (g *Graph) Shared(id string) bool {
	first := ""
	for _, e := range g.In[id] {
		if e.Blocking() {
			if first != "" && first != e.Source {
				return true
			}
			first = e.Source
		}
	}
	return false
}

func (g *Graph) Isolated(id string) bool { return len(g.In[id])+len(g.Out[id]) == 0 }
