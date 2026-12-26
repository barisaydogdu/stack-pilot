package docker

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"

	"stackpilot/internal/events"
	"stackpilot/internal/logstream"
)

const historyLines = "500"

// follower collects one execution for one service. Its cursor survives a
// daemon reconnect, which prevents replaying retained lines.
type follower struct {
	execution string
	cancel    context.CancelFunc
	done      chan struct{}
	cancelled bool
	fetched   bool // set after a complete read of an execution that has ended
	problem   string

	mu     sync.Mutex
	cursor time.Time
}

func (f *follower) running() bool {
	select {
	case <-f.done:
		return false
	default:
		return true
	}
}

// followLocked aligns readers with registrations and the observed execution.
func (m *Manager) followLocked(e *entry) {
	want := map[string]Target{}
	if e.info != nil && e.info.execution() != "" && m.available.ok() && !m.closing {
		for _, t := range e.regs {
			if t.Logs {
				want[t.Service] = t
			}
		}
	}
	for id, f := range e.followers {
		if _, ok := want[id]; !ok {
			f.cancelled = true
			f.cancel()
			if !slices.ContainsFunc(e.regs, func(t Target) bool { return t.Service == id }) {
				delete(e.followers, id)
			}
		}
	}
	for id, t := range want {
		run := e.info.execution()
		prev := e.followers[id]
		next := &follower{execution: run, done: make(chan struct{})}
		if prev != nil && prev.execution == run {
			if prev.running() && !prev.cancelled || prev.fetched || prev.problem != "" {
				continue
			}
		} else if prev != nil {
			// The old reader drains to the end of its own execution first.
			time.AfterFunc(2*time.Second, prev.cancel)
		}
		ctx, cancel := context.WithCancel(m.ctx)
		next.cancel = cancel
		e.followers[id] = next
		api, info := m.api, *e.info
		m.wg.Go(func() {
			defer cancel()
			defer close(next.done)
			if prev != nil {
				select {
				case <-prev.done:
				case <-ctx.Done():
					return
				}
				if prev.execution == run {
					next.advance(prev.position(), time.Time{})
				}
			}
			m.collect(ctx, api, e, next, t, info)
		})
	}
}

func (f *follower) position() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.cursor }

// advance reports whether a line is new and moves the cursor.
func (f *follower) advance(at time.Time, resume time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if at.After(f.cursor) {
		f.cursor = at
	}
	return at.After(resume)
}

func (m *Manager) collect(ctx context.Context, api *client.Client, e *entry, f *follower, t Target, c Info) {
	resume := f.position()
	// The first output can precede the recorded start by a moment.
	since := c.Started.Add(-time.Second)
	if c.Previous != nil && c.Previous.After(since) {
		since = *c.Previous
	}
	if resume.After(since) {
		since = resume
	}
	id := events.Identity{Workspace: t.Workspace, Service: t.Service, Execution: f.execution}
	stream, err := api.ContainerLogs(ctx, c.ID, client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Timestamps: true, Follow: c.live(), Tail: historyLines,
		Since: fmt.Sprintf("%d.%09d", since.Unix(), since.Nanosecond()),
	})
	if err != nil {
		if ctx.Err() == nil && !client.IsErrConnectionFailed(err) && !errdefs.IsNotFound(err) {
			m.logProblem(e, f, id, t, err)
		}
		return
	}
	stop := context.AfterFunc(ctx, func() { stream.Close() })
	defer stop()
	defer stream.Close()
	line := func(out *logstream.Collector, chunk []byte) {
		stamp, text, ok := bytes.Cut(chunk, []byte(" "))
		at, err := time.Parse(time.RFC3339Nano, string(stamp))
		if !ok || err != nil {
			_, _ = out.Write(chunk)
			return
		}
		if f.advance(at, resume) {
			_, _ = out.WriteAt(text, at.UTC().Format(time.RFC3339Nano))
		}
	}
	if c.TTY {
		// A terminal merges both streams. Do not pretend to know the origin.
		out := m.logs.Collect(id, t.Name, "combined")
		defer out.Finish()
		err = split(stream, func(chunk []byte, first bool) {
			if first {
				line(out, chunk)
			} else {
				_, _ = out.Write(chunk)
			}
		})
	} else {
		stdout, stderr := m.logs.Collect(id, t.Name, "stdout"), m.logs.Collect(id, t.Name, "stderr")
		defer stdout.Finish()
		defer stderr.Finish()
		_, err = stdcopy.StdCopy(frames(func(p []byte) { line(stdout, p) }), frames(func(p []byte) { line(stderr, p) }), stream)
	}
	if ctx.Err() == nil && err == nil {
		m.mu.Lock()
		f.fetched = !c.live()
		m.mu.Unlock()
	}
}

// frames receives whole Docker frames. Each one starts with its timestamp.
type frames func([]byte)

func (f frames) Write(p []byte) (int, error) { f(p); return len(p), nil }

// split bounds memory for terminal output that has no frame headers.
func split(r io.Reader, emit func(chunk []byte, first bool)) error {
	b := bufio.NewReaderSize(r, 32<<10)
	first := true
	for {
		chunk, err := b.ReadSlice('\n')
		if len(chunk) > 0 {
			emit(chunk, first)
			first = chunk[len(chunk)-1] == '\n'
		}
		switch {
		case err == nil, errors.Is(err, bufio.ErrBufferFull):
		case errors.Is(err, io.EOF):
			return nil
		default:
			return err
		}
	}
}

func (m *Manager) logProblem(e *entry, f *follower, id events.Identity, t Target, err error) {
	message := "Container logs are unavailable. Check Docker Engine and retry"
	if errdefs.IsNotImplemented(err) || strings.Contains(err.Error(), "does not support reading") {
		message = "This container's logging driver does not support reading logs. Use a readable driver such as local or json-file"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if e.followers[t.Service] != f {
		return
	}
	m.change([]*entry{e}, func() { f.problem = message })
	m.logs.Append(id, logstream.Record{Name: t.Name, Stream: "system", Level: "warn", Message: message})
}
