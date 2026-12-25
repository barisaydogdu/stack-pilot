package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"stackpilot/internal/dependency"
	"stackpilot/internal/orchestrator"
	"stackpilot/internal/process"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
)

type lab struct {
	t         *testing.T
	h         http.Handler
	dir, base string
}

func newLab(t *testing.T) *lab {
	dir := t.TempDir()
	h, end := testAPI(t, filepath.Join(dir, "lab.db"))
	t.Cleanup(end)
	w := decode[workspace.Workspace](t, call(t, h, "POST", endpoint, `{"name":"Lab"}`, 201))
	return &lab{t, h, dir, endpoint + "/" + w.ID}
}

func (l *lab) api(method, path string, body any, want int) []byte {
	l.t.Helper()
	b := ""
	if body != nil {
		v, _ := json.Marshal(body)
		b = string(v)
	}
	return call(l.t, l.h, method, path, b, want)
}

func (l *lab) node(name string, port int, external bool) service.Service {
	c := map[string]any{"name": name, "working_directory": l.dir, "executable": "sleep", "arguments": []string{"60"}}
	if external {
		c["execution_mode"] = "external"
	}
	if port > 0 {
		c["endpoints"] = []service.Endpoint{{Name: "API", Protocol: "http", Host: "127.0.0.1", Port: port}}
	}
	n := decode[service.Service](l.t, l.api("POST", l.base+"/services", c, 201))
	if !external {
		l.api("POST", "/api/v1/services/"+n.ID+"/trust", map[string]any{"updated_at": n.UpdatedAt}, 204)
	}
	if port > 0 {
		l.api("POST", "/api/v1/services/"+n.ID+"/health-checks", map[string]any{"type": "http", "endpoint_id": n.Endpoints[0].ID, "startup_interval_ms": 100, "interval_ms": 1000, "failure_threshold": 1}, 201)
	}
	return n
}

func (l *lab) edge(a, b service.Service, k string, timeout int) dependency.Edge {
	d := dependency.Edge{Target: b.ID, Auto: b.Mode == "local", Kind: k, Condition: "running", Timeout: timeout, Enabled: true}
	if len(b.Endpoints) > 0 {
		d.Condition = "ready"
		d.Endpoint = b.Endpoints[0].ID
	}
	return decode[dependency.Edge](l.t, l.api("POST", "/api/v1/services/"+a.ID+"/dependencies", d, 201))
}

func (l *lab) op(action string, ids ...string) orchestrator.Operation {
	return decode[orchestrator.Operation](l.t, l.api("POST", l.base+"/operations", orchestrator.Request{Action: action, IDs: ids}, 202))
}

func (l *lab) status(id string) process.Status {
	return decode[process.Status](l.t, l.api("GET", "/api/v1/services/"+id+"/runtime", nil, 200))
}

func (l *lab) wait(op orchestrator.Operation, want string) orchestrator.Operation {
	l.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		op = decode[orchestrator.Operation](l.t, l.api("GET", "/api/v1/operations/"+op.ID, nil, 200))
		if op.Completed != 0 {
			if op.State != want {
				l.t.Fatalf("want %s got %+v", want, op)
			}
			return op
		}
		time.Sleep(10 * time.Millisecond)
	}
	l.t.Fatalf("timeout %+v", op)
	return op
}

func TestGraphTransaction(t *testing.T) {
	l := newLab(t)
	a, b := l.node("A", 0, false), l.node("B", 12345, false)
	d := l.edge(a, b, "required", 2000)
	l.api("PATCH", "/api/v1/services/"+b.ID, map[string]any{"name": "Renamed"}, 200)
	l.api("PATCH", "/api/v1/services/"+b.ID, map[string]any{"endpoints": []any{}}, 409)
	if !bytes.Contains(l.api("DELETE", "/api/v1/services/"+b.ID, nil, 409), []byte("Referenced by A")) {
		t.Fatal("missing dependent")
	}
	cycle := l.api("POST", "/api/v1/services/"+b.ID+"/dependencies", map[string]string{"target_service_id": a.ID}, 422)
	if !strings.Contains(string(cycle), "circular_dependency") || !strings.Contains(string(cycle), "A → Renamed → A") {
		t.Fatal(string(cycle))
	}
	cp := decode[workspace.Workspace](t, l.api("POST", l.base+"/duplicate", nil, 201))
	g := decode[orchestrator.Snapshot](t, l.api("GET", endpoint+"/"+cp.ID+"/graph", nil, 200))
	if len(g.Edges) != 1 || g.Edges[0].ID == d.ID || g.Edges[0].Target == b.ID || g.Edges[0].Endpoint == d.Endpoint || g.Checks[g.Edges[0].Endpoint].Service != g.Edges[0].Target {
		t.Fatal(g)
	}
	l.api("DELETE", endpoint+"/"+cp.ID, nil, 204)
	l.api("DELETE", "/api/v1/dependencies/"+d.ID, nil, 204)
	l.api("DELETE", "/api/v1/services/"+b.ID, nil, 204)
}

