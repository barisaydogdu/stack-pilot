package health

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	amqp "github.com/rabbitmq/amqp091-go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	rpc "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func handshake(ctx context.Context, client *http.Client, transport *http.Transport, u *url.URL) error {
	dial := transport.DialContext
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	// Bound even the close handshake if the peer stops responding.
	transport.DialContext = func(ctxDial context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctxDial, network, addr)
		if err == nil {
			context.AfterFunc(ctx, func() { conn.Close() })
		}
		return conn, err
	}
	conn, resp, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		if resp != nil {
			if resp.StatusCode == 401 || resp.StatusCode == 403 {
				return failure{authentication, fmt.Sprintf("WebSocket handshake failed (HTTP %d)", resp.StatusCode)}
			}
			return fmt.Errorf("WebSocket handshake failed (HTTP %d)", resp.StatusCode)
		}
		return connection(err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
	return nil
}

func (t Target) protocol(ctx context.Context, addr, password string) error {
	switch t.Type {
	case "grpc":
		creds := insecure.NewCredentials()
		if t.secure() {
			creds = credentials.NewTLS(t.tlsConfig())
		}
		var last atomic.Pointer[error] // written by the dialer of the connection
		options := []grpc.DialOption{grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
			conn, err := t.dialer().DialContext(ctx, "tcp", addr)
			if err != nil {
				last.Store(&err)
			}
			return conn, err
		})}
		if t.Address.Remote.Auth == "bearer" {
			ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+password)
		}
		cc, err := grpc.NewClient("passthrough:///"+addr, append(options, grpc.WithTransportCredentials(creds), grpc.WithNoProxy(), grpc.WithDisableRetry(), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(4096)))...)
		if err != nil {
			return connection(err)
		}
		defer cc.Close()
		reply, err := rpc.NewHealthClient(cc).Check(ctx, &rpc.HealthCheckRequest{Service: t.RPC})
		if err != nil {
			code := status.Code(err)
			if code == codes.Unauthenticated || code == codes.PermissionDenied {
				return failure{authentication, fmt.Sprintf("gRPC health check failed (%s)", code)}
			}
			if t.Remote() && code == codes.Unavailable {
				if failed := last.Load(); failed != nil {
					return connection(*failed)
				}
				if t.secure() {
					if err := t.verify(ctx, addr); err != nil {
						return connection(err)
					}
				}
			}
			return fmt.Errorf("gRPC health check failed (%s)", code)
		}
		if reply.Status != rpc.HealthCheckResponse_SERVING {
			return fmt.Errorf("gRPC health: %s", reply.Status)
		}
		return nil
	case "postgresql":
		// Supply values as fields, never interpolate credentials into a DSN.
		cfg, err := pgx.ParseConfig("host=127.0.0.1 port=5432 sslmode=disable user=probe dbname=probe password=unused")
		if err != nil {
			return errors.New("Check PostgreSQL client environment")
		}
		cfg.Host, _, _ = net.SplitHostPort(addr)
		cfg.Port = uint16(t.Address.Port)
		cfg.User = t.Username
		cfg.Password = password
		cfg.Database = t.Database
		cfg.Fallbacks = nil
		cfg.RuntimeParams = nil
		cfg.ConnectTimeout = ms(t.Timeout)
		cfg.DialFunc = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return t.dialer().DialContext(ctx, "tcp", addr)
		}
		cfg.LookupFunc = func(_ context.Context, host string) ([]string, error) { return []string{host}, nil }
		if t.secure() {
			cfg.TLSConfig = t.tlsConfig()
		}
		db, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			var denied *pgconn.PgError
			if errors.As(err, &denied) && strings.HasPrefix(denied.Code, "28") {
				return failure{authentication, "PostgreSQL rejected the credentials"}
			}
			if t.Remote() {
				if known, ok := connection(err).(failure); ok {
					return known
				}
			}
			return errors.New("PostgreSQL connection failed. Check credentials, database and TLS")
		}
		defer db.Close(ctx)
		var value int
		if err = db.QueryRow(ctx, "SELECT 1").Scan(&value); err != nil || value != 1 {
			return errors.New("PostgreSQL SELECT 1 failed")
		}
		return nil
	}
	raw, err := t.dialer().DialContext(ctx, "tcp", addr)
	if err != nil {
		return connection(err)
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err = raw.SetDeadline(deadline); err != nil {
		return connection(err)
	}
	conn := raw
	if t.secure() {
		secure := tls.Client(raw, t.tlsConfig())
		if err = secure.HandshakeContext(ctx); err != nil {
			return connection(err)
		}
		conn = secure
	}
	switch t.Type {
	case "redis":
		return t.ping(conn, password)
	case "amqp":
		broker, err := amqp.Open(conn, amqp.Config{SASL: []amqp.Authentication{&amqp.PlainAuth{Username: t.Username, Password: password}}, Vhost: t.VHost, Locale: "en_US", FrameSize: 131072})
		if err != nil {
			var denied *amqp.Error
			if errors.As(err, &denied) && denied.Code == amqp.AccessRefused {
				return failure{authentication, "AMQP rejected the credentials"}
			}
			return errors.New("AMQP handshake failed. Check credentials and virtual host")
		}
		defer broker.CloseDeadline(deadline)
		channel, err := broker.Channel()
		if err != nil {
			return errors.New("AMQP channel open failed")
		}
		if channel.Close() != nil {
			return errors.New("AMQP channel close failed")
		}
		return nil
	}
	return errors.New("Unknown protocol")
}

// The only permitted RESP commands have single-line, fixed positive replies.
func (t Target) ping(conn net.Conn, password string) error {
	reader := bufio.NewReaderSize(conn, 1024)
	send := func(expected string, parts ...string) bool {
		var b strings.Builder
		fmt.Fprintf(&b, "*%d\r\n", len(parts))
		for _, p := range parts {
			fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(p), p)
		}
		if _, err := conn.Write([]byte(b.String())); err != nil {
			return false
		}
		line, err := reader.ReadSlice('\n')
		return err == nil && string(line) == "+"+expected+"\r\n"
	}
	if password != "" {
		args := []string{"AUTH"}
		if t.Username != "" {
			args = append(args, t.Username)
		}
		if !send("OK", append(args, password)...) {
			return failure{authentication, "Redis authentication failed"}
		}
	}
	if t.Database != "" && !send("OK", "SELECT", t.Database) {
		return errors.New("Redis database selection failed")
	}
	if !send("PONG", "PING") {
		return errors.New("Redis PING did not return PONG. Check authentication")
	}
	return nil
}
