package health

import (
	"context"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"stackpilot/internal/events"
	"stackpilot/internal/service"
)

func remoteTarget(address, protocol, path string) Target {
	to := netip.MustParseAddrPort(address)
	c := RemoteDefaults()
	c.Type, c.Path, c.Timeout = "http", path, 400
	return Target{Check: Check{Config: c, Endpoint: "remote"}, Workspace: "w",
		Address: service.Endpoint{ID: "remote", Protocol: protocol, Host: to.Addr().String(), Port: int(to.Port()),
			Remote: service.Remote{ID: "remote", Approved: true, Network: "loopback"}}}
}

func expect(t *testing.T, r Result, availability string) {
	t.Helper()
	if r.Availability != availability {
		t.Fatalf("want %s, got %+v", availability, r)
	}
}

func TestRemoteHTTPStates(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	h := http.NewServeMux()
	h.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {})
	h.HandleFunc("/broken", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte("private-body"))
	})
	h.HandleFunc("/private", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer violet-harbor" {
			w.WriteHeader(401)
		}
	})
	h.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 302) })
	h.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	srv := httptest.NewServer(h)
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	for path, want := range map[string]string{"/ok": "available", "/broken": "unavailable", "/private": authentication, "/moved": "unavailable", "/slow": timeout} {
		r := Probe(t.Context(), remoteTarget(addr, "http", path))
		expect(t, r, want)
		if strings.Contains(r.Error+r.Advice, "private-body") || strings.Contains(r.Error, other.URL) {
			t.Errorf("%s leaks response data: %+v", path, r)
		}
	}
	if elsewhere.Load() != 0 {
		t.Fatal("a redirect was followed")
	}

	m := New(t.Context(), events.New(), 1)
	x := remoteTarget(addr, "http", "/private")
	x.Address.Remote.Auth, x.Address.Remote.Secret = "bearer", "s"
	expect(t, m.probeTarget(t.Context(), x), "unavailable") // no value is stored yet
	m.Credential = func(context.Context, Target) (string, error) { return "violet-harbor", nil }
	expect(t, m.probeTarget(t.Context(), x), "available")
	m.Credential = func(context.Context, Target) (string, error) { return "wrong-credential", nil }
	r := m.probeTarget(t.Context(), x)
	expect(t, r, authentication)
	if strings.Contains(r.Error+r.Advice, "wrong-credential") {
		t.Fatal("credential in a diagnostic")
	}
}

func TestRemoteTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	srv.Config.ErrorLog = nil
	x := remoteTarget(srv.Listener.Addr().String(), "https", "/")
	r := Probe(t.Context(), x)
	expect(t, r, untrusted)
	if r.TLS != "failed" {
		t.Fatalf("%+v", r)
	}
	x.Address.Remote.CA = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	r = Probe(t.Context(), x)
	expect(t, r, "available")
	if r.TLS != "verified" || r.Status != 200 {
		t.Fatalf("%+v", r)
	}
}

func TestRemoteDestinations(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	base := remoteTarget(srv.Listener.Addr().String(), "http", "/")

	unapproved := base
	unapproved.Address.Remote.Approved = false
	if r := Probe(t.Context(), unapproved); r.State != "unhealthy" {
		t.Fatalf("%+v", r)
	}
	// localhost resolves at connection time, so only the dialer can refuse it.
	for _, network := range []string{"public", "private"} {
		x := base
		x.Address.Host, x.Address.Remote.Network = "localhost", network
		if r := Probe(t.Context(), x); r.Code != refused {
			t.Fatalf("%s: %+v", network, r)
		}
	}
	for _, host := range []string{"169.254.169.254", "fe80::1", "0.0.0.0", "224.0.0.1", "::ffff:169.254.169.254"} {
		x := base
		x.Address.Host = host
		if r := Probe(t.Context(), x); r.Code != refused {
			t.Fatalf("%s: %+v", host, r)
		}
	}
	own := base
	own.probe = &probe{own: base.Address.Port}
	if r := Probe(t.Context(), own); r.Code != refused {
		t.Fatalf("%+v", r)
	}
	if hits.Load() != 0 {
		t.Fatal("a refused destination was contacted")
	}
	missing := base
	missing.Address.Host = "orders.invalid"
	missing.Timeout = 5000
	if r := Probe(t.Context(), missing); r.Availability != unknownHost && r.Availability != timeout {
		t.Fatalf("%+v", r)
	}
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	expect(t, Probe(t.Context(), remoteTarget(closed.Addr().String(), "http", "/")), "unavailable")
}

func TestRemoteRecovery(t *testing.T) {
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if down.Load() {
			w.WriteHeader(503)
		}
	}))
	defer srv.Close()
	x := remoteTarget(srv.Listener.Addr().String(), "http", "/")
	x.StartupInterval, x.Failures = 100, 2
	ctx, cancel := context.WithCancel(context.Background())
	hub := events.New()
	m := New(ctx, hub, 1)
	defer func() { cancel(); m.Wait() }()
	sub := hub.Subscribe(ctx, events.Filter{Workspace: "w"})
	defer sub.Close()
	m.Sync("w", map[string]Target{"remote": x})
	m.Demand("test", map[string]bool{"remote": true})
	until := func(want string) {
		t.Helper()
		for range 300 {
			if m.Result(x).Availability == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("want %s, got %+v", want, m.Result(x))
	}
	until("available")
	down.Store(true)
	until("degraded")
	until("unavailable")
	down.Store(false)
	until("available")
	m.Sync("w", nil)
	if r := m.Result(x); r.Monitored || r.Availability != "available" {
		t.Fatalf("the last result is lost: %+v", r)
	}
	edited := x
	edited.Address.Remote.Updated = "later"
	if r := m.Result(edited); r.Availability != "unknown" {
		t.Fatalf("a stale result survived an edit: %+v", r)
	}
}

func TestReadinessValidation(t *testing.T) {
	for name, c := range map[string]struct {
		protocol, json string
		ok             bool
	}{
		"http":     {"https", `{"type":"http","path":"/health"}`, true},
		"mismatch": {"redis", `{"type":"http"}`, false},
		"rapid":    {"https", `{"type":"http","interval_ms":1000}`, false},
		"env":      {"postgresql", `{"type":"postgresql","username":"a","database":"b","password_env":"STACKPILOT_HEALTH_X"}`, false},
		"broken":   {"https", `[]`, false},
	} {
		e := service.RemoteEndpoint{ID: "e", Protocol: c.protocol, Host: "orders.example.test", Port: 443, Readiness: []byte(c.json)}
		if err := Readiness(&e); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
