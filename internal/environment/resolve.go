package environment

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"stackpilot/internal/endpoint"
)

// Value is one candidate for a key.
type Value struct {
	Key      string
	Text     *string
	Type     string
	Secret   string // reference ID
	Required bool
	Variable string // persisted definition, when one exists
}

// Layer groups candidates from one source. Later layers win.
type Layer struct {
	Source string
	Detail string
	Values []Value
}

// Vault reads secret values during resolution.
type Vault interface {
	Secret(id string) (string, error)
	Named(name string) (id string, ok bool)
	// Service resolves the current address behind a service reference.
	Service(ref endpoint.Reference) (string, *Problem)
}

// Problem describes unusable configuration without quoting any value.
type Problem struct {
	Code     string   `json:"code"`
	Key      string   `json:"key,omitempty"`
	Message  string   `json:"message"`
	Source   string   `json:"source,omitempty"`
	Scope    string   `json:"expected_scope,omitempty"`
	Action   string   `json:"action,omitempty"`
	Path     []string `json:"path,omitempty"`
	Blocking bool     `json:"blocking"`
}

type Candidate struct {
	Source string  `json:"source"`
	Detail string  `json:"detail,omitempty"`
	Type   string  `json:"type"`
	Value  *string `json:"value"`
	Masked bool    `json:"masked"`
}

// Entry is the sanitized view of one key. Value is null when it is masked or
// unresolved.
type Entry struct {
	Key        string      `json:"key"`
	Value      *string     `json:"value"`
	Source     string      `json:"source"`
	Detail     string      `json:"detail,omitempty"`
	Type       string      `json:"type"`
	Variable   string      `json:"variable_id,omitempty"`
	Sensitive  bool        `json:"sensitive"`
	Required   bool        `json:"required"`
	Status     string      `json:"status"`
	Overridden []string    `json:"overridden_sources"`
	History    []Candidate `json:"history"`
}

type Resolution struct {
	Entries  []Entry   `json:"variables"`
	Problems []Problem `json:"problems"`
	Files    []Source  `json:"files"`
	Hidden   int       `json:"inherited_system_count"`

	values map[string]string
	prints map[string][32]byte
	redact []string
	used   []Used
}

// Used is the winning definition of a configured key. Both texts may hold
// credentials, so they never leave the backend.
type Used struct {
	Key    string
	Source string
	Refs   []endpoint.Reference
	Text   string // empty when the value is unresolved
}

// Used lists the configured keys without inherited system values.
func (r *Resolution) Used() []Used { return r.used }

