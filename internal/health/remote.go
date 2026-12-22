package health

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"syscall"

	"stackpilot/internal/endpoint"
	"stackpilot/internal/service"
)

// Failure codes of remote checks. The interface maps them to states.
const (
	authentication = "authentication_required"
	untrusted      = "tls_error"
	unknownHost    = "dns_failed"
	timeout        = "timeout"
	refused        = "destination_blocked"
)

type failure struct{ code, message string }

func (f failure) Error() string { return f.message }

// probe holds what one remote check learns. It never leaves the package.
type probe struct {
	credential string
	own        int
	status     int
	resolved   bool
}

// Remote reports whether the target belongs to a remote environment.
func (t Target) Remote() bool { return t.Address.Remote.ID != "" }

func (t Target) roots() *x509.CertPool {
	if t.Address.Remote.CA == "" {
		return nil // system roots
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	pool.AppendCertsFromPEM([]byte(t.Address.Remote.CA))
	return pool
}

// dialer validates each resolved address right before the connection, so a
// changed DNS answer cannot redirect a check to an unapproved network.
func (t Target) dialer() *net.Dialer {
	if !t.Remote() {
		return &net.Dialer{}
	}
	return &net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		t.probe.resolved = true
		to, err := netip.ParseAddrPort(address)
		if err != nil {
			return failure{refused, "The destination could not be verified"}
		}
		class := endpoint.Classify(to.Addr())
		switch {
		case class == "":
			return failure{refused, "The host resolves to a link-local, metadata or reserved address"}
		case !endpoint.Allows(t.Address.Remote.Network, class):
			return failure{refused, "The host resolves to a " + class + " address that is not approved for this endpoint"}
		case class == endpoint.Loopback && t.probe.own != 0 && int(to.Port()) == t.probe.own:
			return failure{refused, "StackPilot's own API cannot be used as a remote endpoint"}
		}
		return nil
	}}
}

// verify repeats only the TLS handshake to explain a failed gRPC connection.
func (t Target) verify(ctx context.Context, addr string) error {
	conn, err := t.dialer().DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	return tls.Client(conn, t.tlsConfig()).HandshakeContext(ctx)
}

// authorized adds the configured credential to the approved destination.
// Redirects are never followed, so it cannot reach another host.
type authorized struct {
	next   http.RoundTripper
	target Target
}

func (a authorized) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("User-Agent", "readiness-check")
	remote := a.target.Address.Remote
	switch remote.Auth {
	case "bearer":
		r.Header.Set("Authorization", "Bearer "+a.target.probe.credential)
	case "header":
		r.Header.Set(remote.AuthName, a.target.probe.credential)
	case "basic":
		r.SetBasicAuth(remote.AuthName, a.target.probe.credential)
	}
	return a.next.RoundTrip(r)
}

var advice = map[string]string{
	authentication: "Check the credential that is configured for the readiness check.",
	untrusted:      "Check the certificate and host name. Add the development CA to the remote environment if it is self-managed.",
	unknownHost:    "Verify the configured hostname and your development network or VPN connection.",
	timeout:        "Check the network path, port and timeout of this endpoint.",
	refused:        "Review the destination. Approve wider network access only if you trust it.",
}

// diagnose adds connection details without addresses, headers or bodies.
func (t Target) diagnose(r *Result, err, deadline error) {
	r.Status = t.probe.status
	var known failure
	switch {
	case err == nil:
	case errors.As(err, &known):
		r.Code, r.Error = known.code, known.message
	case errors.Is(deadline, context.DeadlineExceeded):
		r.Code, r.Error = timeout, "No response within the configured timeout"
	default:
		r.Code = "unavailable"
	}
	r.Advice = advice[r.Code]
	if _, literal := endpoint.Literal(t.Address.Host); literal {
		r.DNS = "not_needed"
	} else if t.probe.resolved {
		r.DNS = "resolved"
	} else if r.Code == unknownHost {
		r.DNS = "failed"
	}
	if t.secure() {
		if r.Code == untrusted {
			r.TLS = "failed"
		} else if err == nil && (t.Type != "tcp" || t.TLS) || t.probe.status != 0 {
			r.TLS = "verified"
		}
	}
	*r = available(*r)
}

// available derives the state that remote services show. A process state such
// as Running is never used for them.
func available(r Result) Result {
	switch r.State {
	case "healthy":
		r.Availability = "available"
		if r.Error != "" {
			r.Availability = "degraded" // Below the failure threshold.
		}
	case "unhealthy":
		r.Availability = "unavailable"
		switch r.Code {
		case authentication, untrusted, unknownHost, timeout:
			r.Availability = r.Code
		}
	case "disabled":
		r.Availability = "unchecked"
	default:
		r.Availability = r.State
	}
	return r
}

// Readiness validates the check of a remote endpoint and fills defaults.
func Readiness(e *service.RemoteEndpoint) error {
	c := RemoteDefaults()
	if err := json.Unmarshal(e.Readiness, &c); err != nil {
		return errors.New("Expected health check settings")
	}
	allowed := map[string][]string{
		"http": {"http", "tcp"}, "https": {"http", "tcp"}, "ws": {"websocket", "http", "tcp"}, "wss": {"websocket", "http", "tcp"},
		"grpc": {"grpc", "tcp"}, "grpc_tls": {"grpc", "tcp"}, "tcp": {"tcp"}, "postgresql": {"postgresql", "tcp"},
		"redis": {"redis", "tcp"}, "valkey": {"redis", "tcp"}, "amqp": {"amqp", "tcp"}, "amqps": {"amqp", "tcp"},
	}[e.Protocol]
	match := false
	for _, kind := range allowed {
		match = match || kind == c.Type
	}
	if !match {
		return errors.New("Choose a check that fits the protocol")
	}
	if !c.Enabled {
		return errors.New("Leave readiness empty to use the endpoint without a check")
	}
	c.TLS = e.TLS
	if err := c.validate(service.Endpoint{Protocol: e.Protocol, Host: e.Host, Port: e.Port, Path: e.Path, Remote: service.Remote{ID: e.ID, Auth: e.Auth}}); err != nil {
		return err
	}
	if c.Interval < 10000 {
		return errors.New("Check remote endpoints at most every 10 seconds")
	}
	raw, err := json.Marshal(c)
	e.Readiness = raw
	return err
}

// RemoteCheck builds the check of an overlaid remote endpoint.
func RemoteCheck(e service.RemoteEndpoint) (Check, bool) {
	if e.Readiness == nil {
		return Check{}, false
	}
	c := Check{ID: e.ID, Service: e.Service, Endpoint: e.ID, Created: e.Created, Updated: e.Updated}
	if json.Unmarshal(e.Readiness, &c.Config) != nil {
		return Check{}, false
	}
	return c, true
}