func TestConcurrentCycle(t *testing.T) {
	l := newLab(t)
	a, b := l.node("A", 0, false), l.node("B", 0, false)
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for _, pair := range [][2]string{{a.ID, b.ID}, {b.ID, a.ID}} {
		wg.Go(func() {
			req := httptest.NewRequest("POST", "http://localhost:9473/api/v1/services/"+pair[0]+"/dependencies", strings.NewReader(fmt.Sprintf(`{"target_service_id":%q}`, pair[1])))
			req.Header.Set("Authorization", "Bearer test")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			l.h.ServeHTTP(rec, req)
			results <- rec.Code
		})
	}
	wg.Wait()
	if (<-results)+(<-results) != 201+422 {
		t.Fatal("cycle not serialized")
	}
}

func TestSharedStartup(t *testing.T) {
	l := newLab(t)
	a, b, db := l.node("A", 0, false), l.node("B", 0, false), l.node("DB", 0, false)
	l.edge(a, db, "required", 2000)
	l.edge(b, db, "required", 2000)
	first, second := l.op("start", a.ID), l.op("start", b.ID)
	l.wait(first, "completed")
	l.wait(second, "completed")
	pid := *l.status(db.ID).PID
	l.wait(l.op("stop_unused", a.ID), "completed")
	if *l.status(db.ID).PID != pid || l.status(b.ID).PID == nil {
		t.Fatal("shared dependency lost")
	}
	l.wait(l.op("stop_unused", b.ID), "completed")
	if l.status(db.ID).PID != nil {
		t.Fatal("automatic process retained")
	}
	l.api("POST", "/api/v1/services/"+db.ID+"/start", nil, 200)
	l.wait(l.op("start", a.ID, b.ID), "completed")
	l.wait(l.op("stop_unused", a.ID, b.ID), "completed")
	if l.status(db.ID).PID == nil {
		t.Fatal("manual dependency lost")
	}
	l.wait(l.op("start"), "completed")
	l.wait(l.op("stop_dependents", db.ID), "completed")
	if l.status(db.ID).PID != nil || l.status(a.ID).PID != nil || l.status(b.ID).PID != nil {
		t.Fatal("shutdown incomplete")
	}
}

func TestReadinessCancellationRetry(t *testing.T) {
	var ok atomic.Bool
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if !ok.Load() {
			w.WriteHeader(503)
		}
	}))
	defer srv.Close()
	l := newLab(t)
	a, b, other, db := l.node("App", 0, false), l.node("API", 0, false), l.node("Other", 0, false), l.node("DB", srv.Listener.Addr().(*net.TCPAddr).Port, true)
	l.edge(a, b, "required", 2000)
	edge := l.edge(b, db, "required", 500)
	req := orchestrator.Request{Action: "start", IDs: []string{a.ID}}
	p := decode[orchestrator.Plan](t, l.api("POST", l.base+"/plans", req, 200))
	if len(p.Steps) != 3 || count.Load() != 0 {
		t.Fatal("preview performed work")
	}
	req.Revision = p.Revision
	l.api("PATCH", "/api/v1/services/"+a.ID, map[string]string{"name": "Browser"}, 200)
	l.api("POST", l.base+"/operations", req, 409)
	op := l.wait(l.op("start", a.ID, other.ID), "partially_failed")
	if l.status(other.ID).PID == nil || l.status(a.ID).PID != nil || count.Load() == 0 {
		t.Fatal(op)
	}
	found := false
	for _, step := range op.Steps {
		if step.ID == a.ID && step.State == "blocked" && strings.Contains(step.Message, "API → DB → Timeout") {
			found = true
		}
	}
	if !found {
		t.Fatal(op)
	}
	ok.Store(true)
	retry := decode[orchestrator.Operation](t, l.api("POST", "/api/v1/operations/"+op.ID+"/retry", map[string]bool{"failed_only": true}, 202))
	l.wait(retry, "completed")
	l.wait(l.op("stop_all"), "completed")
	l.api("PATCH", "/api/v1/dependencies/"+edge.ID, map[string]any{"relationship_type": "optional", "startup_timeout_ms": 200}, 200)
	ok.Store(false)
	l.api("POST", "/api/v1/health-checks/"+decode[orchestrator.Snapshot](t, l.api("GET", l.base+"/graph", nil, 200)).Checks[edge.Endpoint].ID+"/test", nil, 200)
	l.wait(l.op("start", a.ID), "completed_with_warnings")
	l.wait(l.op("stop_all"), "completed")
	l.api("PATCH", "/api/v1/dependencies/"+edge.ID, map[string]any{"relationship_type": "required", "startup_timeout_ms": 5000}, 200)
	for range 5 {
		op = l.op("start", a.ID)
		l.api("POST", "/api/v1/services/"+b.ID+"/stop", nil, 409)
		l.api("POST", "/api/v1/operations/"+op.ID+"/cancel", nil, 202)
		l.wait(op, "cancelled")
	}
}

