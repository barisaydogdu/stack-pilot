package docker_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"stackpilot/internal/docker"
	"stackpilot/internal/docker/dockertest"
	"stackpilot/internal/events"
	"stackpilot/internal/logstream"
)

type store struct {
	mu      sync.Mutex
	targets []docker.Target
	names   []string
}

func (s *store) Registrations(context.Context) ([]docker.Target, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.targets), nil
}
func (s *store) Observed(_ context.Context, _, _, name, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.names = append(s.names, name)
	return nil
}
func (s *store) set(targets ...docker.Target) { s.mu.Lock(); s.targets = targets; s.mu.Unlock() }

type rig struct {
	t      *testing.T
	engine *dockertest.Engine
	m      *docker.Manager
	store  *store
	logs   *logstream.Store
}

func newRig(t *testing.T) *rig {
	t.Helper()
	engine, err := dockertest.New(filepath.Join(t.TempDir(), "d.sock"))
	if err != nil {
		t.Fatal(err)
	}
	logs := logstream.New(events.New(), logstream.Defaults)
	r := &rig{t, engine, docker.New(logs, []string{engine.Socket}), &store{}, logs}
	r.m.Start(r.store)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.m.Close(ctx); err != nil {
			t.Error(err)
		}
		engine.Close()
	})
	return r
}

func (r *rig) register(targets ...docker.Target) {
	r.t.Helper()
	r.store.set(targets...)
	for _, t := range targets {
		if err := r.m.Sync(r.t.Context(), t); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *rig) target(id string) docker.Target {
	return docker.Target{Service: "s", Workspace: "w", Name: "Database", Engine: r.engine.ID, Container: id, Enabled: true, Managed: true, Logs: true}
}

func (r *rig) do(t docker.Target, action string) (string, error) {
	return r.m.Do(r.t.Context(), t, action, "", func(context.Context) (docker.Target, error) { return t, nil })
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out: " + what)
}

func TestAvailability(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "file")
	if err := os.WriteFile(plain, nil, 0600); err != nil {
		t.Fatal(err)
	}
	hung := filepath.Join(dir, "hung.sock")
	l, err := net.Listen("unix", hung) // accepts but never answers
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	stopped := filepath.Join(dir, "stopped.sock")
	old, err := net.ListenUnix("unix", &net.UnixAddr{Name: stopped})
	if err != nil {
		t.Fatal(err)
	}
	old.SetUnlinkOnClose(false)
	old.Close()
	closed := filepath.Join(dir, "closed")
	if err := os.Mkdir(closed, 0700); err != nil {
		t.Fatal(err)
	}
	denied := filepath.Join(closed, "d.sock")
	d, err := net.Listen("unix", denied)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err = os.Chmod(denied, 0); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		filepath.Join(dir, "none"): "unavailable", "relative.sock": "configuration_error",
		plain: "daemon_unreachable configuration_error", stopped: "daemon_unreachable", hung: "daemon_unreachable", denied: "permission_denied",
	} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			t.Parallel()
			if path == denied && os.Getuid() == 0 {
				t.Skip("root ignores socket permissions")
			}
			m := docker.New(logstream.New(events.New(), logstream.Defaults), []string{path})
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if _, err := m.List(ctx); err == nil {
				t.Fatal("listed containers without an engine")
			}
			if a := m.Availability(); !strings.Contains(want, a.State) || a.Message == "" || strings.Contains(a.Message, path) && path != "relative.sock" {
				t.Fatalf("want %s got %+v", want, a)
			}
		})
	}
}

func TestSocketsIgnoreRemoteHosts(t *testing.T) {
	t.Setenv("DOCKER_HOST", "tcp://192.0.2.1:2375")
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1")
	if got := docker.Sockets("", "/home/user"); got[0] != "/var/run/docker.sock" || !slices.Contains(got, "/run/user/1/docker.sock") {
		t.Fatal(got)
	}
	if got := docker.Sockets("unix:///custom.sock", "/home/user"); len(got) != 1 || got[0] != "/custom.sock" {
		t.Fatal(got)
	}
}

