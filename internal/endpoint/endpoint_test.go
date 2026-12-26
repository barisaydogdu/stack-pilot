package endpoint

import (
	"net/netip"
	"testing"
)

func TestFormatting(t *testing.T) {
	for _, c := range []struct {
		a             Address
		url, hostPort string
	}{
		{Address{"https", "inventory.staging.example.com", 443, "/api"}, "https://inventory.staging.example.com/api", "inventory.staging.example.com:443"},
		{Address{"http", "127.0.0.1", 8082, ""}, "http://127.0.0.1:8082", "127.0.0.1:8082"},
		{Address{"https", "::1", 443, ""}, "https://[::1]", "[::1]:443"},
		{Address{"http", "fd12::5", 8080, "/a b"}, "http://[fd12::5]:8080/a%20b", "[fd12::5]:8080"},
		{Address{"wss", "events.staging.example.com", 443, "/ws"}, "wss://events.staging.example.com/ws", "events.staging.example.com:443"},
		{Address{"postgresql", "database.staging.example.com", 5432, "/ignored"}, "postgresql://database.staging.example.com:5432", "database.staging.example.com:5432"},
		{Address{"grpc_tls", "inventory-rpc.staging.example.com", 443, ""}, "", "inventory-rpc.staging.example.com:443"},
	} {
		u, err := c.a.URL()
		if u != c.url || (err != nil) != (c.url == "") || c.a.HostPort() != c.hostPort {
			t.Errorf("%+v: %q %v %q", c.a, u, err, c.a.HostPort())
		}
	}
	if _, err := (Address{Protocol: "http"}).Field("password"); err == nil {
		t.Error("unknown field accepted")
	}
	if DefaultPort("https") != 443 || DefaultPort("tcp") != 0 || Reachable("0.0.0.0") != "127.0.0.1" || Reachable("::") != "::1" {
		t.Error("defaults")
	}
}

func TestParse(t *testing.T) {
	for body, want := range map[string]Reference{
		"services.inventory-api.url":                    {"inventory-api", "", "url"},
		"services.inventory-api.endpoints.grpc.address": {"inventory-api", "grpc", "address"},
		"services.shop.stock.endpoints.http.url":        {"shop.stock", "http", "url"},
	} {
		if r, ok := Parse(body); !ok || r != want || r.String() != "${"+body+"}" {
			t.Errorf("%s: %+v %v", body, r, ok)
		}
	}
	for _, body := range []string{"services.", "services.a", "services..url", "services.a.endpoints.url", "services.a.endpoints.B!.url", "other.a.url", "services.a b.url"} {
		if r, ok := Parse(body); ok {
			t.Errorf("%s accepted as %+v", body, r)
		}
	}
	if Key("Order API", "x") != "order-api" || Key("Ü", "service") != "service" {
		t.Error("keys")
	}
}

func TestClassify(t *testing.T) {
	for ip, want := range map[string]string{
		"93.184.216.34": Public, "2606:2800:220:1::1": Public, "10.1.2.3": Private, "192.168.1.4": Private, "100.70.0.1": Private, "fd12::5": Private,
		"127.0.0.1": Loopback, "::1": Loopback, "::ffff:127.0.0.1": Loopback, "64:ff9b::7f00:1": Loopback,
		"169.254.169.254": "", "::ffff:169.254.169.254": "", "64:ff9b::a9fe:a9fe": "", "fe80::1": "", "fd00:ec2::254": "", "0.0.0.0": "", "::": "", "224.0.0.1": "", "255.255.255.255": "", "100.100.100.200": "",
	} {
		if got := Classify(netip.MustParseAddr(ip)); got != want {
			t.Errorf("%s: %q, want %q", ip, got, want)
		}
	}
	if Allows(Public, Private) || !Allows(Loopback, Public) || Allows(Loopback, "") {
		t.Error("approval levels")
	}
}
