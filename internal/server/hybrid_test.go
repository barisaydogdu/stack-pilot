package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"stackpilot/internal/orchestrator"
	"stackpilot/internal/portable"
	"stackpilot/internal/process"
	"stackpilot/internal/profile"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
)

// fixture is a controlled stand-in for a shared environment.
type fixture struct {
	*httptest.Server
	host string
	port int
	hits atomic.Int32
	code atomic.Int32
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{}
	f.code.Store(200)
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		w.WriteHeader(int(f.code.Load()))
	}))
	t.Cleanup(f.Close)
	u, _ := url.Parse(f.URL)
	f.host = u.Hostname()
	f.port, _ = strconv.Atoi(u.Port())
	return f
}

func (l *lab) environment(name string, standard bool) service.RemoteEnvironment {
	l.t.Helper()
	return decode[service.RemoteEnvironment](l.t, l.api("POST", l.base+"/remote-environments", map[string]any{"name": name, "is_default": standard}, 201))
}

func (l *lab) remote(env, id string, f *fixture, extra map[string]any) service.RemoteEndpoint {
	l.t.Helper()
	body := map[string]any{"environment_id": env, "name": "API", "protocol": "http", "host": f.host, "port": f.port, "network_access": "loopback", "approved": true,
		"readiness": map[string]any{"type": "http", "path": "/health", "failure_threshold": 1, "startup_interval_ms": 1000, "startup_timeout_ms": 4000}}
	for k, v := range extra {
		body[k] = v
	}
	return decode[service.RemoteEndpoint](l.t, l.api("POST", servicePath+id+"/remote-endpoints", body, 201))
}

func (l *lab) hybrid(name, env string, services ...profile.Service) profile.Profile {
	l.t.Helper()
	return decode[profile.Profile](l.t, l.api("POST", l.base+"/profiles", map[string]any{"name": name, "remote_environment_id": env, "services": services}, 201))
}

func (l *lab) connection(id, profile string) orchestrator.Connection {
	l.t.Helper()
	return decode[orchestrator.Connection](l.t, l.api("GET", servicePath+id+"/connections?profile="+profile, nil, 200))
}

// shop builds Storefront → Order API → Inventory API → Orders DB, all local.
type shop struct {
	*lab
	web, order, stock, db service.Service
}

func newShop(t *testing.T) shop {
	l := newLab(t)
	s := shop{lab: l, web: l.recorder("Storefront"), order: l.node("Order API", 0, false), stock: l.node("Inventory API", 0, false), db: l.node("Orders DB", 0, false)}
	s.order = decode[service.Service](t, l.api("PATCH", servicePath+s.order.ID, map[string]any{"endpoints": []service.Endpoint{{Name: "API", Protocol: "http", Host: "127.0.0.1", Port: 18080}}}, 200))
	l.api("POST", servicePath+s.order.ID+"/trust", map[string]any{"updated_at": s.order.UpdatedAt}, 204)
	l.edge2(s.web, s.order)
	l.edge2(s.order, s.stock)
	l.edge2(s.stock, s.db)
	l.serviceEnv(s.web.ID, set("API_URL", "${services.order-api.url}"))
	return s
}

// edge2 waits only for the process.
func (l *lab) edge2(a, b service.Service) {
	l.t.Helper()
	b.Endpoints = nil
	l.edge(a, b, "required", 5000)
}

