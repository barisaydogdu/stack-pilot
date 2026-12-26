package process

import (
	"io"
	"os"
	"time"

	"stackpilot/internal/events"
	"stackpilot/internal/logstream"
)

const capacity = logstream.TailSize

type stream struct {
	*logstream.Collector
	reader, writer *os.File
	done           chan struct{}
}

func openStream(logs *logstream.Store, id events.Identity, name, streamName string) (*stream, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	s := &stream{Collector: logs.Collect(id, name, streamName), reader: r, writer: w, done: make(chan struct{})}
	go func() { defer close(s.done); _, _ = io.Copy(s.Collector, r); s.Finish() }()
	return s, nil
}

// An escaped daemon may retain a writer. Never let it hold up Wait.
func (s *stream) finish() {
	select {
	case <-s.done:
	case <-time.After(200 * time.Millisecond):
	}
	s.reader.Close()
	<-s.done
}