// Source reports one referenced file.
type Source struct {
	Path        string       `json:"path"`
	Required    bool         `json:"required"`
	State       string       `json:"state"`
	Count       int          `json:"variables"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// Privacy levels propagate through references.
const (
	public  = iota
	private // inherited host value outside the visible list
	secret
)

type candidate struct {
	Value
	layer  int
	source string
	detail string
}

type node struct {
	key string
	at  int
}

type outcome struct {
	text    string
	level   int
	problem *Problem
}

type resolver struct {
	keys  map[string][]candidate
	vault Vault
	memo  map[node]outcome
	stack []node
	steps int
}

func fail(code, message string) outcome {
	return outcome{problem: &Problem{Code: code, Message: message, Blocking: true}}
}

// at resolves the highest usable candidate strictly below limit.
func (r *resolver) at(key string, limit int) (int, outcome) {
	list := r.keys[key]
	i := min(limit, len(list)) - 1
	for i >= 0 && list[i].Text == nil && list[i].Secret == "" {
		i--
	}
	if i < 0 {
		return -1, outcome{}
	}
	n := node{key, i}
	if done, ok := r.memo[n]; ok {
		return i, done
	}
	if pos := slices.Index(r.stack, n); pos >= 0 {
		var path []string
		for _, item := range r.stack[pos:] {
			path = append(path, item.key)
		}
		path = append(path, key)
		return i, outcome{problem: &Problem{Code: "circular_reference", Message: "Circular reference " + strings.Join(path, " → "), Path: path, Blocking: true}}
	}
	if len(r.stack) >= maxDepth {
		return i, fail("expansion_limit", fmt.Sprintf("References nest deeper than %d levels", maxDepth))
	}
	r.stack = append(r.stack, n)
	c := list[i]
	var out outcome
	if c.Secret != "" {
		out = r.secret(c.Secret)
	} else {
		if c.Type == Interpolated {
			out = r.expand(c, *c.Text, 0)
		} else {
			out.text = *c.Text
		}
		if c.source == System && !shown(key) {
			out.level = max(out.level, private)
		}
		// A saved plain value was reviewed. Everything else is classified here.
		if (c.Type == Interpolated || c.Variable == "") && LooksSensitive(key, out.text) {
			out.level = secret
		}
	}
	r.stack = r.stack[:len(r.stack)-1]
	r.memo[n] = out
	return i, out
}

func (r *resolver) secret(id string) outcome {
	if r.vault == nil {
		return fail("secret_unavailable", "Secret storage is unavailable")
	}
	text, err := r.vault.Secret(id)
	if err != nil {
		return fail("secret_unavailable", err.Error())
	}
	return outcome{text: text, level: secret}
}

// matching returns the index of the brace that closes a reference body.
func matching(s string) int {
	depth := 1
	for i := 0; i < len(s); i++ {
		switch {
		case strings.HasPrefix(s[i:], "$${"):
			i += 2
			depth++
		case strings.HasPrefix(s[i:], "${"):
			i++
			depth++
		case s[i] == '}':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// expand supports ${NAME}, ${NAME:-default}, ${NAME-default}, ${secret.NAME}
// and ${services.KEY.FIELD}. $${ keeps a literal ${ and every other $ stays unchanged.
func (r *resolver) expand(c candidate, s string, depth int) outcome {
	if depth > maxDepth {
		return fail("expansion_limit", fmt.Sprintf("Default expressions nest deeper than %d levels", maxDepth))
	}
	var b strings.Builder
	level := public
	for s != "" {
		i := strings.Index(s, "${")
		if i < 0 {
			b.WriteString(s)
			break
		}
		if i > 0 && s[i-1] == '$' {
			b.WriteString(s[:i-1])
			b.WriteString("${")
			s = s[i+2:]
			continue
		}
		b.WriteString(s[:i])
		s = s[i+2:]
		end := matching(s)
		if end < 0 {
			return fail("invalid_expression", "Close the ${…} reference")
		}
		if r.steps++; r.steps > maxExpand {
			return fail("expansion_limit", "Too many references")
		}
		got := r.reference(c, s[:end], depth)
		if got.problem != nil {
			return got
		}
		b.WriteString(got.text)
		level = max(level, got.level)
		s = s[end+1:]
		if b.Len() > maxValue {
			return fail("expansion_limit", fmt.Sprintf("Resolved value exceeds %d KiB", maxValue>>10))
		}
	}
	if b.Len() > maxValue {
		return fail("expansion_limit", fmt.Sprintf("Resolved value exceeds %d KiB", maxValue>>10))
	}
	return outcome{text: b.String(), level: level}
}

func (r *resolver) reference(c candidate, body string, depth int) outcome {
	if ref, ok := strings.CutPrefix(body, "secret."); ok {
		if !ValidName(ref) {
			return fail("invalid_expression", "Use ${secret.NAME} for a secret")
		}
		if r.vault != nil {
			if id, found := r.vault.Named(ref); found {
				return r.secret(id)
			}
		}
		return fail("secret_missing", "Secret "+ref+" is not configured")
	}
	if strings.HasPrefix(body, "services.") {
		ref, ok := endpoint.Parse(body)
		if !ok {
			return fail("invalid_expression", "Use ${services.KEY.FIELD} or ${services.KEY.endpoints.KEY.FIELD}")
		}
		if r.vault == nil {
			return fail("endpoint_unresolved", "Service endpoints are unavailable")
		}
		text, problem := r.vault.Service(ref)
		return outcome{text: text, problem: problem}
	}
	key := body
	fallback, optional, orEmpty := "", false, false
	if i := strings.IndexAny(body, ":-"); i >= 0 {
		key = body[:i]
		if rest, ok := strings.CutPrefix(body[i:], ":-"); ok {
			fallback, optional, orEmpty = rest, true, true
		} else if rest, ok := strings.CutPrefix(body[i:], "-"); ok {
			fallback, optional = rest, true
		}
	}
	if !ValidName(key) || !optional && key != body {
		return fail("invalid_expression", "Use ${NAME}, ${NAME:-default} or ${NAME-default}")
	}
	limit := len(r.keys[key])
	if key == c.Key {
		// PATH=/tools:${PATH} extends the value from a lower source.
		limit = slices.IndexFunc(r.keys[key], func(x candidate) bool { return x.layer == c.layer })
	}
	found, out := r.at(key, limit)
	if out.problem != nil {
		return out
	}
	if found < 0 || orEmpty && out.text == "" {
		if optional {
			return r.expand(c, fallback, depth+1)
		}
		p := fail("undefined_reference", "Reference to undefined variable "+key)
		p.problem.Path = []string{c.Key, key}
		return p
	}
	return out
}

// Resolve applies precedence first and interpolation second.
func Resolve(layers []Layer, vault Vault) *Resolution {
	r := &resolver{keys: map[string][]candidate{}, vault: vault, memo: map[node]outcome{}}
	result := &Resolution{Entries: []Entry{}, Problems: []Problem{}, Files: []Source{}, values: map[string]string{}, prints: map[string][32]byte{}}
	configured := map[string]bool{}
	for i, layer := range layers {
		for _, v := range layer.Values {
			if v.Type == "" {
				v.Type = Plain
			}
			r.keys[v.Key] = append(r.keys[v.Key], candidate{v, i, layer.Source, layer.Detail})
			configured[v.Key] = configured[v.Key] || layer.Source != System
		}
	}
	keys := make([]string, 0, len(r.keys))
	for key := range r.keys {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		list := r.keys[key]
		won, out := r.at(key, len(list))
		if won < 0 {
			won = len(list) - 1
			for won > 0 && !list[won].Required {
				won--
			}
			out.problem = &Problem{Code: "missing_variable", Message: key + " is declared without a value"}
		}
		c := list[won]
		e := Entry{Key: key, Source: c.source, Detail: c.detail, Type: c.Type, Variable: c.Variable, Sensitive: out.level > public || c.Secret != "", Status: "ok", Overridden: []string{}, History: []Candidate{}}
		for i, other := range list {
			e.Required = e.Required || other.Required
			if i == won {
				continue
			}
			if i < won && (other.Text != nil || other.Secret != "") {
				e.Overridden = append(e.Overridden, other.source)
			}
			h := Candidate{Source: other.source, Detail: other.detail, Type: other.Type, Value: other.Text}
			h.Masked = other.Secret != "" || other.source == System && !shown(key) || other.Text != nil && other.Variable == "" && LooksSensitive(key, *other.Text)
			if h.Masked {
				h.Value = nil
			}
			e.History = append(e.History, h)
		}
		if out.problem == nil {
			if strings.ContainsRune(out.text, 0) || !utf8.ValidString(out.text) && c.source != System {
				out.problem = &Problem{Code: "invalid_value", Message: "The value contains unsupported characters", Blocking: true}
			}
		}
		if c.source != System {
			u := Used{Key: key, Source: c.source}
			if c.Type == Interpolated && c.Text != nil {
				u.Refs = ServiceReferences(*c.Text)
			}
			if out.problem == nil {
				u.Text = out.text
			}
			result.used = append(result.used, u)
		}
		if out.problem == nil {
			result.values[key] = out.text
			result.prints[key] = fingerprint(key, out.text)
			if out.level == secret {
				result.redact = append(result.redact, out.text)
				if ClientExposed(key) {
					result.Problems = append(result.Problems, Problem{Code: "client_exposed_secret", Key: key, Source: c.source, Message: key + " can be read by every browser user, but its value looks confidential", Action: "Keep credentials out of client-side variables"})
				}
			}
			if !e.Sensitive {
				e.Value = &out.text
			}
			if out.text == "" {
				e.Status = "empty"
			}
		} else {
			p := *out.problem
			p.Key, p.Source = key, c.source
			e.Status = "unresolved"
			if p.Code == "missing_variable" {
				e.Status = "missing"
				p.Blocking = e.Required
			} else if c.source == File && p.Code == "undefined_reference" {
				// The application's own loader may define this name. Leave it out.
				p.Blocking = e.Required
			}
			p.Scope = expected(p.Code, c.source)
			p.Action = action(p)
			result.Problems = append(result.Problems, p)
		}
		if !configured[key] && !shown(key) {
			result.Hidden++
			continue
		}
		result.Entries = append(result.Entries, e)
	}
	return result
}

// ServiceReferences lists the service references of an expression, including
// those inside defaults.
func ServiceReferences(value string) []endpoint.Reference {
	var list []endpoint.Reference
	for rest := value; ; {
		i := strings.Index(rest, "${")
		if i < 0 {
			return list
		}
		escaped := i > 0 && rest[i-1] == '$'
		rest = rest[i+2:]
		if end := strings.IndexByte(rest, '}'); end >= 0 && !escaped {
			if ref, ok := endpoint.Parse(rest[:end]); ok {
				list = append(list, ref)
			}
		}
	}
}

func expected(code, source string) string {
	if strings.HasPrefix(code, "secret") {
		return "secret"
	}
	return source
}

func action(p Problem) string {
	switch p.Code {
	case "missing_variable":
		return "Set " + p.Key + " in the service, workspace or profile environment"
	case "undefined_reference":
		return "Define " + p.Path[len(p.Path)-1] + " or add a default such as ${NAME:-value}"
	case "circular_reference":
		return "Replace one reference in the cycle with a value"
	case "unknown_service", "unknown_endpoint", "ambiguous_endpoint", "unsupported_field":
		return "Edit the connection mapping of " + p.Key
	case "missing_remote_environment":
		return "Select a remote environment in the profile or set a default one"
	case "missing_remote_endpoint", "endpoint_not_approved":
		return "Open Remote environments and complete the endpoint"
	case "unpublished_port":
		return "Publish the port of the existing container or choose another endpoint"
	case "secret_unavailable", "secret_missing":
		return "Set the secret value in the workspace Environment page"
	}
	return "Edit " + p.Key
}

// AddFiles attaches file reports and their problems.
func (r *Resolution) AddFiles(files []Source) {
	r.Files = append(r.Files, files...)
	for _, f := range files {
		if f.State != "loaded" {
			message := map[string]string{"missing": "was not found", "denied": "is not readable inside the project directory", "too_large": fmt.Sprintf("exceeds %d KiB", MaxFile>>10), "invalid": "is not UTF-8 text"}[f.State]
			r.Problems = append(r.Problems, Problem{Code: "environment_file_unavailable", Message: "Environment file " + f.Path + " " + message, Source: File, Scope: File, Action: "Restore the file or remove its reference", Blocking: f.Required})
			continue
		}
		if n := len(f.Diagnostics); n > 0 {
			r.Problems = append(r.Problems, Problem{Code: "environment_file_warning", Message: fmt.Sprintf("%s line %d: %s", f.Path, f.Diagnostics[0].Line, f.Diagnostics[0].Message), Source: File})
		}
	}
}

// Err explains why a service cannot start, or returns nil.
func (r *Resolution) Err(service string) error {
	var list []Problem
	for _, p := range r.Problems {
		if p.Blocking {
			list = append(list, p)
		}
	}
	if len(list) == 0 {
		return nil
	}
	return &Invalid{service, list}
}

type Invalid struct {
	Service  string    `json:"service_name"`
	Problems []Problem `json:"problems"`
}

func (e *Invalid) Error() string {
	var parts []string
	for _, p := range e.Problems {
		text := p.Message
		switch p.Code {
		case "missing_variable":
			text = p.Key + " is missing"
		case "environment_file_unavailable", "circular_reference":
		default:
			text = p.Key + " cannot be resolved (" + p.Message + ")"
		}
		if !slices.Contains(parts, text) {
			parts = append(parts, text)
		}
	}
	extra := ""
	if len(parts) > 3 {
		extra = fmt.Sprintf(" and %d more problems", len(parts)-3)
		parts = parts[:3]
	}
	return e.Service + " could not start because " + strings.Join(parts, ", ") + extra + "."
}

// Environ returns a new sorted slice without duplicate keys.
func (r *Resolution) Environ() []string {
	list := make([]string, 0, len(r.values))
	for k, v := range r.values {
		list = append(list, k+"="+v)
	}
	slices.Sort(list)
	return list
}

// Redact lists sensitive values that output collection should mask.
func (r *Resolution) Redact() []string { return r.redact }

var printKey = func() []byte { b := make([]byte, 32); _, _ = rand.Read(b); return b }()

// fingerprint compares values inside one backend lifetime. The random key
// makes the digest useless outside this process.
func fingerprint(key, value string) [32]byte {
	h := hmac.New(sha256.New, printKey)
	h.Write([]byte(key + "\x00" + value))
	return [32]byte(h.Sum(nil))
}

// Changed names keys whose resolved values differ. Host variables outside
// the visible list are summarized with an empty name.
func Changed(a, b *Resolution) []string {
	seen := map[string]bool{}
	for k, v := range a.prints {
		if b.prints[k] != v {
			seen[k] = true
		}
	}
	for k := range b.prints {
		if _, ok := a.prints[k]; !ok {
			seen[k] = true
		}
	}
	named := map[string]bool{}
	for _, r := range []*Resolution{a, b} {
		for _, e := range r.Entries {
			named[e.Key] = true
		}
	}
	keys := []string{}
	hidden := false
	for k := range seen {
		if named[k] {
			keys = append(keys, k)
		} else {
			hidden = true
		}
	}
	slices.Sort(keys)
	if hidden {
		keys = append(keys, "Inherited system variables")
	}
	return keys
}

// Difference is a masked comparison row.
type Difference struct {
	Key       string  `json:"key"`
	Current   *string `json:"current"`
	Target    *string `json:"target"`
	Sensitive bool    `json:"sensitive"`
	Changed   bool    `json:"changed"`
	Source    string  `json:"source"`
}

func Compare(a, b *Resolution) []Difference {
	changed := map[string]bool{}
	for _, k := range Changed(a, b) {
		changed[k] = true
	}
	index := map[string]Entry{}
	for _, e := range a.Entries {
		index[e.Key] = e
	}
	rows := []Difference{}
	for _, e := range b.Entries {
		old, existed := index[e.Key]
		delete(index, e.Key)
		if e.Source == System && !changed[e.Key] {
			continue
		}
		d := Difference{Key: e.Key, Target: e.Value, Source: e.Source, Sensitive: e.Sensitive || old.Sensitive, Changed: changed[e.Key]}
		if existed {
			d.Current = old.Value
		}
		if d.Sensitive {
			d.Current, d.Target = nil, nil
		}
		rows = append(rows, d)
	}
	for _, e := range index {
		if changed[e.Key] {
			d := Difference{Key: e.Key, Current: e.Value, Source: e.Source, Sensitive: e.Sensitive, Changed: true}
			rows = append(rows, d)
		}
	}
	slices.SortFunc(rows, func(a, b Difference) int { return strings.Compare(a.Key, b.Key) })
	return rows
}
