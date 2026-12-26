package logstream

import (
	"container/list"
	"sync"

	"stackpilot/internal/events"
)

type Limits struct{ Count, ServiceBytes, GlobalBytes int }

var Defaults = Limits{5000, 5 << 20, 100 << 20}

type series struct {
	workspace string
	rows      list.List
	bytes     int
	evicted   uint64
}
type row struct {
	event         *events.Event
	local, global *list.Element
}
type Store struct {
	Hub      *events.Hub
	Parser   *Parser
	limits   Limits
	mu       sync.Mutex
	all      list.List
	services map[string]*series
	bytes    int
}

func New(h *events.Hub, limits Limits, secrets ...string) *Store {
	return &Store{Hub: h, Parser: NewParser(secrets...), limits: limits, services: map[string]*series{}}
}

// Global and per-service FIFO indexes share one immutable event. Appending
// and publishing under one lock makes the snapshot watermark atomic.
func (s *Store) Append(id events.Identity, r Record) *events.Event {
	size := len(r.Message) + len(r.Original) + len(r.Name) + len(r.Request) + len(r.Trace) + len(r.Source) + len(r.Correlation) + len(id.Workspace) + len(id.Service) + len(id.Execution) + 256
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.services[id.Service]
	if b == nil {
		b = &series{workspace: id.Workspace}
		s.services[id.Service] = b
	}
	e := s.Hub.Publish(id, "service.log", &r, size)
	item := &row{event: e}
	item.local = b.rows.PushBack(item)
	item.global = s.all.PushBack(item)
	b.bytes += e.Size
	s.bytes += e.Size
	for b.rows.Len() > s.limits.Count || b.bytes > s.limits.ServiceBytes {
		s.remove(b.rows.Front())
	}
	for s.bytes > s.limits.GlobalBytes {
		s.remove(s.all.Front())
	}
	return e
}

func (s *Store) remove(el *list.Element) {
	item := el.Value.(*row)
	e := item.event
	b := s.services[e.Service]
	b.evicted = e.Sequence
	b.rows.Remove(item.local)
	s.all.Remove(item.global)
	b.bytes -= e.Size
	s.bytes -= e.Size
}

func (s *Store) Forget(id, workspace string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, b := range s.services {
		if key == id || workspace != "" && b.workspace == workspace {
			for b.rows.Len() > 0 {
				s.remove(b.rows.Front())
			}
			delete(s.services, key)
		}
	}
}

type Snapshot struct {
	Rows    []*events.Event
	Through uint64
	Evicted uint64
}

func (s *Store) Snapshot(f events.Filter) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := Snapshot{Through: s.Hub.Cursor()}
	index := &s.all
	for key, b := range s.services {
		if f.Matches(&events.Event{Identity: events.Identity{Workspace: b.workspace, Service: key}, Type: "service.log"}) {
			snap.Evicted = max(snap.Evicted, b.evicted)
			if len(f.Services) == 1 {
				index = &b.rows
			}
		}
	}
	// Copy pointers only. Text matching and network writes never hold this lock.
	snap.Rows = make([]*events.Event, 0, index.Len())
	for el := index.Front(); el != nil; el = el.Next() {
		e := el.Value.(*row).event
		if f.Matches(e) {
			snap.Rows = append(snap.Rows, e)
		}
	}
	return snap
}
