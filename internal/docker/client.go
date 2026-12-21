// Package docker manages explicitly registered containers on a local Docker
// Engine. It never creates, removes or reconfigures Docker resources.
package docker

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/moby/moby/client"
)

const callTimeout = 10 * time.Second

type Availability struct {
	State      string     `json:"state"`
	Message    string     `json:"message"`
	Version    string     `json:"engine_version,omitempty"`
	API        string     `json:"api_version,omitempty"`
	Containers *int       `json:"containers"`
	Running    *int       `json:"running"`
	CheckedAt  *time.Time `json:"checked_at"`
	engine     string
}

func (a Availability) ok() bool { return a.State == "available" }

var (
	unchecked   = Availability{State: "unknown", Message: "Docker has not been checked yet"}
	unreachable = Availability{State: "daemon_unreachable", Message: "Docker Engine is not reachable. Start Docker and retry"}
)

// Sockets lists local candidates in order of preference. An explicit setting
// disables the fallback. Remote DOCKER_HOST values are never used.
func Sockets(explicit, home string) []string {
	if explicit != "" {
		return []string{strings.TrimPrefix(explicit, "unix://")}
	}
	var paths []string
	if host, ok := strings.CutPrefix(os.Getenv("DOCKER_HOST"), "unix://"); ok {
		paths = append(paths, host)
	}
	paths = append(paths, "/var/run/docker.sock")
	if dir := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(dir) {
		paths = append(paths, filepath.Join(dir, "docker.sock"))
	}
	return append(paths, filepath.Join(home, ".docker/run/docker.sock"), filepath.Join(home, ".docker/desktop/docker.sock"))
}

// locate dials before the SDK is used, which distinguishes a missing socket,
// denied access and a stopped daemon without parsing error text.
func locate(ctx context.Context, paths []string) (string, Availability) {
	failure := Availability{State: "unavailable", Message: "Docker Engine was not found. No local Docker socket exists"}
	if len(paths) == 1 {
		failure.Message = "The configured Docker socket does not exist"
	}
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			return "", Availability{State: "configuration_error", Message: "STACKPILOT_DOCKER_SOCKET must be an absolute path to a local Unix socket"}
		}
		conn, err := new(net.Dialer).DialContext(ctx, "unix", path)
		if err == nil {
			conn.Close()
			return path, Availability{}
		}
		switch {
		case errors.Is(err, os.ErrNotExist):
		case errors.Is(err, os.ErrPermission):
			failure = Availability{State: "permission_denied", Message: "StackPilot does not have permission to access Docker"}
		case errors.Is(err, syscall.ENOTSOCK), errors.Is(err, syscall.EINVAL):
			failure = Availability{State: "configuration_error", Message: "The configured Docker path is not a usable Unix socket"}
		default:
			if failure.State != "permission_denied" {
				failure = unreachable
			}
		}
	}
	return "", failure
}

// connect replaces the shared client. A fresh client renegotiates the API
// version after an engine upgrade without racing requests on the old one.
func (m *Manager) connect(parent context.Context) error {
	m.connecting.Lock()
	defer m.connecting.Unlock()
	if a := m.Availability(); a.ok() {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	path, a := locate(ctx, m.sockets)
	var api *client.Client
	if path != "" {
		var err error
		if api, err = client.New(client.WithHost("unix://" + path)); err != nil {
			a = Availability{State: "configuration_error", Message: "The configured Docker socket is not valid"}
		} else if a, err = describe(ctx, api); err != nil {
			api.Close()
			api = nil
		}
	}
	if parent.Err() != nil {
		if api != nil {
			api.Close()
		}
		return parent.Err()
	}
	now := time.Now().UTC()
	a.CheckedAt = &now
	m.setAvailability(a, api)
	if !a.ok() {
		return unavailable(a)
	}
	return nil
}

func describe(ctx context.Context, api *client.Client) (Availability, error) {
	if _, err := api.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true}); err != nil {
		return unreachable, err
	}
	result, err := api.Info(ctx, client.InfoOptions{})
	if err != nil {
		return unreachable, err
	}
	info := result.Info
	if info.ID == "" || len(info.ID) > 256 {
		return Availability{State: "configuration_error", Message: "This engine does not report a stable identity"}, errors.New("missing engine identity")
	}
	return Availability{State: "available", Message: "Connected to the local Docker Engine", Version: label(info.ServerVersion), API: api.ClientVersion(),
		Containers: &info.Containers, Running: &info.ContainersRunning, engine: info.ID}, nil
}

func (m *Manager) Availability() Availability {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.available
}

// client returns the shared connection and tries once when it is down.
func (m *Manager) client(ctx context.Context) (*client.Client, string, error) {
	if m == nil {
		return nil, "", unavailable(Availability{State: "unavailable", Message: "Docker integration is not available"})
	}
	for range 2 {
		m.mu.Lock()
		api, a := m.api, m.available
		m.mu.Unlock()
		if a.ok() {
			return api, a.engine, nil
		}
		if err := m.connect(ctx); err != nil {
			return nil, "", err
		}
		m.Reconnect()
	}
	return nil, "", unavailable(unreachable)
}

// identify confirms which engine answers before a lifecycle request.
func identify(ctx context.Context, api *client.Client, want string) error {
	result, err := api.Info(ctx, client.InfoOptions{})
	if err != nil {
		return err
	}
	if result.Info.ID != want {
		return ErrEngine
	}
	return nil
}

// Refresh measures the connection for the settings page.
func (m *Manager) Refresh(ctx context.Context) Availability {
	api, _, err := m.client(ctx)
	if err != nil {
		return m.Availability()
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	a, err := describe(ctx, api)
	if err != nil {
		m.lost(api)
		return m.Availability()
	}
	now := time.Now().UTC()
	a.CheckedAt = &now
	return a
}