func TestHybridStartup(t *testing.T) {
	s := newShop(t)
	f := newFixture(t)
	dev := s.environment("Development", false)
	s.remote(dev.ID, s.order.ID, f, nil)
	p := s.hybrid("Hybrid", dev.ID, root(s.web.ID), profile.Service{ID: s.order.ID, Mode: "remote"})
	plan := s.preview(p.ID, "start")
	if plan.Environment != "Development" || names(plan.Transition.Start) != "Storefront" || names(plan.Transition.Remote) != "Order API" || names(plan.Skipped) != "Inventory API,Orders DB" {
		t.Fatalf("%+v %+v", plan, plan.Transition)
	}
	if !strings.Contains(plan.Skipped[0].Reason, "Order API") {
		t.Fatal(plan.Skipped)
	}
	if f.hits.Load() != 0 {
		t.Fatal("a preview contacted the remote service")
	}
	s.wait(s.act(p.ID, "start", nil), "completed")
	if got := s.recorded("Storefront")["API_URL"]; got != f.URL {
		t.Fatal(got)
	}
	for _, n := range []service.Service{s.order, s.stock, s.db} {
		if s.status(n.ID).PID != nil {
			t.Fatal("started " + n.Name)
		}
	}
	if f.hits.Load() == 0 {
		t.Fatal("no availability check")
	}
	for _, action := range []string{"start", "stop", "restart"} {
		if body := string(s.api("POST", servicePath+s.order.ID+"/"+action, nil, 409)); !strings.Contains(strings.ToLower(body), "remote") {
			t.Fatal(action, body)
		}
	}
	c := s.connection(s.order.ID, "")
	if c.Mode != "remote" || c.BaseMode != "local" || c.Endpoints[0].URL != f.URL || c.Endpoints[0].Check.Availability != "available" || len(c.Consumers) != 1 || c.Consumers[0].Keys[0] != "API_URL" {
		t.Fatalf("%+v", c)
	}

	// The full graph is still configured.
	if g := decode[orchestrator.Snapshot](t, s.api("GET", s.base+"/graph?profile=base", nil, 200)); len(g.Edges) != 3 {
		t.Fatal(g.Edges)
	}
}

func TestRemoteFailureBlocksOnlyItsBranch(t *testing.T) {
	s := newShop(t)
	worker, reports := s.node("Notification Worker", 0, false), s.node("Report API", 0, false)
	f := newFixture(t)
	f.code.Store(503)
	dev := s.environment("Development", false)
	s.remote(dev.ID, s.order.ID, f, nil)
	d := map[string]any{"target_service_id": s.order.ID, "relationship_type": "optional", "startup_condition": "running", "auto_start": true, "startup_timeout_ms": 5000, "enabled": true}
	s.api("POST", servicePath+reports.ID+"/dependencies", d, 201)
	p := s.hybrid("Hybrid", dev.ID, root(s.web.ID), root(worker.ID), root(reports.ID), profile.Service{ID: s.order.ID, Mode: "remote"})
	op := s.wait(s.act(p.ID, "start", nil), "partially_failed")
	if s.status(s.web.ID).PID != nil || s.status(s.order.ID).PID != nil || s.status(s.stock.ID).PID != nil {
		t.Fatal("a blocked branch or a local replacement started")
	}
	if s.status(worker.ID).PID == nil || s.status(reports.ID).PID == nil {
		t.Fatalf("unrelated services did not start: %+v", op)
	}
	raw, _ := json.Marshal(op)
	if !strings.Contains(string(raw), "Unavailable in Development") {
		t.Fatal(string(raw))
	}
}

func TestLocalRemoteTransitions(t *testing.T) {
	s := newShop(t)
	dev, staging := newFixture(t), newFixture(t)
	a, b := s.environment("Development", false), s.environment("Staging", false)
	s.remote(a.ID, s.order.ID, dev, nil)
	s.remote(b.ID, s.order.ID, staging, nil)
	remote := profile.Service{ID: s.order.ID, Mode: "remote"}
	full := s.hybrid("Full Local", "", root(s.web.ID))
	hybrid := s.hybrid("Hybrid", a.ID, root(s.web.ID), remote)
	other := s.hybrid("Staging Order", b.ID, root(s.web.ID), remote)

	s.wait(s.act(full.ID, "start", nil), "completed")
	if got := s.recorded("Storefront")["API_URL"]; got != "http://127.0.0.1:18080" {
		t.Fatal(got)
	}
	web, order := *s.status(s.web.ID).PID, *s.status(s.order.ID).PID

	// An unavailable target changes nothing.
	dev.code.Store(500)
	op := s.wait(s.act(hybrid.ID, "apply", nil), "failed")
	if *s.status(s.web.ID).PID != web || *s.status(s.order.ID).PID != order {
		t.Fatalf("a failed switch disturbed running services: %+v", op)
	}
	if c := decode[service.Settings](t, s.api("GET", s.base+"/profiles", nil, 200)); c.Applied != full.ID {
		t.Fatal("applied profile was not restored", c)
	}

	dev.code.Store(200)
	plan := s.preview(hybrid.ID, "apply")
	if names(plan.Transition.Restart) != "Storefront" || names(plan.Transition.Stop) != "Inventory API,Order API,Orders DB" {
		t.Fatalf("%+v", plan.Transition)
	}
	if plan.Transition.Restart[0].Keys[0] != "API_URL" {
		t.Fatal(plan.Transition.Restart)
	}
	s.wait(s.act(hybrid.ID, "apply", map[string]any{"revision": plan.Revision}), "completed")
	if got := s.recorded("Storefront")["API_URL"]; got != dev.URL {
		t.Fatal(got)
	}
	if s.status(s.order.ID).PID != nil || s.status(s.db.ID).PID != nil {
		t.Fatal("the local branch is still running")
	}

	plan = s.preview(other.ID, "apply")
	if x := plan.Transition; x.FromEnvironment != "Development" || x.ToEnvironment != "Staging" || names(x.Restart) != "Storefront" {
		t.Fatalf("%+v", x)
	}
	s.wait(s.act(other.ID, "apply", nil), "completed")
	if got := s.recorded("Storefront")["API_URL"]; got != staging.URL {
		t.Fatal(got)
	}

	s.wait(s.act(full.ID, "apply", nil), "completed")
	if got := s.recorded("Storefront")["API_URL"]; got != "http://127.0.0.1:18080" {
		t.Fatal(got)
	}
	if s.status(s.order.ID).PID == nil || s.status(s.db.ID).PID == nil {
		t.Fatal("local dependencies were not restored")
	}
}

