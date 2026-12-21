package docker

import (
	"context"
	"sync"
	"time"

	"github.com/moby/moby/client"

	"stackpilot/internal/events"
)

const (
	maxBackoff = 30 * time.Second
	// A slow safety read covers events lost inside an otherwise healthy stream.
	reconcileEvery = 2 * time.Minute
)

func (m *Manager) monitor() {
	// Workspace copies and removals reach this package through the shared hub.
	sub := m.logs.Hub.Subscribe(m.ctx, events.Filter{Types: map[string]bool{"workspace.removed": true, "workspace.duplicated": true}})
	defer sub.Close()
	m.wg.Go(func() {
		for {
			select {
			case <-sub.Done:
				return
			case <-sub.Ready:
				sub.Drain()
				_ = m.Track(m.ctx)
			}
		}
	})
	_ = m.Track(m.ctx)
	delay := time.Second
	for m.ctx.Err() == nil {
		if m.connect(m.ctx) == nil {
			began := time.Now()
			m.watch()
			if time.Since(began) > 5*time.Second {
				delay = time.Second
				continue
			}
			// The engine answers but its stream fails. Never spin on that.
			select {
			case <-m.retry:
			default:
			}
		}
		select {
		case <-m.ctx.Done():
		case <-m.retry:
		case <-time.After(delay):
			delay = min(delay*2, maxBackoff)
		}
	}
}

// watch opens the stream before the first full read. Anything that changes
// during that read is delivered afterwards, so no transition is missed.
func (m *Manager) watch() {
	m.mu.Lock()
	api := m.api
	m.mu.Unlock()
	if api == nil {
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	defer m.lost(api)
	filter := client.Filters{}.Add("type", "container").
		Add("event", "start", "stop", "die", "restart", "pause", "unpause", "rename", "destroy", "oom", "health_status")
	stream := api.Events(ctx, client.EventsListOptions{Filters: filter})
	if !m.reconcile(ctx, nil) {
		return
	}
	tick := time.NewTicker(reconcileEvery)
	defer tick.Stop()
	pending := map[string]bool{}
	var flush <-chan time.Time
	for {
		select {
		case <-stream.Err:
			return
		case e := <-stream.Messages:
			// Coalesce bursts such as die, stop and start into one inspection.
			if fullID.MatchString(e.Actor.ID) {
				pending[e.Actor.ID] = true
				if flush == nil {
					flush = time.After(50 * time.Millisecond)
				}
			}
		case <-flush:
			flush = nil
			if !m.reconcile(ctx, pending) {
				return
			}
			pending = map[string]bool{}
		case <-m.retry:
			// A failed request may already have replaced this connection.
			m.mu.Lock()
			stale := m.api != api
			m.mu.Unlock()
			if stale {
				return
			}
		case <-m.resync:
			if !m.reconcile(ctx, nil) {
				return
			}
		case <-tick.C:
			if !m.reconcile(ctx, nil) {
				return
			}
		}
	}
}

// reconcile inspects registered containers. A nil filter selects all of them.
func (m *Manager) reconcile(ctx context.Context, only map[string]bool) bool {
	m.mu.Lock()
	engine := m.available.engine
	var keys []string
	for key, e := range m.entries {
		if len(e.regs) > 0 && e.regs[0].Engine == engine && (only == nil || only[e.regs[0].Container]) {
			keys = append(keys, key)
		}
	}
	m.mu.Unlock()
	limit := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, key := range keys {
		limit <- struct{}{}
		wg.Go(func() { defer func() { <-limit }(); _, _ = m.observe(ctx, key) })
	}
	wg.Wait()
	return ctx.Err() == nil && m.Availability().ok()
}
