// Package events orders publications within one backend lifetime.
package events

import (
	"context"
	"crypto/rand"
	"sync"
	"time"
)

type Identity struct {
	Workspace string `json:"workspace_id,omitempty"`
	Service   string `json:"service_id,omitempty"`
	Execution string `json:"execution_id,omitempty"`
}
type Event struct {
	Identity
	Version   int       `json:"version"`
	Instance  string    `json:"instance_id"`
	Sequence  uint64    `json:"sequence"`
	Timestamp time.Time `json:"timestamp"`
	Type      string    `json:"type"`
	Data      any       `json:"data"`
	Size      int       `json:"-"`
}
type Filter struct {
	Workspace       string
	Services, Types map[string]bool
}

// Matches delivers host-wide events to a workspace subscriber that names their
// type. Every other event stays inside its workspace.
func (f Filter) Matches(e *Event) bool {
	return (f.Workspace == "" || e.Workspace == f.Workspace || e.Workspace == "" && f.Types[e.Type]) && (len(f.Services) == 0 || f.Services[e.Service]) && (len(f.Types) == 0 || f.Types[e.Type])
}

type Hub struct {
	Instance string
	mu       sync.Mutex
	seq      uint64
	subs     map[*Subscriber]struct{}
	closed   bool
}

func New() *Hub { return &Hub{Instance: rand.Text(), subs: map[*Subscriber]struct{}{}} }

func (h *Hub) Cursor() uint64 { h.mu.Lock(); defer h.mu.Unlock(); return h.seq }

// Data must be immutable after publication. Only enqueue pointers while locked.
func (h *Hub) Publish(id Identity, kind string, data any, size int) *Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	e := &Event{id, 1, h.Instance, h.seq, time.Now().UTC(), kind, data, size + 512}
	for s := range h.subs {
		if s.filter.Matches(e) {
			s.push(e)
		}
	}
	return e
}

// Wanted reports whether anyone would receive this event, so that samplers can
// skip building messages for nobody.
func (h *Hub) Wanted(id Identity, kind string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := &Event{Identity: id, Type: kind}
	for s := range h.subs {
		if s.filter.Matches(e) {
			return true
		}
	}
	return false
}

// Samples are obsolete as soon as a newer one exists.
func sample(kind string) bool {
	return kind == "monitoring.host.updated" || kind == "monitoring.workspace.updated"
}

const (
	QueueSize  = 512
	QueueBytes = 2 << 20
)

type usage struct{ count, bytes int }

// The hub lock protects membership, queue and accounting. Ready coalesces
// wakeups and is never closed. Only remove closes Done, exactly once.
type Subscriber struct {
	hub            *Hub
	filter         Filter
	Ready          chan struct{}
	Done           chan struct{}
	stop           func() bool
	queue          [QueueSize]*Event
	head, n, bytes int
	per            map[string]usage
	dropped        uint64
	resync         bool
}

func (h *Hub) Subscribe(ctx context.Context, f Filter) *Subscriber {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := &Subscriber{hub: h, filter: f, Ready: make(chan struct{}, 1), Done: make(chan struct{}), per: map[string]usage{}}
	h.subs[s] = struct{}{}
	s.stop = context.AfterFunc(ctx, s.Close)
	if h.closed || ctx.Err() != nil {
		s.remove()
	}
	return s
}

func (s *Subscriber) remove() {
	if _, ok := s.hub.subs[s]; ok {
		delete(s.hub.subs, s)
		s.stop()
		close(s.Done)
	}
}

func (s *Subscriber) Close() { s.hub.mu.Lock(); defer s.hub.mu.Unlock(); s.remove() }

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for s := range h.subs {
		s.remove()
	}
}

func (s *Subscriber) push(e *Event) {
	if sample(e.Type) {
		// Replace the waiting sample. The slot stays empty, which keeps the
		// queue ordered by sequence.
		for i := range s.n {
			slot := (s.head + i) % QueueSize
			if old := s.queue[slot]; old != nil && old.Type == e.Type && old.Workspace == e.Workspace {
				s.queue[slot] = nil
				s.forget(old)
				break
			}
		}
		if s.n >= QueueSize-64 || s.bytes+e.Size > QueueBytes-65536 {
			return // Lifecycle events need the remaining space. The next sample follows soon.
		}
	}
	u := s.per[e.Service]
	switch {
	case e.Type == "service.log" && (s.n >= QueueSize-32 || s.bytes+e.Size > QueueBytes-65536 || u.count >= QueueSize/2 || u.bytes+e.Size > QueueBytes/2):
		s.dropped++
	case s.n == QueueSize || s.bytes+e.Size > QueueBytes:
		s.resync = true
	default:
		s.queue[(s.head+s.n)%QueueSize] = e
		s.n++
		s.bytes += e.Size
		s.per[e.Service] = usage{u.count + 1, u.bytes + e.Size}
	}
	select {
	case s.Ready <- struct{}{}:
	default:
	}
}

func (s *Subscriber) forget(e *Event) {
	s.bytes -= e.Size
	u := s.per[e.Service]
	if u.count == 1 {
		delete(s.per, e.Service)
	} else {
		s.per[e.Service] = usage{u.count - 1, u.bytes - e.Size}
	}
}

// Drain at most one batch so reads, subscription changes and heartbeats
// continue even with a continuously full queue.
func (s *Subscriber) Drain() ([]*Event, uint64, bool) {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	dropped, resync := s.dropped, s.resync
	s.dropped = 0
	s.resync = false
	out := make([]*Event, 0, min(s.n, 64))
	for s.n > 0 && len(out) < 64 {
		e := s.queue[s.head]
		s.queue[s.head] = nil
		s.head = (s.head + 1) % QueueSize
		s.n--
		if e != nil {
			out = append(out, e)
			s.forget(e)
		}
	}
	if s.n > 0 {
		select {
		case s.Ready <- struct{}{}:
		default:
		}
	}
	return out, dropped, resync
}
