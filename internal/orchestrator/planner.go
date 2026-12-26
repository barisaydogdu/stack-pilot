package orchestrator

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"

	"stackpilot/internal/dependency"
	"stackpilot/internal/environment"
	"stackpilot/internal/health"
	"stackpilot/internal/ports"
	"stackpilot/internal/process"
	"stackpilot/internal/service"
)

type Snapshot struct {
	*dependency.Graph
	Checks   map[string]health.Check `json:"checks"`
	Revision string                  `json:"revision"`

	config    service.Configuration
	conflicts map[string]string // unsupported profile combinations by service
	full      *dependency.Graph // configured links, including those behind remote services
}

type Request struct {
	Action   string   `json:"action"`
	IDs      []string `json:"service_ids"`
	Revision string   `json:"revision,omitempty"`
	// Profile actions name their profile. An empty ID is the base workspace.
	Profile string `json:"profile_id,omitempty"`
	// Manual includes services outside the profile that were started by hand.
	Manual bool `json:"include_manual,omitempty"`
}

type Step struct {
	ID       string            `json:"service_id"`
	Name     string            `json:"name"`
	Mode     string            `json:"execution_mode"`
	Intent   string            `json:"intent"`
	Root     bool              `json:"root"`
	Optional bool              `json:"optional"`
	Shared   bool              `json:"shared"`
	Ready    bool              `json:"ready"`
	Review   *service.Service  `json:"review,omitempty"`
	Needs    []dependency.Edge `json:"requires"`
	Gates    []dependency.Edge `json:"gates"`
	Problem  string            `json:"problem,omitempty"`
	// Configuration explains an environment problem without any value.
	Configuration []environment.Problem `json:"configuration,omitempty"`
	// Ports lists possible bind conflicts. They never block the start.
	Ports    []ports.Conflict `json:"port_conflicts,omitempty"`
	State    string           `json:"state"`
	Message  string           `json:"message,omitempty"`
	Started  int64            `json:"started_at_ms"`
	Finished int64            `json:"completed_at_ms"`
	Attempts int              `json:"attempts"`
}

type Plan struct {
	Request
	Steps    []Step   `json:"steps"`
	Excluded []string `json:"excluded"`
	// Preserved lists containers that keep running and why.
	Preserved []Preserved `json:"preserved,omitempty"`
	all       bool
	Warnings  []string `json:"warnings"`
	// Transition summarizes a profile action for review.
	Transition *Transition `json:"transition,omitempty"`
	// Environment names the remote environment that this plan contacts.
	Environment string `json:"remote_environment,omitempty"`
	// Skipped lists local dependencies behind a remote service.
	Skipped []Item `json:"skipped"`
}

type view struct {
	runtime   map[string]process.Status
	results   map[string]health.Result
	automatic map[string]string
	claims    map[string][]string
	holds     map[string]string
	// profiled names executions started by a profile operation.
	profiled map[string]string
	// drift compares live executions with the planned configuration.
	drift       map[string]service.Drift
	environment map[string]*environment.Resolution
	restart     map[string]bool // running services that a profile action restarts
	observe     bool            // allow External services as roots
}

func (s Snapshot) validate() error {
	_, err := s.Order(s.IDs)
	if err != nil {
		return err
	}
	for _, e := range s.Edges {
		if e.Enabled && e.Kind != "informational" && e.Condition == "ready" && !s.Checks[e.Endpoint].Enabled {
			return fmt.Errorf("%s requires an enabled readiness check on %s / %s", s.Nodes[e.Source].Name, s.Nodes[e.Target].Name, s.Endpoints[e.Endpoint].Name)
		}
	}
	return nil
}

