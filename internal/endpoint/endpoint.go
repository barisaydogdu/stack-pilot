// Package endpoint formats service addresses and classifies network
// destinations. It performs no input or output.
package endpoint

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type protocol struct {
	port   int
	scheme string // empty when the protocol has no URL form
	path   bool
	tls    string // "always", "never" or "optional"
}

var protocols = map[string]protocol{
	"http":       {80, "http", true, "never"},
	"https":      {443, "https", true, "always"},
	"ws":         {80, "ws", true, "never"},
	"wss":        {443, "wss", true, "always"},
	"grpc":       {0, "", false, "never"},
	"grpc_tls":   {443, "", false, "always"},
	"tcp":        {0, "", false, "optional"},
	"postgresql": {5432, "postgresql", false, "optional"},
	"redis":      {6379, "redis", false, "optional"},
	"valkey":     {6379, "valkey", false, "optional"},
	"amqp":       {5672, "amqp", false, "never"},
	"amqps":      {5671, "amqps", false, "always"},
}

// Remote reports whether a protocol can describe a remote endpoint.
func Remote(name string) bool { _, ok := protocols[name]; return ok }

// DefaultPort returns zero for protocols that need an explicit port.
func DefaultPort(name string) int { return protocols[name].port }

// Paths reports whether a base path is meaningful for the protocol.
func Paths(name string) bool { return protocols[name].path }

// Secure combines the protocol with an optional TLS setting.
func Secure(name string, enabled bool) bool {
	switch protocols[name].tls {
	case "always":
		return true
	case "never":
		return false
	}
	return enabled
}

// Address is one reachable endpoint without credentials.
type Address struct {
	Protocol string
	Host     string
	Port     int
	Path     string
}

// HostPort brackets IPv6 literals.
func (a Address) HostPort() string { return net.JoinHostPort(a.Host, strconv.Itoa(a.Port)) }

// URL omits a port that the scheme already implies.
func (a Address) URL() (string, error) {
	p := protocols[a.Protocol]
	if p.scheme == "" {
		return "", errors.New("a " + a.Protocol + " endpoint has no URL. Use address, host or port")
	}
	u := url.URL{Scheme: p.scheme, Host: a.HostPort()}
	if p.path {
		if a.Port == p.port {
			u.Host = a.Host
			if strings.Contains(a.Host, ":") {
				u.Host = "[" + a.Host + "]"
			}
		}
		u.Path = a.Path
	}
	return u.String(), nil
}

// Fields are the values that a reference can select.
var Fields = []string{"url", "address", "host", "port", "protocol", "path"}

func (a Address) Field(name string) (string, error) {
	switch name {
	case "url":
		return a.URL()
	case "address":
		return a.HostPort(), nil
	case "host":
		return a.Host, nil
	case "port":
		return strconv.Itoa(a.Port), nil
	case "protocol":
		return a.Protocol, nil
	case "path":
		return a.Path, nil
	}
	return "", errors.New("unsupported field " + name + ". Use " + strings.Join(Fields, ", "))
}

// Reachable replaces a wildcard listen address, which no client can dial.
func Reachable(host string) string {
	if ip, err := netip.ParseAddr(host); err == nil && ip.IsUnspecified() {
		if ip.Is4() {
			return "127.0.0.1"
		}
		return "::1"
	}
	return host
}

// Key turns a display name into a reference key.
func Key(name, fallback string) string {
	s := strings.Trim(unsafe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if s == "" {
		return fallback
	}
	return strings.TrimRight(s[:min(len(s), 60)], "-")
}

var (
	unsafe = regexp.MustCompile(`[^a-z0-9]+`)
	valid  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,86}$`)
)

func ValidKey(s string) bool { return valid.MatchString(s) }

// Reference is a parsed services.KEY[.endpoints.KEY].FIELD expression.
type Reference struct{ Service, Endpoint, Field string }

// Parse reads from the right, because imported service keys may hold dots.
func Parse(body string) (Reference, bool) {
	rest, ok := strings.CutPrefix(body, "services.")
	at := strings.LastIndexByte(rest, '.')
	if !ok || at <= 0 {
		return Reference{}, false
	}
	r := Reference{Service: rest[:at], Field: rest[at+1:]}
	if service, key, found := strings.Cut(r.Service, ".endpoints."); found {
		r.Service, r.Endpoint = service, key
		if !ValidKey(key) {
			return r, false
		}
	}
	return r, r.Service != "" && r.Field != "" && !strings.HasSuffix(r.Service, ".endpoints") && !strings.ContainsAny(r.Service, "${}: ")
}

func (r Reference) String() string {
	middle := ""
	if r.Endpoint != "" {
		middle = ".endpoints." + r.Endpoint
	}
	return "${services." + r.Service + middle + "." + r.Field + "}"
}

// Networks that a user can approve for a remote endpoint. Each level includes
// the previous one.
const (
	Public   = "public"
	Private  = "private"
	Loopback = "loopback"
)

var levels = []string{Public, Private, Loopback}

func ValidNetwork(s string) bool { return slices.Contains(levels, s) }

// Allows reports whether an approval covers a destination class.
func Allows(approved, class string) bool {
	i := slices.Index(levels, class)
	return i >= 0 && i <= slices.Index(levels, approved)
}

var (
	carrier   = netip.MustParsePrefix("100.64.0.0/10")
	translate = netip.MustParsePrefix("64:ff9b::/96")
	// Metadata services and other addresses that no approval unlocks.
	forbidden = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.100.100.200/32"),
		netip.MustParsePrefix("168.63.129.16/32"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
		netip.MustParsePrefix("fd00:ec2::/32"),
		netip.MustParsePrefix("2002::/16"),
	}
)

// Classify names the network of an address. It returns an empty string for
// metadata services, link-local, multicast and reserved destinations.
func Classify(ip netip.Addr) string {
	ip = ip.Unmap().WithZone("")
	if translate.Contains(ip) {
		b := ip.As16()
		ip = netip.AddrFrom4([4]byte(b[12:]))
	}
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return ""
	}
	for _, p := range forbidden {
		if p.Contains(ip) {
			return ""
		}
	}
	switch {
	case ip.IsLoopback():
		return Loopback
	case ip.IsPrivate(), carrier.Contains(ip):
		return Private
	}
	return Public
}

// Literal classifies hosts whose network is known before any lookup.
func Literal(host string) (class string, known bool) {
	name := strings.TrimSuffix(strings.ToLower(host), ".")
	if name == "localhost" || strings.HasSuffix(name, ".localhost") {
		return Loopback, true
	}
	ip, err := netip.ParseAddr(name)
	if err != nil {
		return "", false
	}
	return Classify(ip), true
}
