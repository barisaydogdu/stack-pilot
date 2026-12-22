// Package dockertest serves a small fake Docker Engine API on a private Unix
// socket. Tests use the real SDK without a Docker daemon.
package dockertest

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Binding struct {
	Container, IP string
	Port          int // zero requests a new port at each start
}

type line struct {
	at     time.Time
	stream byte
	text   string
}

type Container struct {
	ID, Name, Image  string
	State            string
	Health           string // empty means no health check
	TTY, NoLogs      bool
	Bindings         []Binding
	Exposed          []string
	Project, Service string
	Env              []string
	// Serve opens real loopback listeners while the container runs.
	Serve bool
	// CPU is a percentage of one core. Memory excludes the reclaimable Cache.
	CPU                        float64
	Memory, Cache, MemoryLimit uint64
	// FailStart is returned by the daemon instead of starting.
	FailStart string
	// HealthyAfter turns a starting health check healthy.
	HealthyAfter time.Duration

	code              int
	started, finished time.Time
	restarts          int
	assigned          []int
	lines             []line
	listeners         []net.Listener
	Starts, Stops     int
	Restarts          int
	StopTimeout       string
}

type Engine struct {
	Socket string
	ID     string

	mu         sync.Mutex
	changed    chan struct{}
	containers map[string]*Container
	events     []map[string]any
	srv        *http.Server
	Requests   []string
	next       int
}

func ID(n int) string { return fmt.Sprintf("%012x%052x", n*0x9e3779b1, n) }

func New(socket string) (*Engine, error) {
	e := &Engine{Socket: socket, ID: "test-engine", containers: map[string]*Container{}, changed: make(chan struct{}), next: 42000}
	return e, e.Up()
}

// Up starts listening. Down simulates a stopped daemon and keeps containers.
func (e *Engine) Up() error {
	_ = os.Remove(e.Socket)
	l, err := net.Listen("unix", e.Socket)
	if err != nil {
		return err
	}
	e.srv = &http.Server{Handler: http.HandlerFunc(e.serve), ReadHeaderTimeout: time.Second}
	go func() { _ = e.srv.Serve(l) }()
	return nil
}

func (e *Engine) Down() {
	_ = e.srv.Close()
	_ = os.Remove(e.Socket)
}

func (e *Engine) Close() {
	e.Down()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, c := range e.containers {
		c.silence()
	}
}

func (c *Container) silence() {
	for _, l := range c.listeners {
		l.Close()
	}
	c.listeners = nil
}

func (e *Engine) wake() { close(e.changed); e.changed = make(chan struct{}) }

func (e *Engine) Add(c Container) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	state, health := c.State, c.Health
	c.State = "created"
	if state == "running" || state == "paused" || state == "exited" {
		_ = e.run(&c)
		if state == "exited" {
			e.halt(&c, 0)
		} else {
			c.State = state
		}
	}
	if c.HealthyAfter == 0 {
		c.Health = health
	}
	c.Starts, c.Stops = 0, 0
	e.containers[c.ID] = &c
	return c.ID
}

// Edit changes a container as another tool would and emits an event.
func (e *Engine) Edit(id, action string, fn func(*Container)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.containers[id]
	fn(c)
	e.emit(id, action)
}

// Act runs an external start, stop, restart or remove.
func (e *Engine) Act(id, action string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.containers[id]
	switch action {
	case "start":
		_ = e.run(c)
	case "stop":
		e.halt(c, 143)
		action = "die"
	case "restart":
		e.halt(c, 143)
		_ = e.run(c)
	case "crash":
		e.halt(c, 2)
		action = "die"
	case "remove":
		c.silence()
		delete(e.containers, id)
		action = "destroy"
	}
	e.emit(id, action)
}

func (e *Engine) Get(id string) (Container, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.containers[id]
	if !ok {
		return Container{}, false
	}
	return *c, true
}

func (e *Engine) Log(id, stream, text string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.log(e.containers[id], stream, text)
	e.wake()
}

func (e *Engine) log(c *Container, stream, text string) {
	kind := byte(1)
	if stream == "stderr" {
		kind = 2
	}
	c.lines = append(c.lines, line{time.Now().UTC(), kind, text})
}

func (e *Engine) emit(id, action string) {
	e.events = append(e.events, map[string]any{"Type": "container", "Action": action, "Actor": map[string]any{"ID": id}, "time": time.Now().Unix(), "timeNano": time.Now().UnixNano()})
	e.wake()
}

