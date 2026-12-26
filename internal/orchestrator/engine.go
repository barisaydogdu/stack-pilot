// Package orchestrator coordinates immutable plans above the native manager.
package orchestrator

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"stackpilot/internal/events"
	"stackpilot/internal/health"
	"stackpilot/internal/ports"
	"stackpilot/internal/process"
	"stackpilot/internal/service"
)

type Operation struct {
	Plan
	ID         string `json:"operation_id"`
	Workspace  string `json:"workspace_id"`
	State      string `json:"state"`
	Created    int64  `json:"created_at_ms"`
	Completed  int64  `json:"completed_at_ms"`
	Done       int    `json:"done"`
	Successful int    `json:"successful"`
}

type active struct {
	cancel    context.CancelFunc
	cleanup   bool
	exclusive map[string]bool
	members   map[string]bool
	workspace string
	whole     bool // a profile action shapes every launch in its workspace
}

type claim struct {
	execution string
	targets   []string
}

type Engine struct {
	// Ports reports bindings that starting services may not get. The result is
	// advice, because only the application's own bind is authoritative.
	Ports    func(ctx context.Context, starting []service.Service, leaving map[string]bool) map[string][]ports.Conflict
	services *service.Manager
	hub      *events.Hub
	health   *health.Manager
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	mu       sync.Mutex
	running  map[string]*active
	history  []Operation
	auto     map[string]string
	retained map[string]string
	pinned   map[string]claim
	external map[string]bool
	profiled map[string]string // executions that a profile action started
}

func New(s *service.Manager) *Engine {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Engine{ctx: ctx, cancel: cancel, services: s, hub: s.Logs().Hub, running: map[string]*active{}, auto: map[string]string{}, retained: map[string]string{}, pinned: map[string]claim{}, external: map[string]bool{}, profiled: map[string]string{}}
	m.health = health.New(ctx, m.hub, 8)
	s.Guard = m.manual
	s.Readiness = health.Readiness
	m.health.Credential = func(ctx context.Context, t health.Target) (string, error) {
		return s.ServiceSecret(ctx, t.Workspace, t.Address.Remote.Secret)
	}
	s.SaveLinks = func(ctx context.Context, tx *sql.Tx, n service.Service, edges []service.Relationship) error {
		snap, err := load(ctx, tx, n.WorkspaceID)
		if err != nil {
			return err
		}
		return writeEdges(ctx, tx, snap, n.ID, edges)
	}
	sub := m.hub.Subscribe(ctx, events.Filter{Types: map[string]bool{"service.status.changed": true, "service.configuration.changed": true, "health.configuration.changed": true, "monitor.requested": true, "workspace.removed": true, "profile.updated": true, "profile.deleted": true, "profile.applied": true, "profile.application.failed": true, "remote.environment.updated": true, "remote.endpoint.updated": true, "orchestration.completed": true, "orchestration.failed": true, "orchestration.cancelled": true}})
	m.wg.Go(func() {
		defer sub.Close()
		for {
			select {
			case <-sub.Done:
				return
			case <-sub.Ready:
				batch, _, lost := sub.Drain()
				ids := map[string]bool{}
				for _, e := range batch {
					ids[e.Workspace] = true
				}
				if lost {
					m.mu.Lock()
					for _, op := range m.history {
						ids[op.Workspace] = true
					}
					m.mu.Unlock()
				}
				for id := range ids {
					m.sync(id)
				}
			}
		}
	})
	return m
}

func (m *Engine) Close() {
	m.mu.Lock()
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	m.health.Wait()
}

func (m *Engine) target(s Snapshot, c health.Check, state process.Status) health.Target {
	if s.Nodes[c.Service].Mode == "remote" {
		state.Execution = "" // A leftover local process says nothing about the remote one.
	}
	address, _ := m.services.Address(s.Nodes[c.Service], s.Endpoints[c.Endpoint])
	return health.Target{Check: c, Workspace: s.Nodes[c.Service].WorkspaceID, Execution: state.Execution, Address: address}
}