func TestResolutionNeverFallsBack(t *testing.T) {
	s := newShop(t)
	f := newFixture(t)
	dev, empty := s.environment("Development", true), s.environment("Staging", false)
	ep := s.remote(dev.ID, s.order.ID, f, map[string]any{"approved": false})
	remote := profile.Service{ID: s.order.ID, Mode: "remote"}
	problem := func(id string) string {
		t.Helper()
		c := s.connection(s.web.ID, id)
		if len(c.Mappings) != 1 {
			t.Fatalf("%+v", c)
		}
		if c.Mappings[0].Value != nil {
			return "value " + *c.Mappings[0].Value
		}
		return c.Mappings[0].Problem
	}
	none, missing, unapproved := s.hybrid("None", "", root(s.web.ID), remote), s.hybrid("Missing", empty.ID, root(s.web.ID), remote), s.hybrid("Unapproved", dev.ID, root(s.web.ID), remote)
	for id, want := range map[string]string{
		none.ID:       "no remote environment has been selected",
		missing.ID:    "The Staging environment does not define an endpoint for Order API",
		unapproved.ID: "approve",
		"base":        "value http://127.0.0.1:18080",
	} {
		if got := problem(id); !strings.Contains(got, want) {
			t.Errorf("want %q, got %q", want, got)
		}
	}
	for _, id := range []string{none.ID, missing.ID, unapproved.ID} {
		s.wait(s.act(id, "start", nil), "failed")
		if s.status(s.web.ID).PID != nil || s.status(s.order.ID).PID != nil {
			t.Fatal("fell back to another mode")
		}
	}
	if f.hits.Load() != 0 {
		t.Fatal("an unapproved endpoint was contacted")
	}
	s.api("POST", "/api/v1/remote-endpoints/"+ep.ID+"/test", nil, 409)
	const one = "/api/v1/remote-endpoints/"
	if e := decode[service.RemoteEndpoint](t, s.api("PATCH", one+ep.ID, map[string]any{"approved": true}, 200)); !e.Approved {
		t.Fatal(e)
	}
	s.api("POST", one+ep.ID+"/test", nil, 200)
	if f.hits.Load() != 1 {
		t.Fatal("test did not reach the endpoint")
	}
	if e := decode[service.RemoteEndpoint](t, s.api("PATCH", one+ep.ID, map[string]any{"name": "Orders"}, 200)); !e.Approved {
		t.Fatal("a rename withdrew the approval")
	}
	if e := decode[service.RemoteEndpoint](t, s.api("PATCH", one+ep.ID, map[string]any{"port": f.port + 1}, 200)); e.Approved {
		t.Fatal("an edited destination stayed approved")
	}

	// Renaming a service keeps its reference.
	s.api("PATCH", servicePath+s.order.ID, map[string]any{"name": "Ordering"}, 200)
	if got := problem("base"); got != "value http://127.0.0.1:18080" {
		t.Fatal(got)
	}
	s.serviceEnv(s.web.ID, set("API_URL", "${services.nothing.url}"))
	if got := problem("base"); !strings.Contains(got, "Unknown service nothing") {
		t.Fatal(got)
	}
}

