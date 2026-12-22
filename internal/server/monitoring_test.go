package server

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"stackpilot/internal/docker/dockertest"
	"stackpilot/internal/monitoring"
	"stackpilot/internal/orchestrator"
	"stackpilot/internal/ports"
	"stackpilot/internal/service"
)

func (l *lab) until(what string, ok func() bool) {
	l.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	l.t.Fatal("timed out: " + what)
}

func (l *lab) usage(id string) monitoring.ServiceUsage {
	l.t.Helper()
	return decode[monitoring.ServiceUsage](l.t, l.api("GET", servicePath+id+"/metrics", nil, 200))
}

func (l *lab) shell(name, script string) service.Service {
	l.t.Helper()
	n := decode[service.Service](l.t, l.api("POST", l.base+"/services", map[string]any{"name": name, "working_directory": l.dir, "executable": "sh", "arguments": []string{"-c", script}}, 201))
	l.api("POST", servicePath+n.ID+"/trust", map[string]any{"updated_at": n.UpdatedAt}, 204)
	return n
}

func TestNativeMonitoring(t *testing.T) {
	l := newLab(t)
	l.api("PATCH", "/api/v1/monitoring/settings", map[string]any{"native_interval_seconds": 1}, 200)
	busy := l.shell("Background Worker", "(while :; do :; done) & sleep 60 & wait")
	external := l.node("Storefront", freePort(t), true)
	if u := l.usage(busy.ID); u.Status != "stopped" || u.CPU != nil || u.Memory != nil {
		t.Fatalf("%+v", u)
	}
	l.api("POST", servicePath+busy.ID+"/start", nil, 200)
	l.until("measured process tree", func() bool {
		u := l.usage(busy.ID)
		return u.Status == "measured" && u.CPU != nil && *u.CPU > 5 && *u.Processes == 3
	})
	tree := string(l.api("GET", servicePath+busy.ID+"/processes", nil, 200))
	if strings.Contains(tree, "while :") {
		t.Fatal("process arguments are visible: " + tree)
	}
	if u := l.usage(external.ID); u.Status != "unavailable" && u.Status != "unsupported" || u.CPU != nil {
		t.Fatalf("an external process was adopted: %+v", u)
	}
	l.until("history", func() bool {
		return strings.Contains(string(l.api("GET", servicePath+busy.ID+"/metrics/history?range=1m", nil, 200)), `"cpu`)
	})
	l.api("POST", servicePath+busy.ID+"/stop", nil, 200)
	l.until("stopped", func() bool { return l.usage(busy.ID).Status == "stopped" })
	l.api("GET", servicePath+busy.ID+"/metrics/history?range=2y", nil, 422)
	l.api("PATCH", "/api/v1/monitoring/settings", map[string]any{"native_interval_seconds": 0}, 422)
	l.api("GET", servicePath+"unknown/metrics", nil, 404)
}

func TestContainerMonitoring(t *testing.T) {
	l := newDockLab(t)
	l.api("PATCH", "/api/v1/monitoring/settings", map[string]any{"docker_interval_seconds": 2}, 200)
	c := postgres(1, "running")
	c.CPU, c.Memory, c.Cache, c.MemoryLimit = 50, 300<<20, 100<<20, 1<<30
	l.engine.Add(c)
	db := l.register(l.base, dockertest.ID(1), nil)
	l.until("container sample", func() bool { u := l.usage(db.ID); return u.Status == "measured" && u.CPU != nil })
	if u := l.usage(db.ID); *u.Memory != 300<<20 || *u.CPU < 40 || *u.CPU > 60 || u.Threads != nil {
		t.Fatalf("%+v", u)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func TestPortConflict(t *testing.T) {
	l := newLab(t)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	port := occupied.Addr().(*net.TCPAddr).Port
	api := decode[service.Service](t, l.api("POST", l.base+"/services", map[string]any{"name": "Order API", "working_directory": l.dir, "executable": "sleep", "arguments": []string{"60"},
		"endpoints": []service.Endpoint{{Name: "API", Protocol: "http", Host: "127.0.0.1", Port: port}}}, 201))
	l.api("POST", servicePath+api.ID+"/trust", map[string]any{"updated_at": api.UpdatedAt}, 204)
	web := l.shell("Storefront", "exec sleep 60")
	l.api("POST", servicePath+web.ID+"/dependencies", map[string]any{"target_service_id": api.ID, "auto_start": true, "startup_timeout_ms": 1000}, 201)

	report := func(path string) ports.Report {
		return decode[ports.Report](t, l.api("GET", path, nil, 200))
	}
	l.api("POST", "/api/v1/ports/refresh", nil, 200)
	conflicts := string(l.api("GET", l.base+"/ports/conflicts", nil, 200))
	if !strings.Contains(conflicts, fmt.Sprint(port)) || !strings.Contains(conflicts, api.ID) {
		t.Fatal(conflicts)
	}
	plan := decode[orchestrator.Plan](t, l.api("POST", l.base+"/plans", map[string]any{"action": "start", "service_ids": []string{web.ID}}, 200))
	warned := false
	for _, step := range plan.Steps {
		warned = warned || step.ID == api.ID && len(step.Ports) == 1
	}
	if !warned {
		t.Fatalf("%+v", plan.Steps)
	}

	suggest := decode[struct {
		Alternatives []int `json:"alternatives"`
	}](t, l.api("POST", servicePath+api.ID+"/ports/suggest", map[string]any{"endpoint_id": api.Endpoints[0].ID}, 200))
	if len(suggest.Alternatives) == 0 {
		t.Fatal("no suggestion")
	}
	l.api("POST", servicePath+api.ID+"/ports/apply", map[string]any{"endpoint_id": api.Endpoints[0].ID, "port": port}, 422)
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	l.api("POST", servicePath+api.ID+"/ports/apply", map[string]any{"endpoint_id": api.Endpoints[0].ID, "port": taken.Addr().(*net.TCPAddr).Port}, 409)
	l.api("POST", servicePath+api.ID+"/ports/apply", map[string]any{"endpoint_id": api.Endpoints[0].ID, "port": suggest.Alternatives[0]}, 200)
	if r := report(servicePath + api.ID + "/ports"); len(r.Conflicts) != 0 || len(r.Endpoints) != 1 || r.Endpoints[0].Port != suggest.Alternatives[0] {
		t.Fatalf("%+v", r)
	}
	if conn, err := net.Dial("tcp", occupied.Addr().String()); err != nil {
		t.Fatal("the unrelated listener was touched")
	} else {
		conn.Close()
	}
}
