// Package process owns native foreground commands for one backend lifetime.
package process

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"sync"
	"time"

	"stackpilot/internal/events"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/logstream"
)

var (
	ErrActive   = errors.New("Stop managed services before removing them or changing execution mode")
	ErrClosing  = errors.New("StackPilot is shutting down")
	ErrDisabled = errors.New("Enable this service before starting it")
	ErrExternal = errors.New("This service is managed externally")
	ErrRemote   = errors.New("Remote services are managed outside StackPilot")
	ErrTrust    = errors.New("Review the saved command and working directory before starting")
	ErrCleanup  = errors.New("Could not confirm process group cleanup. Check runtime details")
)

type Config struct {
	ID, Name, Workspace, Mode, Directory, Executable string
	Arguments                                        []string
	Enabled, Trusted                                 bool
	// Resolve fills Environment right before a launch. A failure prevents
	// process creation, and prevents a restart from stopping the old process.
	Resolve func(context.Context, *Config) error
	// Environment is complete and belongs to this launch only.
	Environment []string
	// Resolved keeps the sanitized launch configuration for comparisons.
	Resolved any
}

func (c Config) SameCommand(other Config) bool {
	return c.Directory == other.Directory && c.Executable == other.Executable && slices.Equal(c.Arguments, other.Arguments)
}

type Status struct {
	Instance        string     `json:"instance_id"`
	Revision        uint64     `json:"revision"`
	Execution       string     `json:"execution_id,omitempty"`
	ID              string     `json:"service_id"`
	State           string     `json:"state"`
	Ownership       string     `json:"ownership"`
	PID             *int       `json:"pid"`
	Group           *int       `json:"process_group_id"`
	StartedAt       *time.Time `json:"started_at"`
	ExitedAt        *time.Time `json:"exited_at"`
	Uptime          *int64     `json:"uptime_seconds"`
	Code            *int       `json:"last_exit_code"`
	Signal          *string    `json:"last_exit_signal"`
	Error           *string    `json:"last_error"`
	Requested       bool       `json:"stop_requested"`
	Forced          bool       `json:"forced"`
	RestartRequired bool       `json:"restart_required"`
	// Changes and Configuration compare the launch with saved configuration.
	Changes       []string   `json:"changed_keys,omitempty"`
	Configuration string     `json:"configuration_state,omitempty"`
	Stdout        string     `json:"stdout,omitempty"`
	Stderr        string     `json:"stderr,omitempty"`
	Mode          string     `json:"execution_mode,omitempty"`
	Container     *Container `json:"container,omitempty"`
}

func ptr[T any](v T) *T { return &v }

func clone[T any](v *T) *T {
	if v == nil {
		return nil
	}
	return ptr(*v)
}

type run struct {
	cmd            *exec.Cmd
	stdout, stderr *stream
	stop, done     chan struct{}
	start          uint64 // kernel start time of the leader, zero if unreadable
}
type entry struct {
	config         Config
	operation      string
	status         Status
	current        *run
	stdout, stderr *stream
	busy           chan struct{}
}

type Manager struct {
	Logs     *logstream.Store
	roots    filesystem.Roots
	timeout  time.Duration
	starts   chan struct{}
	signals  chan struct{}
	reapMu   sync.Mutex // Only for nonblocking reaps after exit notification.
	mu       sync.Mutex
	entries  map[string]*entry
	revision uint64
	closing  bool
	wg       sync.WaitGroup
}

func New(roots filesystem.Roots, timeout time.Duration, parallel int, secrets ...string) *Manager {
	return NewWithLogs(roots, timeout, parallel, logstream.New(events.New(), logstream.Defaults, secrets...))
}

func NewWithLogs(roots filesystem.Roots, timeout time.Duration, parallel int, logs *logstream.Store) *Manager {
	return &Manager{
		roots: roots, timeout: timeout, Logs: logs,
		starts:  make(chan struct{}, parallel),
		signals: make(chan struct{}, parallel),
		entries: map[string]*entry{},
	}
}

func (m *Manager) Parallelism() int { return cap(m.starts) }

func (m *Manager) Status(c Config, details bool) Status {
	s := Status{Instance: m.Logs.Hub.Instance, ID: c.ID, State: "stopped", Ownership: "unknown"}
	if c.Mode == "external" || c.Mode == "remote" {
		s.State = "unknown"
		s.Ownership = c.Mode
		return s
	}
	m.mu.Lock()
	e := m.entries[c.ID]
	if e == nil {
		m.mu.Unlock()
		return s
	}
	s = e.status
	s.Instance = m.Logs.Hub.Instance
	out, errOut := e.stdout, e.stderr
	s.RestartRequired = e.current != nil && !e.config.SameCommand(c)
	m.mu.Unlock()
	// Pointer values in the registry are immutable. Give callers independent copies.
	s.PID, s.Group, s.Code = clone(s.PID), clone(s.Group), clone(s.Code)
	s.StartedAt, s.ExitedAt = clone(s.StartedAt), clone(s.ExitedAt)
	s.Signal, s.Error = clone(s.Signal), clone(s.Error)
	if s.PID != nil {
		s.Uptime = ptr(int64(time.Since(*s.StartedAt) / time.Second))
	}
	if details && out != nil {
		s.Stdout = out.Text()
		s.Stderr = errOut.Text()
	}
	return s
}

