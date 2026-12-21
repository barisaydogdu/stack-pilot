package logstream

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"time"
	"unicode/utf16"

	"stackpilot/internal/events"
)

type Query struct {
	Scope         events.Filter
	Limit         int
	After, Before uint64
	Forward       bool
	From, To      time.Time
	Search        *regexp.Regexp
	Values        url.Values
}

var ErrFilter = errors.New("Check log filters, cursor, time range and page size")

func ParseQuery(v url.Values) (Query, error) {
	q := Query{Values: v, Limit: 200, Forward: v.Has("after")}
	q.Scope = events.Filter{Workspace: v.Get("workspace_id"), Services: map[string]bool{}}
	for k, values := range v {
		if len(values) > 128 || k != "service_id" && len(values) != 1 {
			return q, ErrFilter
		}
		for _, s := range values {
			if len(s) > 512 || s == "" {
				return q, ErrFilter
			}
			var err error
			switch k {
			case "service_id":
				if q.Scope.Services[s] {
					return q, ErrFilter
				}
				q.Scope.Services[s] = true
			case "workspace_id", "request_id", "trace_id", "correlation_id", "execution_id", "instance_id", "search":
			case "level":
				if level(s) != s {
					return q, ErrFilter
				}
			case "stream":
				if s != "stdout" && s != "stderr" && s != "combined" && s != "system" {
					return q, ErrFilter
				}
			case "format":
				if s != "json" && s != "jsonl" && s != "text" {
					return q, ErrFilter
				}
			case "case_sensitive", "regex":
				if s != "true" && s != "false" {
					return q, ErrFilter
				}
			case "from":
				q.From, err = time.Parse(time.RFC3339Nano, s)
			case "to":
				q.To, err = time.Parse(time.RFC3339Nano, s)
			case "after":
				q.After, err = strconv.ParseUint(s, 10, 64)
			case "before":
				q.Before, err = strconv.ParseUint(s, 10, 64)
				if q.Before == 0 {
					return q, ErrFilter
				}
			case "limit":
				q.Limit, err = strconv.Atoi(s)
			default:
				return q, ErrFilter
			}
			if err != nil {
				return q, ErrFilter
			}
		}
	}
	if q.Limit < 1 || q.Limit > 1000 || !q.To.IsZero() && q.From.After(q.To) || q.Forward && q.Before != 0 {
		return q, ErrFilter
	}
	if pattern := v.Get("search"); pattern != "" {
		if v.Get("regex") != "true" {
			pattern = regexp.QuoteMeta(pattern)
		}
		if v.Get("case_sensitive") != "true" {
			pattern = "(?i)" + pattern
		}
		var err error
		q.Search, err = regexp.Compile(pattern)
		if err != nil {
			return q, errors.New("Invalid Go regular expression")
		}
	}
	return q, nil
}

func (q Query) Match(e *events.Event) bool {
	r := e.Data.(*Record)
	v := q.Values
	return e.Sequence > q.After && (q.Before == 0 || e.Sequence < q.Before) &&
		!e.Timestamp.Before(q.From) && (q.To.IsZero() || !e.Timestamp.After(q.To)) &&
		(v.Get("execution_id") == "" || e.Execution == v.Get("execution_id")) &&
		(v.Get("stream") == "" || r.Stream == v.Get("stream")) &&
		(v.Get("level") == "" || r.Level == v.Get("level")) &&
		(v.Get("request_id") == "" || r.Request == v.Get("request_id")) &&
		(v.Get("trace_id") == "" || r.Trace == v.Get("trace_id")) &&
		(v.Get("correlation_id") == "" || r.Correlation == v.Get("correlation_id")) &&
		(q.Search == nil || q.Search.MatchString(r.Message) || r.Original != "" && q.Search.MatchString(r.Original))
}

// Browser offsets use UTF-16. Never execute user regexes on the UI thread.
func (q Query) Highlights(r *Record) [][2]int {
	if q.Search == nil {
		return nil
	}
	var spans [][2]int
	pos, units := 0, 0
	for _, m := range q.Search.FindAllStringIndex(r.Message, 64) {
		if m[0] == m[1] {
			continue
		}
		start := units
		for _, c := range r.Message[pos:m[0]] {
			start += utf16.RuneLen(c)
		}
		units = start
		for _, c := range r.Message[m[0]:m[1]] {
			units += utf16.RuneLen(c)
		}
		spans = append(spans, [2]int{start, units})
		pos = m[1]
	}
	return spans
}