func TestDiscoveryIsSafeAndReadOnly(t *testing.T) {
	r := newRig(t)
	r.engine.Add(dockertest.Container{ID: dockertest.ID(1), Name: "orders-db", Image: "registry.test/base/postgres:17", State: "running", Health: "healthy", Env: []string{"POSTGRES_PASSWORD=env-secret"},
		Bindings: []dockertest.Binding{{Container: "5432/tcp", IP: "127.0.0.1", Port: 15432}}, Exposed: []string{"9999/tcp"}, Project: "shop", Service: "db"})
	r.engine.Add(dockertest.Container{ID: dockertest.ID(2), Name: "broker", Image: "rabbitmq:4", State: "exited",
		Bindings: []dockertest.Binding{{Container: "5672/tcp", Port: 5672}, {Container: "5672/tcp", IP: "::", Port: 5672}, {Container: "15672/tcp"}}})
	r.engine.Add(dockertest.Container{ID: dockertest.ID(3), Name: "internal", Image: "private/thing", State: "paused", Exposed: []string{"53/udp"}})
	r.engine.Add(dockertest.Container{ID: dockertest.ID(4), Name: "six", Image: "app", State: "running", Bindings: []dockertest.Binding{{Container: "8080/tcp", IP: "::"}, {Container: "53/udp", Port: 5353}}})
	list, err := r.m.List(t.Context())
	if err != nil || len(list) != 4 {
		t.Fatal(list, err)
	}
	raw, _ := json.Marshal(list)
	for _, secret := range []string{"env-secret", "POSTGRES_PASSWORD", "label-secret", "private.token"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("leaked " + secret)
		}
	}
	by := map[string]docker.Info{}
	for _, c := range list {
		by[c.Name] = c
	}
	db := by["orders-db"]
	if db.State != "running" || db.Health != "healthy" || db.Project != "shop" || db.Suggestion.Category != "database" || len(db.Suggestion.Endpoints) != 1 || len(db.Ports) != 2 || db.Ports[1].HostPort != 0 {
		t.Fatalf("%+v", db)
	}
	if e := db.Suggestion.Endpoints[0]; e.Host != "127.0.0.1" || e.Port != 15432 || e.Protocol != "postgresql" || e.Container != "5432/tcp" {
		t.Fatalf("%+v", e)
	}
	broker := by["broker"]
	if len(broker.Suggestion.Endpoints) != 1 || broker.Suggestion.Endpoints[0].Host != "127.0.0.1" || !broker.Ports[2].Dynamic || broker.ExitCode == nil {
		t.Fatalf("invented an endpoint: %+v", broker)
	}
	if c := by["internal"]; len(c.Suggestion.Endpoints) != 0 || c.Suggestion.Category != "custom" || c.State != "paused" || c.Health != "not_configured" {
		t.Fatalf("%+v", c)
	}
	if e := by["six"].Suggestion.Endpoints; len(e) != 2 || e[0].Protocol != "udp" || e[1].Host != "::1" || e[1].Port == 0 {
		t.Fatalf("%+v", e)
	}
	for _, id := range []string{"orders-db", dockertest.ID(1)[:12], strings.ToUpper(dockertest.ID(10))} {
		if _, err := r.m.Inspect(t.Context(), id); !errors.Is(err, docker.ErrInvalid) {
			t.Fatal(id, err)
		}
	}
	for _, request := range r.engine.Requests {
		if strings.HasPrefix(request, "POST") || strings.HasPrefix(request, "DELETE") {
			t.Fatal("discovery changed state: " + request)
		}
	}
}

func TestLifecycleAndOwnership(t *testing.T) {
	r := newRig(t)
	id := r.engine.Add(dockertest.Container{ID: dockertest.ID(1), Name: "db", Image: "postgres", State: "exited"})
	target := r.target(id)
	r.register(target)
	results := make(chan string, 6)
	for range 6 {
		go func() { result, _ := r.do(target, "start"); results <- result }()
	}
	counts := map[string]int{}
	for range 6 {
		counts[<-results]++
	}
	if c, _ := r.engine.Get(id); counts["started"] != 1 || counts["already_running"] != 5 || c.Starts != 1 {
		t.Fatal(counts, c.Starts)
	}
	first := r.m.Status(target)
	if first.State != "running" || first.Ownership != "stackpilot" || first.PID != nil || !first.Active() || first.Uptime == nil {
		t.Fatalf("%+v", first)
	}
	if result, err := r.do(target, "restart"); result != "restarted" || err != nil {
		t.Fatal(result, err)
	}
	if s := r.m.Status(target); s.Execution == first.Execution || s.Ownership != "stackpilot" {
		t.Fatalf("%+v", s)
	}
	expected := func(context.Context) (docker.Target, error) { return target, nil }
	if _, err := r.m.Do(t.Context(), target, "stop", first.Execution, expected); !errors.Is(err, docker.ErrChanged) {
		t.Fatal("stopped a different execution", err)
	}
	r.engine.Act(id, "restart")
	eventually(t, "external restart", func() bool { return r.m.Status(target).Ownership == "pre_existing" })
	timeout := 7
	target.StopTimeout = &timeout
	for _, want := range []string{"stopped", "already_stopped"} {
		if result, err := r.do(target, "stop"); result != want || err != nil {
			t.Fatal(result, err)
		}
	}
	if c, ok := r.engine.Get(id); !ok || c.StopTimeout != "7" {
		t.Fatal(c.StopTimeout, ok)
	}
	if s := r.m.Status(target); s.State != "stopped" || s.Container.State != "exited" || *s.Code != 143 {
		t.Fatalf("%+v", s)
	}
	target.Managed = false
	for _, action := range []string{"start", "restart"} {
		if _, err := r.do(target, action); !errors.Is(err, docker.ErrMonitor) {
			t.Fatal(action, err)
		}
	}
	r.engine.Act(id, "start")
	if result, err := r.do(target, "start"); result != "already_running" || err != nil {
		t.Fatal(result, err)
	}
	if _, err := r.do(target, "stop"); !errors.Is(err, docker.ErrMonitor) {
		t.Fatal(err)
	}
	if c, _ := r.engine.Get(id); c.State != "running" {
		t.Fatal(c.State)
	}
}

