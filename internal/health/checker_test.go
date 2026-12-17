package health

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	rpc "google.golang.org/grpc/health/grpc_health_v1"

	"stackpilot/internal/events"
	"stackpilot/internal/service"
)

func fixture(addr net.Addr, kind string) Target {
	c := Defaults()
	c.Type = kind
	c.Timeout = 600
	a := addr.(*net.TCPAddr)
	return Target{Check: Check{Config: c}, Address: service.Endpoint{Host: a.IP.String(), Port: a.Port}}
}

func TestHTTPAndSocket(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bad":
			http.Error(w, "private response", 503)
		case "/redirect":
			http.Redirect(w, r, "/", 302)
		case "/timeout":
			<-r.Context().Done()
		case "/ws":
			conn, err := websocket.Accept(w, r, nil)
			if err == nil {
				defer conn.CloseNow()
				conn.Read(r.Context())
			}
		}
	}))
	defer srv.Close()
	for _, tc := range []struct{ kind, path, want string }{{"http", "/", "healthy"}, {"http", "/bad", "unhealthy"}, {"http", "/redirect", "unhealthy"}, {"http", "/timeout", "unhealthy"}, {"websocket", "/ws", "healthy"}, {"websocket", "/bad", "unhealthy"}, {"tcp", "", "healthy"}} {
		target := fixture(srv.Listener.Addr(), tc.kind)
		target.Path = tc.path
		if tc.path == "/timeout" {
			target.Timeout = 60
		}
		r := Probe(t.Context(), target)
		if r.State != tc.want || strings.Contains(r.Error, "private") || r.Duration <= 0 {
			t.Fatal(tc, r)
		}
	}
	target := fixture(srv.Listener.Addr(), "tcp")
	srv.Close()
	if Probe(t.Context(), target).Error != "Connection refused" {
		t.Fatal("missing refusal")
	}
	for _, host := range []string{"example.org", "169.254.169.254", "192.168.5.10", "8.8.8.8"} {
		t.Setenv("STACKPILOT_PROBE_IPS", "")
		target.Address.Host = host
		if target.Validate(target.Address) == nil {
			t.Fatal(host)
		}
	}
}

func TestGRPC(t *testing.T) {
	for _, code := range []rpc.HealthCheckResponse_ServingStatus{rpc.HealthCheckResponse_SERVING, rpc.HealthCheckResponse_NOT_SERVING, -1} {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		server := grpc.NewServer()
		if code >= 0 {
			h := health.NewServer()
			h.SetServingStatus("", code)
			rpc.RegisterHealthServer(server, h)
		}
		go server.Serve(l)
		result := Probe(t.Context(), fixture(l.Addr(), "grpc"))
		server.Stop()
		if (result.State == "healthy") != (code == rpc.HealthCheckResponse_SERVING) || code < 0 && !strings.Contains(result.Error, "Unimplemented") {
			t.Fatal(code, result)
		}
	}
}

func TestRedisAndCredentials(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(time.Second))
		r := bufio.NewReader(conn)
		for _, want := range []string{"*1\r\n", "$4\r\n", "PING\r\n"} {
			if s, _ := r.ReadString('\n'); s != want {
				return
			}
		}
		conn.Write([]byte("+PONG\r\n"))
	}()
	if r := Probe(t.Context(), fixture(l.Addr(), "redis")); r.State != "healthy" {
		t.Fatal(r)
	}
	l.Close()
	for _, kind := range []string{"postgresql", "amqp", "redis"} {
		target := fixture(l.Addr(), kind)
		target.Username = "fixture"
		target.Database = "0"
		target.Secret = "STACKPILOT_HEALTH_TEST"
		t.Setenv(target.Secret, "")
		if result := Probe(t.Context(), target); !strings.Contains(result.Error, "Credential unavailable") {
			t.Fatal(result)
		}
		t.Setenv(target.Secret, "private-value")
		if result := Probe(t.Context(), target); result.State != "unhealthy" || strings.Contains(result.Error, os.Getenv(target.Secret)) {
			t.Fatal(result)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if result := Probe(ctx, target); !strings.Contains(result.Error, "canceled") {
			t.Fatal(result)
		}
	}
}

func TestThresholds(t *testing.T) {
	s := slot{target: Target{Check: Check{Config: Defaults()}}, result: Result{State: "healthy"}}
	for i := range 3 {
		s.record(Result{State: "unhealthy"})
		if (s.result.State == "unhealthy") != (i == 2) {
			t.Fatal(i)
		}
	}
	s.target.Successes = 2
	for i := range 2 {
		s.record(Result{State: "healthy"})
		if (s.result.State == "healthy") != (i == 1) {
			t.Fatal(i)
		}
	}
}

func TestObsoleteProbeAndBound(t *testing.T) {
	started := make(chan struct{}, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	m := New(ctx, events.New(), 2)
	defer func() { cancel(); m.Wait() }()
	targets := map[string]Target{}
	for _, id := range []string{"a", "b", "c", "d"} {
		target := fixture(server.Listener.Addr(), "http")
		target.Timeout = 3000
		target.Endpoint = id
		target.Execution = "first"
		targets[id] = target
	}
	m.Sync("", targets)
	for range 2 {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("probe did not start")
		}
	}
	m.mu.Lock()
	if len(m.permits) != 2 {
		t.Error("unexpected probe concurrency")
	}
	m.mu.Unlock()
	old := targets["a"]
	updated := old
	updated.Execution = "second"
	updated.Delay = 2500
	m.Sync("", map[string]Target{"a": updated})
	if m.Result(old).State != "unknown" || m.Result(updated).State != "checking" {
		t.Fatal("stale result crossed execution boundary")
	}
}
