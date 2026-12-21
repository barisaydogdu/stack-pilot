package logstream

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"stackpilot/internal/events"
)

const TailSize = 16 << 10
const queueBytes = 1 << 20

type line struct {
	text, stamp           string
	truncated, terminated bool
}

// Each pipe owns one framer and one worker. The pipe reader is the sole
// sender and closes the queue at EOF. Saturation never waits for consumers.
type Collector struct {
	store        *Store
	id           events.Identity
	name, stream string
	queue        chan line
	queued       atomic.Int64
	dropped      atomic.Uint64
	done         chan struct{}

	mu            sync.Mutex
	partial       []byte
	stamp         string
	truncated, cr bool
	drainBy       atomic.Int64
}

func (s *Store) Collect(id events.Identity, name, stream string) *Collector {
	c := &Collector{store: s, id: id, name: name, stream: stream, queue: make(chan line, 2048), done: make(chan struct{})}
	go c.consume()
	return c
}

func (c *Collector) Write(p []byte) (int, error) { return c.WriteAt(p, "") }

// WriteAt attaches a source timestamp supplied by the producer. A timestamp
// inside the application's own record takes precedence.
func (c *Collector) WriteAt(p []byte, stamp string) (int, error) {
	n := len(p)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.partial) == 0 {
		c.stamp = stamp
	}
	for len(p) > 0 {
		if c.cr {
			c.cr = false
			if p[0] == '\n' {
				p = p[1:]
				continue
			}
		}
		i := bytes.IndexAny(p, "\r\n")
		if i < 0 {
			i = len(p)
		}
		c.extend(p[:i])
		p = p[i:]
		if len(p) > 0 {
			c.cr = p[0] == '\r'
			c.emit(true)
			p = p[1:]
		}
	}
	return n, nil
}

func (c *Collector) extend(p []byte) {
	// Keep a prefix and rolling suffix for huge progress lines, including
	// diagnostics from commands that never write a newline.
	space := MaxLine - len(c.partial)
	c.partial = append(c.partial, p[:min(space, len(p))]...)
	if len(p) <= space {
		return
	}
	c.truncated = true
	p = p[space:]
	tail := c.partial[MaxLine-TailSize:]
	if len(p) > TailSize {
		p = p[len(p)-TailSize:]
	}
	copy(tail, tail[len(p):])
	copy(tail[TailSize-len(p):], p)
}

func (c *Collector) emit(terminated bool) {
	size := int64(len(c.partial))
	if c.queued.Add(size) <= queueBytes {
		select {
		case c.queue <- line{string(c.partial), c.stamp, c.truncated, terminated}:
			c.partial = c.partial[:0]
			c.truncated = false
			return
		default:
		}
	}
	c.queued.Add(-size)
	c.dropped.Add(1)
	c.partial = c.partial[:0]
	c.truncated = false
}

func (c *Collector) Finish() {
	c.mu.Lock()
	if len(c.partial) > 0 {
		c.emit(false)
	}
	c.partial = nil
	c.drainBy.Store(time.Now().Add(300 * time.Millisecond).UnixNano())
	close(c.queue)
	c.mu.Unlock()
	<-c.done
	c.queue = nil
}

func (c *Collector) report() {
	if n := c.dropped.Swap(0); n > 0 {
		c.store.Append(c.id, Record{Name: c.name, Stream: "system", Level: "warn", Message: fmt.Sprintf("%d %s lines lost before retention", n, c.stream), Dropped: n})
		c.store.Hub.Publish(c.id, "logs.dropped", map[string]any{"reason": "ingestion", "count": n}, 128)
	}
}

func (c *Collector) consume() {
	defer close(c.done)
	var processed int
	for l := range c.queue {
		c.queued.Add(-int64(len(l.text)))
		if until := c.drainBy.Load(); until != 0 && time.Now().UnixNano() > until && len(c.queue) > 0 {
			c.dropped.Add(1)
			continue
		}
		r := c.store.Parser.Parse(l.text, l.truncated)
		r.terminated = l.terminated
		r.Stream = c.stream
		r.Name = c.name
		if r.Source == "" {
			r.Source = l.stamp
		}
		c.store.Append(c.id, r)
		processed++
		if len(c.queue) == 0 || processed%512 == 0 {
			c.report()
		}
	}
	c.report()
}

func suffix(s string) string {
	if len(s) > TailSize {
		return strings.Clone(strings.ToValidUTF8(s[len(s)-TailSize:], ""))
	}
	return s
}

// Reconstruct Phase 3 diagnostics on demand from the retained entries. The
// only uncommitted text is the current partial line, sanitized before use.
func (c *Collector) Text() string {
	c.mu.Lock()
	partial, truncated := string(c.partial), c.truncated
	c.mu.Unlock()
	var text string
	if partial != "" {
		r := c.store.Parser.Parse(partial, truncated)
		text = r.Text()
	}
	var parts []string
	size := len(text)
	c.store.mu.Lock()
	if b := c.store.services[c.id.Service]; b != nil {
		for item := b.rows.Back(); item != nil && size < TailSize; item = item.Prev() {
			e := item.Value.(*row).event
			if e.Execution != c.id.Execution {
				break
			}
			r := e.Data.(*Record)
			if r.Stream != c.stream {
				continue
			}
			if r.terminated {
				parts = append(parts, "\n")
				size++
			}
			parts = append(parts, r.Text())
			size += len(r.Text())
		}
	}
	c.store.mu.Unlock()
	var out strings.Builder
	for i := len(parts) - 1; i >= 0; i-- {
		out.WriteString(parts[i])
	}
	out.WriteString(text)
	return suffix(out.String())
}