func (m *Engine) sync(w string) {
	s, err := m.read(m.ctx, w)
	if err != nil {
		if errors.Is(err, service.ErrWorkspace) {
			m.health.Sync(w, nil)
		}
		return
	}
	targets := map[string]health.Target{}
	m.mu.Lock()
	for ep, c := range s.Checks {
		n := s.Nodes[c.Service]
		r := m.services.Status(n)
		if c.Enabled && (n.Mode != "remote" && r.State == "running" || n.Mode == "external" && m.external[ep] || n.Mode == "remote" && m.external[ep] && m.consumedLocked(s, n.ID)) {
			targets[ep] = m.target(s, c, r)
		}
	}
	m.mu.Unlock()
	m.health.Sync(w, targets)
}

func (m *Engine) viewLocked(s Snapshot) view {
	v := view{runtime: map[string]process.Status{}, results: map[string]health.Result{}, automatic: map[string]string{}, claims: map[string][]string{}, profiled: map[string]string{}}
	for _, n := range s.Nodes {
		r := m.services.Status(n)
		v.runtime[n.ID] = r
		v.automatic[n.ID] = m.auto[n.Resource()]
		v.profiled[n.ID] = m.profiled[n.Resource()]
		if pin := m.pinned[n.ID]; pin.execution == r.Execution && r.Active() {
			v.claims[n.ID] = pin.targets
		}
	}
	for ep, c := range s.Checks {
		v.results[ep] = m.health.Result(m.target(s, c, v.runtime[c.Service]))
	}
	return v
}

func (m *Engine) reserve(key string, a *active) error {
	if m.ctx.Err() != nil {
		return process.ErrClosing
	}
	if len(m.running) >= 32 {
		return service.InUse("Too many concurrent operations")
	}
	for _, other := range m.running {
		if a.workspace != "" && a.workspace == other.workspace && (a.whole || other.whole) {
			return service.InUse("Another operation is active in this workspace. Wait or cancel it first")
		}
		for id := range a.members {
			if other.members[id] && (other.exclusive[id] || a.exclusive[id]) {
				return service.InUse("An active operation needs this service. Wait or cancel it first")
			}
		}
	}
	m.running[key] = a
	return nil
}

func (m *Engine) manual(n service.Service, action string) (func(string), error) {
	if err := m.confirmImpact(n, action); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := rand.Text()
	before := m.services.Status(n).Execution
	a := &active{members: map[string]bool{n.Resource(): true}, exclusive: map[string]bool{n.Resource(): action != "start"}}
	if err := m.reserve(key, a); err != nil {
		return nil, err
	}
	return func(result string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.running, key)
		if result != "" {
			delete(m.auto, n.Resource())
			execution := m.services.Status(n).Execution
			m.retained[n.Resource()] = execution
			if action == "restart" && before != "" && m.profiled[n.Resource()] == before {
				// Applying new values keeps the service under its profile.
				m.profiled[n.Resource()] = execution
			}
		}
	}, nil
}

// checkPorts compares starting services with the sockets of this moment.
// Services that the same plan stops first do not count as occupants.
func (m *Engine) checkPorts(ctx context.Context, s Snapshot, p *Plan) {
	if m.Ports == nil {
		return
	}
	starting, leaving := []service.Service{}, map[string]bool{}
	for _, step := range p.Steps {
		switch step.Intent {
		case "start", "restart":
			starting = append(starting, s.Nodes[step.ID])
		case "stop", "retire", "handoff":
			leaving[step.ID] = true
		}
	}
	found := m.Ports(ctx, starting, leaving)
	for i := range p.Steps {
		p.Steps[i].Ports = found[p.Steps[i].ID]
	}
}

