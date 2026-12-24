package service

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"stackpilot/internal/environment"
)

var (
	errTerminalDirectory = errors.New("Check the saved project directory. It is missing, changed or outside the allowed folders")
	errTerminalDesktop   = errors.New("Start StackPilot from your Linux desktop session to open a terminal")
	errTerminalMissing   = errors.New("No supported terminal found. Install xdg-terminal-exec or a desktop terminal")
	errTerminalStart     = errors.New("Could not open a terminal. Check your desktop session and terminal settings")
)

// The request selects only a saved service. Never interpret the project name,
// directory, service command or environment as a terminal launch command.
func (m *Manager) openTerminal(ctx context.Context, id string) error {
	s, err := m.record(ctx, id)
	if err != nil {
		return err
	}
	root, path, err := m.roots.Open(s.Directory)
	if err != nil {
		return errTerminalDirectory
	}
	defer root.Close()
	if path != s.Directory || strings.ContainsAny(path, "\r\n") {
		return errTerminalDirectory
	}
	dir, err := root.Open(".")
	if err != nil {
		return errTerminalDirectory
	}
	defer dir.Close()
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errTerminalDesktop
	}
	for _, name := range []string{"xdg-terminal-exec", "ptyxis", "gnome-terminal", "kgx", "konsole", "xfce4-terminal", "x-terminal-emulator", "xterm"} {
		program, err := exec.LookPath(name)
		if err != nil || !filepath.IsAbs(program) {
			continue
		}
		var args []string
		switch name {
		case "xdg-terminal-exec":
			args = []string{"--dir=" + path}
		case "konsole":
			args = []string{"--workdir", path}
		case "ptyxis", "gnome-terminal", "kgx", "xfce4-terminal":
			args = []string{"--working-directory=" + path}
		}
		cmd := exec.Command(program, args...)
		cmd.Dir = "/proc/self/fd/" + strconv.Itoa(int(dir.Fd()))
		cmd.Env = []string{"PWD=" + path}
		for k, v := range environment.Inherit(os.Environ(), "developer") {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return errTerminalStart
		}
		// Desktop launchers can exit immediately or stay alive with the window.
		// Reap either kind without tying the user's terminal to the HTTP request.
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err != nil {
				return errTerminalStart
			}
		case <-time.After(500 * time.Millisecond):
		case <-ctx.Done():
		}
		return nil
	}
	return errTerminalMissing
}