func TestRemoteEndpointValidation(t *testing.T) {
	l := newLab(t)
	a := l.node("Order API", 0, false)
	dev := l.environment("Development", true)
	l.api("POST", l.base+"/remote-environments", map[string]any{"name": "development"}, 422)
	path := servicePath + a.ID + "/remote-endpoints"
	valid := map[string]any{"environment_id": dev.ID, "name": "API", "protocol": "https", "host": "orders.example.test"}
	for name, change := range map[string]map[string]any{
		"scheme":      {"host": "https://orders.example.test"},
		"credentials": {"host": "user:pass@orders.example.test"},
		"metadata":    {"host": "169.254.169.254", "network_access": "loopback"},
		"private":     {"host": "10.1.2.3"},
		"loopback":    {"host": "localhost", "network_access": "private"},
		"port":        {"port": 70000},
		"protocol":    {"protocol": "ssh"},
		"path":        {"base_path": "/a?token=x"},
		"traversal":   {"base_path": "/a/../b"},
		"auth":        {"auth_type": "bearer", "secret_id": "missing"},
		"readiness":   {"readiness": map[string]any{"type": "http", "interval_ms": 1000}},
		"environment": {"environment_id": "missing"},
	} {
		body := map[string]any{}
		for k, v := range valid {
			body[k] = v
		}
		for k, v := range change {
			body[k] = v
		}
		t.Run(name, func(t *testing.T) { call(t, l.h, "POST", path, encode(body), 422) })
	}
	e := decode[service.RemoteEndpoint](t, l.api("POST", path, valid, 201))
	if e.Approved || e.Port != 443 || !e.TLS || !e.Primary || e.Key != "api" {
		t.Fatalf("%+v", e)
	}
	l.api("POST", path, valid, 422)
	l.api("PATCH", "/api/v1/remote-environments/"+dev.ID, map[string]any{"ca_certificates": "-----BEGIN PRIVATE KEY-----\nAA==\n-----END PRIVATE KEY-----"}, 422)
	cp := decode[service.RemoteEnvironment](t, l.api("POST", "/api/v1/remote-environments/"+dev.ID+"/duplicate", nil, 201))
	if cp.Default || len(cp.Endpoints) != 1 || cp.Endpoints[0].ID == e.ID {
		t.Fatalf("%+v", cp)
	}
	p := l.hybrid("Hybrid", dev.ID, profile.Service{ID: a.ID, Participation: profile.Root, Mode: "remote"})
	if body := string(l.api("DELETE", "/api/v1/remote-environments/"+dev.ID, nil, 409)); !strings.Contains(body, "Hybrid") {
		t.Fatal(body)
	}
	copied := decode[workspace.Workspace](t, l.api("POST", l.base+"/duplicate", nil, 201))
	view := string(l.api("GET", endpoint+"/"+copied.ID+"/remote-environments", nil, 200))
	if strings.Contains(view, `"approved":true`) || strings.Contains(view, dev.ID) || !strings.Contains(view, "orders.example.test") {
		t.Fatal(view)
	}
	l.api("DELETE", profilePath+p.ID, nil, 204)
	l.api("DELETE", "/api/v1/remote-environments/"+dev.ID, nil, 204)
	l.api("GET", "/api/v1/remote-environments/"+dev.ID, nil, 404)
	l.api("PATCH", "/api/v1/remote-endpoints/"+e.ID, map[string]any{"name": "x"}, 404)
}

