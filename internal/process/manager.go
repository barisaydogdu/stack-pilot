// Package process owns native foreground commands for one backend lifetime.
package process

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"stackpilot/internal/filesystem"
)

var (
	ErrActive   = errors.New("Stop managed services before removing them or changing execution mode")
	ErrClosing  = errors.New("StackPilot is shutting down")
	ErrDisabled = errors.New("Enable this service before starting it")
	ErrExternal = errors.New("This service is managed externally")
	ErrTrust    = errors.New("Review the saved command and working directory before starting")
	ErrCleanup  = errors.New("Could not confirm process group cleanup. Check runtime details")
)

type Config struct {
	ID, Workspace, Mode, Directory, Executable string
	Arguments                                  []string
	Enabled, Trusted                           bool
}

func (c Config) sameCommand(other Config) bool {
	return c.Directory == other.Directory && c.Executable == other.Executable && slices.Equal(c.Arguments, other.Arguments)
}

type Status struct {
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
	Stdout          string     `json:"stdout,omitempty"`
	Stderr          string     `json:"stderr,omitempty"`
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
}
type entry struct {
	config         Config
	status         Status
	current        *run
	stdout, stderr *stream
	busy           chan struct{}
}

type Manager struct {
	redact  *strings.Replacer
	roots   filesystem.Roots
	timeout time.Duration
	starts  chan struct{}
	signals chan struct{}
	reapMu  sync.Mutex // Only for nonblocking reaps after exit notification.
	mu      sync.Mutex
	entries map[string]*entry
	closing bool
	wg      sync.WaitGroup
}

func New(roots filesystem.Roots, timeout time.Duration, parallel int, secrets ...string) *Manager {
	return &Manager{
		roots: roots, timeout: timeout, redact: redactor(secrets),
		starts:  make(chan struct{}, parallel),
		signals: make(chan struct{}, parallel),
		entries: map[string]*entry{},
	}
}
func (m *Manager) Parallelism() int { return cap(m.starts) }

func (m *Manager) Status(c Config, details bool) Status {
	s := Status{ID: c.ID, State: "stopped", Ownership: "unknown"}
	if c.Mode == "external" {
		s.State = "unknown"
		s.Ownership = "external"
		return s
	}
	m.mu.Lock()
	e := m.entries[c.ID]
	if e == nil {
		m.mu.Unlock()
		return s
	}
	s = e.status
	out, errOut := e.stdout, e.stderr
	s.RestartRequired = e.current != nil && !e.config.sameCommand(c)
	m.mu.Unlock()
	// Pointer values in the registry are immutable. Give callers independent copies.
	s.PID, s.Group, s.Code = clone(s.PID), clone(s.Group), clone(s.Code)
	s.StartedAt, s.ExitedAt = clone(s.StartedAt), clone(s.ExitedAt)
	s.Signal, s.Error = clone(s.Signal), clone(s.Error)
	if s.PID != nil {
		s.Uptime = ptr(int64(time.Since(*s.StartedAt) / time.Second))
	}
	if details && out != nil {
		s.Stdout = out.text(m.redact)
		s.Stderr = errOut.text(m.redact)
	}
	return s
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

func requestStop(e *entry, state string) {
	if !e.status.Requested {
		e.status.Requested = true
		e.status.State = state
		close(e.current.stop)
	}
}

type LaunchError struct{ error }

// Do serializes just this ID. load reads the database after reservation and
// again after a restart's cleanup. No request context owns the resulting run.
func (m *Manager) Do(ctx context.Context, c Config, action string, load func(context.Context) (Config, error)) (string, error) {
	if action != "start" && action != "stop" && action != "restart" {
		return "", errors.New("Invalid lifecycle action")
	}
	e, err := m.reserve(ctx, c)
	if err != nil {
		return "", err
	}
	defer func() {
		m.mu.Lock()
		close(e.busy)
		e.busy = nil
		if e.status.State == "restarting" && e.current == nil {
			e.status.State = "stopped"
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
	if action == "restart" {
		e.status.State = "restarting"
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
		requestStop(e, state)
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
				e.status.State = "unknown"
				e.status.Error = ptr(ErrCleanup.Error())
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
	if err = ctx.Err(); err != nil {
		return "", err
	}
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return "", ErrClosing
	}
	if action == "start" {
		e.status.State = "starting"
	}
	m.mu.Unlock()
	r, err := launch(m.roots, c)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		e.status = Status{ID: c.ID, State: "failed", Ownership: "unknown", Error: ptr(err.Error())}
		e.stdout, e.stderr = nil, nil
		return "", LaunchError{err}
	}
	pid := r.cmd.Process.Pid
	c.Arguments = slices.Clone(c.Arguments)
	e.current, e.config = r, c
	e.stdout, e.stderr = r.stdout, r.stderr
	e.status = Status{
		ID: c.ID, State: "running", Ownership: "managed", PID: &pid, Group: &pid, StartedAt: ptr(time.Now().UTC()),
		Code: e.status.Code, Signal: e.status.Signal, ExitedAt: e.status.ExitedAt,
	}
	m.wg.Add(1)
	go m.monitor(e, r)
	if m.closing {
		requestStop(e, "stopping")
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
			requestStop(e, "stopping")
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
