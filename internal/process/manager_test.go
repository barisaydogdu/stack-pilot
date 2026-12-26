package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"stackpilot/internal/events"
	"stackpilot/internal/filesystem"
)

// This test binary is also a foreground program with deterministic readiness.
func TestHelper(t *testing.T) {
	if len(os.Args) < 4 || os.Args[2] != "--" {
		return
	}
	mode := os.Args[3]
	switch mode {
	case "zero":
		os.Exit(0)
	case "error":
		fmt.Fprint(os.Stderr, "early failure")
		os.Exit(17)
	case "noise":
		for range 128 {
			fmt.Print(strings.Repeat("x", 32768))
			fmt.Fprint(os.Stderr, strings.Repeat("y", 32768))
		}
		fmt.Print("out-end")
		fmt.Fprint(os.Stderr, "err-end\nTOKEN=hide-me\n", os.Getenv("TEST_SECRET"), " local-api-credential")
	case "tree", "orphan":
		child := exec.Command(os.Args[0], "-test.run=^TestHelper$", "--", "ignore")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(2)
		}
		for {
			if _, err := os.Stat("ready-ignore"); err == nil {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if mode == "orphan" {
			os.Exit(0)
		}
	case "ignore":
		signal.Ignore(unix.SIGTERM)
	}
	term := make(chan os.Signal, 1)
	if mode != "ignore" {
		signal.Notify(term, unix.SIGTERM)
	}
	if err := os.WriteFile("ready-"+mode, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		os.Exit(3)
	}
	select {
	case <-term:
	case <-time.After(30 * time.Second):
		os.Exit(4)
	}
	fmt.Print("graceful")
	os.Exit(0)
}

func manager(t *testing.T) (*Manager, Config) {
	t.Helper()
	if err := EnableSubreaper(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	roots, err := filesystem.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The race runtime normally sleeps a second on clean exit.
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	t.Setenv("TEST_SECRET", "sensitive-value")
	m := New(roots, 300*time.Millisecond, 2, "local-api-credential")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := m.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	return m, Config{ID: "test", Workspace: "ws", Mode: "local", Directory: dir, Executable: exe, Arguments: []string{"-test.run=^TestHelper$", "--", "serve"}, Enabled: true, Trusted: true}
}

func act(ctx context.Context, m *Manager, c Config, action string) (string, error) {
	return m.Do(ctx, c, action, func(context.Context) (Config, error) { return c, nil })
}

func runAction(t *testing.T, m *Manager, c Config, action string) Status {
	t.Helper()
	if _, err := act(t.Context(), m, c, action); err != nil {
		t.Fatal(err)
	}
	return m.Status(c, true)
}

func until(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatal("deadline exceeded")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func ready(t *testing.T, c Config, mode string) int {
	t.Helper()
	var pid int
	until(t, func() bool {
		data, _ := os.ReadFile(filepath.Join(c.Directory, "ready-"+mode))
		pid, _ = strconv.Atoi(string(data))
		return pid > 1
	})
	return pid
}

func gone(t *testing.T, pid int) {
	t.Helper()
	if err := unix.Kill(pid, 0); err != unix.ESRCH {
		t.Fatalf("PID %d still present: %v", pid, err)
	}
}

func TestLifecycle(t *testing.T) {
	m, c := manager(t)
	ctx, cancel := context.WithCancel(t.Context())
	if _, err := act(ctx, m, c, "start"); err != nil {
		t.Fatal(err)
	}
	cancel()
	pid := ready(t, c, "serve")
	s := m.Status(c, true)
	group, err := unix.Getpgid(pid)
	if err != nil || group != pid || s.State != "running" || *s.PID != pid || *s.Group != pid {
		t.Fatal(s, err)
	}
	*s.PID = 0
	until(t, func() bool { return *m.Status(c, false).Uptime >= 1 })
	c.Arguments = append(c.Arguments, "literal arg", "")
	if !m.Status(c, false).RestartRequired {
		t.Fatal("edit not detected")
	}
	s = runAction(t, m, c, "restart")
	gone(t, pid)
	if s.State != "running" || *s.PID == pid || s.RestartRequired {
		t.Fatal(s)
	}
	pid = *s.PID
	until(t, func() bool { return ready(t, c, "serve") == pid })
	s = runAction(t, m, c, "stop")
	if s.State != "stopped" || !s.Requested || s.Forced || s.Stdout != "graceful" || s.Uptime != nil || s.PID != nil {
		t.Fatal(s)
	}
	gone(t, pid)
	runAction(t, m, c, "stop")
	if runAction(t, m, c, "restart").State != "running" {
		t.Fatal("restart stopped")
	}
}

func TestExitAndOutput(t *testing.T) {
	for _, mode := range []string{"zero", "error", "noise", "tree", "orphan", "ignore"} {
		t.Run(mode, func(t *testing.T) {
			m, c := manager(t)

			c.Arguments[2] = mode
			first := runAction(t, m, c, "start")
			switch mode {
			case "zero", "error":
				until(t, func() bool { return m.Status(c, false).ExitedAt != nil })
				s := m.Status(c, true)
				if mode == "zero" && (s.State != "exited" || *s.Code != 0) || mode == "error" && (s.State != "failed" || *s.Code != 17 || s.Stderr != "early failure" || s.Error == nil) {
					t.Fatal(s)
				}
			case "noise":
				ready(t, c, mode)
				until(t, func() bool {
					s := m.Status(c, true)
					return strings.HasSuffix(s.Stdout, "out-end") && strings.Contains(s.Stderr, "err-end")
				})
				s := m.Status(c, true)
				if len(s.Stdout) > capacity || len(s.Stderr) > capacity || strings.Contains(s.Stderr, "hide-me") || strings.Contains(s.Stderr, "sensitive-value") || strings.Contains(s.Stderr, "local-api-credential") {
					t.Fatal("invalid output retention")
				}
				runAction(t, m, c, "stop")
			case "tree", "ignore", "orphan":
				child := ready(t, c, "ignore")
				if mode != "orphan" {
					ready(t, c, mode)
					runAction(t, m, c, "stop")
				} else {
					until(t, func() bool { return m.Status(c, false).State == "exited" })
				}
				if !m.Status(c, false).Forced {
					t.Fatal("expected escalation")
				}
				gone(t, child)
				gone(t, *first.PID)
			}
		})
	}
}

func TestLaunchValidationAndIsolation(t *testing.T) {
	m, c := manager(t)
	for _, id := range []int{-1, 0, 1, unix.Getpgrp()} {
		if signalGroup(id, 0) == nil {
			t.Fatal(id)
		}
	}
	c.Executable = "./start.sh"
	c.Arguments = []string{"a b", "", "$HOME"}
	script := filepath.Join(c.Directory, "start.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s|%s|%s|%s' \"$PWD\" \"$1\" \"$2\" \"$3\""), 0600); err != nil {
		t.Fatal(err)
	}
	for _, exe := range []string{"./start.sh", "stackpilot-nonexistent-tool", "", "bad\x00name", "missing-dir"} {
		bad := c
		bad.Executable = exe
		if exe == "missing-dir" {
			bad.Directory += "/gone"
		}
		if _, err := act(t.Context(), m, bad, "start"); err == nil || m.Status(bad, false).State != "failed" {
			t.Fatal(exe)
		}
	}
	if err := os.Chmod(script, 0700); err != nil {
		t.Fatal(err)
	}
	runAction(t, m, c, "start")
	until(t, func() bool { return m.Status(c, false).State == "exited" })
	if got := m.Status(c, true).Stdout; got != c.Directory+"|a b||$HOME" {
		t.Fatal(got)
	}
}

func TestConcurrentLifecycle(t *testing.T) {
	m, c := manager(t)
	var started atomic.Int32
	var wg sync.WaitGroup
	parallel := func(actions ...string) {
		for i := range 20 {
			wg.Go(func() {
				outcome, err := act(t.Context(), m, c, actions[i%len(actions)])
				if err != nil {
					t.Error(err)
				}
				if outcome == "started" {
					started.Add(1)
				}
				_ = m.Status(c, true)
			})
		}
		wg.Wait()
	}
	parallel("start")
	if started.Load() != 1 {
		t.Fatal(started.Load())
	}
	ready(t, c, "serve")
	parallel("stop")
	parallel("start", "stop")
	parallel("restart", "stop")
	if err := m.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := act(t.Context(), m, c, "restart"); !errors.Is(err, ErrClosing) {
		t.Fatal(err)
	}
}

func TestIndependentStartsBounded(t *testing.T) {
	m, c := manager(t)
	var wg sync.WaitGroup
	var active, peak atomic.Int32
	barrier := make(chan struct{})
	for i := range 6 {
		wg.Go(func() {
			cfg := c
			cfg.ID = strconv.Itoa(i)
			calls := 0
			_, err := m.Do(t.Context(), cfg, "start", func(ctx context.Context) (Config, error) {
				calls++
				if calls == 2 {
					n := active.Add(1)
					for p := peak.Load(); p < n && !peak.CompareAndSwap(p, n); p = peak.Load() {
					}
					select {
					case <-barrier:
					case <-time.After(3 * time.Second):
						t.Error("blocked startup")
					}
					active.Add(-1)
				}
				return cfg, nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	until(t, func() bool { return peak.Load() >= 2 })
	close(barrier)
	wg.Wait()
	if peak.Load() != 2 {
		t.Fatal(peak.Load())
	}
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { other.Process.Kill(); other.Wait() }()
	if err := m.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := other.Process.Signal(unix.Signal(0)); err != nil {
		t.Fatal(err)
	}
}

func TestShutdownDuringRestart(t *testing.T) {
	m, c := manager(t)
	c.Arguments[2] = "ignore"
	runAction(t, m, c, "start")
	pid := ready(t, c, "ignore")
	done := make(chan error, 1)
	go func() { _, err := act(t.Context(), m, c, "restart"); done <- err }()
	until(t, func() bool { return m.Status(c, false).State == "restarting" })
	if err := m.CheckIdle(c.ID, ""); !errors.Is(err, ErrActive) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, ErrClosing) {
		t.Fatal(err)
	}
	gone(t, pid)
	if m.Status(c, false).State != "stopped" {
		t.Fatal(m.Status(c, false))
	}
}

func TestExitDuringStop(t *testing.T) {
	m, c := manager(t)
	c.Arguments[2] = "ignore"
	runAction(t, m, c, "start")
	pid := ready(t, c, "ignore")
	child, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Release()
	done := make(chan error, 1)
	go func() { _, err := act(t.Context(), m, c, "stop"); done <- err }()
	until(t, func() bool { return m.Status(c, false).State == "stopping" })
	if err := child.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	s := m.Status(c, false)
	if s.State != "stopped" || !s.Requested || s.Signal == nil {
		t.Fatal(s)
	}
	gone(t, pid)
}

func TestTenProcessesWithUnreadSubscriber(t *testing.T) {
	m, base := manager(t)
	sub := m.Logs.Hub.Subscribe(t.Context(), events.Filter{})
	defer sub.Close()
	configs := make([]Config, 10)
	for i := range configs {
		c := base
		c.ID = fmt.Sprintf("load-%d", i)
		c.Executable = "/bin/sh"
		c.Arguments = []string{"-c", `(echo "child stdout"; echo "child stderr" >&2); i=0; while [ "$i" -lt 1000 ]; do echo "INFO output $i"; i=$((i+1)); done; exec sleep 60`}
		configs[i] = c
		runAction(t, m, c, "start")
	}
	until(t, func() bool {
		for _, c := range configs {
			s := m.Status(c, true)
			if s.State != "running" || !strings.Contains(s.Stdout, "output 999") || !strings.Contains(s.Stderr, "child stderr") {
				return false
			}
		}
		return true
	})
	if got := len(m.Logs.Snapshot(events.Filter{}).Rows); got < 10000 {
		t.Fatal(got)
	}
	if _, n, _ := sub.Drain(); n == 0 {
		t.Fatal("expected subscriber overflow")
	}
	start := time.Now()
	for _, c := range configs {
		if s := runAction(t, m, c, "stop"); s.State != "stopped" {
			t.Fatal(s)
		}
	}
	t.Logf("ten sequential stops with unread subscriber: %s", time.Since(start))
}

func TestStopDuringContinuousOutput(t *testing.T) {
	m, c := manager(t)
	c.Executable = "/bin/sh"
	c.Arguments = []string{"-c", `while true; do echo "INFO streaming"; done`}
	first := runAction(t, m, c, "start")
	until(t, func() bool { return len(m.Logs.Snapshot(events.Filter{}).Rows) > 300 })
	next := runAction(t, m, c, "restart")
	if first.Execution == next.Execution || next.State != "running" {
		t.Fatal("restart identity")
	}
	if s := runAction(t, m, c, "stop"); s.State != "stopped" {
		t.Fatal(s)
	}
}
