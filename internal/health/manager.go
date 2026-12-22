package health

import (
	"context"
	"sync"
	"time"

	"stackpilot/internal/events"
)

// A slot belongs to one configuration and execution. Retiring a slot invalidates
// the pointer captured by its worker, even if the old socket completes late.
type slot struct {
	target    Target
	wait      chan struct{}
	once      bool
	result    Result
	last      Result
	next      time.Time
	good, bad int
	busy      bool
	cancel    context.CancelFunc
}

type Manager struct {
	mu      sync.Mutex
	samples chan struct{}
	slots   map[string]*slot
	fast    map[string]map[string]bool
	wake    chan struct{}
	hub     *events.Hub
	permits chan struct{}
	wg      sync.WaitGroup
	ctx     context.Context
	latest  map[string]sample // last result per remote endpoint
	// Credential reads the secret of a remote check right before it runs.
	Credential func(context.Context, Target) (string, error)
	// Own is the port of this backend, which remote checks never reach.
	Own int
}

type sample struct {
	target Target
	result Result
}

// probeTarget runs one check with its credential. The secret stays on the
// stack of the probe and is never part of a stored target.
func (m *Manager) probeTarget(ctx context.Context, t Target) Result {
	if !t.Remote() {
		return Probe(ctx, t)
	}
	t.probe = &probe{own: m.Own}
	if t.Address.Remote.Auth != "" {
		value, err := "", error(nil)
		if m.Credential != nil {
			value, err = m.Credential(ctx, t)
		}
		if err != nil || value == "" {
			return Result{At: time.Now().UTC(), State: "unhealthy", Code: "credential_unavailable", Availability: "unavailable",
				Error: "The secret for this readiness check is not available", Advice: "Set the secret value on the Environment page"}
		}
		t.probe.credential = value
	}
	return Probe(ctx, t)
}

func New(ctx context.Context, hub *events.Hub, parallel int) *Manager {
	m := &Manager{ctx: ctx, samples: make(chan struct{}), hub: hub, latest: map[string]sample{}, slots: map[string]*slot{}, fast: map[string]map[string]bool{}, wake: make(chan struct{}, 1), permits: make(chan struct{}, parallel)}
	m.wg.Go(m.loop)
	return m
}

// Samples wakes pending gates even when a fresh result repeats the previous
// state. Identical samples stay off the WebSocket.
func (m *Manager) Samples() <-chan struct{} { m.mu.Lock(); defer m.mu.Unlock(); return m.samples }

func (m *Manager) Wait() { m.wg.Wait() }

func (m *Manager) notify() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) Sync(workspace string, targets map[string]Target) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, s := range m.slots {
		if s.once {
			// A single test answers its caller and is not part of monitoring.
			if targets[id] == s.target {
				s.once = false
			} else if s.target.Remote() && targets[id].ID == "" {
				continue
			}
		}
		if s.target.Workspace == workspace && targets[id] != s.target {
			if s.cancel != nil {
				s.cancel()
			}
			if s.wait != nil {
				close(s.wait)
				s.wait = nil
			}
			delete(m.slots, id)
		}
	}
	for id, t := range targets {
		if m.slots[id] == nil {
			m.slots[id] = &slot{target: t, next: time.Now().Add(ms(t.Delay)), result: Result{State: "checking"}}
		}
	}
	m.notify()
}

func (m *Manager) Result(t Target) Result {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !t.Enabled {
		return Result{State: "disabled"}
	}
	if s := m.slots[t.Endpoint]; s != nil && s.target == t {
		if t.Remote() {
			r := available(s.result)
			r.Monitored = true
			return r
		}
		return s.result
	}
	if t.Remote() {
		// An older sample is shown with its time and never satisfies a gate.
		if last := m.latest[t.Endpoint]; last.target == t {
			return available(last.result)
		}
		return Result{State: "unknown", Availability: "unknown"}
	}
	return Result{State: "unknown"}
}

func (m *Manager) Demand(op string, ids map[string]bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ids == nil {
		delete(m.fast, op)
		return
	}
	for id := range ids {
		if !m.fast[op][id] {
			if s := m.slots[id]; s != nil && !s.last.At.IsZero() && !s.busy {
				s.next = time.Now()
			}
		}
	}
	m.fast[op] = ids
	m.notify()
}

func (m *Manager) loop() {
	for m.ctx.Err() == nil {
		m.mu.Lock()
		next := time.Now().Add(time.Hour)
		for _, s := range m.slots {
			if s.busy {
				continue
			}
			if time.Now().Before(s.next) {
				if s.next.Before(next) {
					next = s.next
				}
				continue
			}
			select {
			case m.permits <- struct{}{}:
				ctx, cancel := context.WithCancel(m.ctx)
				s.busy = true
				s.cancel = cancel
				m.wg.Go(func() { defer cancel(); m.finish(s, m.probeTarget(ctx, s.target)) })
			default: // completion wakes the loop
			}
		}
		m.mu.Unlock()
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		case <-time.After(time.Until(next)):
		}
	}
}

func (s *slot) record(r Result) {
	s.last = r
	if r.State == "healthy" {
		s.bad = 0
		s.good++
		if s.good < s.target.Successes {
			r.State = s.result.State
		}
	} else {
		s.good = 0
		s.bad++
		if s.bad < s.target.Failures {
			r.State = s.result.State
		}
	}
	s.result = r
}

func (m *Manager) finish(s *slot, r Result) {
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.notify()
	<-m.permits
	t := s.target
	if m.slots[t.Endpoint] != s {
		return
	}
	before := s.result
	s.busy = false
	s.record(r)
	if t.Remote() {
		m.latest[t.Endpoint] = sample{t, s.result}
	}
	close(m.samples)
	m.samples = make(chan struct{})
	if s.wait != nil {
		close(s.wait)
		s.wait = nil
	}
	if s.once {
		delete(m.slots, t.Endpoint)
		return
	}
	interval := t.Interval
	for _, ids := range m.fast {
		if ids[t.Endpoint] {
			interval = t.StartupInterval
			break
		}
	}
	s.next = time.Now().Add(ms(interval))
	if before.State != s.result.State || before.Error != r.Error {
		shared := s.result
		if t.Remote() {
			shared = available(shared)
		}
		m.hub.Publish(events.Identity{Workspace: t.Workspace, Service: t.Service, Execution: t.Execution}, "health.changed", map[string]any{"endpoint_id": t.Endpoint, "result": shared}, 1024)
	}
}

// Test shares a live probe or asks the bounded worker pool for a single sample.
func (m *Manager) Test(ctx context.Context, t Target) Result {
	m.mu.Lock()
	s := m.slots[t.Endpoint]
	if s != nil && s.target != t && t.Remote() && s.once {
		// The endpoint was edited while an earlier test was still running.
		if s.cancel != nil {
			s.cancel()
		}
		if s.wait != nil {
			close(s.wait)
			s.wait = nil
		}
		s = nil
	}
	if s != nil && s.target != t {
		m.mu.Unlock()
		return Result{State: "unavailable", Error: "Execution changed. Retry the check"}
	}
	if s == nil {
		s = &slot{target: t, once: true}
		m.slots[t.Endpoint] = s
	}
	if s.wait == nil {
		s.wait = make(chan struct{})
		s.next = time.Now()
	}
	wait := s.wait
	m.notify()
	m.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-m.ctx.Done():
	case <-wait:
		m.mu.Lock()
		defer m.mu.Unlock()
		if !s.last.At.IsZero() {
			if t.Remote() {
				return available(s.last)
			}
			return s.last
		}
	}
	return Result{State: "unavailable", Error: "Health test cancelled"}
}