func (e *Engine) run(c *Container) error {
	if c.FailStart != "" {
		return errors.New(c.FailStart)
	}
	c.started, c.State, c.code = time.Now().UTC(), "running", 0
	c.Starts++
	c.assigned = nil
	for _, b := range c.Bindings {
		port := b.Port
		if c.Serve {
			l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
			if err != nil {
				c.silence()
				c.State = "exited"
				return errors.New("driver failed programming external connectivity: address already in use")
			}
			port = l.Addr().(*net.TCPAddr).Port
			c.listeners = append(c.listeners, l)
			go func() {
				_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") }))
			}()
		} else if port == 0 {
			e.next++
			port = e.next
		}
		c.assigned = append(c.assigned, port)
	}
	if c.Health != "" {
		c.Health = "starting"
		if c.HealthyAfter > 0 {
			run := c.started
			time.AfterFunc(c.HealthyAfter, func() {
				e.mu.Lock()
				defer e.mu.Unlock()
				if c.State == "running" && c.started.Equal(run) {
					c.Health = "healthy"
					e.emit(c.ID, "health_status: healthy")
				}
			})
		}
	}
	e.log(c, "stdout", c.Name+" accepting connections")
	return nil
}

func (e *Engine) halt(c *Container, code int) {
	c.silence()
	c.State, c.code, c.finished = "exited", code, time.Now().UTC()
	c.assigned = nil
}

func port(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func (c *Container) inspect() map[string]any {
	requested, live, exposed := map[string][]map[string]string{}, map[string][]map[string]string{}, map[string]any{}
	for i, b := range c.Bindings {
		requested[b.Container] = append(requested[b.Container], map[string]string{"HostIp": b.IP, "HostPort": port(b.Port)})
		exposed[b.Container] = struct{}{}
		if i < len(c.assigned) {
			ip := b.IP
			if ip == "" {
				ip = "0.0.0.0"
			}
			live[b.Container] = append(live[b.Container], map[string]string{"HostIp": ip, "HostPort": port(c.assigned[i])})
		}
	}
	for _, p := range c.Exposed {
		exposed[p] = struct{}{}
		if c.State == "running" {
			live[p] = nil
		}
	}
	stamp := func(t time.Time) string { return t.Format(time.RFC3339Nano) }
	up := c.State == "running" || c.State == "paused" || c.State == "restarting"
	state := map[string]any{"Status": c.State, "Running": up, "Paused": c.State == "paused", "Restarting": c.State == "restarting", "ExitCode": c.code, "StartedAt": stamp(c.started), "FinishedAt": stamp(c.finished)}
	config := map[string]any{"Image": c.Image, "Tty": c.TTY, "Env": c.Env, "ExposedPorts": exposed, "Labels": map[string]string{"com.docker.compose.project": c.Project, "com.docker.compose.service": c.Service, "private.token": "label-secret"}}
	if c.Health != "" {
		state["Health"] = map[string]any{"Status": c.Health}
		config["Healthcheck"] = map[string]any{"Test": []string{"CMD", "check"}}
	}
	return map[string]any{"Id": c.ID, "Name": "/" + c.Name, "Created": "2026-01-01T00:00:00Z", "RestartCount": c.restarts, "State": state, "Config": config,
		"HostConfig": map[string]any{"PortBindings": requested}, "NetworkSettings": map[string]any{"Ports": live}}
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

func fail(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"message": message})
}

func (e *Engine) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Api-Version", "1.51")
	w.Header().Set("Ostype", "linux")
	path := r.URL.Path
	if rest, ok := strings.CutPrefix(path, "/v1."); ok {
		_, path, _ = strings.Cut(rest, "/")
		path = "/" + path
	}
	e.mu.Lock()
	e.Requests = append(e.Requests, r.Method+" "+path)
	e.mu.Unlock()
	switch path {
	case "/_ping":
		w.WriteHeader(200)
		return
	case "/info":
		e.mu.Lock()
		defer e.mu.Unlock()
		running := 0
		for _, c := range e.containers {
			if c.State == "running" {
				running++
			}
		}
		reply(w, 200, map[string]any{"ID": e.ID, "Containers": len(e.containers), "ContainersRunning": running, "ServerVersion": "29.1.0"})
		return
	case "/events":
		e.stream(w, r.Context())
		return
	case "/containers/json":
		e.mu.Lock()
		defer e.mu.Unlock()
		list := []map[string]any{}
		for id, c := range e.containers {
			list = append(list, map[string]any{"Id": id, "Names": []string{"/" + c.Name}, "State": c.State})
		}
		sort.Slice(list, func(i, j int) bool { return list[i]["Id"].(string) < list[j]["Id"].(string) })
		reply(w, 200, list)
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 3 || parts[0] != "containers" {
		fail(w, 404, "page not found")
		return
	}
	id, action := parts[1], parts[2]
	e.mu.Lock()
	c := e.containers[id]
	if c == nil {
		e.mu.Unlock()
		fail(w, 404, "No such container: "+id)
		return
	}
	if action == "logs" {
		e.mu.Unlock()
		e.logs(w, r, id)
		return
	}
	defer e.mu.Unlock()
	switch r.Method + " " + action {
	case "GET json":
		reply(w, 200, c.inspect())
	case "GET stats":
		reply(w, 200, c.stats())
	case "POST start":
		if c.State == "running" {
			w.WriteHeader(304)
			return
		}
		if err := e.run(c); err != nil {
			fail(w, 500, err.Error())
			return
		}
		e.emit(id, "start")
		w.WriteHeader(204)
	case "POST stop":
		c.StopTimeout = r.URL.Query().Get("t")
		if c.State == "exited" {
			w.WriteHeader(304)
			return
		}
		c.Stops++
		e.halt(c, 143)
		e.emit(id, "die")
		w.WriteHeader(204)
	case "POST restart":
		c.Restarts++
		e.halt(c, 143)
		if err := e.run(c); err != nil {
			fail(w, 500, err.Error())
			return
		}
		e.emit(id, "restart")
		w.WriteHeader(204)
	default:
		fail(w, 404, "page not found")
	}
}