func (m *Engine) preview(ctx context.Context, w string, r Request, execute bool) (any, error) {
	id := service.Active
	if r.profile() {
		id = r.Profile
	}
	s, err := m.under(ctx, w, id)
	if err != nil {
		return nil, err
	}
	for id, n := range s.Nodes {
		if n.Mode == "local" {
			s.Nodes[id] = m.services.Inspect(n)
		}
	}
	others, err := m.neighbors(ctx, s)
	if err != nil {
		return nil, err
	}
	// Files and secrets are read before the engine lock is taken.
	resolved, drift := m.inspect(ctx, s, r)
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.viewLocked(s)
	v.holds = m.holdsLocked(s, others, nil)
	v.environment, v.drift = resolved, drift
	var p Plan
	if r.profile() {
		p, err = profilePlan(s, r, v)
	} else {
		p, err = plan(s, r, v)
	}
	if err != nil {
		return nil, err
	}
	if !execute {
		// Socket inspection can take a while, so it runs without the lock.
		m.mu.Unlock()
		m.checkPorts(ctx, s, &p)
		m.mu.Lock()
		return p, nil
	}
	a := &active{members: map[string]bool{}, exclusive: map[string]bool{}, workspace: w, whole: r.profile()}
	for _, step := range p.Steps {
		resource := s.Nodes[step.ID].Resource()
		a.members[resource] = true
		a.exclusive[resource] = step.Intent == "stop" || step.Intent == "restart" || step.Intent == "handoff" || step.Intent == "retire"
		if step.Review != nil && !step.Optional {
			return nil, process.ErrTrust
		}
	}
	op := Operation{Plan: p, Workspace: w, ID: rand.Text(), State: "running", Created: time.Now().UnixMilli()}
	if err = m.reserve(op.ID, a); err != nil {
		return nil, err
	}
	if r.applies() {
		if err = m.services.SetApplied(context.WithoutCancel(ctx), w, r.Profile, "applying"); err != nil {
			delete(m.running, op.ID)
			return nil, err
		}
	}
	run, cancel := context.WithCancel(m.ctx)
	a.cancel = cancel
	for _, step := range p.Steps {
		if observed(s.Nodes[step.ID]) {
			for _, d := range step.Gates {
				m.external[d.Endpoint] = true
			}
		}
	}
	m.hub.Publish(events.Identity{Workspace: w}, "monitor.requested", nil, 0)
	m.history = append(m.history, op)
	m.hub.Publish(events.Identity{Workspace: w}, "orchestration.started", map[string]string{"operation_id": op.ID}, 128)
	m.wg.Go(func() { defer cancel(); m.run(run, s, op) })
	return op, nil
}

func (m *Engine) operations(w, id string) []Operation {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := []Operation{}
	for _, op := range slices.Backward(m.history) {
		if (w == "" || w == op.Workspace) && (id == "" || id == op.ID) {
			result = append(result, op)
		}
	}
	return result
}

func (m *Engine) abort(id string, cleanup bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.running[id]
	if a == nil || a.cancel == nil {
		return service.InUse("Operation has already finished")
	}

	a.cleanup = cleanup
	a.cancel()
	a.cancel = nil
	return nil
}

func (m *Engine) publish(op Operation, final bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kind := "progress"
	if final {
		delete(m.running, op.ID)
		kind = "completed"
		if strings.Contains(op.State, "failed") {
			kind = "failed"
		} else if op.State == "cancelled" {
			kind = "cancelled"
		}
	}
	for i := range m.history {
		if m.history[i].ID == op.ID {
			old := m.history[i]
			op.Steps = slices.Clone(op.Steps)
			op.Warnings = slices.Clone(op.Warnings)
			m.history[i] = op
			for j, t := range op.Steps {
				if old.Steps[j].State != t.State || old.Steps[j].Message != t.Message {
					m.hub.Publish(events.Identity{Workspace: op.Workspace, Service: t.ID}, "orchestration.step.changed", map[string]string{"operation_id": op.ID, "state": t.State, "message": t.Message}, len(t.Message)+256)
				}
			}
			break
		}
	}
	if len(m.history) > 64 {
		for i, h := range m.history {
			if h.Completed != 0 {
				m.history = slices.Delete(m.history, i, i+1)
				break
			}
		}
	}
	m.hub.Publish(events.Identity{Workspace: op.Workspace}, "orchestration."+kind, map[string]any{"operation_id": op.ID, "state": op.State, "done": op.Done, "successful": op.Successful}, 256)
}
