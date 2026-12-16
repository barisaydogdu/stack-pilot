package process

import (
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

const capacity = 16 << 10

// One byte ring per stream. Writers never wait for the UI or a newline.
type tail struct {
	mu        sync.Mutex
	buf       [capacity]byte
	end, size int
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(p)
	if n > capacity {
		p = p[n-capacity:]
	}
	first := copy(t.buf[t.end:], p)
	copy(t.buf[:], p[first:])
	t.end = (t.end + len(p)) % capacity
	t.size = min(capacity, t.size+len(p))
	return n, nil
}

var assignment = regexp.MustCompile(`(?im)^[A-Za-z_][A-Za-z_0-9]*=.*$|(?i)(password|token|secret|api[_-]?key|authorization)\s*[:=].*`)
var sensitive = regexp.MustCompile(`(?i)password|token|secret|key|credential|auth|cookie`)

func redactor(secrets []string) *strings.Replacer {
	var pairs []string
	for _, secret := range secrets {
		if secret != "" {
			pairs = append(pairs, secret, "[redacted]")
		}
	}
	for _, item := range os.Environ() {
		name, value, _ := strings.Cut(item, "=")
		if value != "" && sensitive.MatchString(name) {
			pairs = append(pairs, value, "[redacted]")
		}
	}
	return strings.NewReplacer(pairs...)
}

func (t *tail) text(redact *strings.Replacer) string {
	t.mu.Lock()
	start := (t.end + capacity - t.size) % capacity
	data := append([]byte(nil), t.buf[start:start+min(t.size, capacity-start)]...)
	if len(data) < t.size {
		data = append(data, t.buf[:t.end]...)
	}
	t.mu.Unlock()
	s := assignment.ReplaceAllString(strings.ToValidUTF8(string(data), "�"), "[redacted]")
	s = redact.Replace(s)
	if len(s) > capacity {
		s = strings.ToValidUTF8(s[len(s)-capacity:], "")
	}
	return s
}

type stream struct {
	tail
	reader, writer *os.File
	done           chan struct{}
}

func openStream() (*stream, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	s := &stream{reader: r, writer: w, done: make(chan struct{})}
	go func() { defer close(s.done); _, _ = io.Copy(&s.tail, r) }()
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
