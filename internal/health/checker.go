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
	return &tls.Config{ServerName: t.Address.Host, MinVersion: tls.VersionTLS12}
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func Probe(parent context.Context, t Target) Result {
	start := time.Now()
	ctx, cancel := context.WithTimeout(parent, ms(t.Timeout))
	defer cancel()
	err := t.Validate(t.Address)
	if err == nil {
		err = t.probe(ctx)
	}
	r := Result{At: time.Now().UTC(), State: "healthy", Duration: float64(time.Since(start).Microseconds()) / 1000}
	if err != nil {
		r.State = "unhealthy"
		r.Error = err.Error()
		if ctx.Err() != nil {
			r.Error = ctx.Err().Error()
		}
	}
	return r
}

func connection(err error) error {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return errors.New("Connection refused")
	}
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		return errors.New("TLS verification failed")
	}
	return errors.New("Connection or protocol handshake failed")
}

func (t Target) probe(ctx context.Context) error {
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
	dial := &net.Dialer{}
	switch t.Type {
	case "tcp":
		conn, err := dial.DialContext(ctx, "tcp", addr)
		if err != nil {
			return connection(err)
		}
		return conn.Close()
	case "http", "websocket":
		// Pin the literal IP. The original host is used only for TLS verification.
		transport := &http.Transport{TLSClientConfig: t.tlsConfig(), DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 32768}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		u := t.url(addr)
		if t.Type == "websocket" {
			return handshake(ctx, client, u)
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
		if !validStatuses(t.Expected, resp.StatusCode) {
			return fmt.Errorf("HTTP %d. Expected %s", resp.StatusCode, t.Expected)
		}
		return nil
	default:
		return t.protocol(ctx, addr, password)
	}
}
