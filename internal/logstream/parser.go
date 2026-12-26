package logstream

import (
	"encoding/json"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

const MaxLine = 64 << 10
const mask = "[redacted]"

type Record struct {
	terminated  bool
	Name        string `json:"service_name"`
	Stream      string `json:"stream"`
	Level       string `json:"level"`
	Message     string `json:"message"`
	Original    string `json:"original,omitempty"`
	Structured  bool   `json:"structured,omitempty"`
	Source      string `json:"source_timestamp,omitempty"`
	Request     string `json:"request_id,omitempty"`
	Trace       string `json:"trace_id,omitempty"`
	Correlation string `json:"correlation_id,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
	Dropped     uint64 `json:"dropped,omitempty"`
}

func (r *Record) Text() string {
	if r.Original != "" {
		return r.Original
	}
	return r.Message
}

var (
	controls      = regexp.MustCompile("\x1b(?:\\[[0-?]*[ -/]*[@-~]|\\][^\x07\x1b]*(?:\x07|\x1b\\\\)?)|[\\x00-\\x08\\x0b-\\x1f\\x7f-\\x9f]")
	sensitive     = regexp.MustCompile(`(?i)passw(or)?d|token|secret|api[_-]?key|credential|auth(orization)?$|cookie|session[_-]?id|private[_-]?key|database[_-]?url`)
	envAssignment = regexp.MustCompile(`^[A-Z_][A-Z_0-9]*=.*$`)
	assignment    = regexp.MustCompile(`(?i)(?:[\w.-]*(?:passw(or)?d|token|secret|api[_-]?key|credential|authorization|cookie|session[_-]?id|private[_-]?key|database[_-]?url)["']?\s*[:=]|bearer\s+|[a-z]+://[^\s/]+:[^\s/]*@)[^\n]*`)
	jwt           = regexp.MustCompile(`eyJ[\w-]+\.[\w-]+\.[\w-]+`)
	tokens        = regexp.MustCompile(`(?i)(?:^|\s)(request_?id|trace_?id|correlation_?id|level|severity|time|timestamp|msg|message)=("(?:[^"\\]|\\.)*"|[^\s]+)`)
	prefix        = regexp.MustCompile(`(?i)^(?:\d{4}[-/]\d\d[-/]\d\d[T ])?(?:\d\d:\d\d:\d\d[.0-9+Z:-]*\s+)?\[?(trace|debug|info|warn(?:ing)?|error|fatal)\b`)
)

// Parser masks known secrets. Values registered later apply to new lines.
type Parser struct {
	secrets atomic.Pointer[strings.Replacer]
	mu      sync.Mutex
	known   map[string]bool
}

// Shorter values would mask unrelated text.
const minSecret = 4
const maxSecrets = 4096

// Protect adds resolved secrets of managed processes. Values stay in memory.
func (p *Parser) Protect(values []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	size := len(p.known)
	add := func(s string) {
		if len(s) >= minSecret && len(p.known) < maxSecrets {
			p.known[s] = true
		}
	}
	for _, v := range values {
		add(v)
		add(url.QueryEscape(v))
		if strings.ContainsAny(v, "\n\r") {
			for _, line := range strings.FieldsFunc(v, func(r rune) bool { return r == '\n' || r == '\r' }) {
				if len(line) >= 8 {
					add(line)
				}
			}
		}
	}
	if len(p.known) != size {
		p.build()
	}
}

func (p *Parser) build() {
	list := make([]string, 0, len(p.known))
	for s := range p.known {
		list = append(list, s)
	}
	// Prefer the longest match when one secret contains another.
	slices.SortFunc(list, func(a, b string) int { return len(b) - len(a) })
	var pairs []string
	for _, s := range list {
		pairs = append(pairs, s, mask)
	}
	p.secrets.Store(strings.NewReplacer(pairs...))
}

func NewParser(secrets ...string) *Parser {
	p := &Parser{known: map[string]bool{}}
	for _, item := range os.Environ() {
		name, value, _ := strings.Cut(item, "=")
		if strings.HasPrefix(name, "STACKPILOT_HEALTH_") || sensitive.MatchString(name) || strings.Contains(strings.ToLower(name), "key") {
			secrets = append(secrets, value)
		}
	}
	for _, s := range secrets {
		if s != "" {
			p.known[s] = true
		}
	}
	p.build()
	return p
}

func (p *Parser) clean(s string) string {
	s = strings.ToValidUTF8(s, "�")
	if controls.MatchString(s) {
		s = controls.ReplaceAllString(s, "")
	}
	s = p.secrets.Load().Replace(s)
	if strings.Contains(s, "eyJ") {
		s = jwt.ReplaceAllString(s, mask)
	}
	if strings.ContainsAny(s, "=: ") {
		s = assignment.ReplaceAllString(s, mask)
	}
	return s
}

func (p *Parser) scrub(v any, depth int) any {
	if depth > 32 {
		return "[depth limit]"
	}
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			k = p.clean(k)
			if sensitive.MatchString(k) {
				out[k] = mask
			} else {
				out[k] = p.scrub(item, depth+1)
			}
		}
		return out
	case []any:
		for i, item := range x {
			x[i] = p.scrub(item, depth+1)
		}
	case string:
		return p.clean(x)
	}
	return v
}

func level(s string) string {
	switch l := strings.ToLower(s); l {
	case "trace", "debug", "info", "warn", "error", "fatal":
		return l
	case "warning":
		return "warn"
	}
	return "unknown"
}

func (r *Record) field(key, value string) {
	switch strings.ToLower(key) {
	case "message", "msg":
		if value != "" {
			r.Message = value
		}
	case "level", "severity":
		r.Level = level(value)
	case "time", "timestamp", "ts":
		r.Source = value
	case "request_id", "requestid":
		r.Request = value
	case "trace_id", "traceid":
		r.Trace = value
	case "correlation_id", "correlationid":
		r.Correlation = value
	}
}

func clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// Original is the sole stored representation of structured fields. Decode it
// on demand in the inspector. Never retain the input object or raw bytes.
func (p *Parser) Parse(line string, truncated bool) Record {
	if len(line) > MaxLine {
		line = line[:MaxLine]
		truncated = true
	}
	// Strip terminal decoration before attempting JSON, including colored JSON.
	line = controls.ReplaceAllString(line, "")
	plain := strings.TrimSpace(line)
	r := Record{Level: "unknown", Truncated: truncated}
	if strings.HasPrefix(plain, "{") && json.Valid([]byte(plain)) {
		var fields map[string]any
		d := json.NewDecoder(strings.NewReader(plain))
		d.UseNumber()
		if d.Decode(&fields) == nil {
			fields = p.scrub(fields, 0).(map[string]any)
			b, _ := json.Marshal(fields)
			r.Original = string(b)
			r.Structured = true
			for k, v := range fields {
				switch a := v.(type) {
				case string:
					r.field(k, a)
				case json.Number:
					r.field(k, a.String())
				}
			}
			if r.Message == "" {
				r.Message = r.Original
				r.Original = ""
			}
		}
	}
	if !r.Structured {
		text := p.clean(line)
		if envAssignment.MatchString(text) {
			text = mask
		}
		r.Message = text
		if m := prefix.FindStringSubmatch(text); m != nil {
			r.Level = level(m[1])
		}
		if strings.Contains(text, "=") {
			for _, m := range tokens.FindAllStringSubmatch(text, 64) {
				r.field(m[1], strings.Trim(m[2], "\""))
			}
			if text != r.Message {
				r.Original = text
			}
		}
	}
	if len(r.Request) > 512 {
		r.Request = ""
	}
	if len(r.Trace) > 512 {
		r.Trace = ""
	}
	if len(r.Correlation) > 512 {
		r.Correlation = ""
	}
	if len(r.Source) > 512 {
		r.Source = ""
	}
	if len(r.Text()) > MaxLine {
		r.Message = strings.Clone(clip(r.Text(), MaxLine))
		r.Original = ""
		r.Structured = false
		r.Truncated = true
	}
	return r
}