func encode(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestRemoteOnlyService(t *testing.T) {
	l := newLab(t)
	f := newFixture(t)
	dev := l.environment("Development", true)
	body := map[string]any{"name": "Auth API", "category": "backend", "execution_mode": "remote", "remote_endpoints": []map[string]any{
		{"environment_id": dev.ID, "name": "API", "protocol": "http", "host": f.host, "port": f.port, "network_access": "loopback", "approved": true, "readiness": map[string]any{"type": "http"}}}}
	n := decode[service.Service](t, l.api("POST", l.base+"/services", body, 201))
	if n.Mode != "remote" || n.Directory != "" || n.Key != "auth-api" {
		t.Fatalf("%+v", n)
	}
	a := l.node("Order API", 0, false)
	l.api("POST", servicePath+a.ID+"/dependencies", map[string]any{"target_service_id": n.ID, "relationship_type": "required", "startup_condition": "running", "startup_timeout_ms": 5000, "enabled": true}, 201)
	op := l.wait(l.op("start", a.ID), "completed")
	if op.Environment != "Development" || f.hits.Load() == 0 {
		t.Fatalf("%+v", op)
	}
	l.api("POST", l.base+"/operations", orchestrator.Request{Action: "start", IDs: []string{n.ID}}, 422)
	if s := decode[process.Status](t, l.api("GET", servicePath+n.ID+"/runtime", nil, 200)); s.PID != nil {
		t.Fatal("remote service has a process")
	}
	body["name"], body["remote_endpoints"].([]map[string]any)[0]["host"] = "Broken API", "http://x"
	if raw := string(l.api("POST", l.base+"/services", body, 422)); !strings.Contains(raw, "remote_endpoints.0.host") {
		t.Fatal(raw)
	}
	if strings.Contains(string(l.api("GET", l.base+"/services", nil, 200)), "Broken API") {
		t.Fatal("a rejected registration was stored")
	}
}

func TestClientExposedSecret(t *testing.T) {
	l := newLab(t)
	a := l.node("Storefront", 0, false)
	id := decode[struct{ ID string }](t, l.api("POST", l.base+"/secrets", map[string]any{"name": "API_KEY", "storage": "session", "value": "violet-harbor-7"}, 201)).ID
	for _, key := range []string{"VITE_KEY", "NEXT_PUBLIC_KEY", "REACT_APP_KEY", "VUE_APP_KEY"} {
		l.api("PUT", servicePath+a.ID+"/environment", map[string]any{"variables": vars{{"key": key, "type": "secret", "secret_id": id, "enabled": true}}}, 422)
	}
	l.serviceEnv(a.ID, map[string]any{"key": "SERVER_KEY", "type": "secret", "secret_id": id, "enabled": true})
}

func TestHybridExportImport(t *testing.T) {
	s := newShop(t)
	id := decode[struct{ ID string }](t, s.api("POST", s.base+"/secrets", map[string]any{"name": "CHECK_TOKEN", "storage": "session", "value": "violet-harbor-7"}, 201)).ID
	dev := s.environment("Development", true)
	s.api("POST", servicePath+s.order.ID+"/remote-endpoints", map[string]any{"environment_id": dev.ID, "name": "API", "protocol": "https", "host": "orders.internal.example.test", "base_path": "/v1", "approved": true,
		"auth_type": "bearer", "secret_id": id, "readiness": map[string]any{"type": "http", "path": "/health"}}, 201)
	s.hybrid("Hybrid", dev.ID, root(s.web.ID), profile.Service{ID: s.order.ID, Mode: "remote"})
	s.api("PATCH", s.base, map[string]any{"root_directory": s.dir}, 200)
	s.api("PATCH", servicePath+s.order.ID, map[string]any{"name": "Ordering"}, 200) // The key stays order-api.

	out := decode[portable.Export](t, s.api("GET", s.base+"/export", nil, 200))
	for _, hidden := range []string{"violet-harbor-7", "approved", id, dev.ID} {
		if strings.Contains(out.Content, hidden) {
			t.Fatalf("export contains %s\n%s", hidden, out.Content)
		}
	}
	for _, want := range []string{"remote_environment: development", "secret: CHECK_TOKEN", "order-api:", "${services.order-api.url}"} {
		if !strings.Contains(out.Content, want) {
			t.Fatalf("missing %s\n%s", want, out.Content)
		}
	}
	safe := decode[portable.Export](t, s.api("GET", s.base+"/export?remote=placeholder", nil, 200))
	if strings.Contains(safe.Content, "internal.example.test") || !strings.Contains(safe.Content, "order-api.development.placeholder.invalid") {
		t.Fatal(safe.Content)
	}
	r := decode[portable.Report](t, s.api("POST", endpoint+"/import/preview", map[string]any{"content": safe.Content, "name": "Safe", "root_directory": s.dir}, 200))
	if !r.Valid || len(r.Remote) != 1 || !r.Remote[0].Placeholder || len(r.Missing) != 1 {
		t.Fatalf("%+v", r)
	}
	r = decode[portable.Report](t, s.api("POST", endpoint+"/import", map[string]any{"content": out.Content, "name": "Copy", "root_directory": s.dir}, 201))
	cp := &lab{t, s.h, s.dir, endpoint + "/" + r.Workspace}
	view := string(cp.api("GET", cp.base+"/remote-environments", nil, 200))
	if strings.Contains(view, `"approved":true`) || !strings.Contains(view, `"not_approved"`) {
		t.Fatal(view)
	}
	again := decode[portable.Export](t, cp.api("GET", cp.base+"/export", nil, 200))
	if again.Content != strings.Replace(out.Content, "name: Lab\n", "name: Copy\n", 1) {
		t.Fatalf("not stable\n%s\n%s", out.Content, again.Content)
	}

	head := "version: 1\nworkspace: {name: Bad}\nservices:\n  api: {category: backend, mode: remote}\nremote_environments:\n  dev:\n    services:\n"
	for i, c := range []struct{ body, want string }{
		{"      other: {endpoints: [{protocol: https, host: a.example.test}]}\n", "Unknown service other"},
		{"      api: {endpoints: [{protocol: https, host: 'https://a.example.test'}]}\n", "hostname"},
		{"      api: {endpoints: [{protocol: https, host: 169.254.169.254}]}\n", "metadata"},
		{"      api: {endpoints: [{protocol: https, host: a.example.test, approved: true}]}\n", "approved"},
		{"      api: {endpoints: [{protocol: https, host: a.example.test, health: {type: http, command: x}}]}\n", "Unsupported health setting"},
		{"      api: {endpoints: [{protocol: https, host: a.example.test}]}\nprofiles:\n  p: {roots: [api], remote_environment: prod}\n", "Unknown remote environment prod"},
	} {
		raw := string(s.api("POST", endpoint+"/import/preview", map[string]any{"content": head + c.body}, 200))
		if !strings.Contains(raw, c.want) || strings.Contains(raw, `"valid":true`) {
			t.Error(fmt.Sprint(i), raw)
		}
	}
}

func TestRemoteFailureAtRuntime(t *testing.T) {
	s := newShop(t)
	f := newFixture(t)
	dev := s.environment("Development", false)
	ep := s.remote(dev.ID, s.order.ID, f, nil)
	p := s.hybrid("Hybrid", dev.ID, root(s.web.ID), profile.Service{ID: s.order.ID, Mode: "remote"})
	s.wait(s.act(p.ID, "start", nil), "completed")
	pid := *s.status(s.web.ID).PID
	for _, step := range []struct {
		code     int32
		degraded int
	}{{500, 1}, {200, 0}} {
		f.code.Store(step.code)
		s.api("POST", "/api/v1/remote-endpoints/"+ep.ID+"/test", nil, 200)
		if c := s.connection(s.web.ID, ""); len(c.Degraded) != step.degraded {
			t.Fatalf("%d: %+v", step.code, c)
		}
		if *s.status(s.web.ID).PID != pid || s.status(s.order.ID).PID != nil {
			t.Fatal("a remote failure changed local processes")
		}
	}
}

func TestRemoteCredentialStaysPrivate(t *testing.T) {
	s := newShop(t)
	const value = "violet-harbor-7"
	f := newFixture(t)
	seen := make(chan string, 64)
	f.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("X-Check-Key")
		http.Error(w, "body "+r.Header.Get("X-Check-Key"), 403)
	})
	id := decode[struct{ ID string }](t, s.api("POST", s.base+"/secrets", map[string]any{"name": "CHECK_TOKEN", "storage": "session", "value": value}, 201)).ID
	dev := s.environment("Development", true)
	ep := s.remote(dev.ID, s.order.ID, f, map[string]any{"auth_type": "header", "auth_name": "X-Check-Key", "secret_id": id})
	result := s.api("POST", "/api/v1/remote-endpoints/"+ep.ID+"/test", nil, 200)
	if got := <-seen; got != value || !strings.Contains(string(result), "authentication_required") {
		t.Fatal(string(result))
	}
	p := s.hybrid("Hybrid", dev.ID, root(s.web.ID), profile.Service{ID: s.order.ID, Mode: "remote"})
	s.wait(s.act(p.ID, "start", nil), "failed")
	for _, path := range []string{"/remote-environments", "/connections", "/operations", "/services", "/environment/overview", "/export"} {
		if strings.Contains(string(s.api("GET", s.base+path, nil, 200)), value) {
			t.Error("credential exposed by " + path)
		}
	}
	s.api("DELETE", "/api/v1/secrets/"+id, nil, 409)
}