func TestConcurrentClaimAndStaleShutdown(t *testing.T) {
	var ready atomic.Bool
	probing := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case probing <- struct{}{}:
		default:
		}
		if !ready.Load() {
			w.WriteHeader(503)
		}
	}))
	defer server.Close()
	l := newLab(t)
	a, b, db, external := l.node("First", 0, false), l.node("Second", 0, false), l.node("Database", 0, false), l.node("External", server.Listener.Addr().(*net.TCPAddr).Port, true)
	for _, root := range []service.Service{a, b} {
		l.edge(root, db, "required", 4000)
		l.edge(root, external, "required", 4000)
	}
	op := l.op("start", a.ID)
	select {
	case <-probing:
	case <-time.After(3 * time.Second):
		t.Fatal("no external probe")
	}
	for deadline := time.Now().Add(2 * time.Second); l.status(db.ID).PID == nil; {
		if time.Now().After(deadline) {
			t.Fatal("launch blocked by external probe")
		}
		time.Sleep(time.Millisecond * 5)
	}
	pid := *l.status(db.ID).PID
	other := l.op("start", b.ID)
	l.api("POST", l.base+"/operations", orchestrator.Request{Action: "stop_all"}, 409)
	l.api("POST", "/api/v1/operations/"+op.ID+"/cancel", map[string]bool{"stop_new": true}, 202)
	l.wait(op, "cancelled")
	if *l.status(db.ID).PID != pid {
		t.Fatal("lost shared process")
	}
	ready.Store(true)
	l.wait(other, "completed")
	req := orchestrator.Request{Action: "stop_unused", IDs: []string{b.ID}}
	p := decode[orchestrator.Plan](t, l.api("POST", l.base+"/plans", req, 200))
	req.Revision = p.Revision
	l.api("POST", "/api/v1/services/"+db.ID+"/start", nil, 200)
	l.api("POST", l.base+"/operations", req, 409)
	l.wait(l.op("stop_unused", b.ID), "completed")
	if *l.status(db.ID).PID != pid {
		t.Fatal("lost retained process")
	}
}

func TestDistinctGatesAndMonitoring(t *testing.T) {
	var healthy atomic.Bool
	var concurrent, peak atomic.Int32
	together := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		active := concurrent.Add(1)
		defer concurrent.Add(-1)
		if active == 2 && peak.CompareAndSwap(0, 2) {
			close(together)
		}
		select {
		case <-together:
		case <-r.Context().Done():
			return
		}
		if r.URL.Path == "/slow" && !healthy.Load() {
			w.WriteHeader(503)
		}
	}))
	defer srv.Close()
	l := newLab(t)
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	external := l.node("Dual", port, true)
	eps := append(external.Endpoints, service.Endpoint{Name: "Slow", Protocol: "http", Host: "127.0.0.1", Port: port, Path: "/slow"})
	updated := decode[service.Service](t, l.api("PATCH", "/api/v1/services/"+external.ID, map[string]any{"endpoints": eps}, 200))
	ep := updated.Endpoints[1]
	l.api("POST", "/api/v1/services/"+external.ID+"/health-checks", map[string]any{"endpoint_id": ep.ID, "type": "http", "failure_threshold": 1, "startup_interval_ms": 100, "interval_ms": 1000}, 201)
	a, b := l.node("A", 0, false), l.node("B", 0, false)
	l.edge(a, external, "required", 3000)
	updated.Endpoints = updated.Endpoints[1:]
	l.edge(b, updated, "required", 500)
	l.wait(l.op("start", a.ID, b.ID), "partially_failed")
	if peak.Load() != 2 || l.status(a.ID).PID == nil || l.status(b.ID).PID != nil {
		t.Fatal("unrelated gate delayed or satisfied another branch")
	}
	healthy.Store(true)
	l.wait(l.op("start", b.ID), "completed")
	pid := *l.status(b.ID).PID
	for _, want := range []string{"unhealthy", "healthy"} {
		healthy.Store(want == "healthy")
		for deadline := time.Now().Add(4 * time.Second); ; {
			h := decode[map[string]struct {
				State string `json:"state"`
			}](t, l.api("GET", l.base+"/health", nil, 200))
			if h[ep.ID].State == want {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal(h)
			}
			time.Sleep(30 * time.Millisecond)
		}
		if *l.status(b.ID).PID != pid {
			t.Fatal("monitor changed the running process")
		}
	}
}

