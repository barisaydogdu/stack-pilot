package environment

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const MaxFile = 256 << 10

// Pair is one assignment. Literal values came from single quotes and are
// never interpolated.
type Pair struct {
	Key     string
	Value   string
	Literal bool
	Line    int
}

// Diagnostic never quotes file content.
type Diagnostic struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
}

// Parse reads dotenv syntax without expanding or executing anything.
func Parse(data []byte) ([]Pair, []Diagnostic) {
	if len(data) > MaxFile {
		return nil, []Diagnostic{{0, fmt.Sprintf("File exceeds %d KiB", MaxFile>>10)}}
	}
	if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return nil, []Diagnostic{{0, "Use UTF-8 text"}}
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	var pairs []Pair
	var notes []Diagnostic
	index := map[string]int{}
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		start := i + 1
		line := strings.TrimSpace(lines[i])
		if line == "" || line[0] == '#' {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "export"); ok && strings.TrimLeft(rest, " \t") != rest {
			line = strings.TrimLeft(rest, " \t")
		}
		key, raw, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok {
			notes = append(notes, Diagnostic{start, "Expected KEY=VALUE"})
			continue
		}
		if !ValidName(key) {
			notes = append(notes, Diagnostic{start, "Use letters, digits and underscores in names"})
			continue
		}
		raw = strings.TrimSpace(raw)
		p := Pair{Key: key, Line: start}
		if raw != "" && (raw[0] == '"' || raw[0] == '\'') {
			quote := raw[0]
			body := raw[1:]
			end := closing(body, quote)
			for end < 0 && i+1 < len(lines) {
				i++
				body += "\n" + lines[i]
				end = closing(body, quote)
			}
			if end < 0 {
				// Continue after the opening line, so one typo cannot hide the rest.
				i = start - 1
				notes = append(notes, Diagnostic{start, "Close the quoted value"})
				continue
			}
			if tail := strings.TrimSpace(body[end+1:]); tail != "" && tail[0] != '#' {
				notes = append(notes, Diagnostic{start, "Unexpected text after the quoted value"})
				continue
			}
			p.Value = body[:end]
			p.Literal = quote == '\''
			if quote == '"' {
				p.Value = unescape(p.Value)
			}
		} else {
			if strings.HasPrefix(raw, "#") {
				raw = ""
			}
			for j := 1; j < len(raw); j++ {
				if raw[j] == '#' && (raw[j-1] == ' ' || raw[j-1] == '\t') {
					raw = strings.TrimSpace(raw[:j])
					break
				}
			}
			p.Value = raw
		}
		if len(p.Value) > maxValue {
			notes = append(notes, Diagnostic{start, "Value is too long"})
			continue
		}
		if at, found := index[key]; found {
			notes = append(notes, Diagnostic{start, fmt.Sprintf("%s repeats line %d. The last value wins", key, pairs[at].Line)})
			pairs[at] = p
			continue
		}
		if len(pairs) == MaxVariables {
			notes = append(notes, Diagnostic{start, fmt.Sprintf("Only the first %d variables are used", MaxVariables)})
			break
		}
		index[key] = len(pairs)
		pairs = append(pairs, p)
	}
	return pairs, notes
}

func closing(s string, quote byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && quote == '"' {
			i++
		} else if s[i] == quote {
			return i
		}
	}
	return -1
}

func unescape(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			out.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			out.WriteByte('\n')
		case 'r':
			out.WriteByte('\r')
		case 't':
			out.WriteByte('\t')
		case '"', '\\':
			out.WriteByte(s[i])
		case '$':
			out.WriteByte('$')
			if i+1 < len(s) && s[i+1] == '{' {
				out.WriteByte('$') // Keep an escaped reference literal.
			}
		default:
			out.WriteByte('\\')
			out.WriteByte(s[i])
		}
	}
	return out.String()
}
