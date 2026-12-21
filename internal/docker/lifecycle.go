package docker

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/moby/moby/client"

	"stackpilot/internal/events"
	"stackpilot/internal/process"
)

func (m *Manager) reserve(ctx context.Context, t Target) (*entry, error) {
	for {
		m.mu.Lock()
		if m.closing {
			m.mu.Unlock()
			return nil, process.ErrClosing
		}
		e := m.entryLocked(t.Key())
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

// Do serializes operations per physical container, across all services and
// workspaces that share it. load rereads permissions after reservation.
// A nonempty expect limits an automatic stop to that exact execution.
func (m *Manager) Do(ctx context.Context, t Target, action, expect string, load func(context.Context) (Target, error)) (result string, failure error) {
	if action != "start" && action != "stop" && action != "restart" {
		return "", errors.New("Invalid lifecycle action")
	}
	if m == nil {
		_, _, err := m.client(ctx)
		return "", err
	}
	e, err := m.reserve(ctx, t)
	if err != nil {
		return "", err
	}
	id := events.Identity{Workspace: t.Workspace, Service: t.Service}
	op := rand.Text()
	m.logs.Hub.Publish(id, "operation.started", map[string]string{"action": action, "operation_id": op}, 192)
	defer func() {
		m.mu.Lock()
		m.change([]*entry{e}, func() { e.action = "" })
		close(e.busy)
		e.busy = nil
		if len(e.regs) == 0 {
			delete(m.entries, t.Key())
		}
		m.mu.Unlock()
		kind := "operation.completed"
		if failure != nil {
			kind = "operation.failed"
		}
		m.logs.Hub.Publish(id, kind, map[string]string{"action": action, "operation_id": op, "result": result}, 192)
		m.wg.Done()
	}()
	fresh, err := load(ctx)
	if err != nil {
		return "", err
	}
	if fresh.Key() != t.Key() {
		return "", ErrChanged
	}
	t = fresh
	if action != "stop" && !t.Enabled {
		return "", process.ErrDisabled
	}
	api, _, err := m.client(ctx)
	if err != nil {
		return "", err
	}
	check, cancel := context.WithTimeout(ctx, callTimeout)
	err = identify(check, api, t.Engine)
	cancel()
	if err != nil {
		return "", m.failed(api, err, action)
	}
	before, err := m.observe(ctx, t.Key())
	if err != nil {
		return "", err
	}
	if action == "start" && before.State == "running" {
		m.mu.Lock()
		m.change([]*entry{e}, func() { e.problem = "" })
		m.mu.Unlock()
		return "already_running", nil
	}
	if !t.Managed {
		return "", ErrMonitor
	}
	if action == "stop" && !before.live() && before.State != "removing" {
		return "already_stopped", nil
	}
	switch before.State {
	case "paused":
		return "", ErrPaused
	case "restarting":
		if action == "start" {
			return "", ErrRestarting
		}
	case "removing", "dead":
		return "", ErrState
	}
	if expect != "" && before.execution() != expect {
		return "", ErrChanged
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	return m.commit(ctx, e, t, api, before, action)
}

// commit detaches from the request. A closed browser or cancelled operation
// must not leave the outcome of an accepted Docker call unobserved.
func (m *Manager) commit(parent context.Context, e *entry, t Target, api *client.Client, before Info, action string) (_ string, failure error) {
	defer func() {
		if known := new(Error); errors.As(failure, &known) {
			m.mu.Lock()
			m.change([]*entry{e}, func() { e.problem = known.Message })
			m.mu.Unlock()
		}
	}()
	grace := before.StopSeconds
	if t.StopTimeout != nil {
		grace = *t.StopTimeout
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), min(time.Duration(grace)*time.Second, 2*time.Minute)+30*time.Second)
	defer cancel()
	m.mu.Lock()
	owned := e.owned != "" && e.owned == before.execution()
	m.change([]*entry{e}, func() {
		e.problem = ""
		e.action = map[string]string{"start": "starting", "stop": "stopping", "restart": "restarting"}[action]
	})
	m.mu.Unlock()
	requested := time.Now()
	var err error
	switch action {
	case "start":
		_, err = api.ContainerStart(ctx, t.Container, client.ContainerStartOptions{})
	case "stop":
		_, err = api.ContainerStop(ctx, t.Container, client.ContainerStopOptions{Timeout: t.StopTimeout})
	case "restart":
		_, err = api.ContainerRestart(ctx, t.Container, client.ContainerRestartOptions{Timeout: t.StopTimeout})
	}
	if err != nil {
		err = m.failed(api, err, action)
	}
	after, seen := m.observe(ctx, t.Key())
	if err = errors.Join(err, seen); err != nil {
		var known *Error
		if errors.As(err, &known) {
			return "", known
		}
		return "", err
	}
	if action == "stop" {
		if after.live() {
			return "", ErrState
		}
		return "stopped", nil
	}
	if after.State != "running" {
		return "", &Error{422, "docker_start_failed", "The container did not stay running. " + after.Status + ". Inspect its logs"}
	}
	// Docker accepts a start that somebody else won. Claim the instance only
	// when it began after this request, or when a restart replaced our own.
	fresh := after.Started != nil && !after.Started.Before(requested) && after.execution() != before.execution()
	m.mu.Lock()
	m.change([]*entry{e}, func() {
		e.owned = ""
		if fresh && (owned || !before.live()) {
			e.owned = after.execution()
		}
	})
	m.mu.Unlock()
	if action == "restart" {
		return "restarted", nil
	}
	if !fresh {
		return "already_running", nil
	}
	return "started", nil
}
