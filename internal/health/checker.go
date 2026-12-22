package health

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"syscall"
	"time"

	"stackpilot/internal/service"
)

type Target struct {
	Check
	Address              service.Endpoint
	Workspace, Execution string
	probe                *probe // set on the copy that a probe uses
}

func (t Target) secure() bool {
	switch t.Address.Protocol {
	case "https", "wss", "grpc_tls", "amqps":
		return true
	}
	return t.TLS
}

func (t Target) url(addr string) *url.URL {
	path := t.Path
	if path == "" {
		path = t.Address.Path
	}
	scheme := "http"
	if t.secure() {
		scheme = "https"
	}
	return &url.URL{Scheme: scheme, Host: addr, Path: path}
}

func (t Target) tlsConfig() *tls.Config {
	return &tls.Config{ServerName: t.Address.Host, MinVersion: tls.VersionTLS12, RootCAs: t.roots()}
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func Probe(parent context.Context, t Target) Result {
	if t.Remote() && t.probe == nil {
		t.probe = &probe{}
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(parent, ms(t.Timeout))
	defer cancel()
	err := t.Validate(t.Address)
	if err == nil {
		err = t.run(ctx)
	}
	r := Result{At: time.Now().UTC(), State: "healthy", Duration: float64(time.Since(start).Microseconds()) / 1000}
	if err != nil {
		r.State = "unhealthy"
		r.Error = err.Error()
		if ctx.Err() != nil {
			r.Error = ctx.Err().Error()
		}
	}
	if t.Remote() {
		t.diagnose(&r, err, ctx.Err())
	}
	return r
}

func connection(err error) error {
	var known failure
	if errors.As(err, &known) {
		return known
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return failure{unknownHost, "DNS resolution failed"}
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return errors.New("Connection refused")
	}
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		return failure{untrusted, "TLS verification failed"}
	}
	return errors.New("Connection or protocol handshake failed")
}

func (t Target) run(ctx context.Context) error {
	addr, err := address(t.Address)
	if err != nil {
		return err
	}
	var password string
	if t.Secret != "" {
		password = os.Getenv(t.Secret)
		if password == "" {
			return errors.New("Credential unavailable. Set the referenced backend environment variable")
		}
	}
	dial := t.dialer()
	if t.Remote() {
		password = t.probe.credential
	}
	switch t.Type {
	case "tcp":
		conn, err := dial.DialContext(ctx, "tcp", addr)
		if err != nil {
			return connection(err)
		}
		defer conn.Close()
		if t.Remote() && t.TLS {
			if err = tls.Client(conn, t.tlsConfig()).HandshakeContext(ctx); err != nil {
				return connection(err)
			}
		}
		return nil
	case "http", "websocket":
		// Pin the literal IP. The original host is used only for TLS verification.
		transport := &http.Transport{TLSClientConfig: t.tlsConfig(), DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 32768, DialContext: dial.DialContext}
		defer transport.CloseIdleConnections()
		var tripper http.RoundTripper = transport
		if t.Remote() {
			tripper = authorized{transport, t}
		}
		client := &http.Client{Transport: tripper, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		u := t.url(addr)
		if t.Type == "websocket" {
			return handshake(ctx, client, transport, u)
		}
		req, err := http.NewRequestWithContext(ctx, t.Method, u.String(), nil)
		if err != nil {
			return errors.New("Invalid HTTP request")
		}
		resp, err := client.Do(req)
		if err != nil {
			return connection(err)
		}
		resp.Body.Close()
		if t.Remote() {
			t.probe.status = resp.StatusCode
			if resp.StatusCode == 401 || resp.StatusCode == 403 {
				if !validStatuses(t.Expected, resp.StatusCode) {
					return failure{authentication, fmt.Sprintf("HTTP %d. The endpoint requires valid credentials", resp.StatusCode)}
				}
			}
			if resp.StatusCode >= 300 && resp.StatusCode < 400 && !validStatuses(t.Expected, resp.StatusCode) {
				return fmt.Errorf("HTTP %d. Redirects are not followed. Enter the final address", resp.StatusCode)
			}
		}
		if !validStatuses(t.Expected, resp.StatusCode) {
			return fmt.Errorf("HTTP %d. Expected %s", resp.StatusCode, t.Expected)
		}
		return nil
	default:
		return t.protocol(ctx, addr, password)
	}
}
