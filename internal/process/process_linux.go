package process

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"stackpilot/internal/command"
	"stackpilot/internal/environment"
	"stackpilot/internal/events"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/logstream"
	"stackpilot/internal/procfs"
)

// StackPilot is the nearest reaper for orphaned grandchildren. Never wait
// for arbitrary children: each monitor owns just one private process group.
func EnableSubreaper() error {
	return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)
}

func launch(roots filesystem.Roots, c Config, logs *logstream.Store, id events.Identity) (*run, error) {
	if os.Geteuid() == 0 {
		return nil, errors.New("Run StackPilot as an unprivileged user")
	}
	if !command.ValidExecutable(c.Executable) {
		return nil, errors.New("Check the saved executable")
	}
	for _, arg := range c.Arguments {
		if strings.ContainsAny(arg, "\x00\r\n") {
			return nil, errors.New("Check the saved arguments")
		}
	}
	root, canonical, err := roots.Open(c.Directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if canonical != c.Directory {
		return nil, errors.New("Project directory changed. Review its location before starting")
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, filesystem.ErrDenied
	}
	defer dir.Close()
	cmd := exec.Command(c.Executable, c.Arguments...)
	// chdir happens before exec and before the CLOEXEC directory fd closes.
	cmd.Dir = "/proc/self/fd/" + strconv.Itoa(int(dir.Fd()))
	if c.Resolve == nil {
		for k, v := range environment.Inherit(os.Environ(), "") {
			c.Environment = append(c.Environment, k+"="+v)
		}
	}
	// The slice belongs to this command. os.Setenv is never involved.
	cmd.Env = slices.DeleteFunc(slices.Clone(c.Environment), func(entry string) bool { return strings.HasPrefix(entry, "PWD=") })
	cmd.Env = append(cmd.Env, "PWD="+canonical)
	if path, ok := lookup(cmd.Env, "PATH"); ok && !strings.Contains(c.Executable, "/") {
		// exec.Command searched the backend's PATH. Use the one the child gets.
		cmd.Path, cmd.Err = search(c.Executable, path)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	out, err := openStream(logs, id, c.Name, "stdout")
	if err != nil {
		return nil, err
	}
	errOut, err := openStream(logs, id, c.Name, "stderr")
	if err != nil {
		out.writer.Close()
		out.finish()
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = out.writer, errOut.writer
	err = cmd.Start()
	out.writer.Close()
	errOut.writer.Close()
	if err != nil {
		out.finish()
		errOut.finish()
		switch {
		case errors.Is(err, exec.ErrNotFound):
			return nil, fmt.Errorf("Executable %q was not found in the service PATH. Start StackPilot from your development terminal or use an absolute path", c.Executable)
		case errors.Is(err, os.ErrNotExist):
			return nil, fmt.Errorf("Cannot find %q or its interpreter in the project environment", c.Executable)
		case errors.Is(err, os.ErrPermission):
			return nil, fmt.Errorf("StackPilot does not have permission to execute %q", c.Executable)
		}
		return nil, err
	}
	// The child is not reaped yet, so its PID cannot belong to anyone else.
	leader, _ := procfs.Host.Stat(cmd.Process.Pid)
	return &run{cmd: cmd, stdout: out, stderr: errOut, stop: make(chan struct{}), done: make(chan struct{}), start: leader.Start}, nil
}

func lookup(environ []string, key string) (string, bool) {
	for _, entry := range environ {
		if value, ok := strings.CutPrefix(entry, key+"="); ok {
			return value, true
		}
	}
	return "", false
}

// search finds a program in the resolved PATH. Empty and relative entries are
// skipped, as exec.LookPath refuses them too.
func search(name, path string) (string, error) {
	var denied error
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		file := filepath.Join(dir, name)
		info, err := os.Stat(file)
		if err != nil || info.IsDir() {
			continue
		}
		if unix.Access(file, unix.X_OK) == nil {
			return file, nil
		}
		denied = os.ErrPermission
	}
	if denied != nil {
		return name, denied
	}
	return name, exec.ErrNotFound
}

func signalGroup(id int, sig unix.Signal) error {
	if id <= 1 || id == unix.Getpgrp() {
		return errors.New("Refusing to signal an unsafe process group")
	}
	err := unix.Kill(-id, sig)
	if errors.Is(err, unix.ESRCH) {
		return nil
	}
	return err
}

// Observe exit without reaping. Until the monitor calls Wait the leader's
// identity stays pinned, even if a stop races a natural exit.
func observe(pid int, ready chan<- error) {
	for {
		var info unix.Siginfo
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if err != unix.EINTR {
			ready <- err
			return
		}
	}
}

// After Wait, a live or unreaped adopted child pins the PGID. ECHILD
// permanently ends our permission to signal that group.
func (m *Manager) reap(cmd *exec.Cmd) (bool, error) {
	m.reapMu.Lock()
	defer m.reapMu.Unlock()
	// waitid has reported exit, and both writers are files. Wait cannot
	// block on a running process or inherited output descriptors here.
	if cmd.ProcessState == nil {
		_ = cmd.Wait()
		if cmd.ProcessState == nil {
			return false, errors.New("Lost process ownership")
		}
	}
	group := cmd.Process.Pid
	for {
		// A new session could acquire the numeric ID between the final reap
		// and our next wait. Peek first, then reject any replacement leader.
		// Other monitors cannot reap a new leader during this check.
		var info unix.Siginfo
		err := unix.Waitid(unix.P_PGID, group, &info, unix.WEXITED|unix.WNOWAIT|unix.WNOHANG, nil)
		if err == unix.EINTR {
			continue
		}
		if err == unix.ECHILD {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if _, err = unix.Getpgid(group); err == nil {
			return false, nil
		} else if err != unix.ESRCH {
			return false, err
		}

		pid, err := unix.Wait4(-group, nil, unix.WNOHANG, nil)
		if err == unix.EINTR {
			continue
		}
		if err == unix.ECHILD {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if pid == 0 {
			return true, nil
		}
	}
}

// Exactly one monitor owns signals, reaping, and escalation for this run.
func (m *Manager) monitor(e *entry, r *run) {
	defer m.wg.Done()
	pid := r.cmd.Process.Pid
	leader := make(chan error, 1)
	go observe(pid, leader)
	var exited <-chan error = leader
	var tick, force <-chan time.Time
	var stop <-chan struct{} = r.stop
	var problem error
	forced := false
	var ended time.Time

	signal := func(sig unix.Signal) error {
		m.signals <- struct{}{}
		defer func() { <-m.signals }()
		if exited != nil {
			group, err := unix.Getpgid(pid)
			if err != nil || group != pid {
				return errors.New("Could not confirm the owned process group")
			}
		}
		return signalGroup(pid, sig)
	}
	terminate := func() {
		if stop == nil {
			return
		}
		stop = nil
		problem = signal(unix.SIGTERM)
		force = time.After(m.timeout)
	}
monitor:
	for {
		select {
		case <-stop:
			terminate()
			continue
		case <-force:
			forced = true
			if err := signal(unix.SIGKILL); err != nil {
				problem = err
			}
			force = nil
			continue
		case err := <-exited:
			exited = nil
			ended = time.Now().UTC()
			if err != nil {
				_ = r.cmd.Wait()
				problem = errors.New("Lost process ownership")
				break monitor
			}
		case <-tick:
		}
		alive, err := m.reap(r.cmd)
		if err != nil {
			problem = err
			break
		}
		if !alive {
			break
		}
		m.mu.Lock()
		e.status.PID = nil
		if e.status.State != "restarting" {
			m.transition(e, "stopping")
		}
		m.mu.Unlock()
		terminate()
		tick = time.After(20 * time.Millisecond)
	}
	r.stdout.finish()
	r.stderr.finish()
	m.mu.Lock()
	defer m.mu.Unlock()
	defer close(r.done)
	s := &e.status
	defer m.changed(e, s.State)
	s.PID = nil
	s.ExitedAt = &ended
	s.Forced = forced
	s.Code, s.Signal = nil, nil
	if problem != nil {
		s.State = "unknown"
		s.Error = ptr("Could not verify process cleanup: " + problem.Error())
		return
	}
	s.Error = nil
	result := r.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if result.Signaled() {
		s.Signal = ptr(unix.SignalName(result.Signal()))
	} else if result.Exited() {
		s.Code = ptr(result.ExitStatus())
	}
	e.current = nil
	s.Group = nil
	switch {
	case s.Requested:
		if s.State != "restarting" {
			s.State = "stopped"
		}
	case result.Signaled():
		s.State = "failed"
		s.Error = ptr("Process exited unexpectedly on " + *s.Signal)
	case result.ExitStatus() != 0:
		s.State = "failed"
		s.Error = ptr(fmt.Sprintf("Process exited unexpectedly with code %d", result.ExitStatus()))
	default:
		s.State = "exited"
	}
	if forced && s.Error == nil {
		s.Error = ptr(fmt.Sprintf("Forced termination was required after %s", m.timeout))
	}
}