func TestCheckedRestartAndRunningRoot(t *testing.T) {
	l := newLab(t)
	app, worker := l.node("Root", 0, false), l.node("Worker", 0, false)
	d := l.edge(app, worker, "required", 2000)
	l.api("POST", "/api/v1/services/"+app.ID+"/start", nil, 200)
	original := l.status(app.ID).Execution
	l.wait(l.op("start", app.ID), "completed")
	shared := l.status(worker.ID).Execution
	if shared == "" || l.status(app.ID).Execution != original {
		t.Fatal("running root was replaced or dependency missing")
	}
	l.wait(l.op("restart", app.ID), "completed")
	if l.status(app.ID).Execution == original || l.status(worker.ID).Execution != shared {
		t.Fatal("wrong service replaced")
	}
	l.api("DELETE", "/api/v1/dependencies/"+d.ID, nil, 204)
	if l.status(worker.ID).Execution != shared || l.status(worker.ID).PID == nil {
		t.Fatal("editing graph stopped running process")
	}
	l.wait(l.op("stop_unused", app.ID), "completed")
	if l.status(worker.ID).PID != nil {
		t.Fatal("lost captured automatic dependency")
	}
}

func TestCheckOnlyAndIndependentFailure(t *testing.T) {
	l := newLab(t)
	root, dependency, independent := l.node("Root", 0, false), l.node("Passive", 0, false), l.node("Sibling", 0, false)
	l.api("POST", "/api/v1/services/"+root.ID+"/dependencies", map[string]any{"target_service_id": dependency.ID, "auto_start": false, "startup_timeout_ms": 150}, 201)
	l.wait(l.op("start", root.ID, independent.ID), "partially_failed")
	if l.status(root.ID).PID != nil || l.status(dependency.ID).Execution != "" || l.status(independent.ID).PID == nil {
		t.Fatal("check-only edge launched a process or stopped sibling")
	}
}

func TestShutdownDuringReadiness(t *testing.T) {
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer srv.Close()
	dir := t.TempDir()
	server, closeServer := testServer(t, filepath.Join(dir, "close.db"))
	defer closeServer()
	w := decode[workspace.Workspace](t, call(t, server.Handler, "POST", endpoint, `{"name":"Shutdown"}`, 201))
	l := &lab{t, server.Handler, dir, endpoint + "/" + w.ID}
	a, b := l.node("Web", 0, false), l.node("IDE", srv.Listener.Addr().(*net.TCPAddr).Port, true)
	l.edge(a, b, "required", 30000)
	op := l.op("start", a.ID)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no readiness check")
	}
	server.Engine.Close()
	l.wait(op, "cancelled")
	if l.status(a.ID).PID != nil {
		t.Fatal("late launch after shutdown")
	}
}

func TestRunningWithEndpoint(t *testing.T) {
	l := newLab(t)
	client, target := l.node("Consumer", 0, false), l.node("Provider", 12345, false)
	ep := target.Endpoints[0].ID
	path := servicePath + client.ID + "/dependencies"
	edge := dependency.Edge{Target: target.ID, Endpoint: ep, Kind: "required", Condition: "running", Auto: true, Timeout: 3000, Enabled: true}
	l.api("PUT", path, []dependency.Edge{edge}, 200)
	graph := decode[orchestrator.Snapshot](t, l.api("GET", l.base+"/graph", nil, 200))
	if len(graph.Edges) != 1 || graph.Edges[0].Endpoint != ep || graph.Edges[0].Condition != "running" {
		t.Fatal(graph.Edges)
	}
	// A check on the endpoint can be removed without breaking a process gate.
	l.api("DELETE", "/api/v1/health-checks/"+graph.Checks[ep].ID, nil, 204)
	edge.Condition = "ready"
	l.api("PUT", path, []dependency.Edge{edge}, 422)
	// The provider runs sleep and never listens. Running must still let the consumer start.
	l.wait(l.op("start", client.ID), "completed")
	if l.status(target.ID).PID == nil || l.status(client.ID).PID == nil {
		t.Fatal("expected both processes to be running")
	}
	l.wait(l.op("stop_unused", client.ID), "completed")
}
