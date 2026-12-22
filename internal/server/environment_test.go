package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"stackpilot/internal/orchestrator"
	"stackpilot/internal/portable"
	"stackpilot/internal/process"
	"stackpilot/internal/profile"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
)

const (
	servicePath = "/api/v1/services/"
	profilePath = "/api/v1/profiles/"
)

type vars []map[string]any

func set(key, value string) map[string]any {
	kind := "plain"
	if strings.Contains(value, "${") {
		kind = "interpolated"
	}
	return map[string]any{"key": key, "type": kind, "value": value, "enabled": true}
}

func (l *lab) workspaceEnv(list ...map[string]any) {
	l.t.Helper()
	l.api("PUT", l.base+"/environment", map[string]any{"variables": list}, 200)
}

func (l *lab) serviceEnv(id string, list ...map[string]any) {
	l.t.Helper()
	l.api("PUT", servicePath+id+"/environment", map[string]any{"variables": list}, 200)
}

// recorder writes its real environment to a file.
func (l *lab) recorder(name string) service.Service {
	l.t.Helper()
	n := decode[service.Service](l.t, l.api("POST", l.base+"/services", map[string]any{"name": name, "working_directory": l.dir, "executable": "sh",
		"arguments": []string{"-c", "env > '" + name + ".tmp' && mv '" + name + ".tmp' '" + name + ".out' && exec sleep 60"}}, 201))
	l.api("POST", servicePath+n.ID+"/trust", map[string]any{"updated_at": n.UpdatedAt}, 204)
	return n
}

func (l *lab) recorded(name string) map[string]string {
	l.t.Helper()
	path := filepath.Join(l.dir, name+".out")
	for range 300 {
		if data, err := os.ReadFile(path); err == nil {
			os.Remove(path)
			result := map[string]string{}
			for line := range strings.Lines(string(data)) {
				k, v, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "=")
				result[k] = v
			}
			return result
		}
		time.Sleep(10 * time.Millisecond)
	}
	l.t.Fatalf("%s wrote no environment", name)
	return nil
}

func (l *lab) state(id string) (process.Status, string) {
	s := l.status(id)
	return s, strings.Join(s.Changes, ",")
}

