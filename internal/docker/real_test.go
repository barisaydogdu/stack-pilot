package docker_test

import (
	"context"
	"crypto/rand"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"stackpilot/internal/docker"
	"stackpilot/internal/events"
	"stackpilot/internal/logstream"
)

// TestRealEngine is opt-in. It uses an image that is already present, creates
// one uniquely named and labelled container, and removes only that ID.
// STACKPILOT_DOCKER_INTEGRATION=1 go test ./internal/docker -run RealEngine -v
func TestRealEngine(t *testing.T) {
	if os.Getenv("STACKPILOT_DOCKER_INTEGRATION") != "1" {
		t.Skip("set STACKPILOT_DOCKER_INTEGRATION=1 to use a real Docker Engine")
	}
	image := os.Getenv("STACKPILOT_DOCKER_TEST_IMAGE")
	if image == "" {
		image = "busybox:1.37"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	home, _ := os.UserHomeDir()
	sockets := docker.Sockets(os.Getenv("STACKPILOT_DOCKER_SOCKET"), home)
	at := slices.IndexFunc(sockets, func(path string) bool {
		conn, err := net.Dial("unix", path)
		if err == nil {
			conn.Close()
		}
		return err == nil
	})
	if at < 0 {
		t.Skip("no reachable Docker socket")
	}
	api, err := client.New(client.WithHost("unix://" + sockets[at]))
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	if _, err = api.ImageInspect(ctx, image); err != nil {
		t.Skipf("image %s is not present. This test never pulls images", image)
	}
	port := network.MustParsePort("8080/tcp")
	created, err := api.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: "stackpilot-test-" + strings.ToLower(rand.Text()),
		Config: &container.Config{Image: image, Labels: map[string]string{"stackpilot.test": "true"}, Env: []string{"TEST_SECRET=env-secret"},
			Cmd:          []string{"sh", "-c", "echo out-line; echo err-line >&2; mkdir -p /tmp/www; exec httpd -f -p 8080 -h /tmp/www"},
			ExposedPorts: network.PortSet{port: {}}},
		HostConfig: &container.HostConfig{PortBindings: network.PortMap{port: {{HostIP: netip.MustParseAddr("127.0.0.1")}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := api.ContainerRemove(ctx, created.ID, client.ContainerRemoveOptions{Force: true}); err != nil {
			t.Errorf("remove the test container %s manually: %v", created.ID, err)
		}
	})
	logs := logstream.New(events.New(), logstream.Defaults)
	m := docker.New(logs, sockets[at:at+1])
	saved := &store{}
	m.Start(saved)
	defer func() { _ = m.Close(context.Background()) }()
	info, err := m.Inspect(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	one := 1
	target := docker.Target{Service: "s", Workspace: "w", Name: "Real", Engine: info.Engine, Container: info.ID, Enabled: true, Managed: true, Logs: true, StopTimeout: &one}
	saved.set(target)
	if err = m.Sync(ctx, target); err != nil {
		t.Fatal(err)
	}
	do := func(action, want string) {
		t.Helper()
		if result, err := m.Do(ctx, target, action, "", func(context.Context) (docker.Target, error) { return target, nil }); err != nil || result != want {
			t.Fatal(action, result, err)
		}
	}
	do("start", "started")
	do("start", "already_running")
	s := m.Status(target)
	if s.State != "running" || s.Ownership != "stackpilot" || len(s.Container.Ports) != 1 || s.Container.Ports[0].HostPort == 0 {
		t.Fatalf("%+v %+v", s, s.Container)
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(s.Container.Ports[0].HostPort))
	eventually(t, "published port", func() bool {
		conn, err := net.DialTimeout("tcp", address, time.Second)
		if err == nil {
			conn.Close()
		}
		return err == nil
	})
	for stream, text := range map[string]string{"stdout": "out-line", "stderr": "err-line"} {
		eventually(t, stream, func() bool {
			return slices.ContainsFunc(logs.Snapshot(events.Filter{Workspace: "w"}).Rows, func(e *events.Event) bool {
				r := e.Data.(*logstream.Record)
				return r.Stream == stream && r.Message == text
			})
		})
	}
	do("restart", "restarted")
	if again := m.Status(target); again.Execution == s.Execution {
		t.Fatal("restart kept the execution identity")
	}
	if _, err = api.ContainerRestart(ctx, created.ID, client.ContainerRestartOptions{Timeout: &one}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "external restart event", func() bool { return m.Status(target).Ownership == "pre_existing" })
	do("stop", "stopped")
	do("stop", "already_stopped")
	if _, err = m.Inspect(ctx, created.ID); err != nil {
		t.Fatal("stop removed the container", err)
	}
}