// Launched returns the configuration of the live execution, if any.
func (m *Manager) Launched(id string) (Config, string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.entries[id]; e != nil && e.current != nil {
		return e.config, e.status.Execution, true
	}
	return Config{}, "", false
}

// Live identifies one verified process group for read-only monitoring.
type Live struct {
	Service, Workspace, Name, Execution string
	PID                                 int
	// Start is the kernel start time of the leader. It was read before the
	// leader could be reaped, so PID and Start never name another process.
	Start uint64
	Since time.Time
}

// Live lists running groups whose leader still exists. Observation never
// changes ownership.
func (m *Manager) Live() []Live {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := []Live{}
	for _, e := range m.entries {
		if e.current != nil && e.status.PID != nil && e.current.start > 0 {
			list = append(list, Live{e.config.ID, e.config.Workspace, e.config.Name, e.status.Execution, *e.status.PID, e.current.start, *e.status.StartedAt})
		}
	}
	return list
}

// Check inside the metadata write transaction. A later reservation must
// reload the persisted configuration after that transaction completes.
func (m *Manager) CheckIdle(id, workspace string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, e := range m.entries {
		if (key == id || e.config.Workspace == workspace && workspace != "") && (e.busy != nil || e.current != nil) {
			return ErrActive
		}
	}
	return nil
}

func (m *Manager) Forget(id, workspace string) {
	m.Logs.Forget(id, workspace)
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, e := range m.entries {
		if (key == id || e.config.Workspace == workspace && workspace != "") && e.busy == nil && e.current == nil {
			delete(m.entries, key)
		}
	}
}

func (m *Manager) reserve(ctx context.Context, c Config) (*entry, error) {
	for {
		m.mu.Lock()
		if m.closing {
			m.mu.Unlock()
			return nil, ErrClosing
		}
		e := m.entries[c.ID]
		if e == nil {
			e = &entry{config: c, status: Status{ID: c.ID, State: "stopped", Ownership: "unknown"}}
			m.entries[c.ID] = e
		}
		wait := e.busy
		if wait == nil {
			e.busy = make(chan struct{})
			m.wg.Add(1)
			m.mu.Unlock()
			return e, nil
		}
		m.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func eligible(c Config, action string) error {
	if c.Mode != "local" {
		return ErrExternal
	}
	if action != "stop" {
		if !c.Enabled {
			return ErrDisabled
		}
		if !c.Trusted {
			return ErrTrust
		}
	}
	return nil
}

func (m *Manager) requestStop(e *entry, state string) {
	if !e.status.Requested {
		e.status.Requested = true
		m.transition(e, state)
		close(e.current.stop)
	}
}

type LaunchError struct{ error }

// Do serializes just this ID. load reads the database after reservation and
// again after a restart's cleanup. No request context owns the resulting run.
func (m *Manager) Do(ctx context.Context, c Config, action string, load func(context.Context) (Config, error)) (result string, failure error) {
	if action != "start" && action != "stop" && action != "restart" {
		return "", errors.New("Invalid lifecycle action")
	}
	e, err := m.reserve(ctx, c)
	if err != nil {
		return "", err
	}
	op := rand.Text()
	m.mu.Lock()
	e.operation = op
	m.Logs.Hub.Publish(identity(e), "operation.started", map[string]string{"action": action, "operation_id": op}, 192)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		e.operation = ""
		kind := "operation.completed"
		if failure != nil {
			kind = "operation.failed"
		}
		m.Logs.Hub.Publish(identity(e), kind, map[string]string{"action": action, "operation_id": op, "result": result}, 192)
		close(e.busy)
		e.busy = nil
		if e.status.State == "restarting" && e.current == nil {
			m.transition(e, "stopped")
		}
		m.mu.Unlock()
		m.wg.Done()
	}()
	c, err = load(ctx)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return "", ErrClosing
	}
	active := e.current
	if active != nil && e.status.State == "unknown" {
		m.mu.Unlock()
		return "", ErrCleanup
	}
	if action == "start" && active != nil && e.status.State == "running" {
		m.mu.Unlock()
		return "already_running", nil
	}
	if err = eligible(c, action); err != nil {
		m.mu.Unlock()
		return "", err
	}
	if action == "restart" && c.Resolve != nil {
		// Validate before the running process loses its place.
		m.mu.Unlock()
		if err = c.Resolve(ctx, &c); err != nil {
			return "", err
		}
		m.mu.Lock()
		if m.closing {
			m.mu.Unlock()
			return "", ErrClosing
		}
		active = e.current
	}
	if action == "restart" {
		m.transition(e, "restarting")
	}
	if active != nil {
		if action == "start" {
			m.mu.Unlock()
			return "", ErrActive
		}
		state := "stopping"
		if action == "restart" {
			state = "restarting"
		}
		m.requestStop(e, state)
	}
	m.mu.Unlock()
	if active != nil {
		select {
		case <-active.done:
			m.mu.Lock()
			incomplete := e.current != nil
			m.mu.Unlock()
			if incomplete {
				return "", ErrCleanup
			}
		case <-time.After(m.timeout + 2*time.Second):
			m.mu.Lock()
			if e.current == active {
				e.status.Error = ptr(ErrCleanup.Error())
				m.transition(e, "unknown")
			}
			m.mu.Unlock()
			return "", ErrCleanup
		}
	}
	if action == "stop" {
		if active == nil {
			return "already_stopped", nil
		}
		return "stopped", nil
	}
	if active != nil {
		// Restart already committed to stopping. A closed browser cannot cancel replacement.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
	}
	return m.start(ctx, e, action, load)
}

