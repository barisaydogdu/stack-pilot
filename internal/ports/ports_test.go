package ports

import (
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"

	"stackpilot/internal/process"
	"stackpilot/internal/procfs"
	"stackpilot/internal/service"
)

const table = `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 111 1 0 100 0 0 10 0
   1: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 112 1 0 100 0 0 10 0
   2: 0100007F:1F91 0100007F:9999 01 00000000:00000000 00:00000000 00000000  1000        0 113 1 0 100 0 0 10 0
   broken line
`

func TestParseTables(t *testing.T) {
	list := parse([]byte(table), "tcp", "ipv4")
	if len(list) != 2 || list[0].Address.String() != "127.0.0.1" || list[0].Port != 8080 || list[0].Inode != 111 || list[1].Address.String() != "0.0.0.0" || list[1].User != 0 {
		t.Fatalf("%+v", list)
	}
	six := strings.ReplaceAll(table, "0100007F:1F90 00000000:0000", "00000000000000000000000001000000:1F90 00000000000000000000000000000000:0000")
	if list = parse([]byte(six), "tcp", "ipv6"); list[0].Address != netip.IPv6Loopback() {
		t.Fatal(list[0].Address)
	}
	mapped, _ := address("0000000000000000FFFF00000100007F")
	if mapped.Unmap().String() != "127.0.0.1" {
		t.Fatal(mapped)
	}
	// An unconnected UDP socket is bound. A connected one is not a server.
	udp := strings.ReplaceAll(table, " 0A ", " 07 ")
	if list = parse([]byte(udp), "udp", "ipv4"); len(list) != 2 || list[0].Transport != "udp" {
		t.Fatal(list)
	}
}

func TestOverlap(t *testing.T) {
	for _, c := range []struct {
		a, b          string
		same, certain bool
	}{
		{"127.0.0.1", "127.0.0.1", true, true},
		{"0.0.0.0", "127.0.0.1", true, true},
		{"127.0.0.1", "192.168.1.5", false, true},
		{"::", "::1", true, true},
		{"::", "127.0.0.1", true, false}, // depends on IPV6_V6ONLY
		{"0.0.0.0", "::1", false, true},
		{"0.0.0.0", "::", true, false},
		{"::ffff:127.0.0.1", "127.0.0.1", true, true},
	} {
		same, certain := overlap(netip.MustParseAddr(c.a), netip.MustParseAddr(c.b))
		if same != c.same || certain != c.certain {
			t.Errorf("%s and %s: %v %v", c.a, c.b, same, certain)
		}
	}
}

