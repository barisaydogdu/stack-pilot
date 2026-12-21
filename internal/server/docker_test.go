package server

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"stackpilot/internal/dependency"
	"stackpilot/internal/docker"
	"stackpilot/internal/docker/dockertest"
	"stackpilot/internal/orchestrator"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
)

type dockLab struct {
	*lab
	engine *dockertest.Engine
	path   string
	close  func()
}

func newDockLab(t *testing.T) *dockLab {
	t.Helper()
	dir := t.TempDir()
	engine, err := dockertest.New(filepath.Join(dir, "d.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(engine.Close)
	l := &dockLab{lab: &lab{t: t, dir: dir}, engine: engine, path: filepath.Join(dir, "lab.db")}
	l.open()
	t.Cleanup(func() { l.close() })
	l.base = l.workspace("Lab")
	return l
}

func (l *dockLab) open() {
	srv, end := dockerServer(l.t, l.path, l.engine.Socket)
	l.h, l.close = srv.Handler, end
}

func (l *dockLab) workspace(name string) string {
	return endpoint + "/" + decode[workspace.Workspace](l.t, l.api("POST", endpoint, map[string]string{"name": name}, 201)).ID
}

func (l *dockLab) register(base, id string, options map[string]any) service.Service {
	l.t.Helper()
	body := map[string]any{"container_id": id}
	for k, v := range options {
		body[k] = v
	}
	return decode[service.Service](l.t, l.api("POST", base+"/docker-services", body, 201))
}

func (l *dockLab) link(a, b service.Service, options map[string]any) {
	l.t.Helper()
	body := map[string]any{"target_service_id": b.ID, "auto_start": b.Docker.AutoStart, "startup_timeout_ms": 2000}
	for k, v := range options {
		body[k] = v
	}
	l.api("POST", "/api/v1/services/"+a.ID+"/dependencies", body, 201)
}

func (l *dockLab) state(id string) string { c, _ := l.engine.Get(id); return c.State }

func (l *dockLab) until(what string, ok func() bool) {
	l.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	l.t.Fatal("timed out: " + what)
}

func postgres(n int, state string) dockertest.Container {
	return dockertest.Container{ID: dockertest.ID(n), Name: "example-postgres", Image: "postgres:17", State: state, Env: []string{"POSTGRES_PASSWORD=env-secret"},
		Bindings: []dockertest.Binding{{Container: "5432/tcp", IP: "127.0.0.1"}}, Serve: true}
}

var auto = map[string]any{"management_mode": "managed", "auto_start": true, "auto_stop": true}

func TestDockerUnavailable(t *testing.T) {
	l := newLab(t)
	if got := decode[docker.Availability](t, l.api("GET", "/api/v1/docker/status", nil, 200)); got.State != "unavailable" || got.Message == "" {
		t.Fatal(got)
	}
	l.api("POST", "/api/v1/docker/reconnect", nil, 200)
	if body := l.api("GET", "/api/v1/docker/containers", nil, 503); !strings.Contains(string(body), "docker_unavailable") {
		t.Fatal(string(body))
	}
	l.api("POST", l.base+"/docker-services", map[string]any{"container_id": dockertest.ID(1)}, 503)
	n := l.node("Native", 0, false)
	l.wait(l.op("start", n.ID), "completed")
}

func TestDockerRegistration(t *testing.T) {
	l := newDockLab(t)
	id := l.engine.Add(postgres(1, "running"))
	raw := string(l.api("GET", "/api/v1/docker/containers", nil, 200)) + string(l.api("GET", "/api/v1/docker/containers/"+id, nil, 200))
	if strings.Contains(raw, "secret") || strings.Contains(raw, "POSTGRES_PASSWORD") {
		t.Fatal(raw)
	}
	l.api("GET", "/api/v1/docker/containers/example-postgres", nil, 422)
	l.api("GET", "/api/v1/docker/containers/"+dockertest.ID(9), nil, 404)
	for _, bad := range []map[string]any{
		{"container_id": id, "auto_start": true}, {"container_id": id, "management_mode": "root"}, {"container_id": id, "management_mode": "managed", "stop_timeout_seconds": 900},
		{"container_id": id, "native_health": true}, {"container_id": "example-postgres"},
	} {
		l.api("POST", l.base+"/docker-services", bad, 422)
	}
	n := l.register(l.base, id, nil)
	if n.Name != "PostgreSQL" || n.Category != "database" || n.Docker.Management != "monitor" || n.Docker.AutoStart || n.Docker.AutoStop || !n.Docker.Logs || n.Endpoints[0].Port == 0 {
		t.Fatalf("%+v %+v", n, n.Docker)
	}
	l.api("POST", l.base+"/docker-services", map[string]any{"container_id": id, "name": "Again"}, 409)
	other := l.workspace("Other")
	l.register(other, id, nil)
	list := decode[[]service.Discovered](t, l.api("GET", "/api/v1/docker/containers", nil, 200))
	if len(list) != 1 || len(list[0].Registered) != 2 {
		t.Fatal(list)
	}
	url := "/api/v1/services/" + n.ID
	for _, action := range []string{"stop", "restart"} {
		l.api("POST", url+"/"+action, nil, 403)
	}
	l.api("PATCH", url+"/docker", map[string]any{"auto_stop": true}, 422)
	l.api("PATCH", url+"/docker", map[string]any{}, 400)
	l.api("PATCH", url+"/docker", auto, 200)
	l.api("PATCH", url, map[string]any{"execution_mode": "local"}, 422)
	l.api("PATCH", url, map[string]any{"execution_mode": "docker", "executable": "docker"}, 422)
	l.api("PATCH", url, map[string]any{"name": "Main database"}, 200)
	cp := decode[workspace.Workspace](t, l.api("POST", l.base+"/duplicate", nil, 201))
	copied := decode[[]service.Service](t, l.api("GET", endpoint+"/"+cp.ID+"/services", nil, 200))
	if d := copied[0].Docker; d == nil || d.Container != id || d.Management != "monitor" || d.AutoStart || d.AutoStop {
		t.Fatalf("copied permissions: %+v", d)
	}
	l.close()
	l.open()
	saved := decode[service.Service](t, l.api("GET", url, nil, 200))
	if saved.Name != "Main database" || !saved.Docker.AutoStop || saved.Docker.Container != id {
		t.Fatalf("%+v", saved)
	}
	l.until("restored state", func() bool { return l.status(n.ID).State == "running" })
	if l.status(n.ID).Ownership != "pre_existing" {
		t.Fatal(l.status(n.ID).Ownership)
	}
	l.api("PATCH", url+"/docker", map[string]any{"management_mode": "monitor"}, 200)
	if d := decode[service.Service](t, l.api("GET", url, nil, 200)).Docker; d.AutoStart || d.AutoStop {
		t.Fatal(d)
	}
	l.api("DELETE", url, nil, 204)
	l.api("DELETE", other, nil, 204)
	l.api("DELETE", endpoint+"/"+cp.ID, nil, 204)
	if c, ok := l.engine.Get(id); !ok || c.State != "running" || c.Stops+c.Restarts != 0 {
		t.Fatal("registration changes touched the container")
	}
	for _, r := range l.engine.Requests {
		if strings.HasPrefix(r, "DELETE") || strings.HasPrefix(r, "POST") {
			t.Fatal(r)
		}
	}
}

func TestDockerMixedOrchestration(t *testing.T) {
	l := newDockLab(t)
	pg := postgres(1, "exited")
	pg.Health, pg.HealthyAfter = "starting", 150*time.Millisecond
	owned := l.engine.Add(pg)
	cache := l.engine.Add(dockertest.Container{ID: dockertest.ID(2), Name: "example-cache", Image: "valkey/valkey:8", State: "running"})
	app := l.node("API", 0, false)
	native := map[string]any{"native_health": true, "endpoints": []map[string]any{{"name": "PostgreSQL", "protocol": "postgresql", "host": "127.0.0.1", "port": 1, "container_port": "5432/tcp"}}}
	for k, v := range auto {
		native[k] = v
	}
	db, store := l.register(l.base, owned, native), l.register(l.base, cache, auto)
	l.link(app, db, nil)
	l.link(app, store, nil)
	// The database publishes a new random port, and its endpoint follows it.
	l.api("POST", "/api/v1/services/"+db.ID+"/health-checks", map[string]any{"type": "tcp", "endpoint_id": db.Endpoints[0].ID, "startup_interval_ms": 100, "interval_ms": 1000}, 201)
	op := l.wait(l.op("start", app.ID), "completed")
	if op.Steps[len(op.Steps)-1].ID != app.ID {
		t.Fatal(op.Steps)
	}
	if c, _ := l.engine.Get(owned); c.Health != "healthy" || c.Starts != 1 {
		t.Fatal(c.Health, c.Starts)
	}
	if c, _ := l.engine.Get(cache); c.Starts != 0 {
		t.Fatal("restarted a running container")
	}
	p := decode[orchestrator.Plan](t, l.api("POST", l.base+"/plans", orchestrator.Request{Action: "stop_unused", IDs: []string{app.ID}}, 200))
	if len(p.Steps) != 2 || len(p.Preserved) != 1 || p.Preserved[0].ID != store.ID || !strings.Contains(p.Preserved[0].Reason, "before") {
		t.Fatalf("%+v", p)
	}
	l.api("POST", "/api/v1/services/"+db.ID+"/stop", nil, 409) // API needs it
	l.wait(l.op("stop_all"), "completed")
	if l.state(owned) != "exited" || l.state(cache) != "running" || l.status(app.ID).PID != nil {
		t.Fatal("wrong shutdown", l.state(owned), l.state(cache))
	}
	// A manual start is never automatic, even with automatic shutdown on.
	l.api("POST", "/api/v1/services/"+db.ID+"/start", nil, 200)
	l.wait(l.op("start", app.ID), "completed")
	l.wait(l.op("stop_unused", app.ID), "completed")
	if l.state(owned) != "running" {
		t.Fatal("stopped a manually started container")
	}
	l.wait(l.op("stop", db.ID), "completed")
	// An execution replaced outside StackPilot is no longer owned.
	l.wait(l.op("start", app.ID), "completed")
	l.engine.Act(owned, "restart")
	l.until("replacement", func() bool { return l.status(db.ID).Ownership == "pre_existing" })
	l.wait(l.op("stop_all"), "completed")
	if l.state(owned) != "running" {
		t.Fatal("stopped an externally restarted container")
	}
	l.api("PATCH", "/api/v1/services/"+db.ID+"/docker", map[string]any{"auto_stop": false}, 200)
	l.wait(l.op("stop", db.ID), "completed")
	l.wait(l.op("start", app.ID), "completed")
	l.close()
	if l.state(owned) != "running" {
		t.Fatal("backend shutdown stopped a container")
	}
	l.open()
}

func TestDockerSharedAcrossWorkspaces(t *testing.T) {
	l := newDockLab(t)
	id := l.engine.Add(postgres(1, "exited"))
	first := l.base
	second := l.workspace("Second")
	a, dbA := l.node("A", 0, false), l.register(first, id, auto)
	l.link(a, dbA, nil)
	l.base = second
	b, dbB := l.node("B", 0, false), l.register(second, id, auto)
	l.link(b, dbB, nil)
	opB := l.op("start", b.ID)
	l.base = first
	opA := l.op("start", a.ID)
	l.wait(opA, "completed")
	l.wait(opB, "completed")
	if c, _ := l.engine.Get(id); c.Starts != 1 {
		t.Fatal("concurrent starts", c.Starts)
	}
	p := decode[orchestrator.Plan](t, l.api("POST", first+"/plans", orchestrator.Request{Action: "stop", IDs: []string{dbA.ID}}, 200))
	if !slices.ContainsFunc(p.Warnings, func(w string) bool { return strings.Contains(w, "Required by B in another workspace") }) {
		t.Fatalf("%+v", p.Warnings)
	}
	l.wait(l.op("stop_all"), "completed")
	if l.state(id) != "running" {
		t.Fatal("stopped a container required elsewhere")
	}
	l.base = second
	l.wait(l.op("stop_all"), "completed")
	if l.state(id) != "exited" {
		t.Fatal("last user left the container running")
	}
	// A registration without automatic shutdown protects it everywhere.
	l.api("PATCH", "/api/v1/services/"+dbA.ID+"/docker", map[string]any{"auto_stop": false}, 200)
	l.wait(l.op("start", b.ID), "completed")
	l.wait(l.op("stop_all"), "completed")
	if l.state(id) != "running" {
		t.Fatal("ignored the other workspace's policy")
	}
}

func TestDockerFailureAndCancellation(t *testing.T) {
	l := newDockLab(t)
	bad := postgres(1, "exited")
	bad.FailStart = "port is already allocated"
	id := l.engine.Add(bad)
	slow := l.engine.Add(dockertest.Container{ID: dockertest.ID(2), Name: "example-broker", Image: "rabbitmq:4", Health: "starting"})
	passive := l.engine.Add(dockertest.Container{ID: dockertest.ID(3), Name: "example-queue", Image: "nats:2"})
	app, solo := l.node("API", 0, false), l.node("Worker", 0, false)
	db := l.register(l.base, id, auto)
	l.link(app, db, nil)
	op := l.wait(l.op("start", app.ID, solo.ID), "partially_failed")
	if !slices.ContainsFunc(op.Steps, func(s orchestrator.Step) bool {
		return s.ID == app.ID && s.State == "blocked" && strings.Contains(s.Message, "host port")
	}) || l.status(solo.ID).PID == nil {
		t.Fatalf("%+v", op.Steps)
	}
	edges := decode[[]dependency.Edge](t, l.api("GET", "/api/v1/services/"+app.ID+"/dependencies", nil, 200))
	l.api("PATCH", "/api/v1/dependencies/"+edges[0].ID, map[string]any{"relationship_type": "optional"}, 200)
	l.wait(l.op("start", app.ID), "completed_with_warnings")
	l.wait(l.op("stop_all"), "completed")

	gated := map[string]any{"native_health": true}
	for k, v := range auto {
		gated[k] = v
	}
	broker := l.register(l.base, slow, gated)
	second := l.node("Consumer", 0, false)
	l.link(second, broker, map[string]any{"startup_timeout_ms": 20000})
	op = l.op("start", second.ID)
	l.until("broker started", func() bool { return l.state(slow) == "running" && l.status(broker.ID).Ownership == "stackpilot" })
	l.until("health gate", func() bool {
		op := decode[orchestrator.Operation](t, l.api("GET", "/api/v1/operations/"+op.ID, nil, 200))
		return slices.ContainsFunc(op.Steps, func(s orchestrator.Step) bool { return s.State == "checking" })
	})
	l.api("POST", "/api/v1/operations/"+op.ID+"/cancel", map[string]bool{"stop_new": true}, 202)
	l.wait(op, "cancelled")
	if l.state(slow) != "exited" || l.status(second.ID).PID != nil {
		t.Fatal("cleanup kept the container it created", l.state(slow))
	}

	queue := l.register(l.base, passive, nil)
	third := l.node("Reader", 0, false)
	l.link(third, queue, map[string]any{"startup_timeout_ms": 200})
	op = l.wait(l.op("start", third.ID), "failed")
	if c, _ := l.engine.Get(passive); c.Starts != 0 {
		t.Fatal("started a Monitor Only container")
	}
	l.engine.Act(passive, "start")
	l.until("observed start", func() bool { return l.status(queue.ID).State == "running" })
	l.wait(l.op("start", third.ID), "completed")
	l.engine.Down()
	l.until("unavailable", func() bool { return l.status(queue.ID).State == "unavailable" })
	l.wait(l.op("start", solo.ID), "completed")
	l.wait(l.op("stop_all"), "completed")
}

func TestDockerRebind(t *testing.T) {
	l := newDockLab(t)
	old := l.engine.Add(postgres(1, "running"))
	n := l.register(l.base, old, auto)
	l.engine.Act(old, "remove")
	l.until("missing", func() bool { return l.status(n.ID).State == "missing" })
	next := l.engine.Add(postgres(2, "running"))
	if l.status(n.ID).State != "missing" {
		t.Fatal("matched a replacement by name")
	}
	url := "/api/v1/services/" + n.ID
	l.api("POST", url+"/start", nil, 409)
	l.api("POST", url+"/docker/rebind", map[string]any{"container_id": next}, 422)
	got := decode[service.Service](t, l.api("POST", url+"/docker/rebind", map[string]any{"container_id": next, "confirm": true}, 200))
	if got.Docker.Container != next || got.Docker.Management != "monitor" || got.Docker.AutoStop || got.ID != n.ID {
		t.Fatalf("%+v", got.Docker)
	}
	l.api("POST", url+"/stop", nil, 403)
}

func TestDockerSocketEvents(t *testing.T) {
	l := newDockLab(t)
	id := l.engine.Add(postgres(1, "running"))
	l.register(l.base, id, nil)
	server := httptest.NewServer(l.h)
	defer server.Close()
	c := dial(t, server.URL, "localhost:9473", origin, "test", 101)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"subscribe","workspace_id":"`+strings.TrimPrefix(l.base, endpoint+"/")+`","events":["service.status.changed","docker.container.missing","docker.container.renamed"]}`)); err != nil {
		t.Fatal(err)
	}
	read := func(want string) {
		t.Helper()
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				t.Fatal(want, err)
			}
			if strings.Contains(string(raw), "env-secret") {
				t.Fatal("leaked environment")
			}
			if strings.Contains(string(raw), want) {
				return
			}
		}
	}
	read("subscribed")
	l.engine.Edit(id, "rename", func(c *dockertest.Container) { c.Name = "renamed-postgres" })
	read("docker.container.renamed")
	l.engine.Act(id, "stop")
	read(`"state":"exited"`)
	l.engine.Act(id, "remove")
	read("docker.container.missing")
}
