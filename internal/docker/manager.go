package docker

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/client"

	"stackpilot/internal/events"
	"stackpilot/internal/logstream"
	"stackpilot/internal/process"
)

// Target is a persisted registration. Engine and Container form the physical
// identity. Names are display metadata only.
type Target struct {
	Service, Workspace, Name string
	Engine, Container        string
	LastName, Image          string
	Enabled, Managed         bool
	NativeHealth, Logs       bool
	StopTimeout              *int
}

func (t Target) Key() string { return t.Engine + "/" + t.Container }

// Store is the persistence owned by the service layer.
type Store interface {
	Registrations(context.Context) ([]Target, error)
	Observed(ctx context.Context, engine, container, name, image string) error
}

type entry struct {
	info    *Info // immutable last inspection
	missing bool
	action  string // transient state shown during a StackPilot operation
	owned   string // execution started by this backend
	problem string
	regs    []Target
	busy    chan struct{}
	ticket  uint64 // newest applied inspection

	revision  uint64
	followers map[string]*follower
}

// Manager owns one engine connection, one event stream and the last observed
// state of each registered container. Docker remains authoritative.
type Manager struct {
	logs       *logstream.Store
	store      Store
	sockets    []string
	connecting sync.Mutex
	tracking   sync.Mutex
	retry      chan struct{}
	resync     chan struct{}
	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup

	mu        sync.Mutex
	api       *client.Client
	available Availability
	entries   map[string]*entry
	tickets   uint64
	revision  uint64
	closing   bool
}

func New(logs *logstream.Store, sockets []string) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{logs: logs, sockets: sockets, ctx: ctx, cancel: cancel, available: unchecked, retry: make(chan struct{}, 1), resync: make(chan struct{}, 1), entries: map[string]*entry{}}
}