func TestProcessEnvironment(t *testing.T) {
	t.Setenv("STACKPILOT_TOKEN", "own-setting")
	t.Setenv("SHOP_HOST_VALUE", "inherited")
	l := newLab(t)
	a, b := l.recorder("Order API"), l.recorder("Inventory API")
	if err := os.WriteFile(filepath.Join(l.dir, ".env"), []byte("FROM_FILE=yes\nLOG_LEVEL=trace\n"), 0600); err != nil {
		t.Fatal(err)
	}
	updated := decode[service.Service](t, l.api("PATCH", servicePath+a.ID, map[string]any{"environment_files": []string{".env"}}, 200))
	l.api("POST", servicePath+a.ID+"/trust", map[string]any{"updated_at": updated.UpdatedAt}, 204)
	l.workspaceEnv(set("APP_ENV", "development"), set("LOG_LEVEL", "info"))
	l.serviceEnv(a.ID, set("LOG_LEVEL", "debug"), set("BANNER", "${APP_ENV}/$(id)"))
	l.wait(l.op("start", a.ID, b.ID), "completed")
	first, second := l.recorded("Order API"), l.recorded("Inventory API")
	if first["LOG_LEVEL"] != "debug" || first["FROM_FILE"] != "yes" || first["BANNER"] != "development/$(id)" || first["SHOP_HOST_VALUE"] != "inherited" {
		t.Fatal(first["LOG_LEVEL"], first["FROM_FILE"], first["BANNER"])
	}
	if second["LOG_LEVEL"] != "info" || second["FROM_FILE"] != "" || second["BANNER"] != "" || second["STACKPILOT_TOKEN"] != "" || os.Getenv("APP_ENV") != "" {
		t.Fatal("environments are not isolated")
	}
	pid := *l.status(b.ID).PID

	// Only services whose resolved values differ need a restart.
	l.workspaceEnv(set("APP_ENV", "development"), set("LOG_LEVEL", "notice"))
	if s, keys := l.state(a.ID); s.RestartRequired || keys != "" {
		t.Fatal("overridden change flagged", keys)
	}
	if s, keys := l.state(b.ID); !s.RestartRequired || keys != "LOG_LEVEL" || *s.PID != pid {
		t.Fatalf("%+v", s)
	}
	l.wait(l.op("restart", b.ID), "completed")
	if got := l.recorded("Inventory API"); got["LOG_LEVEL"] != "notice" {
		t.Fatal(got["LOG_LEVEL"])
	}
	if s, _ := l.state(b.ID); s.RestartRequired {
		t.Fatal("restart did not clear the change")
	}

	// A failed resolution keeps the old process.
	pid = *l.status(b.ID).PID
	l.serviceEnv(b.ID, map[string]any{"key": "DATABASE_URL", "type": "plain", "value": nil, "required": true, "enabled": true})
	body := string(l.api("POST", servicePath+b.ID+"/restart", nil, 422))
	if !strings.Contains(body, "Inventory API could not start because DATABASE_URL is missing.") || *l.status(b.ID).PID != pid {
		t.Fatal(body)
	}
	if err := os.WriteFile(filepath.Join(l.dir, ".env"), []byte("FROM_FILE=no\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if s, keys := l.state(a.ID); keys != "FROM_FILE" || s.Configuration != "restart_required" {
		t.Fatalf("%+v", s)
	}
}

func TestMissingVariableBlocksBranch(t *testing.T) {
	l := newLab(t)
	web, order, db, other := l.node("Storefront", 0, false), l.node("Order API", 0, false), l.node("Inventory API", 0, false), l.node("Notification Worker", 0, false)
	l.edge(web, order, "required", 2000)
	l.edge(order, db, "required", 2000)
	l.serviceEnv(order.ID, map[string]any{"key": "DATABASE_URL", "type": "plain", "value": nil, "required": true, "enabled": true})
	op := l.wait(l.op("start"), "partially_failed")
	raw, _ := json.Marshal(op)
	if !strings.Contains(string(raw), "Order API could not start because DATABASE_URL is missing.") {
		t.Fatal(string(raw))
	}
	if l.status(web.ID).PID != nil || l.status(order.ID).PID != nil || l.status(order.ID).Execution != "" || l.status(other.ID).PID == nil {
		t.Fatal(op)
	}
}

func TestSecretsAreWriteOnly(t *testing.T) {
	l := newLab(t)
	a := l.recorder("Order API")
	const value = "zebra-lantern-42"
	created := l.api("POST", l.base+"/secrets", map[string]any{"name": "DB_PASSWORD", "storage": "session", "value": value}, 201)
	id := decode[struct{ ID string }](t, created).ID
	l.workspaceEnv(map[string]any{"key": "DB_PASSWORD", "type": "secret", "secret_id": id, "enabled": true}, set("DATABASE_URL", "postgres://app:${DB_PASSWORD}@localhost/shop"))
	l.api("PUT", l.base+"/environment", map[string]any{"variables": vars{set("API_TOKEN", value)}}, 422)
	l.wait(l.op("start", a.ID), "completed")
	if got := l.recorded("Order API"); got["DATABASE_URL"] != "postgres://app:"+value+"@localhost/shop" {
		t.Fatal("secret did not reach the process")
	}
	l.api("DELETE", "/api/v1/secrets/"+id, nil, 409)
	leaks := []string{string(created), string(l.api("GET", l.base+"/secrets", nil, 200)), string(l.api("GET", l.base+"/environment", nil, 200)), string(l.api("GET", l.base+"/environment/overview", nil, 200)),
		string(l.api("GET", servicePath+a.ID+"/environment/effective", nil, 200)), string(l.api("GET", l.base+"/export", nil, 200)), string(l.api("GET", l.base+"/operations", nil, 200))}
	for _, suffix := range []string{"", "-wal"} {
		data, _ := os.ReadFile(filepath.Join(l.dir, "lab.db"+suffix))
		leaks = append(leaks, string(data))
	}
	for i, body := range leaks {
		if strings.Contains(body, value) {
			t.Errorf("secret exposed by source %d", i)
		}
	}
	l.api("PATCH", "/api/v1/secrets/"+id, map[string]any{"value": "another-lantern"}, 200)
	if s, keys := l.state(a.ID); !s.RestartRequired || keys != "DATABASE_URL,DB_PASSWORD" {
		t.Fatalf("%+v", s)
	}
}

func TestEnvironmentFileImport(t *testing.T) {
	l := newLab(t)
	a := l.node("Order API", 0, false)
	content := "PORT=8080\nDB_PASSWORD=hidden-value\n"
	parsed := string(l.api("POST", l.base+"/environment/parse", map[string]any{"content": content}, 200))
	if strings.Contains(parsed, "hidden-value") || !strings.Contains(parsed, "8080") {
		t.Fatal(parsed)
	}
	l.api("POST", l.base+"/environment/import", map[string]any{"content": content, "target_service_id": a.ID, "items": vars{{"key": "PORT", "as": "plain"}, {"key": "DB_PASSWORD", "as": "plain"}}}, 422)
	l.api("POST", l.base+"/environment/import", map[string]any{"content": content, "target_service_id": a.ID, "items": vars{{"key": "PORT", "as": "plain"}, {"key": "DB_PASSWORD", "as": "secret", "storage": "session"}}}, 204)
	view := string(l.api("GET", servicePath+a.ID+"/environment/effective", nil, 200))
	if strings.Contains(view, "hidden-value") || !strings.Contains(view, `"valid":true`) {
		t.Fatal(view)
	}
	for _, path := range []string{"../outside", "/etc/passwd", "missing.env"} {
		l.api("POST", l.base+"/environment/parse", map[string]any{"service_id": a.ID, "path": path}, 422)
	}
}

func (l *lab) profile(name string, services []profile.Service, list ...map[string]any) profile.Profile {
	l.t.Helper()
	if list == nil {
		list = vars{}
	}
	return decode[profile.Profile](l.t, l.api("POST", l.base+"/profiles", map[string]any{"name": name, "services": services, "variables": list}, 201))
}

func root(id string) profile.Service { return profile.Service{ID: id, Participation: profile.Root} }

func (l *lab) preview(id, action string) orchestrator.Plan {
	l.t.Helper()
	return decode[orchestrator.Plan](l.t, l.api("POST", profilePath+id+"/preview", map[string]any{"action": action}, 200))
}

func (l *lab) act(id, action string, body any) orchestrator.Operation {
	l.t.Helper()
	return decode[orchestrator.Operation](l.t, l.api("POST", profilePath+id+"/"+action, body, 202))
}

func names(items []orchestrator.Item) string {
	list := []string{}
	for _, i := range items {
		list = append(list, i.Name)
	}
	slices.Sort(list)
	return strings.Join(list, ",")
}

func TestProfileTransition(t *testing.T) {
	l := newLab(t)
	web, order, inventory, worker := l.node("Storefront", 0, false), l.recorder("Order API"), l.node("Inventory API", 0, false), l.node("Notification Worker", 0, false)
	l.edge(web, order, "required", 2000)
	l.edge(order, inventory, "required", 2000)
	l.workspaceEnv(set("LOG_LEVEL", "info"))
	full := l.profile("Full Stack", []profile.Service{root(web.ID), root(worker.ID)})
	level := "warn"
	override := root(order.ID)
	override.Variables = append(override.Variables, decode[profile.Profile](t, []byte(`{"variables":[{"key":"LOG_LEVEL","type":"plain","value":"`+level+`","enabled":true}]}`)).Variables...)
	backend := l.profile("Backend Development", []profile.Service{override})

	l.api("PUT", l.base+"/profiles/selected", map[string]any{"profile_id": full.ID}, 204)
	for _, n := range []service.Service{web, order, inventory, worker} {
		if l.status(n.ID).PID != nil {
			t.Fatal("selection started a process")
		}
	}
	l.wait(l.act(full.ID, "start", nil), "completed")
	if got := l.recorded("Order API"); got["LOG_LEVEL"] != "info" {
		t.Fatal(got["LOG_LEVEL"])
	}
	pids := map[string]int{}
	for _, n := range []service.Service{web, order, inventory, worker} {
		pids[n.ID] = *l.status(n.ID).PID
	}
	p := l.preview(backend.ID, "apply")
	if x := p.Transition; names(x.Stop) != "Notification Worker,Storefront" || names(x.Restart) != "Order API" || names(x.Keep) != "Inventory API" || names(x.Start) != "" {
		t.Fatalf("%+v", x)
	}
	l.api("PUT", l.base+"/profiles/selected", map[string]any{"profile_id": backend.ID}, 204)
	for id, pid := range pids {
		if *l.status(id).PID != pid {
			t.Fatal("preview or selection changed a process")
		}
	}
	l.api("POST", profilePath+backend.ID+"/start", nil, 409)
	l.wait(l.act(backend.ID, "apply", map[string]any{"revision": p.Revision}), "completed")
	if got := l.recorded("Order API"); got["LOG_LEVEL"] != "warn" {
		t.Fatal(got["LOG_LEVEL"])
	}
	if l.status(web.ID).PID != nil || l.status(worker.ID).PID != nil || *l.status(inventory.ID).PID != pids[inventory.ID] || *l.status(order.ID).PID == pids[order.ID] {
		t.Fatal("unexpected transition")
	}
	l.api("POST", profilePath+backend.ID+"/apply", map[string]any{"revision": p.Revision}, 409)
	list := string(l.api("GET", l.base+"/profiles", nil, 200))
	if !strings.Contains(list, `"applied_profile_id":"`+backend.ID+`"`) || !strings.Contains(list, `"applied_state":"applied"`) || !strings.Contains(list, `"dependency_count":1`) {
		t.Fatal(list)
	}
	l.wait(l.act(backend.ID, "stop", nil), "completed")
	if l.status(order.ID).PID != nil || l.status(inventory.ID).PID != nil {
		t.Fatal("profile still running")
	}
}

func TestProfilePreservesManualServices(t *testing.T) {
	l := newLab(t)
	a, b := l.node("Order API", 0, false), l.node("Notification Worker", 0, false)
	only := l.profile("Backend", []profile.Service{root(a.ID)})
	l.api("POST", servicePath+b.ID+"/start", nil, 200)
	l.wait(l.act(only.ID, "apply", nil), "completed")
	if l.status(b.ID).PID == nil || l.status(a.ID).PID == nil {
		t.Fatal("manual service lost")
	}
	l.wait(l.act(only.ID, "apply", map[string]any{"include_manual": true}), "completed")
	if l.status(b.ID).PID != nil {
		t.Fatal("explicit choice ignored")
	}
}

func TestExcludedDependencyConflict(t *testing.T) {
	l := newLab(t)
	a, b := l.node("Order API", 0, false), l.node("Inventory API", 0, false)
	l.edge(a, b, "required", 1000)
	p := l.profile("Broken", []profile.Service{root(a.ID), {ID: b.ID, Participation: profile.Excluded}})
	plan := l.preview(p.ID, "start")
	if names(plan.Transition.Conflicts) == "" {
		t.Fatalf("%+v", plan)
	}
	l.wait(l.act(p.ID, "start", nil), "failed")
	if l.status(a.ID).PID != nil || l.status(b.ID).PID != nil {
		t.Fatal("excluded dependency bypassed")
	}
	if list := string(l.api("GET", l.base+"/profiles", nil, 200)); !strings.Contains(list, `"applied_state":"partial"`) {
		t.Fatal(list)
	}
}

func TestExportImport(t *testing.T) {
	l := newLab(t)
	for _, dir := range []string{"orders", "stock"} {
		if err := os.Mkdir(filepath.Join(l.dir, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	l.api("PATCH", l.base, map[string]any{"root_directory": l.dir}, 200)
	order, stock, db := l.node("Order API", 0, false), l.node("Inventory API", 0, false), l.node("Orders DB", 5432, true)
	l.api("PATCH", servicePath+order.ID, map[string]any{"working_directory": filepath.Join(l.dir, "orders"), "environment_files": []string{".env"}, "required_environment_files": []string{".env"}}, 200)
	l.api("PATCH", servicePath+stock.ID, map[string]any{"working_directory": filepath.Join(l.dir, "stock"), "arguments": []string{"--password", "tiger-lily-99"}}, 200)
	l.edge(order, stock, "required", 2000)
	edge := l.edge(order, db, "optional", 4000)
	id := decode[struct{ ID string }](t, l.api("POST", l.base+"/secrets", map[string]any{"name": "DB_PASSWORD", "storage": "session", "value": "zebra-lantern-42"}, 201)).ID
	l.workspaceEnv(set("LOG_LEVEL", "info"), map[string]any{"key": "DB_PASSWORD", "type": "secret", "secret_id": id, "enabled": true}, map[string]any{"key": "LITERAL", "type": "plain", "value": "${KEEP}", "enabled": true})
	l.serviceEnv(order.ID, map[string]any{"key": "REGION", "type": "plain", "value": nil, "required": true, "description": "Deployment region", "enabled": true})
	x := root(order.ID)
	x.Endpoints = []profile.Endpoint{}
	l.profile("Backend", []profile.Service{x, {ID: db.ID, Participation: profile.Available, Endpoints: []profile.Endpoint{{ID: db.Endpoints[0].ID, Host: "127.0.0.1", Port: 6000}}}}, set("LOG_LEVEL", "debug"))

	out := decode[portable.Export](t, l.api("GET", l.base+"/export", nil, 200))
	for _, hidden := range []string{"zebra-lantern-42", "tiger-lily-99", l.dir, order.ID, edge.ID, "trust", "pid"} {
		if strings.Contains(out.Content, hidden) {
			t.Fatalf("export contains %s:\n%s", hidden, out.Content)
		}
	}
	request := map[string]any{"content": out.Content, "root_directory": l.dir}
	report := decode[portable.Report](t, l.api("POST", endpoint+"/import/preview", request, 200))
	if report.Valid || len(report.Errors) != 1 || report.Errors[0].Path != "workspace.name" {
		t.Fatalf("%+v\n%s", report, out.Content)
	}
	before := string(l.api("GET", endpoint, nil, 200))
	request["name"] = "Copy"
	report = decode[portable.Report](t, l.api("POST", endpoint+"/import/preview", request, 200))
	if !report.Valid || len(report.Services) != 3 || !slices.Equal(report.Secrets, []string{"DB_PASSWORD"}) || string(l.api("GET", endpoint, nil, 200)) != before {
		t.Fatalf("%+v", report)
	}
	report = decode[portable.Report](t, l.api("POST", endpoint+"/import", request, 201))
	copied := &lab{t, l.h, l.dir, endpoint + "/" + report.Workspace}
	g := decode[orchestrator.Snapshot](t, copied.api("GET", copied.base+"/graph", nil, 200))
	if len(g.Edges) != 2 {
		t.Fatal(g)
	}
	for _, n := range decode[[]service.Service](t, copied.api("GET", copied.base+"/services", nil, 200)) {
		if n.Trusted || copied.status(n.ID).PID != nil {
			t.Fatal("import trusted or started a command")
		}
		if n.Mode == "local" {
			copied.api("POST", servicePath+n.ID+"/start", nil, 409)
		}
	}
	again := decode[portable.Export](t, copied.api("GET", copied.base+"/export", nil, 200))
	if again.Content != strings.Replace(out.Content, "name: Lab\n", "name: Copy\n", 1) {
		t.Fatalf("not stable\n%s\n%s", out.Content, again.Content)
	}
}

func TestImportRejectsUntrustedInput(t *testing.T) {
	l := newLab(t)
	head := "version: 1\nworkspace:\n  name: Shop\n"
	svc := head + "services:\n  api:\n    category: backend\n    mode: local\n    executable: sleep\n    arguments: ['60']\n"
	for name, c := range map[string]struct{ content, want string }{
		"version":    {"version: 2\nworkspace: {name: A}", "not supported"},
		"unknown":    {head + "extra: 1\n", "extra"},
		"runtime":    {svc + "    pid: 12\n", "pid"},
		"alias":      {head + "environment:\n  A: &a x\n  B: *a\n", "anchors"},
		"depth":      {head + "x: " + strings.Repeat("[", 60) + strings.Repeat("]", 60), "nested"},
		"documents":  {head + "---\nversion: 1\n", "single"},
		"size":       {strings.Repeat("#", 300<<10), "exceeds"},
		"mode":       {strings.Replace(svc, "mode: local", "mode: tunnel", 1), "tunnel"},
		"dependency": {svc + "    directory: .\n    dependencies:\n      - service: nothing\n", "Unknown service"},
		"cycle":      {head + "environment:\n  A: ${B}\n  B: ${A}\n" + strings.TrimPrefix(svc, head) + "    directory: .\n", "→"},
		"duplicate":  {head + "environment:\n  A: x\n  A: y\n", "already"},
		"plaintext":  {head + "environment:\n  API_TOKEN: abcdef-token\n", "environment"},
	} {
		raw := string(l.api("POST", endpoint+"/import/preview", map[string]any{"content": c.content, "root_directory": l.dir}, 200))
		r := decode[portable.Report](t, []byte(raw))
		if r.Valid || !strings.Contains(raw, c.want) {
			t.Errorf("%s: %s", name, raw)
		}
		l.api("POST", endpoint+"/import", map[string]any{"content": c.content, "root_directory": l.dir}, 422)
	}
	for _, dir := range []string{"/etc", "../../etc", ""} {
		r := decode[portable.Report](t, l.api("POST", endpoint+"/import/preview", map[string]any{"content": svc + "    directory: '" + dir + "'\n", "root_directory": l.dir}, 200))
		if r.Valid || len(r.Missing) != 1 || r.Services[0].Needs != "directory" {
			t.Errorf("%s: %+v", dir, r)
		}
	}
	docker := head + "services:\n  cache:\n    category: cache\n    mode: docker\n    container: {name: cache, image: 'cache:1'}\n"
	r := decode[portable.Report](t, l.api("POST", endpoint+"/import/preview", map[string]any{"content": docker}, 200))
	if r.Valid || r.Services[0].Needs != "container" {
		t.Fatalf("%+v", r)
	}
	l.api("POST", endpoint+"/import", map[string]any{"content": docker, "containers": map[string]string{"cache": "external"}}, 201)
	if list := decode[[]workspace.Workspace](t, l.api("GET", endpoint, nil, 200)); len(list) != 2 {
		t.Fatal("failed imports left data", list)
	}
}

func TestDocumentedConfiguration(t *testing.T) {
	l := newLab(t)
	raw, err := os.ReadFile("../../docs/workspace-configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	_, content, _ := strings.Cut(string(raw), "```yaml\n")
	content, _, _ = strings.Cut(content, "```")
	if err = os.Mkdir(filepath.Join(l.dir, "order-api"), 0700); err != nil {
		t.Fatal(err)
	}
	r := decode[portable.Report](t, l.api("POST", endpoint+"/import", map[string]any{"content": content, "root_directory": l.dir}, 201))
	if !r.Valid || len(r.Services) != 2 || len(r.Profiles) != 1 {
		t.Fatalf("%+v", r)
	}

	raw, err = os.ReadFile("../../docs/hybrid-development.md")
	if err != nil {
		t.Fatal(err)
	}
	_, content, _ = strings.Cut(string(raw), "```yaml\n")
	content, _, _ = strings.Cut(content, "```")
	for _, dir := range []string{"storefront", "inventory-api"} {
		if err = os.Mkdir(filepath.Join(l.dir, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	r = decode[portable.Report](t, l.api("POST", endpoint+"/import", map[string]any{"content": content, "name": "Hybrid", "root_directory": l.dir}, 201))
	if !r.Valid || len(r.Services) != 4 || len(r.Profiles) != 2 || len(r.Remote) != 2 || len(r.Missing) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestDefaultProfileIsPreselected(t *testing.T) {
	l := newLab(t)
	a := l.node("Order API", 0, false)
	p := l.profile("Backend", []profile.Service{root(a.ID)})
	selected := func() string {
		return decode[service.Settings](t, l.api("GET", l.base+"/profiles", nil, 200)).Selected
	}
	if selected() != "" {
		t.Fatal("an ordinary profile was selected")
	}
	l.api("PATCH", profilePath+p.ID, map[string]any{"is_default": true}, 200)
	if selected() != p.ID {
		t.Fatal("the default was not selected")
	}
	l.api("PUT", l.base+"/profiles/selected", map[string]any{"profile_id": ""}, 204)
	l.api("PATCH", profilePath+p.ID, map[string]any{"description": "Services only"}, 200)
	if selected() != "" {
		t.Fatal("an edit replaced the explicit choice")
	}
}

func TestProfileExportImport(t *testing.T) {
	l := newLab(t)
	a := l.node("Order API", 0, false)
	p := l.profile("Backend", []profile.Service{root(a.ID)}, set("LOG_LEVEL", "debug"))
	out := decode[portable.Export](t, l.api("GET", profilePath+p.ID+"/export", nil, 200))
	path := l.base + "/profiles/import"
	l.api("POST", path, map[string]any{"content": out.Content}, 422)
	content := regexp.MustCompile(`name: Backend`).ReplaceAllString(out.Content, "name: Copied")
	l.api("POST", path, map[string]any{"content": content, "preview": true}, 200)
	l.api("POST", path, map[string]any{"content": content}, 201)
	if list := string(l.api("GET", l.base+"/profiles", nil, 200)); strings.Count(list, `"root_count":1`) != 2 {
		t.Fatal(list)
	}
	l.api("POST", path, map[string]any{"content": strings.ReplaceAll(strings.Replace(content, "Copied", "Third", 1), "order-api", "nothing")}, 422)
	cp := decode[workspace.Workspace](t, l.api("POST", l.base+"/duplicate", nil, 201))
	if list := string(l.api("GET", endpoint+"/"+cp.ID+"/profiles", nil, 200)); strings.Count(list, `"root_count":1`) != 2 || strings.Contains(list, a.ID) {
		t.Fatal(list)
	}
}