// stats answers like a daemon on cgroup v2. A stopped container reports no
// counters.
func (c *Container) stats() map[string]any {
	now := time.Now()
	if c.State != "running" {
		return map[string]any{"read": "0001-01-01T00:00:00Z", "cpu_stats": map[string]any{}, "memory_stats": map[string]any{}}
	}
	up := now.Sub(c.started)
	limit := c.MemoryLimit
	if limit == 0 {
		limit = 1 << 62
	}
	seconds := uint64(up.Milliseconds())
	return map[string]any{
		"read":         now.Format(time.RFC3339Nano),
		"cpu_stats":    map[string]any{"cpu_usage": map[string]any{"total_usage": uint64(float64(up) * c.CPU / 100)}, "online_cpus": 4},
		"memory_stats": map[string]any{"usage": c.Memory + c.Cache, "limit": limit, "stats": map[string]uint64{"inactive_file": c.Cache}},
		"networks":     map[string]any{"eth0": map[string]uint64{"rx_bytes": seconds, "tx_bytes": 2 * seconds}},
		"blkio_stats":  map[string]any{"io_service_bytes_recursive": []map[string]any{{"op": "read", "value": seconds}, {"op": "write", "value": 3 * seconds}}},
		"pids_stats":   map[string]any{"current": 3},
	}
}

func (e *Engine) stream(w http.ResponseWriter, ctx context.Context) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	flusher := w.(http.Flusher)
	flusher.Flush()
	e.mu.Lock()
	sent := len(e.events)
	for {
		batch, wait := e.events[sent:], e.changed
		sent = len(e.events)
		e.mu.Unlock()
		for _, event := range batch {
			if json.NewEncoder(w).Encode(event) != nil {
				return
			}
		}
		flusher.Flush()
		select {
		case <-ctx.Done():
			return
		case <-wait:
		}
		e.mu.Lock()
	}
}

func (e *Engine) logs(w http.ResponseWriter, r *http.Request, id string) {
	e.mu.Lock()
	c := e.containers[id]
	if c.NoLogs {
		e.mu.Unlock()
		fail(w, 501, "configured logging driver does not support reading")
		return
	}
	run := c.started
	seconds, nanos, _ := strings.Cut(r.URL.Query().Get("since"), ".")
	s, _ := strconv.ParseInt(seconds, 10, 64)
	n, _ := strconv.ParseInt(nanos, 10, 64)
	since := time.Unix(s, n)
	w.WriteHeader(200)
	flusher := w.(http.Flusher)
	sent := 0
	for sent < len(c.lines) && c.lines[sent].at.Before(since) {
		sent++
	}
	if tail, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil {
		sent = max(sent, len(c.lines)-tail)
	}
	for {
		batch, wait := c.lines[sent:], e.changed
		sent = len(c.lines)
		live := c.State == "running" && c.started.Equal(run) && r.URL.Query().Get("follow") == "1"
		e.mu.Unlock()
		for _, l := range batch {
			text := l.at.Format(time.RFC3339Nano) + " " + l.text + "\n"
			if c.TTY {
				_, _ = w.Write([]byte(strings.ReplaceAll(text, "\n", "\r\n")))
				continue
			}
			head := []byte{l.stream, 0, 0, 0, 0, 0, 0, 0}
			binary.BigEndian.PutUint32(head[4:], uint32(len(text)))
			_, _ = w.Write(append(head, text...))
		}
		flusher.Flush()
		if !live {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-wait:
		}
		e.mu.Lock()
	}
}