func TestUnsupportedStates(t *testing.T) {
	r := newRig(t)
	paused := r.target(r.engine.Add(dockertest.Container{ID: dockertest.ID(1), Name: "p", Image: "x", State: "paused"}))
	broken := r.target(r.engine.Add(dockertest.Container{ID: dockertest.ID(2), Name: "b", Image: "x", FailStart: "Bind for 0.0.0.0:80 failed: port is already allocated secret-path"}))
	broken.Service = "b"
	r.register(paused, broken)
	for _, action := range []string{"start", "stop", "restart"} {
		if _, err := r.do(paused, action); !errors.Is(err, docker.ErrPaused) {
			t.Fatal(action, err)
		}
	}
	if _, err := r.do(broken, "start"); !errors.Is(err, docker.ErrPort) {
		t.Fatal(err)
	}
	r.engine.Edit(broken.Container, "stop", func(c *dockertest.Container) { c.FailStart = "raw daemon secret-path" })
	if _, err := r.do(broken, "start"); err == nil || strings.Contains(err.Error(), "secret-path") {
		t.Fatal(err)
	}
	if s := r.m.Status(broken); s.Error == nil || strings.Contains(*s.Error, "secret-path") {
		t.Fatalf("%+v", s)
	}
	other := paused
	other.Engine = "replaced"
	if _, err := r.do(other, "stop"); !errors.Is(err, docker.ErrEngine) {
		t.Fatal(err)
	}
	if s := r.m.Status(other); s.State != "unavailable" {
		t.Fatal(s.State)
	}
}

func TestEventsRenameRemovalAndReplacement(t *testing.T) {
	r := newRig(t)
	id := r.engine.Add(dockertest.Container{ID: dockertest.ID(1), Name: "db", Image: "postgres", State: "running", Health: "starting"})
	target := r.target(id)
	target.LastName, target.Image = "db", "postgres"
	sub := r.logs.Hub.Subscribe(t.Context(), events.Filter{Workspace: "w"})
	defer sub.Close()
	seen := map[string]bool{}
	saw := func(kind string) func() bool {
		return func() bool {
			batch, _, _ := sub.Drain()
			for _, e := range batch {
				seen[e.Type] = true
			}
			return seen[kind]
		}
	}
	r.register(target)
	r.engine.Edit(id, "health_status: healthy", func(c *dockertest.Container) { c.Health = "unhealthy" })
	eventually(t, "health event", saw("docker.health.changed"))
	eventually(t, "native health", func() bool {
		s := r.m.Status(target)
		return s.State == "running" && s.Container.Health == "unhealthy"
	})
	r.engine.Edit(id, "rename", func(c *dockertest.Container) { c.Name = "renamed" })
	eventually(t, "rename event", saw("docker.container.renamed"))
	eventually(t, "saved name", func() bool {
		r.store.mu.Lock()
		defer r.store.mu.Unlock()
		return slices.Contains(r.store.names, "renamed")
	})
	r.engine.Act(id, "crash")
	eventually(t, "crash", func() bool { return r.m.Status(target).State == "exited" })
	r.engine.Act(id, "remove")
	eventually(t, "removal event", saw("docker.container.missing"))
	replacement := r.engine.Add(dockertest.Container{ID: dockertest.ID(2), Name: "renamed", Image: "postgres", State: "running"})
	for _, action := range []string{"start", "stop", "restart"} {
		if _, err := r.do(target, action); !errors.Is(err, docker.ErrMissing) {
			t.Fatal(action, err)
		}
	}
	if c, _ := r.engine.Get(replacement); c.Stops+c.Restarts != 0 || r.m.Status(target).State != "missing" {
		t.Fatal("controlled a replacement")
	}
}

