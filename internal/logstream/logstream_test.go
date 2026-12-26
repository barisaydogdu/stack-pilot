package logstream

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"stackpilot/internal/events"
)

func TestCollector(t *testing.T) {
	store := New(events.New(), Defaults, "private-key")
	id := events.Identity{Workspace: "workspace", Service: "one", Execution: "run"}
	c := store.Collect(id, "API", "stdout")
	for _, p := range []string{"\x1b[32mINFO hi\x1b[0m\r", "\nprogress\rnext\n\x1b]52;c;unsafe\a\xf0\x9f", "\x99\x82\n", strings.Repeat("a", MaxLine+10), "\nno newline"} {
		_, _ = c.Write([]byte(p))
	}
	c.Finish()
	d := store.Collect(id, "API", "stderr")
	_, _ = d.Write([]byte("private-key warning\nTOKEN=leak"))
	d.Finish()
	rows := store.Snapshot(events.Filter{}).Rows
	if len(rows) != 8 {
		t.Fatal(len(rows))
	}
	for i, want := range []string{"INFO hi", "progress", "next", "🙂", strings.Repeat("a", MaxLine), "no newline", "[redacted] warning", "[redacted]"} {
		r := rows[i].Data.(*Record)
		if r.Message != want || r.Truncated != (i == 4) || (r.Stream == "stderr") != (i > 5) || !utf8.ValidString(r.Message) {
			t.Fatalf("entry %d: %.50s", i, r.Message)
		}
	}
	if !strings.HasSuffix(c.Text(), "no newline") || strings.Contains(d.Text(), "leak") {
		t.Fatal("diagnostics")
	}
}

func TestParseAndRedact(t *testing.T) {
	t.Setenv("SAMPLE_SECRET", "env-value")
	p := NewParser("private-api")
	r := p.Parse(`{"time":"now","msg":"started","level":"WARN","traceId":"t","request_id":"req","correlationId":"cid","span_id":"s","nested":[{"ACCESS_TOKEN":"abc","Password":"bad"}],"other":9007199254740993,"error":"private-api"}`, false)
	if !r.Structured || r.Level != "warn" || r.Message != "started" || r.Source != "now" || r.Trace != "t" || r.Request != "req" || r.Correlation != "cid" || !strings.Contains(r.Text(), "9007199254740993") || strings.Count(r.Text(), mask) != 3 {
		t.Fatal(r)
	}
	for _, key := range []string{"password", "passwd", "Token", "access_token", "refresh_token", "Authorization", "API-Key", "secret", "cookie", "Set-Cookie", "client_secret", "sessionId"} {
		for _, input := range []string{key + "=danger", fmt.Sprintf(`{"%s":"danger"}`, key), fmt.Sprintf(`{"%s":"danger`, key)} {
			parsed := p.Parse(input, false)
			b, _ := json.Marshal(parsed)
			if strings.Contains(string(b), "danger") {
				t.Fatalf("leak: %s", key)
			}
		}
	}
	for _, input := range []string{"Bearer danger", "postgres://user:danger@example/db", "env-value", "private-api"} {
		r := p.Parse(input, false)
		if r.Message != mask {
			t.Fatal("plain text leak")
		}
	}
	r = p.Parse(`time=now level=ERROR msg="failed request" request_id=abc traceId=xyz`, false)
	if r.Request != "abc" || r.Trace != "xyz" || r.Message != "failed request" || r.Level != "error" {
		t.Fatal(r)
	}
	for _, line := range []string{"an error is possible", "{broken", "ordinary stderr"} {
		r := p.Parse(line, false)
		if r.Level != "unknown" || r.Message != line {
			t.Fatal(r)
		}
	}
}

func TestLimitsAndDeletion(t *testing.T) {
	h := events.New()
	s := New(h, Limits{2, 2200, 3000})
	id := events.Identity{Workspace: "x", Service: "a", Execution: "first"}
	s.Append(id, Record{})
	s.Append(id, Record{})
	id.Execution = "second"
	s.Append(id, Record{})
	rows := s.Snapshot(events.Filter{})
	if rows.Evicted != 1 || len(rows.Rows) != 2 || rows.Rows[0].Execution != "first" || rows.Rows[1].Execution != "second" {
		t.Fatal(rows)
	}
	s.Append(id, Record{Message: strings.Repeat("b", 900)})
	if s.all.Len() != 1 {
		t.Fatal("byte limit")
	}
	s.Append(events.Identity{Workspace: "y", Service: "b"}, Record{Message: strings.Repeat("c", 900)})
	if s.all.Len() != 1 || s.bytes > 3000 {
		t.Fatal("global eviction")
	}
	s.Forget("b", "")
	s.Forget("", "x")
	if s.all.Len() != 0 || len(s.services) != 0 || s.bytes != 0 {
		t.Fatal("leaked history")
	}
}

func TestFilter(t *testing.T) {
	for _, bad := range []string{"regex=true&search=%28", "before=1&after=0", "limit=1001", "from=yesterday", "stream=other", "level=ok", "after=-1", "bad=field"} {
		v, _ := url.ParseQuery(bad)
		if _, err := ParseQuery(v); err == nil {
			t.Fatal(bad)
		}
	}
	q, err := ParseQuery(url.Values{"search": {"fo+"}, "regex": {"true"}})
	if err != nil {
		t.Fatal(err)
	}
	matches := q.Highlights(&Record{Message: "🙂Foo foo"})
	if len(matches) != 2 || matches[0] != [2]int{2, 5} || matches[1] != [2]int{6, 9} {
		t.Fatal(matches)
	}
}

func BenchmarkIngestion(b *testing.B) {
	store := New(events.New(), Defaults)
	id := events.Identity{Service: "api"}
	b.ReportAllocs()
	for b.Loop() {
		store.Append(id, store.Parser.Parse(`{"msg":"checkout","level":"INFO","request_id":"abc","token":"secret"}`, false))
	}
}

func BenchmarkAppend(b *testing.B) {
	store := New(events.New(), Defaults)
	b.ReportAllocs()
	for b.Loop() {
		store.Append(events.Identity{Service: "a"}, Record{Message: "checkout"})
	}
}

func BenchmarkFiltering5000(b *testing.B) {
	store := New(events.New(), Defaults)
	for range 5000 {
		store.Append(events.Identity{Service: "a"}, Record{Message: "payment #123"})
	}
	q, _ := ParseQuery(url.Values{"search": {"payment #[0-9]+"}, "regex": {"true"}})
	b.ReportAllocs()
	for b.Loop() {
		for _, e := range store.Snapshot(q.Scope).Rows {
			if !q.Match(e) {
				b.Fatal("no match")
			}
		}
	}
}
