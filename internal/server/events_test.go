package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"stackpilot/internal/events"
	"stackpilot/internal/logstream"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
)

const origin = "http://127.0.0.1:5173"

func dial(t *testing.T, url, host, source, token string, status int) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c, r, err := websocket.Dial(ctx, url+socketPath, &websocket.DialOptions{Host: host, Subprotocols: []string{"stackpilot.v1", "bearer." + token}, HTTPHeader: http.Header{"Origin": {source}}})
	if r == nil || r.StatusCode != status || (status == 101) != (err == nil) {
		t.Fatalf("%v %v", r, err)
	}
	if c != nil {
		t.Cleanup(func() { c.CloseNow() })
	}
	return c
}

func TestSocketIsolation(t *testing.T) {
	srv, done := testServer(t, filepath.Join(t.TempDir(), "socket.db"))
	defer done()
	h := srv.Handler
	create := func(name string) string {
		return decode[workspace.Workspace](t, call(t, h, "POST", endpoint, `{"name":"`+name+`"}`, 201)).ID
	}
	a, b := create("A"), create("B")
	server := httptest.NewServer(h)
	defer server.Close()
	const host = "localhost:9473"
	dial(t, server.URL, host, origin, "wrong", 401)
	dial(t, server.URL, host, "https://example.org", "test", 403)
	dial(t, server.URL, "other:9473", origin, "test", 403)
	dial(t, server.URL, host, "", "test", 403)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	first := dial(t, server.URL, host, origin, "test", 101)
	second := dial(t, server.URL, host, origin, "test", 101)
	read := func(c *websocket.Conn, want string) {
		t.Helper()
		_, raw, err := c.Read(ctx)
		if err != nil || !strings.Contains(string(raw), want) {
			t.Fatalf("expected %s got %s %v", want, raw, err)
		}
	}
	send := func(c *websocket.Conn, cmd, want string) {
		t.Helper()
		if err := c.Write(ctx, websocket.MessageText, []byte(cmd)); err != nil {
			t.Fatal(err)
		}
		read(c, want)
	}
	for _, c := range []*websocket.Conn{first, second} {
		read(c, "connection.ready")
	}
	for _, cmd := range []string{"{", `{"type":"subscribe"}`, `{"type":"subscribe","global":true,"events":["execute"]}`, `{"type":"subscribe","workspace_id":"` + a + `","service_ids":["bad"]}`} {
		send(first, cmd, "invalid_subscription")
	}
	subscribe := func(id string) string {
		return `{"type":"subscribe","workspace_id":"` + id + `","events":["service.log"]}`
	}
	send(first, subscribe(a), "subscribed")
	send(second, `{"type":"subscribe","global":true}`, "subscribed")
	emit := func(id string) { srv.events.hub.Publish(events.Identity{Workspace: id}, "service.log", "line", 10) }
	emit(b)
	emit(a)
	read(first, a)
	read(second, b)
	send(first, subscribe(b), "subscribed")
	emit(a)
	emit(b)
	read(first, b)
	send(first, `{"type":"unsubscribe"}`, "unsubscribed")
	emit(b)
	send(first, subscribe(a), "subscribed")
	_ = second.Write(ctx, websocket.MessageText, []byte(strings.Repeat("a", 17000)))
	for {
		if _, _, err := second.Read(ctx); err != nil {
			break
		}
	}
	first.CloseRead(ctx)
	if err := srv.CloseEvents(ctx); err != nil {
		t.Fatal(err)
	}
	dial(t, server.URL, host, origin, "test", 503)
}

func TestHeartbeatEvictsUnresponsiveClient(t *testing.T) {
	srv, done := testServer(t, filepath.Join(t.TempDir(), "socket.db"))
	defer done()
	srv.events.heartbeat = 50 * time.Millisecond
	srv.events.timeout = 100 * time.Millisecond
	server := httptest.NewServer(srv.Handler)
	defer server.Close()
	c := dial(t, server.URL, "localhost:9473", origin, "test", 101)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, _, err := c.Read(ctx); err != nil {
		t.Fatal(err)
	}
	// Do not read pings or send pongs.
	ended := make(chan struct{})
	go func() { srv.events.clients.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-ctx.Done():
		t.Fatal("silent peer still connected")
	}
}

func TestRetainedAPI(t *testing.T) {
	srv, done := testServer(t, filepath.Join(t.TempDir(), "history.db"))
	defer done()
	h := srv.Handler
	store := srv.events.services.Logs()
	w := decode[workspace.Workspace](t, call(t, h, "POST", endpoint, `{"name":"Logs"}`, 201))
	base := endpoint + "/" + w.ID
	create := func(name string) string {
		return decode[service.Service](t, call(t, h, "POST", base+"/services", `{"name":"`+name+`","execution_mode":"external"}`, 201)).ID
	}
	id, other := create("API"), create("Web")
	for i := 0; i < 5003; i++ {
		r := store.Parser.Parse(fmt.Sprintf(`{"level":"INFO","msg":"item %d","requestId":"a","password":"hidden"}`, i), false)
		r.Stream = "stderr"
		store.Append(events.Identity{Workspace: w.ID, Service: id, Execution: fmt.Sprint(i / 4000)}, r)
	}
	store.Append(events.Identity{Workspace: w.ID, Service: other}, logstream.Record{Message: "unrelated"})
	path := "/api/v1/services/" + id
	type result struct {
		Entries    []events.Event `json:"entries"`
		More       bool           `json:"has_more"`
		Next       int            `json:"next_cursor"`
		Truncated  bool           `json:"history_truncated"`
		Executions []string       `json:"executions"`
	}
	get := func(path string) result { return decode[result](t, call(t, h, "GET", path, "", 200)) }
	recent := get(path + "/logs?limit=2")
	if !recent.More || !recent.Truncated || recent.Next != int(store.Hub.Cursor())-2 || len(recent.Executions) != 2 {
		t.Fatal(recent)
	}
	previous := get(path + "/logs?limit=2&before=5002")
	if previous.Next != 5000 {
		t.Fatal(previous)
	}
	delta := get(base + "/logs?after=4999&level=info&stream=stderr&request_id=a&search=item&limit=2")
	if !delta.More || delta.Next != 5001 || delta.Truncated {
		t.Fatal(delta)
	}
	if !get(path + "/logs?after=1").Truncated {
		t.Fatal("expired cursor")
	}
	call(t, h, "GET", path+"/logs?instance_id=expired", "", 409)
	call(t, h, "GET", base+"/logs?service_id=unknown", "", 404)
	call(t, h, "GET", path+"/logs?service_id="+other, "", 422)
	for _, format := range []string{"text", "json", "jsonl"} {
		data := call(t, h, "GET", "/api/v1/logs?format="+format+"&execution_id=1&service_id="+id, "", 200)
		if strings.Contains(string(data), "hidden") || strings.Contains(string(data), "unrelated") || !strings.Contains(string(data), "item 5002") || format == "json" && !json.Valid(data) {
			t.Fatal(format)
		}
	}
	call(t, h, "DELETE", path, "", 204)
	if len(get("/api/v1/logs").Entries) != 1 {
		t.Fatal("service deletion")
	}
	call(t, h, "DELETE", base, "", 204)
	if len(get("/api/v1/logs").Entries) != 0 {
		t.Fatal("workspace deletion")
	}
}
