package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"stackpilot/internal/events"
	"stackpilot/internal/httpapi"
	"stackpilot/internal/service"
)

const socketPath = "/api/v1/events"

// Browser WebSockets cannot set Authorization. Offer a second protocol token
// as a credential. Only the public protocol is negotiated or echoed.
func socketAuth(r *http.Request, token string) bool {
	for _, line := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, p := range strings.Split(line, ",") {
			if token != "" && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(p)), []byte("bearer."+token)) == 1 {
				return true
			}
		}
	}
	return false
}

type sockets struct {
	services           *service.Manager
	hub                *events.Hub
	mu                 sync.Mutex
	closing            bool
	clients            sync.WaitGroup
	heartbeat, timeout time.Duration
}

func (s *sockets) stopAdmission() { s.mu.Lock(); s.closing = true; s.mu.Unlock() }

func (s *sockets) close(ctx context.Context) error {
	s.stopAdmission()
	s.hub.Close()
	done := make(chan struct{})
	go func() { s.clients.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type subscriptionRequest struct {
	Type      string   `json:"type"`
	Request   string   `json:"request_id"`
	Workspace string   `json:"workspace_id"`
	Global    bool     `json:"global"`
	Services  []string `json:"service_ids"`
	Events    []string `json:"events"`
}

func (s *sockets) parse(ctx context.Context, raw []byte) (subscriptionRequest, events.Filter, bool) {
	var c subscriptionRequest
	var f events.Filter
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || len(c.Request) > 128 {
		return subscriptionRequest{}, f, false
	}
	if c.Type == "unsubscribe" {
		return c, f, true
	}
	if c.Type != "subscribe" || c.Global == (c.Workspace != "") || len(c.Services) > 128 {
		return c, f, false
	}
	f = events.Filter{Workspace: c.Workspace, Services: map[string]bool{}, Types: map[string]bool{}}
	for _, id := range c.Services {
		if id == "" || f.Services[id] {
			return c, f, false
		}
		f.Services[id] = true
	}
	for _, kind := range c.Events {
		switch kind {
		case "service.status.changed", "service.configuration.changed", "service.log", "operation.started", "operation.progress", "operation.completed", "operation.failed", "logs.dropped", "docker.availability.changed", "docker.container.updated", "docker.container.missing", "docker.container.renamed", "docker.health.changed", "health.configuration.changed", "health.changed", "dependency.changed", "orchestration.started", "orchestration.progress", "orchestration.step.changed", "orchestration.completed", "orchestration.failed", "orchestration.cancelled", "environment.updated", "service.restart.required", "profile.created", "profile.updated", "profile.deleted", "profile.selected", "profile.applied", "profile.application.failed", "remote.environment.updated", "remote.endpoint.updated",
			"monitoring.host.updated", "monitoring.workspace.updated", "monitoring.threshold.triggered", "monitoring.threshold.resolved", "ports.changed", "port.conflict.detected", "port.conflict.resolved", "git.status.changed", "git.branch.changed", "git.conflicts.changed":
			f.Types[kind] = true
		default:
			return c, f, false
		}
	}
	if f.Types["service.log"] {
		f.Types["logs.dropped"] = true
	}
	return c, f, s.services.Scope(ctx, c.Workspace, f.Services)
}

func (s *sockets) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") == "" || r.URL.RawQuery != "" {
		httpapi.Error(w, 403, "forbidden", "A trusted origin and no query string are required", nil)
		return
	}
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		httpapi.Error(w, 503, "closing", "StackPilot is shutting down", nil)
		return
	}
	s.clients.Add(1)
	s.mu.Unlock()
	defer s.clients.Done()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"stackpilot.v1"}, OriginPatterns: []string{"127.0.0.1:5173", "localhost:5173"}})
	if err != nil {
		return
	}
	conn.SetReadLimit(16 << 10)
	ctx, cancel := context.WithCancel(r.Context())
	incoming := make(chan []byte, 4)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer cancel()
		for {
			kind, b, err := conn.Read(ctx)
			if err != nil || kind != websocket.MessageText {
				return
			}
			select {
			case incoming <- b:
			case <-ctx.Done():
				return
			default:
				return
			}
		}
	}()
	defer func() { cancel(); conn.CloseNow(); <-readDone }()
	write := func(value any) bool {
		payload, err := json.Marshal(value)
		if err != nil {
			return false
		}
		deadline, stop := context.WithTimeout(ctx, s.timeout)
		defer stop()
		return conn.Write(deadline, websocket.MessageText, payload) == nil
	}
	control := func(kind string, data any) bool {
		return write(events.Event{Version: 1, Type: kind, Instance: s.hub.Instance, Sequence: s.hub.Cursor(), Timestamp: time.Now().UTC(), Data: data})
	}
	// Even idle connections observe hub shutdown. The handler alone replaces
	// subscriptions and writes frames. Read processes protocol pongs in parallel.
	idle := events.Filter{Types: map[string]bool{"idle": true}}
	sub := s.hub.Subscribe(ctx, idle)
	defer func() { sub.Close() }()
	if !control("connection.ready", nil) {
		return
	}
	beat := time.NewTicker(s.heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sub.Done:
			conn.Close(websocket.StatusGoingAway, "StackPilot stopped")
			return
		case <-beat.C:
			deadline, stop := context.WithTimeout(ctx, s.timeout)
			err := conn.Ping(deadline)
			stop()
			if err != nil || !control("heartbeat", nil) {
				return
			}
		case raw := <-incoming:
			c, f, ok := s.parse(ctx, raw)
			if !ok {
				if !control("error", map[string]string{"request_id": c.Request, "code": "invalid_subscription", "message": "Check subscription type, scope and events"}) {
					return
				}
				continue
			}
			if c.Type == "unsubscribe" {
				f = idle
			}
			s.mu.Lock()
			if s.closing {
				s.mu.Unlock()
				return
			}
			sub.Close()
			sub = s.hub.Subscribe(ctx, f)
			s.mu.Unlock()
			if !control(c.Type+"d", map[string]string{"request_id": c.Request}) {
				return
			}
		case <-sub.Ready:
			batch, lost, resync := sub.Drain()
			if lost > 0 && !control("logs.dropped", map[string]any{"count": lost, "reason": "slow_consumer"}) {
				return
			}
			if resync && !control("resync.required", nil) {
				return
			}
			if len(batch) > 0 && !write(batch) {
				return
			}
		}
	}
}
