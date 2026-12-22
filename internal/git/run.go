// Package git inspects local repositories with the installed Git. It runs a
// fixed set of read-only commands and never contacts a remote.
package git

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var (
	ErrUnavailable = errors.New("Git is not installed or not on the PATH of StackPilot")
	ErrTimeout     = errors.New("Git did not finish in time")
	ErrUntrusted   = errors.New("Git refuses this repository because another user owns it. Review its ownership or safe.directory yourself")
	ErrFailed      = errors.New("Git could not read this repository")
	errNone        = errors.New("not a repository")
)

// runner executes Git without a shell. The slots bound all repositories.
type runner struct {
	path  string
	slots chan struct{}
	limit time.Duration
	env   []string
}

// Relative PATH entries are skipped, so a project cannot supply its own git.
func locate() string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		file := filepath.Join(dir, "git")
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return file
		}
	}
	return ""
}

// settings disable everything in a repository's configuration that could run
// a program, open a connection or write to the repository during inspection.
var settings = [][2]string{
	{"core.fsmonitor", "false"},
	{"core.hooksPath", "/dev/null"},
	{"core.pager", "cat"},
	{"core.quotePath", "false"},
	{"core.sshCommand", "false"},
	{"credential.helper", ""},
	{"diff.external", ""},
	{"diff.autoRefreshIndex", "false"},
	{"diff.submodule", "short"},
	{"gc.auto", "0"},
	{"maintenance.auto", "false"},
	{"log.showSignature", "false"},
	{"protocol.allow", "never"},
	{"safe.bareRepository", "explicit"},
	{"color.ui", "false"},
}

func newRunner(parallel int) *runner {
	r := &runner{path: locate(), slots: make(chan struct{}, parallel), limit: 10 * time.Second}
	// Git keeps the developer's own configuration, including safe.directory.
	// Variables such as GIT_DIR must not redirect the inspection.
	for _, key := range []string{"HOME", "PATH", "XDG_CONFIG_HOME", "USER", "LOGNAME", "TMPDIR"} {
		if v, ok := os.LookupEnv(key); ok {
			r.env = append(r.env, key+"="+v)
		}
	}
	r.env = append(r.env, "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS=", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1",
		"GIT_ALLOW_PROTOCOL=", "GIT_PAGER=cat", "GIT_EXTERNAL_DIFF=", "GIT_LITERAL_PATHSPECS=1", "GIT_ATTR_NOSYSTEM=1")
	return r
}

// sink keeps a bounded prefix and lets the command finish or fail on a pipe.
type sink struct {
	bytes.Buffer
	limit int
	full  bool
}

func (s *sink) Write(p []byte) (int, error) {
	if room := s.limit - s.Len(); len(p) > room {
		s.Buffer.Write(p[:max(0, room)])
		s.full = true
		return len(p), nil
	}
	return s.Buffer.Write(p)
}

// run returns at most limit bytes. Extra settings use environment variables,
// because names of filter drivers can contain any character.
func (r *runner) run(ctx context.Context, dir string, limit int, extra [][2]string, args ...string) ([]byte, bool, error) {
	if r.path == "" {
		return nil, false, ErrUnavailable
	}
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	call, cancel := context.WithTimeout(ctx, r.limit)
	defer cancel()
	cmd := exec.CommandContext(call, r.path, append([]string{"--no-pager", "--no-replace-objects"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append([]string{}, r.env...)
	all := append(append([][2]string{}, settings...), extra...)
	cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(all)))
	for i, s := range all {
		n := strconv.Itoa(i)
		cmd.Env = append(cmd.Env, "GIT_CONFIG_KEY_"+n+"="+s[0], "GIT_CONFIG_VALUE_"+n+"="+s[1])
	}
	out, problem := &sink{limit: limit}, &sink{limit: 4096}
	cmd.Stdout, cmd.Stderr = out, problem
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	switch text := problem.String(); {
	case err == nil:
		return out.Bytes(), out.full, nil
	case ctx.Err() != nil:
		return nil, false, ctx.Err()
	case call.Err() != nil:
		return nil, false, ErrTimeout
	case strings.Contains(text, "dubious ownership"):
		return nil, false, ErrUntrusted
	case strings.Contains(text, "not a git repository"), strings.Contains(text, "must be run in a work tree"), strings.Contains(text, "cannot use bare repository"):
		return nil, false, errNone
	}
	return nil, false, ErrFailed // Git messages can quote paths and URLs.
}