func TestDaemonRecovery(t *testing.T) {
	r := newRig(t)
	id := r.engine.Add(dockertest.Container{ID: dockertest.ID(1), Name: "db", Image: "postgres"})
	target := r.target(id)
	r.register(target)
	if _, err := r.do(target, "start"); err != nil {
		t.Fatal(err)
	}
	messages := func() (n int) {
		for _, e := range r.logs.Snapshot(events.Filter{Workspace: "w"}).Rows {
			if strings.Contains(e.Data.(*logstream.Record).Message, "accepting") {
				n++
			}
		}
		return n
	}
	eventually(t, "first log", func() bool { return messages() == 1 })
	r.engine.Down()
	eventually(t, "unavailable", func() bool { return r.m.Status(target).State == "unavailable" })
	if _, err := r.do(target, "stop"); err == nil {
		t.Fatal("stopped without an engine")
	}
	if err := r.engine.Up(); err != nil {
		t.Fatal(err)
	}
	r.m.Reconnect()
	eventually(t, "recovery", func() bool { return r.m.Status(target).State == "running" })
	if s := r.m.Status(target); s.Ownership != "stackpilot" {
		t.Fatal("unchanged execution lost its owner", s.Ownership)
	}
	r.engine.Log(id, "stdout", "after recovery")
	eventually(t, "resumed logs", func() bool {
		rows := r.logs.Snapshot(events.Filter{Workspace: "w"}).Rows
		return len(rows) > 0 && strings.Contains(rows[len(rows)-1].Data.(*logstream.Record).Message, "after recovery")
	})
	if messages() != 1 {
		t.Fatal("history repeated after reconnect")
	}
	// Changes made while disconnected are found by reconciliation.
	r.engine.Down()
	r.engine.Act(id, "restart")
	if err := r.engine.Up(); err != nil {
		t.Fatal(err)
	}
	r.m.Reconnect()
	eventually(t, "missed restart", func() bool { return r.m.Status(target).Ownership == "pre_existing" })
}

func TestLogs(t *testing.T) {
	r := newRig(t)
	plain := r.target(r.engine.Add(dockertest.Container{ID: dockertest.ID(1), Name: "a", Image: "x", State: "running"}))
	tty := r.target(r.engine.Add(dockertest.Container{ID: dockertest.ID(2), Name: "b", Image: "x", State: "running", TTY: true}))
	none := r.target(r.engine.Add(dockertest.Container{ID: dockertest.ID(3), Name: "c", Image: "x", State: "running", NoLogs: true}))
	quiet := r.target(r.engine.Add(dockertest.Container{ID: dockertest.ID(4), Name: "d", Image: "x", State: "running"}))
	plain.Service, tty.Service, none.Service, quiet.Service = "plain", "tty", "none", "quiet"
	quiet.Logs = false
	for range 900 {
		r.engine.Log(plain.Container, "stdout", "old")
	}
	r.register(plain, tty, none, quiet)
	r.engine.Log(plain.Container, "stderr", "password=hunter2")
	r.engine.Log(plain.Container, "stdout", `{"level":"error","msg":"structured","request_id":"r1"}`)
	r.engine.Log(tty.Container, "stderr", "terminal")
	rows := func(id string) (list []*logstream.Record) {
		for _, e := range r.logs.Snapshot(events.Filter{Services: map[string]bool{id: true}}).Rows {
			if record := e.Data.(*logstream.Record); record.Stream != "system" {
				list = append(list, record)
			}
		}
		return list
	}
	last := func(id string) *logstream.Record {
		if list := rows(id); len(list) > 0 {
			return list[len(list)-1]
		}
		return &logstream.Record{}
	}
	eventually(t, "structured", func() bool {
		return slices.ContainsFunc(rows("plain"), func(r *logstream.Record) bool { return r.Request == "r1" && r.Level == "error" && r.Source != "" })
	})
	eventually(t, "stderr", func() bool {
		return slices.ContainsFunc(rows("plain"), func(r *logstream.Record) bool { return r.Stream == "stderr" && r.Message == "[redacted]" })
	})
	if n := len(rows("plain")); n > 502 {
		t.Fatal("unbounded history", n)
	}
	eventually(t, "terminal", func() bool { r := last("tty"); return r.Message == "terminal" && r.Stream == "combined" })
	eventually(t, "driver", func() bool { return strings.Contains(r.m.Status(none).Container.LogError, "logging driver") })
	if len(rows("quiet")) != 0 {
		t.Fatal("collected disabled logs")
	}
	if _, err := r.do(plain, "restart"); err != nil {
		t.Fatal(err)
	}
	r.engine.Log(plain.Container, "stdout", "second run")
	eventually(t, "new execution", func() bool {
		list := r.logs.Snapshot(events.Filter{Services: map[string]bool{"plain": true}}).Rows
		e := list[len(list)-1]
		return e.Data.(*logstream.Record).Message == "second run" && e.Execution == r.m.Status(plain).Execution
	})
	r.register(tty)
	r.engine.Log(plain.Container, "stdout", "ignored")
	eventually(t, "discarded history", func() bool { return len(rows("plain")) == 0 })
}