// Real sockets of this test process, read from the real tables.
func TestRealSockets(t *testing.T) {
	find := func(transport, address string, port int) *Socket {
		t.Helper()
		list, err := Sockets(procfs.Host)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(list, func(s Socket) bool {
			return s.Transport == transport && s.Port == port && s.Address.String() == address
		})
		if i < 0 {
			return nil
		}
		return &list[i]
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	u, err := net.ListenPacket("udp4", l.Addr().String()) // the same port number
	if err != nil {
		t.Skip(err)
	}
	defer u.Close()
	tcp, udp := find("tcp", "127.0.0.1", port), find("udp", "127.0.0.1", port)
	if tcp == nil || udp == nil {
		t.Fatal("listener or bound socket not found")
	}
	inodes, err := procfs.Host.Sockets(os.Getpid())
	if err != nil || !slices.Contains(inodes, tcp.Inode) || !slices.Contains(inodes, udp.Inode) {
		t.Fatal("own sockets were not attributed", err)
	}
	if free(hosts("127.0.0.1"), "tcp", port) {
		t.Fatal("an occupied port was called free")
	}
	l.Close()
	if find("tcp", "127.0.0.1", port) != nil {
		t.Fatal("a closed listener remained")
	}
	if !free(hosts("127.0.0.1"), "tcp", port) || find("tcp", "127.0.0.1", port) != nil {
		t.Fatal("the check must release its socket")
	}
	if six, err := net.Listen("tcp6", "[::]:0"); err == nil {
		defer six.Close()
		if find("tcp", "::", six.Addr().(*net.TCPAddr).Port) == nil {
			t.Fatal("IPv6 wildcard not found")
		}
	}
}

func bound(transport, ip string, port int, source string, services ...Associate) Listener {
	a := netip.MustParseAddr(ip)
	state := "listening"
	if transport == "udp" {
		state = "bound"
	}
	return Listener{ID: identify(transport, a, port), Transport: transport, Address: ip, Port: port, State: state, Ownership: "visible", Owners: []Owner{{42, "java"}}, Services: services, Source: source, ip: a}
}

func local(id string, eps ...service.Endpoint) service.Service {
	return service.Service{ID: id, WorkspaceID: "w", Config: service.Config{Name: id, Mode: "local", Enabled: true, Endpoints: eps}}
}

func ep(id, protocol, host string, port int) service.Endpoint {
	return service.Endpoint{ID: id, Name: id, Protocol: protocol, Host: host, Port: port}
}

func check(listeners []Listener, states map[string]string, output string, items ...service.Service) (map[string]Endpoint, []Conflict) {
	list, conflicts := assess(input{services: items, names: map[string]string{"w": "Shop", "v": "Lab"}, listeners: listeners,
		status: func(s service.Service) process.Status {
			r := process.Status{State: states[s.ID]}
			if r.State == "running" {
				pid := 7
				r.PID = &pid
			}
			return r
		},
		address: func(_ service.Service, e service.Endpoint) (service.Endpoint, bool) { return e, true },
		output:  func(service.Service) string { return output },
	})
	result := map[string]Endpoint{}
	for _, e := range list {
		result[e.ID] = e
	}
	return result, conflicts
}

func TestAssess(t *testing.T) {
	api := local("api", ep("http", "http", "localhost", 8080), ep("rpc", "grpc", "localhost", 8080), ep("stats", "udp", "127.0.0.1", 8080))
	stopped := map[string]string{}
	running := map[string]string{"api": "running"}
	own := bound("tcp", "0.0.0.0", 8080, "managed", Associate{Service: "api"})

	// Several protocols of one service share a listener without a conflict.
	e, c := check([]Listener{own}, running, "", api)
	if len(c) != 0 || e["http"].Status != "listening" || e["rpc"].Status != "listening" || e["stats"].Status != "missing_listener" || e["http"].Actual != "0.0.0.0:8080" {
		t.Fatalf("%+v %+v", e, c)
	}
	// A foreign TCP listener does not affect UDP.
	foreign := bound("tcp", "127.0.0.1", 8080, "unmanaged")
	e, c = check([]Listener{foreign}, stopped, "", api)
	if len(c) != 2 || e["http"].Status != "potential_conflict" || e["stats"].Status != "available" || !c[0].Certain || !strings.Contains(c[0].Message, "java (PID 42)") {
		t.Fatalf("%+v %+v", e, c)
	}
	// Another address is free, and an IPv6 wildcard is only a possible conflict.
	if e, c = check([]Listener{bound("tcp", "192.168.7.7", 8080, "unmanaged")}, stopped, "", api); len(c) != 0 || e["http"].Status != "available" {
		t.Fatalf("%+v", c)
	}
	if _, c = check([]Listener{bound("tcp", "::", 8080, "unmanaged")}, stopped, "", local("x", ep("a", "http", "127.0.0.1", 8080))); len(c) != 1 || c[0].Certain {
		t.Fatalf("%+v", c)
	}
	// Confirmed failures need evidence from the application.
	failed := map[string]string{"api": "failed"}
	if e, c = check([]Listener{foreign}, failed, "listen tcp 127.0.0.1:8080: bind: address already in use", api); c[0].Kind != "bind_failure" || e["http"].Status != "bind_failure" {
		t.Fatalf("%+v", c)
	}
	if _, c = check([]Listener{foreign}, failed, "panic: nil pointer", api); c[0].Kind != "occupied" {
		t.Fatalf("%+v", c)
	}
	// The application chose another interface.
	if e, _ = check([]Listener{bound("tcp", "192.168.7.7", 8080, "managed", Associate{Service: "x"})}, map[string]string{"x": "running"}, "", local("x", ep("a", "http", "127.0.0.1", 8080))); e["a"].Status != "different_binding" {
		t.Fatalf("%+v", e)
	}
}

func TestAssessOtherModes(t *testing.T) {
	remote := local("cloud", ep("r", "http", "127.0.0.1", 8080))
	remote.Mode = "remote"
	external := local("ide", ep("x", "http", "127.0.0.1", 8080))
	external.Mode = "external"
	e, c := check([]Listener{bound("tcp", "127.0.0.1", 8080, "unmanaged")}, nil, "", remote, external)
	if _, ok := e["r"]; ok || len(c) != 0 || e["x"].Status != "listening" {
		t.Fatalf("%+v %+v", e, c)
	}
	lan := local("lan", ep("l", "http", "203.0.113.9", 80))
	if e, _ = check(nil, nil, "", lan); len(e) != 0 {
		t.Fatal("an address of another computer is not a local port")
	}
	// Two idle services of one workspace with the same binding.
	a, b := local("a", ep("a1", "http", "localhost", 9000)), local("b", ep("b1", "http", "0.0.0.0", 9000))
	other := local("z", ep("z1", "http", "localhost", 9000))
	other.WorkspaceID = "v"
	if e, c = check(nil, nil, "", a, b, other); len(c) != 1 || c[0].Kind != "configuration" || e["z1"].Status != "available" || e["b1"].Status != "potential_conflict" {
		t.Fatalf("%+v %+v", e, c)
	}
	b.Enabled = false
	if _, c = check(nil, nil, "", a, b); len(c) != 0 {
		t.Fatalf("%+v", c)
	}
}