// Start begins monitoring in the background. An absent engine never delays startup.
func (m *Manager) Start(store Store) {
	m.store = store
	m.wg.Go(m.monitor)
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Reconnect skips the current retry delay.
func (m *Manager) Reconnect() { signal(m.retry) }

func (m *Manager) Close(ctx context.Context) error {
	m.mu.Lock()
	m.closing = true
	m.mu.Unlock()
	m.cancel()
	done := make(chan struct{})
	go func() { m.wg.Wait(); close(done) }()
	var err error
	select {
	case <-done:
	case <-ctx.Done():
		err = ctx.Err()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.api != nil {
		m.api.Close()
	}
	return err
}

func mapped(c *Info) string {
	switch c.State {
	case "created":
		return "stopped"
	case "running", "paused", "restarting":
		return c.State
	case "removing":
		return "stopping"
	case "dead":
		return "failed"
	case "exited":
		// SIGTERM and SIGKILL codes are the normal result of docker stop.
		if c.ExitCode != nil && slices.Contains([]int{0, 137, 143}, *c.ExitCode) && !c.OOM {
			return "stopped"
		}
		return "exited"
	}
	return "unknown"
}

func ptr[T any](v T) *T { return &v }

func (m *Manager) Status(t Target) process.Status {
	if m == nil {
		return process.Status{ID: t.Service, State: "unavailable", Ownership: "unknown", Mode: "docker"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.statusLocked(t, m.entries[t.Key()])
	if s.StartedAt != nil && s.Active() {
		s.Uptime = ptr(max(0, int64(time.Since(*s.StartedAt)/time.Second)))
	}
	return s
}

func (m *Manager) statusLocked(t Target, e *entry) process.Status {
	c := process.Container{ID: t.Container, Short: t.Container[:min(12, len(t.Container))], Name: t.LastName, Image: t.Image, State: "unknown", Health: "unknown", Ports: []process.Port{}}
	s := process.Status{Instance: m.logs.Hub.Instance, ID: t.Service, Mode: "docker", State: "unknown", Ownership: "unknown", Container: &c}
	if e != nil {
		s.Revision = e.revision
	}
	switch {
	case !m.available.ok():
		if m.available.State != "unknown" {
			s.State = "unavailable"
			c.State = "unavailable"
			s.Error = ptr(m.available.Message)
		}
		return s
	case t.Engine != m.available.engine:
		s.State = "unavailable"
		c.State = "unavailable"
		s.Error = ptr(ErrEngine.Message)
		return s
	case e == nil:
		return s
	case e.missing:
		s.State, c.State = "missing", "missing"
		s.Error = ptr(ErrMissing.Message)
		return s
	case e.info == nil:
		return s
	}
	c = e.info.Container
	c.Ports = slices.Clone(c.Ports)
	if f := e.followers[t.Service]; f != nil && f.execution == e.info.execution() {
		c.LogError = f.problem
	}
	s.State = mapped(e.info)
	s.Execution = e.info.execution()
	s.StartedAt = e.info.Started
	s.ExitedAt = e.info.Finished
	s.Code = e.info.ExitCode
	if e.info.live() {
		s.Ownership = "pre_existing"
		if e.owned != "" && e.owned == s.Execution {
			s.Ownership = "stackpilot"
		}
	} else if e.info.OOM {
		s.Error = ptr("The container ran out of memory")
	} else if e.info.StartFailure {
		s.Error = ptr("Docker reported a start failure. Inspect the container in Docker")
	}
	if e.problem != "" {
		s.Error = ptr(e.problem)
	}
	if e.action != "" {
		s.State = e.action
	}
	return s
}

// change applies one mutation and publishes only visible differences. Called
// with the registry lock held, like native transitions.
func (m *Manager) change(entries []*entry, fn func()) {
	before := make([][]process.Status, len(entries))
	for i, e := range entries {
		for _, t := range e.regs {
			before[i] = append(before[i], m.statusLocked(t, e))
		}
	}
	fn()
	for i, e := range entries {
		m.followLocked(e)
		differs := false
		for j, t := range e.regs {
			differs = differs || !reflect.DeepEqual(before[i][j], m.statusLocked(t, e))
		}
		if !differs {
			continue
		}
		m.revision++
		e.revision = m.revision
		for j, t := range e.regs {
			m.publish(t, before[i][j], m.statusLocked(t, e))
		}
	}
}

func (m *Manager) publish(t Target, old, now process.Status) {
	id := events.Identity{Workspace: t.Workspace, Service: t.Service, Execution: now.Execution}
	m.logs.Hub.Publish(id, "service.status.changed", struct {
		process.Status
		Previous string `json:"previous_state"`
	}{now, old.State}, 2048+256*len(now.Container.Ports))
	a, b := old.Container, now.Container
	switch {
	case b.State == "missing" && a.State != "missing":
		m.logs.Hub.Publish(id, "docker.container.missing", map[string]string{"container_id": b.ID, "name": b.Name}, 512)
	case a.Name != b.Name:
		m.logs.Hub.Publish(id, "docker.container.renamed", map[string]string{"container_id": b.ID, "from": a.Name, "to": b.Name}, 512)
	case a.Image != b.Image || !slices.Equal(a.Ports, b.Ports) || a.RestartCount != b.RestartCount:
		m.logs.Hub.Publish(id, "docker.container.updated", map[string]any{"container_id": b.ID, "ports": b.Ports}, 512+256*len(b.Ports))
	}
	if a.Health != b.Health {
		m.logs.Hub.Publish(id, "docker.health.changed", map[string]string{"container_id": b.ID, "health": b.Health, "previous": a.Health}, 256)
	}
	if old.State == now.State || old.State == "unknown" || now.State == "unknown" {
		return
	}
	level := "info"
	message := "Container " + now.State
	if now.Code != nil && (now.State == "exited" || now.State == "stopped") {
		message += " with code " + strconv.Itoa(*now.Code)
	}
	switch now.State {
	case "missing", "failed", "unavailable":
		level = "error"
	case "exited":
		level = "warn"
	}
	if now.State == "unavailable" && now.Error != nil {
		message = *now.Error
	}
	m.logs.Append(id, logstream.Record{Name: t.Name, Stream: "system", Level: level, Message: message})
}

func (m *Manager) all() []*entry {
	list := make([]*entry, 0, len(m.entries))
	for _, e := range m.entries {
		list = append(list, e)
	}
	return list
}

func (m *Manager) setAvailability(a Availability, api *client.Client) {
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.available
	if m.api != nil && m.api != api {
		m.api.Close()
	}
	m.change(m.all(), func() {
		m.available = a
		m.api = api
		// Reads made before a disconnect say nothing about the present.
		for _, e := range m.entries {
			e.info, e.missing = nil, false
		}
	})
	if old.State == a.State {
		return
	}
	seen := map[string]bool{}
	for _, e := range m.entries {
		for _, t := range e.regs {
			if !seen[t.Workspace] {
				seen[t.Workspace] = true
				m.logs.Hub.Publish(events.Identity{Workspace: t.Workspace}, "docker.availability.changed", map[string]string{"state": a.State, "message": a.Message}, 512)
			}
		}
	}
}

// lost marks a broken connection unless a newer client replaced it.
func (m *Manager) lost(api *client.Client) {
	m.mu.Lock()
	current := m.api == api && api != nil && !m.closing
	m.mu.Unlock()
	if current {
		now := time.Now().UTC()
		a := unreachable
		a.CheckedAt = &now
		m.setAvailability(a, nil)
		m.Reconnect()
	}
}

func (m *Manager) failed(api *client.Client, err error, action string) error {
	if client.IsErrConnectionFailed(err) {
		m.lost(api)
	}
	return translate(err, action)
}

// Track reloads registrations after a committed configuration change.
func (m *Manager) Track(ctx context.Context) error {
	if m == nil || m.store == nil {
		return nil
	}
	m.tracking.Lock()
	defer m.tracking.Unlock()
	targets, err := m.store.Registrations(ctx)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := map[string][]Target{}
	services := map[string]bool{}
	for _, t := range targets {
		next[t.Key()] = append(next[t.Key()], t)
		services[t.Service] = true
	}
	for key, e := range m.entries {
		for id, f := range e.followers {
			// A reader may append once more after the service history was
			// discarded. Clear it when that reader has finished.
			if !services[id] && !m.closing {
				m.wg.Go(func() { <-f.done; m.logs.Forget(id, "") })
			}
		}
		if len(next[key]) == 0 {
			e.regs = nil
			m.followLocked(e)
			if e.busy == nil {
				delete(m.entries, key)
			}
		}
	}
	for key, regs := range next {
		e := m.entryLocked(key)
		e.regs = regs
		m.followLocked(e)
	}
	signal(m.resync)
	return nil
}

func (m *Manager) entryLocked(key string) *entry {
	e := m.entries[key]
	if e == nil {
		e = &entry{followers: map[string]*follower{}}
		m.entries[key] = e
	}
	return e
}

// Sync adopts new registrations and reads one container before returning.
func (m *Manager) Sync(ctx context.Context, t Target) error {
	if err := m.Track(ctx); err != nil || m == nil {
		return err
	}
	_, err := m.observe(ctx, t.Key())
	return err
}

// CheckIdle prevents metadata removal during a container operation. A running
// container never blocks removal because it is preserved.
func (m *Manager) CheckIdle(t Target) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.entries[t.Key()]; e != nil && e.busy != nil {
		return ErrBusy
	}
	return nil
}

func (m *Manager) ticket() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tickets++
	return m.tickets
}

// observe reads one container. A slower, older response never replaces a
// newer one, so events and lifecycle calls may overlap.
func (m *Manager) observe(ctx context.Context, key string) (Info, error) {
	api, engine, err := m.client(ctx)
	if err != nil {
		return Info{}, err
	}
	want, id, _ := strings.Cut(key, "/")
	if want != engine {
		return Info{}, ErrEngine
	}
	n := m.ticket()
	info, err := inspect(ctx, api, engine, id)
	if err = m.failedInspect(api, err); err != nil && err != ErrMissing {
		return info, err
	}
	m.mu.Lock()
	e := m.entries[key]
	renamed := false
	if e != nil && m.api == api && n > e.ticket {
		e.ticket = n
		renamed = err == nil && slices.ContainsFunc(e.regs, func(t Target) bool { return t.LastName != info.Name || t.Image != info.Image })
		m.change([]*entry{e}, func() {
			e.missing = err != nil
			e.info = nil
			if err == nil {
				e.info = &info
				if e.owned != "" && e.owned != info.execution() {
					e.owned = "" // someone else restarted it
				}
			}
		})
		if renamed {
			for i := range e.regs {
				e.regs[i].LastName, e.regs[i].Image = info.Name, info.Image
			}
		}
	}
	m.mu.Unlock()
	if renamed && m.store != nil {
		_ = m.store.Observed(ctx, engine, id, info.Name, info.Image)
	}
	return info, err
}

func (m *Manager) failedInspect(api *client.Client, err error) error {
	if err == nil {
		return nil
	}
	return m.failed(api, err, "inspect")
}