func (m *Manager) start(ctx context.Context, e *entry, action string, load func(context.Context) (Config, error)) (string, error) {
	select {
	case m.starts <- struct{}{}:
		defer func() { <-m.starts }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	c, err := load(ctx)
	if err != nil {
		return "", err
	}
	if err = eligible(c, action); err != nil {
		return "", err
	}
	if c.Resolve != nil {
		if err = c.Resolve(ctx, &c); err != nil {
			return "", err
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return "", ErrClosing
	}
	e.config = c
	e.status.Execution = rand.Text()
	e.status.Requested = false
	e.status.Error = nil
	e.status.Forced = false
	e.stdout, e.stderr = nil, nil
	m.transition(e, "starting")
	id := identity(e)
	m.mu.Unlock()
	r, err := launch(m.roots, c, m.Logs, id)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		e.status = Status{ID: c.ID, Execution: id.Execution, State: "starting", Ownership: "unknown", Error: ptr(err.Error())}
		m.transition(e, "failed")
		e.stdout, e.stderr = nil, nil
		return "", LaunchError{err}
	}
	pid := r.cmd.Process.Pid
	c.Arguments = slices.Clone(c.Arguments)
	e.current, e.config = r, c
	e.stdout, e.stderr = r.stdout, r.stderr
	e.status = Status{
		ID: c.ID, Execution: id.Execution, State: "starting", Ownership: "managed", PID: &pid, Group: &pid, StartedAt: ptr(time.Now().UTC()),
		Code: e.status.Code, Signal: e.status.Signal, ExitedAt: e.status.ExitedAt,
	}
	m.transition(e, "running")
	m.wg.Add(1)
	go m.monitor(e, r)
	if m.closing {
		m.requestStop(e, "stopping")
		return "", ErrClosing
	}
	if action == "restart" {
		return "restarted", nil
	}
	return "started", nil
}

// Fan out via existing monitors. No new per-service shutdown workers.
func (m *Manager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	m.closing = true
	for _, e := range m.entries {
		if e.current != nil {
			m.requestStop(e, "stopping")
		}
	}
	m.mu.Unlock()
	finished := make(chan struct{})
	go func() { m.wg.Wait(); close(finished) }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-finished:
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.entries {
		if e.current != nil {
			return ErrCleanup
		}
	}
	return nil
}

func identity(e *entry) events.Identity {
	return events.Identity{Workspace: e.config.Workspace, Service: e.config.ID, Execution: e.status.Execution}
}

// Called under the registry lock. Only publish immutable state and fixed
// lifecycle descriptions. No network, subprocess or database calls here.
func (m *Manager) transition(e *entry, state string) {
	previous := e.status.State
	if previous == state {
		return
	}
	e.status.State = state
	m.changed(e, previous)
}

func (m *Manager) changed(e *entry, previous string) {
	m.revision++
	e.status.Instance = m.Logs.Hub.Instance
	e.status.Revision = m.revision
	s := e.status
	id := identity(e)
	m.Logs.Hub.Publish(id, "service.status.changed", struct {
		Status
		Previous string `json:"previous_state"`
	}{s, previous}, 1024)
	if e.operation != "" {
		m.Logs.Hub.Publish(id, "operation.progress", map[string]string{"operation_id": e.operation, "state": s.State}, 192)
	}
	message := "Process " + s.State
	level := "info"
	if s.State == "running" {
		verb := "started"
		if s.ExitedAt != nil {
			verb = "restarted"
		}
		message = fmt.Sprintf("Process %s with PID %d", verb, *s.PID)
	}
	if s.State == "restarting" {
		message = "Restart requested"
	}
	if s.ExitedAt != nil && s.PID == nil && s.Group == nil && s.Requested && previous == "restarting" {
		message = "Previous process stopped"
	}
	if s.State == "failed" || s.State == "unknown" {
		level = "error"
	}
	if s.State == "failed" || s.State == "exited" || s.State == "stopped" {
		if s.Code != nil {
			message += fmt.Sprintf(" with code %d", *s.Code)
		}
		if s.Signal != nil {
			message += " on " + *s.Signal
		}
	}
	if id.Execution != "" {
		m.Logs.Append(id, logstream.Record{Name: e.config.Name, Stream: "system", Message: message, Level: level})
	}
}