func plan(s Snapshot, r Request, v view) (Plan, error) {
	p := Plan{Request: r}

	p.Revision = s.Revision
	order, err := s.Order(s.IDs)
	if err != nil {
		return p, err
	}
	stop := slices.Contains([]string{"stop", "stop_unused", "stop_dependents", "stop_all"}, r.Action)
	if stop || r.Action == "restart" {
		// A new execution or a manual retention can change the shutdown impact
		// without a configuration write. Bind confirmation to that runtime as well.
		h := sha256.New()
		fmt.Fprintln(h, s.Revision)
		for _, id := range s.IDs {
			status := v.runtime[id]
			fmt.Fprintln(h, id, status.Execution, status.State, v.automatic[id], v.claims[id], v.holds[id])
		}
		p.Revision = fmt.Sprintf("%x", h.Sum(nil))
	}
	if r.Revision != "" && r.Revision != p.Revision {
		return p, errStale
	}
	if !stop && r.Action != "start" && r.Action != "restart" {
		return p, errors.New("Choose a supported action")
	}
	if r.Action == "stop_all" || r.Action == "start" && r.IDs == nil {
		p.IDs = []string{}
		p.all = true
		for _, id := range s.IDs {
			n := s.Nodes[id]
			if n.Docker != nil && (stop || !n.Docker.Managed()) {
				// Stop All treats containers as dependencies, never as roots.
				if !stop {
					p.Warnings = append(p.Warnings, n.Name+" skipped as a root (Monitor Only)")
				}
				continue
			}
			if controllable(n, v.runtime[id]) && stop && v.runtime[id].PID != nil || lifecycle(n) && !stop && n.Enabled {
				p.IDs = append(p.IDs, id)
			} else if !stop {
				p.Warnings = append(p.Warnings, n.Name+" skipped as a root ("+n.Mode+" or disabled)")
			}
		}
	}
	if len(p.IDs) == 0 && r.Action != "stop_all" {
		return p, errors.New("Select at least one eligible local or Docker service")
	}
	roots := map[string]bool{}
	for _, id := range p.IDs {
		if roots[id] || !lifecycle(s.Nodes[id]) && !(stop && controllable(s.Nodes[id], v.runtime[id])) && !(v.observe && observed(s.Nodes[id])) {
			return p, errors.New("Select distinct local or Docker services in this workspace")
		}
		roots[id] = true
	}
	if stop {
		p = shutdownPlan(s, p, v, order, roots)
		if len(p.Steps) == 0 {
			reason := "Nothing to stop"
			for _, item := range p.Preserved {
				reason += ". " + item.Name + " stays running (" + item.Reason + ")"
			}
			return p, errors.New(reason)
		}
		return p, nil
	}
	// Only automatic targets expand their own prerequisites. Check-only links
	// observe an instance without implicitly launching the target's stack.
	launch := map[string]bool{}
	included := map[string]bool{}
	gates := map[string][]dependency.Edge{}
	required := map[string]bool{}
	queue := slices.Clone(p.IDs)
	for _, id := range queue {
		required[id] = true
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if launch[id] {
			continue
		}
		launch[id] = true
		included[id] = true
		for _, d := range s.Out[id] {
			if !d.Enabled || d.Kind == "informational" {
				continue
			}
			gates[d.Target] = append(gates[d.Target], d)
			included[d.Target] = true
			if d.Auto && startable(s.Nodes[d.Target]) {
				queue = append(queue, d.Target)
			}
		}
	}
	for _, id := range slices.Backward(order) {
		if required[id] && launch[id] {
			for _, e := range s.Out[id] {
				if e.Blocking() {
					required[e.Target] = true
				}
			}
		}
	}
	for _, id := range order {
		n := s.Nodes[id]
		if !included[id] {
			p.Excluded = append(p.Excluded, id)
			continue
		}
		st := Step{ID: id, Name: n.Name, Mode: n.Mode, Root: roots[id], Optional: !required[id], Shared: s.Shared(id), State: "pending", Gates: gates[id], Intent: "check"}
		if launch[id] && lifecycle(n) {
			st.Intent = "start"
			if v.runtime[id].State == "running" {
				st.Intent = "reuse"
			}
			if roots[id] && r.Action == "restart" {
				st.Intent = "restart"
				impact(&p, s, v, id, roots)
				warn(&p, s, v, map[string]bool{id: true})
			} else if v.restart[id] && st.Intent == "reuse" {
				st.Intent = "restart" // The profile planner reports the impact.
			}
			for _, d := range s.Out[id] {
				if d.Blocking() {
					st.Needs = append(st.Needs, d)
				}
			}
			if st.Intent != "reuse" {
				if !n.Trusted && n.Enabled && n.Mode == "local" {
					st.Review = &n
				}
				if n.Docker != nil {
					if !n.Docker.Managed() {
						st.Problem = "Monitor Only. Allow StackPilot to manage this container first"
					}
				} else if n.Directory == "" || n.Executable == "" || n.DirectoryMissing {
					st.Problem = "Check working directory and executable"
				} else if r := v.environment[id]; r != nil {
					if err := r.Err(n.Name); err != nil {
						st.Problem = err.Error()
					}
					for _, problem := range r.Problems {
						st.Configuration = append(st.Configuration, problem)
						if !problem.Blocking {
							p.Warnings = append(p.Warnings, n.Name+": "+problem.Message)
						}
					}
				}
			}
		}
		if !n.Enabled {
			st.Problem = "Service is disabled"
			if n.Excluded != "" {
				st.Problem = n.Name + " is excluded by the profile " + n.Excluded
			}
		}
		if reason := s.conflicts[id]; reason != "" {
			st.Problem = reason
		}
		if v.runtime[id].State == "missing" {
			st.Problem = "The registered container no longer exists. Reconnect it"
		}
		if !lifecycle(n) && !observed(n) {
			st.Problem = "Unsupported execution mode"
		}
		if st.Root && n.Docker != nil && n.Docker.NativeHealth {
			st.Gates = append(st.Gates, rootGate(id))
		}
		if st.Root {
			for _, ep := range n.Endpoints {
				if c := s.Checks[ep.ID]; c.Enabled {
					st.Gates = append(st.Gates, dependency.Edge{ID: "root:" + ep.ID, Target: id, Kind: "required", Condition: "ready", Endpoint: ep.ID, Timeout: c.StartupTimeout, Enabled: true})
				}
			}
		}
		if n.Mode == "remote" {
			p.Environment = remoteName(s)
			if !slices.ContainsFunc(st.Gates, func(d dependency.Edge) bool { return d.Condition == "ready" }) && st.Problem == "" {
				p.Warnings = append(p.Warnings, n.Name+" is used without an availability check")
			}
		}
		st.Ready = len(st.Gates) > 0
		for _, d := range st.Gates {
			if d.Condition == "ready" {
				if !s.Checks[d.Endpoint].Enabled {
					st.Problem = "Configure an enabled endpoint check"
				}
				if err := s.Checks[d.Endpoint].Validate(s.Endpoints[d.Endpoint]); err != nil {
					st.Problem = err.Error()
				}
				if v.results[d.Endpoint].State != "healthy" {
					st.Ready = false
				}
			} else if !up(n, v.runtime[id]) {
				st.Ready = false
			}
		}
		p.Steps = append(p.Steps, st)
	}
	p.Skipped = skipped(s, p.IDs, included)
	slices.SortStableFunc(p.Steps, func(a, b Step) int {
		if a.Optional == b.Optional {
			return 0
		}
		if a.Optional {
			return 1
		}
		return -1
	})
	return p, nil
}

var errStale = errors.New("Configuration changed. Preview the plan again")
