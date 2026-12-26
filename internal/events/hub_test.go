package events

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestFilteringOverflowAndCancellation(t *testing.T) {
	h := New()
	ctx, cancel := context.WithCancel(t.Context())
	slow := h.Subscribe(ctx, Filter{})
	fast := h.Subscribe(ctx, Filter{Workspace: "x", Services: map[string]bool{"a": true}, Types: map[string]bool{"service.log": true}})
	for i := 0; i < 10000; i++ {
		id := Identity{Workspace: "x", Service: "a"}
		h.Publish(Identity{Workspace: "y", Service: "a"}, "service.log", nil, 1)
		h.Publish(Identity{Workspace: "x", Service: "b"}, "service.log", nil, 1)
		want := h.Publish(id, "service.log", nil, 200)
		actual, dropped, resync := fast.Drain()
		if len(actual) != 1 || actual[0] != want || dropped != 0 || resync {
			t.Fatal(i)
		}
	}
	if slow.n > QueueSize-32 || slow.bytes > QueueBytes || slow.dropped == 0 {
		t.Fatal("missing bounds")
	}
	h.Publish(Identity{Service: "quiet"}, "service.status.changed", nil, 16)
	found := false
	for slow.n > 0 {
		batch, _, _ := slow.Drain()
		for _, e := range batch {
			if e.Service == "quiet" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("lost lifecycle")
	}
	for range QueueSize + 1 {
		h.Publish(Identity{}, "service.status.changed", nil, 1)
	}
	if _, _, resync := slow.Drain(); !resync {
		t.Fatal("missing resync")
	}
	cancel()
	select {
	case <-slow.Done:
	case <-time.After(time.Second):
		t.Fatal("subscriber leak")
	}
	fast.Close()
	h.Close()
	if len(h.subs) != 0 {
		t.Fatal("leak")
	}
}

func TestConcurrentClose(t *testing.T) {
	h := New()
	s := h.Subscribe(t.Context(), Filter{})
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			for range 400 {
				sub := h.Subscribe(t.Context(), Filter{})
				h.Publish(Identity{}, "service.log", nil, 1)
				sub.Close()
			}
		})
	}
	group.Go(func() { s.Close(); h.Close() })
	group.Wait()
	h.Close()
}

func BenchmarkDistribution(b *testing.B) {
	h := New()
	for range 4 {
		h.Subscribe(b.Context(), Filter{})
	}
	b.ReportAllocs()
	for b.Loop() {
		h.Publish(Identity{Service: "api"}, "service.log", nil, 64)
		if h.seq%64 == 0 {
			for s := range h.subs {
				s.Drain()
			}
		}
	}
}

func TestSamplesCoalesce(t *testing.T) {
	h := New()
	workspace := h.Subscribe(t.Context(), Filter{Workspace: "x", Types: map[string]bool{"monitoring.host.updated": true, "monitoring.workspace.updated": true, "service.status.changed": true}})
	unnamed := h.Subscribe(t.Context(), Filter{Workspace: "x"})
	if !h.Wanted(Identity{}, "monitoring.host.updated") || h.Wanted(Identity{Workspace: "y"}, "git.status.changed") {
		t.Fatal("wrong demand")
	}
	h.Publish(Identity{}, "monitoring.host.updated", 1, 10)
	h.Publish(Identity{Workspace: "x"}, "monitoring.workspace.updated", 1, 10)
	h.Publish(Identity{Workspace: "x"}, "service.status.changed", 1, 10)
	h.Publish(Identity{Workspace: "y"}, "monitoring.workspace.updated", 1, 10)
	h.Publish(Identity{Workspace: "x"}, "monitoring.workspace.updated", 2, 10)
	got, dropped, resync := workspace.Drain()
	if len(got) != 3 || got[0].Type != "monitoring.host.updated" || got[1].Type != "service.status.changed" || got[2].Data != 2 || dropped != 0 || resync {
		t.Fatalf("%v", got)
	}
	if workspace.bytes != 0 || len(workspace.per) != 0 {
		t.Fatal("wrong accounting", workspace.bytes, workspace.per)
	}
	if got, _, _ = unnamed.Drain(); len(got) != 2 {
		t.Fatalf("a host-wide event reached a subscriber that did not name it: %v", got)
	}
	// Samples never use the space of lifecycle events.
	for range 5000 {
		h.Publish(Identity{}, "monitoring.host.updated", nil, 1000)
	}
	h.Publish(Identity{Workspace: "x"}, "service.status.changed", 3, 10)
	last := []*Event{}
	for workspace.n > 0 {
		batch, _, lost := workspace.Drain()
		if lost {
			t.Fatal("samples forced a resynchronization")
		}
		last = append(last, batch...)
	}
	if last[len(last)-1].Data != 3 {
		t.Fatal("lost lifecycle event")
	}
}
