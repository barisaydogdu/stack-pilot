package monitoring

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"stackpilot/internal/docker"
	"stackpilot/internal/process"
	"stackpilot/internal/procfs"
)

// fakeProc records proc files, so that counters are exact.
type fakeProc struct {
	t   *testing.T
	dir string
}

func newProc(t *testing.T) fakeProc {
	f := fakeProc{t, t.TempDir()}
	f.uptime(1000)
	return f
}

func (f fakeProc) write(name, text string) {
	f.t.Helper()
	path := filepath.Join(f.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f fakeProc) uptime(seconds int) { f.write("uptime", fmt.Sprintf("%d.00 0.00\n", seconds)) }

type proc struct {
	pid, parent, session int
	cpu, start           uint64
	pages                int
	read, written        int
	noIO                 bool
	name                 string
	state                string
}

func (f fakeProc) add(p proc) {
	if p.name == "" {
		p.name = "app"
	}
	if p.state == "" {
		p.state = "S"
	}
	f.write(fmt.Sprintf("%d/stat", p.pid), fmt.Sprintf("%d (%s) %s %d %d %d 0 -1 0 0 0 0 0 %d 0 0 0 20 0 2 0 %d 1048576 %d 0\n", p.pid, p.name, p.state, p.parent, p.session, p.session, p.cpu, p.start, p.pages))
	if !p.noIO {
		f.write(fmt.Sprintf("%d/io", p.pid), fmt.Sprintf("rchar: 9\nwchar: 9\nread_bytes: %d\nwrite_bytes: %d\n", p.read, p.written))
	} else if err := os.MkdirAll(filepath.Join(f.dir, fmt.Sprint(p.pid), "io"), 0o755); err != nil { // reading fails
		f.t.Fatal(err)
	}
	f.write(fmt.Sprintf("%d/smaps_rollup", p.pid), "00-ff ---p\nRss: 8 kB\nPss: 4 kB\n")
	f.write(fmt.Sprintf("%d/fd/0", p.pid), "")
}

func (f fakeProc) remove(pid int) { _ = os.RemoveAll(filepath.Join(f.dir, fmt.Sprint(pid))) }

func near(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 0.01 {
		t.Fatalf("%s: got %v, want %v", name, show(got), want)
	}
}

func show(v *float64) any {
	if v == nil {
		return "null"
	}
	return *v
}

func TestNativeAccounting(t *testing.T) {
	f := newProc(t)
	n := &natives{fs: procfs.FS(f.dir), states: map[string]*groupState{}}
	live := []process.Live{{Service: "api", Execution: "one", PID: 100, Start: 500}}
	f.add(proc{pid: 100, parent: 1, session: 100, cpu: 40, start: 500, pages: 10, read: 4096, name: "make) run (dev"})
	f.add(proc{pid: 101, parent: 100, session: 100, cpu: 1000, start: 510, pages: 20})
	f.add(proc{pid: 900, parent: 1, session: 900, cpu: 7, start: 5, pages: 99, name: "app"}) // same name, unrelated
	f.add(proc{pid: 102, parent: 100, session: 100, start: 510, state: "Z"})
	now := time.Now()
	first := n.sample(live, 8, now)["api"]
	if first.CPU != nil || first.ReadRate != nil || !first.pending {
		t.Fatalf("a first sample has no rates: %+v", first)
	}
	if *first.Processes != 2 || *first.Children != 1 || *first.Threads != 4 || *first.Memory != 30*uint64(os.Getpagesize()) || *first.Read != 4096 || *first.Proportional != 8192 {
		t.Fatalf("%+v", first)
	}
	if first.members[0].Name != "make) run (dev" || !first.members[0].Leader || first.members[1].Parent != 100 {
		t.Fatalf("%+v", first.members)
	}

	// Two seconds later the child used four CPU seconds on several cores. A
	// new short-lived child contributes its whole lifetime.
	f.uptime(1002)
	f.add(proc{pid: 100, parent: 1, session: 100, cpu: 40, start: 500, pages: 10, read: 8192})
	f.add(proc{pid: 101, parent: 100, session: 100, cpu: 1380, start: 510, pages: 20, written: 2048})
	f.add(proc{pid: 103, parent: 101, session: 100, cpu: 20, start: 100100, pages: 1})
	now = now.Add(2 * time.Second)
	second := n.sample(live, 8, now)["api"]
	near(t, "cpu", second.CPU, 200)
	near(t, "host share", second.HostCPU, 25)
	near(t, "read rate", second.ReadRate, 2048)
	near(t, "write rate", second.WriteRate, 1024)

	// PID 101 is reused by another member with a smaller counter, and 103
	// exits. Neither produces a negative or lifetime value.
	f.uptime(1004)
	f.remove(103)
	f.add(proc{pid: 101, parent: 100, session: 100, cpu: 10, start: 100300, pages: 5, written: 512})
	now = now.Add(2 * time.Second)
	third := n.sample(live, 8, now)["api"]
	near(t, "cpu after PID reuse", third.CPU, 5)
	if *third.Processes != 2 || *third.Written != 2048+512 {
		t.Fatalf("%+v", third)
	}

	// A process that joins later but started long ago has no interval yet.
	f.add(proc{pid: 104, parent: 100, session: 104, cpu: 99999, start: 20, pages: 1, read: 1 << 30})
	now = now.Add(2 * time.Second)
	joined := n.sample(live, 8, now)["api"]
	near(t, "cpu after join", joined.CPU, 0)
	near(t, "read rate after join", joined.ReadRate, 0)
	if last := joined.members[len(joined.members)-1]; !last.Detached || last.PID != 104 {
		t.Fatalf("a descendant in its own session is marked: %+v", last)
	}

	// Without elapsed time there is no rate.
	if m := n.sample(live, 8, now)["api"]; m.CPU != nil || m.ReadRate != nil {
		t.Fatalf("%+v", m)
	}

	// Denied I/O counters are unavailable, not zero.
	f.remove(101)
	f.add(proc{pid: 101, parent: 100, session: 100, cpu: 10, start: 100300, pages: 5, noIO: true})
	now = now.Add(2 * time.Second)
	if m := n.sample(live, 8, now)["api"]; m.Read != nil || m.WriteRate != nil || m.CPU == nil {
		t.Fatalf("%+v", m)
	}

	// A restart is a new execution and begins with a first sample.
	live[0].Execution, live[0].PID, live[0].Start = "two", 200, 100500
	f.add(proc{pid: 200, parent: 1, session: 200, cpu: 90, start: 100500, pages: 1})
	now = now.Add(2 * time.Second)
	if m := n.sample(live, 8, now)["api"]; m.CPU != nil || !m.pending || *m.Processes != 1 {
		t.Fatalf("%+v", m)
	}

	// Another process now has the leader's PID.
	f.add(proc{pid: 200, parent: 1, session: 200, cpu: 90, start: 777777, pages: 1})
	if m := n.sample(live, 8, now.Add(time.Second))["api"]; m.problem == "" || m.Memory != nil {
		t.Fatalf("reused leader PID was measured: %+v", m)
	}
	if n.sample(nil, 8, now); len(n.states) != 0 {
		t.Fatal("inactive groups must be released")
	}
}

func TestMembersNeverShared(t *testing.T) {
	list := []procfs.Process{{PID: 10, Session: 10, Start: 1}, {PID: 20, Parent: 10, Session: 20, Start: 2}, {PID: 21, Parent: 20, Session: 20, Start: 3}, {PID: 11, Parent: 10, Session: 10, Start: 4}}
	got := members(list, []process.Live{{Execution: "a", PID: 10, Start: 1}, {Execution: "b", PID: 20, Start: 2}})
	if len(got["a"]) != 2 || len(got["b"]) != 2 {
		t.Fatalf("%+v", got)
	}
}

func TestHostSample(t *testing.T) {
	f := newProc(t)
	links := filepath.Join(f.dir, "class")
	if err := os.MkdirAll(filepath.Join(links, "eth0", "device"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &hostState{fs: procfs.FS(f.dir), net: links}
	write := func(user, idle, traffic int) {
		f.write("stat", fmt.Sprintf("cpu  %d 0 0 %d 0 0 0 0 0 0\ncpu0 %d 0 0 %d 0 0 0 0 0 0\ncpu1 0 0 0 5 0 0 0 0\nintr 5\n", user, idle, user, idle))
		f.write("net/dev", fmt.Sprintf("Inter-|\n face |bytes\n  eth0: %d 0 0 0 0 0 0 0 %d 0\n docker0: %d 0 0 0 0 0 0 0 5 0\n lo: 1 0 0 0 0 0 0 0 1 0\n", traffic, traffic*2, traffic))
	}
	write(100, 100, 1000)
	f.write("meminfo", "MemTotal: 1000 kB\nMemFree: 100 kB\nMemAvailable: 600 kB\nCached: 500 kB\nSwapTotal: 100 kB\nSwapFree: 75 kB\n")
	f.write("loadavg", "0.50 1.25 2.00 1/2 3\n")
	now := time.Now()
	first := h.sample(now)
	if first.CPU.Percent != nil || first.Network.ReceiveRate != nil {
		t.Fatal("the first sample has no rates")
	}
	if first.CPU.Logical != 2 || first.Memory.Used != 400<<10 || first.Memory.Percent != 40 || first.Memory.SwapPercent != 25 || first.Load[1] != 1.25 {
		t.Fatalf("%+v %+v", first.CPU, first.Memory)
	}
	write(175, 125, 5000)
	second := h.sample(now.Add(2 * time.Second))
	near(t, "host cpu", second.CPU.Percent, 75)
	near(t, "receive", second.Network.ReceiveRate, 2000)
	if second.Network.Basis != "physical" || second.Network.Received != 5000 {
		t.Fatalf("bridges and loopback must not count: %+v", second.Network)
	}
	write(1, 1, 10) // counters restarted
	third := h.sample(now.Add(4 * time.Second))
	if third.CPU.Percent != nil || third.Network.ReceiveRate != nil {
		t.Fatalf("%+v", third.CPU)
	}
	f.write("meminfo", "MemTotal: 1000 kB\n")
	if h.sample(now.Add(6*time.Second)).Memory != nil {
		t.Fatal("missing values are null")
	}
}

func TestContainerRates(t *testing.T) {
	at := time.Now()
	u := func(n uint64) *uint64 { return &n }
	before := containerSample{execution: "x", counters: docker.Counters{Read: at, CPU: u(1e9), Memory: u(50), Received: u(100), Fetched: u(0)}}
	raw := docker.Counters{Read: at.Add(2 * time.Second), CPU: u(4e9), Memory: u(100), Limit: u(400), Received: u(50), Sent: u(9), Fetched: u(4000)}
	m := derive(raw, before, true, at)
	near(t, "cpu", m.CPU, 150)
	near(t, "limit share", m.Share, 25)
	near(t, "block reads", m.ReadRate, 2000)
	if m.ReceiveRate != nil || m.SendRate != nil {
		t.Fatal("a reset or unknown counter has no rate")
	}
	if m = derive(raw, before, false, at); m.CPU != nil || !m.pending {
		t.Fatal("a restarted container has no rate")
	}
	raw.Limit = u(1 << 62)
	if m = derive(raw, before, true, at); m.Limit != nil || m.Share != nil {
		t.Fatal("an unlimited container has no limit")
	}
	if m = derive(docker.Counters{}, before, true, at); m.problem == "" {
		t.Fatal("empty statistics are unavailable")
	}
}

func TestAggregateCountsSharedOnce(t *testing.T) {
	cpu, mem, n := 50.0, uint64(100), 2
	box := ServiceUsage{Usage: Usage{CPU: &cpu, Memory: &mem, Processes: &n}, Mode: "docker", Status: "measured", Resource: "docker/e/c", Shared: true}
	a, b := box, box
	a.Service, b.Service = "a", "b"
	native := ServiceUsage{Usage: Usage{Memory: ptr(uint64(300)), Processes: &n}, Service: "c", Resource: "c", Mode: "local", Status: "pending"}
	idle := ServiceUsage{Service: "d", Resource: "d", Status: "stopped"}
	total := aggregate([]ServiceUsage{a, b, native, idle}, 4)
	if *total.CPU != 50 || *total.HostCPU != 12.5 || *total.Memory != 400 || total.Processes != 4 || total.Containers != 1 || total.Services != 3 || total.Shared != 1 || total.Unmeasured != 1 || total.TopMemory != "c" || total.TopCPU != "a" {
		t.Fatalf("%+v", total)
	}
	if empty := aggregate(nil, 4); empty.CPU != nil || empty.Memory != nil {
		t.Fatal("nothing measured is null, not zero")
	}
}

func value(c, m float64) values {
	v := missing()
	v[cpu], v[memory] = c, m
	return v
}

func TestHistory(t *testing.T) {
	h := &history{series: map[string]*series{}}
	h.configure(time.Hour, 1<<20)
	start := time.Now().Add(-2 * time.Hour).Truncate(time.Minute)
	at := start
	for i := range 3600 { // two hours at two seconds
		load := 10.0
		if i == 3000 {
			load = 900 // one spike, about 20 minutes before the end
		}
		execution := "a"
		if i >= 3500 {
			execution = "b"
		}
		h.add("service/x", execution, at, value(load, 1000))
		at = at.Add(2 * time.Second)
	}
	s := h.series["service/x"]
	if len(s.fine.items) != maxFine || len(s.old.items) != 360 {
		t.Fatalf("retention is not bounded: %d %d", len(s.fine.items), len(s.old.items))
	}
	points, breaks, _ := h.query("service/x", at, time.Hour, maxPoints)
	if len(points) > maxPoints+2 || len(points) < 170 || len(breaks) != 1 {
		t.Fatal(len(points), breaks)
	}
	peak, average := 0.0, 0.0
	for i, p := range points {
		if v := p.Values["cpu_percent"]; v[2] > peak {
			peak, average = v[2], v[0]
		}
		if i > 0 && p.Time < points[i-1].Time {
			t.Fatal("points are out of order")
		}
		if _, ok := p.Values["disk_read_rate"]; ok {
			t.Fatal("unmeasured metrics must stay absent")
		}
	}
	if peak != 900 || average >= 900 {
		t.Fatalf("the spike was lost: %v %v", peak, average)
	}
	if last := points[len(points)-1]; last.Generation != 1 {
		t.Fatal("a restart starts a new generation")
	}

	// Silence is a gap, not a line.
	at = at.Add(40 * time.Second)
	h.add("service/x", "b", at, value(1, 1))
	points, _, _ = h.query("service/x", at, time.Minute, maxPoints)
	gaps := 0
	for _, p := range points {
		if p.Gap {
			gaps++
		}
	}
	if gaps != 1 {
		t.Fatalf("expected one gap: %+v", points)
	}

	h.configure(5*time.Minute, 1<<20)
	if n := len(h.series["service/x"].old.items); n != 30 {
		t.Fatal(n)
	}
	h.add("service/y", "", at.Add(time.Second), value(1, 1))
	h.configure(5*time.Minute, 1000)
	if len(h.series) != 1 || h.series["service/y"] == nil {
		t.Fatal("the budget evicts the least recently updated series")
	}
	h.prune(at.Add(time.Hour))
	if len(h.series) != 0 {
		t.Fatal("expired series remain")
	}
}

func TestGrowthIgnoresSawtooth(t *testing.T) {
	h := &history{series: map[string]*series{}}
	h.configure(time.Hour, 1<<20)
	now := time.Now()
	for i := range 300 {
		at := now.Add(time.Duration(i) * 2 * time.Second)
		saw := float64(i%20) * 100
		h.add("flat", "", at, value(0, 1000+saw))
		h.add("leak", "", at, value(0, 1000+saw+float64(i)*10))
	}
	end := now.Add(600 * time.Second)
	if g, ok := h.growth("flat", end, 590*time.Second); !ok || math.Abs(g) > 1 {
		t.Fatal(g, ok)
	}
	if g, ok := h.growth("leak", end, 590*time.Second); !ok || g < 2000 {
		t.Fatal(g, ok)
	}
	if _, ok := h.growth("leak", end, 20*time.Minute); ok {
		t.Fatal("a short history proves nothing")
	}
}

func TestThresholds(t *testing.T) {
	s := Defaults()
	s.Cooldown = 100
	s.Rules["service_cpu"] = Rule{true, 100, 200, 50, 30}
	a := alerts{map[string]*watch{}}
	now := time.Now()
	step := func(seconds int, v *float64, execution string) []change {
		now = now.Add(time.Duration(seconds) * time.Second)
		return a.evaluate(now, s, []observation{{rule: "service_cpu", subject: "x", name: "API", execution: execution, value: v}})
	}
	quiet := func(what string, c []change) {
		t.Helper()
		if len(c) != 0 {
			t.Fatalf("%s: %+v", what, c)
		}
	}
	quiet("start", step(0, ptr(150.0), "a"))
	quiet("short", step(20, ptr(150.0), "a"))
	quiet("interrupted", step(5, ptr(80.0), "a"))
	quiet("again", step(5, ptr(150.0), "a"))
	quiet("unavailable resets the wait", step(20, nil, "a"))
	quiet("again", step(5, ptr(150.0), "a"))
	if c := step(30, ptr(150.0), "a"); len(c) != 1 || c[0].warning.Level != "warning" || c[0].resolved != "" {
		t.Fatalf("%+v", c)
	}
	quiet("no repetition", step(60, ptr(150.0), "a"))
	quiet("critical needs time", step(1, ptr(250.0), "a"))
	if c := step(30, ptr(250.0), "a"); len(c) != 1 || c[0].warning.Level != "critical" {
		t.Fatalf("%+v", c)
	}
	quiet("between limits", step(60, ptr(80.0), "a"))
	quiet("missing data is no recovery", step(60, nil, "a"))
	quiet("recovering", step(1, ptr(10.0), "a"))
	if c := step(30, ptr(10.0), "a"); len(c) != 1 || c[0].resolved != "recovered" || len(a.list()) != 0 {
		t.Fatalf("%+v", c)
	}
	quiet("new problem", step(1, ptr(150.0), "a"))
	now = now.Add(-120 * time.Second) // still inside the cooldown
	a.watches["service_cpu:x"].pending = now.Add(-time.Minute)
	a.watches["service_cpu:x"].notified = now.Add(-time.Second)
	quiet("cooldown", step(1, ptr(150.0), "a"))
	if len(a.list()) != 1 {
		t.Fatal("a silent warning is still listed")
	}
	quiet("a silent warning ends silently", step(1, ptr(150.0), "b"))
	if len(a.list()) != 0 {
		t.Fatal("another execution starts clean")
	}
	low := a.evaluate(now, Settings{Rules: map[string]Rule{"disk_available": {true, 10, 5, 12, 0}}}, []observation{{rule: "disk_available", subject: "/", name: "/", value: ptr(4.0)}})
	if len(low) != 1 || low[0].warning.Level != "critical" {
		t.Fatalf("%+v", low)
	}
}

func TestSettingsValidation(t *testing.T) {
	if err := Defaults().validate(); err != nil {
		t.Fatal(err)
	}
	s := Defaults()
	s.Native = 0
	s.Rules["service_cpu"] = Rule{Warning: 10, Critical: 5}
	s.Rules["other"] = Rule{}
	if err, ok := s.validate().(Fields); !ok || len(err) != 3 {
		t.Fatal(err)
	}
}

func BenchmarkScan(b *testing.B) {
	for b.Loop() {
		if _, err := procfs.Host.Scan(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHistoryAdd(b *testing.B) {
	h := &history{series: map[string]*series{}}
	h.configure(time.Hour, 16<<20)
	now := time.Now()
	for i := 0; b.Loop(); i++ {
		h.add("service/x", "a", now.Add(time.Duration(i)*2*time.Second), value(1, 1))
	}
}

func BenchmarkHistoryQueryHour(b *testing.B) {
	h := &history{series: map[string]*series{}}
	h.configure(time.Hour, 16<<20)
	now := time.Now()
	for i := range 1800 {
		h.add("service/x", "a", now.Add(time.Duration(i)*2*time.Second), value(1, 1))
	}
	for b.Loop() {
		h.query("service/x", now.Add(time.Hour), time.Hour, maxPoints)
	}
}
