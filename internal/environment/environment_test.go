package environment

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"stackpilot/internal/endpoint"
)

type fakeVault map[string]string

func (f fakeVault) Named(name string) (string, bool) { _, ok := f[name]; return name, ok }
func (f fakeVault) Service(ref endpoint.Reference) (string, *Problem) {
	if ref.Service != "inventory-api" {
		return "", &Problem{Code: "unknown_service", Message: "Unknown service " + ref.Service, Blocking: true}
	}
	return "https://inventory.staging.example.com/" + ref.Endpoint, nil
}
func (f fakeVault) Secret(id string) (string, error) { return f[id], nil }

func text(kind, key, value string) Value { return Value{Key: key, Text: &value, Type: kind} }

func TestPrecedenceAndSources(t *testing.T) {
	layers := []Layer{
		{Source: System, Values: []Value{text(Plain, "LOG_LEVEL", "error"), text(Plain, "PATH", "/usr/bin")}},
		{Source: Workspace, Values: []Value{text(Plain, "LOG_LEVEL", "info"), text(Plain, "PORT", "8080")}},
		{Source: File, Detail: ".env", Values: []Value{text(Plain, "LOG_LEVEL", "trace")}},
		{Source: File, Detail: ".env.local", Values: []Value{text(Plain, "LOG_LEVEL", "notice")}},
		{Source: Service, Values: []Value{text(Plain, "LOG_LEVEL", "debug"), text(Interpolated, "PATH", "/tools:${PATH}")}},
		{Source: Profile, Values: []Value{text(Interpolated, "URL", "http://localhost:${PORT}")}},
		{Source: ProfileService, Values: []Value{text(Plain, "LOG_LEVEL", "warn")}},
		{Source: Runtime, Values: []Value{text(Plain, "PORT", "")}},
	}
	want := []string{"error", "info", "trace", "notice", "debug", "debug", "warn", "warn"}
	for i, level := range want {
		if got := Resolve(layers[:i+1], nil).values["LOG_LEVEL"]; got != level {
			t.Errorf("layer %d: %s, want %s", i, got, level)
		}
	}
	r := Resolve(layers, nil)
	if r.values["PATH"] != "/tools:/usr/bin" || r.values["URL"] != "http://localhost:" {
		t.Fatal(r.values)
	}
	for _, e := range r.Entries {
		if e.Key == "LOG_LEVEL" && (e.Source != ProfileService || !slices.Equal(e.Overridden, []string{System, Workspace, File, File, Service})) {
			t.Fatalf("%+v", e)
		}
		if e.Key == "PORT" && e.Status != "empty" {
			t.Fatalf("%+v", e)
		}
	}
	if !slices.IsSorted(r.Environ()) || len(r.Environ()) != 4 {
		t.Fatal(r.Environ())
	}
}

func TestInterpolation(t *testing.T) {
	for _, c := range []struct{ in, want, code string }{
		{"${HOST}:${PORT}", "localhost:80", ""},
		{"${NONE:-${HOST}}", "localhost", ""},
		{"${EMPTY:-x}-${EMPTY-x}", "x-", ""},
		{"$${HOST} $HOME $(id) `id`", "${HOST} $HOME $(id) `id`", ""},
		{"${NONE}", "", "undefined_reference"},
		{"${HOST", "", "invalid_expression"},
		{"${HOST/a/b}", "", "invalid_expression"},
		{"${secret.NOPE}", "", "secret_missing"},
		{"${A}", "", "circular_reference"},
	} {
		r := Resolve([]Layer{{Source: Workspace, Values: []Value{text(Plain, "HOST", "localhost"), text(Plain, "PORT", "80"), text(Plain, "EMPTY", ""), text(Interpolated, "A", "${B}"), text(Interpolated, "B", "${C}"), text(Interpolated, "C", "${A}"), text(Interpolated, "X", c.in)}}}, fakeVault{})
		i := slices.IndexFunc(r.Problems, func(p Problem) bool { return p.Key == "X" })
		if c.code == "" && (i >= 0 || r.values["X"] != c.want) || c.code != "" && (i < 0 || r.Problems[i].Code != c.code || !r.Problems[i].Blocking) {
			t.Errorf("%s: %q %+v", c.in, r.values["X"], r.Problems)
		}
		if c.code == "circular_reference" && !strings.Contains(r.Problems[i].Message, "→") {
			t.Error(r.Problems[i].Message)
		}
	}
	// Doubling values must stop at a limit instead of exhausting memory.
	list := []Value{text(Plain, "V0", strings.Repeat("x", 1000))}
	for i := range 40 {
		list = append(list, text(Interpolated, fmt.Sprintf("V%d", i+1), fmt.Sprintf("${V%d}${V%d}", i, i)))
	}
	if err := Resolve([]Layer{{Source: Workspace, Values: list}}, nil).Err("API"); err == nil || !strings.Contains(err.Error(), "exceeds") && !strings.Contains(err.Error(), "deeper") {
		t.Fatal(err)
	}
}

func TestSecretsStayMasked(t *testing.T) {
	const hidden = "correct-horse"
	vault := fakeVault{"DB": hidden}
	r := Resolve([]Layer{
		{Source: System, Values: []Value{text(Plain, "PRIVATE_HOST_VALUE", "host-detail")}},
		{Source: Workspace, Values: []Value{{Key: "PASSWORD", Type: Secret, Secret: "DB"}, text(Interpolated, "URL", "postgres://app:${PASSWORD}@db"), text(Interpolated, "COPY", "${PRIVATE_HOST_VALUE}")}},
	}, vault)
	if r.values["URL"] != "postgres://app:"+hidden+"@db" {
		t.Fatal(r.values)
	}
	other := Resolve([]Layer{{Source: Workspace, Values: []Value{{Key: "PASSWORD", Type: Secret, Secret: "DB"}}}}, fakeVault{"DB": "changed-value"})
	view := fmt.Sprintf("%+v", struct{ A, B, C any }{r.Entries, r.Problems, Compare(r, other)})
	for _, e := range r.Entries {
		if e.Value != nil {
			view += *e.Value
		}
	}
	if strings.Contains(view, hidden) || strings.Contains(view, "host-detail") || strings.Contains(view, "PRIVATE_HOST_VALUE") && r.Hidden != 1 {
		t.Fatal(view)
	}
	if !slices.Contains(Changed(r, other), "PASSWORD") {
		t.Fatal("changed secret not detected")
	}
}

func TestRequired(t *testing.T) {
	missing := Value{Key: "DATABASE_URL", Type: Plain, Required: true}
	r := Resolve([]Layer{{Source: Workspace, Values: []Value{missing}}}, nil)
	if err := r.Err("Order API"); err == nil || err.Error() != "Order API could not start because DATABASE_URL is missing." {
		t.Fatal(err)
	}
	r = Resolve([]Layer{{Source: Workspace, Values: []Value{missing}}, {Source: File, Values: []Value{text(Plain, "DATABASE_URL", "")}}}, nil)
	if err := r.Err("Order API"); err != nil {
		t.Fatal(err)
	}
}

func TestParse(t *testing.T) {
	pairs, notes := Parse([]byte("\ufeffA=1\r\n# comment\nexport B='two $X' # note\nC=\"line\\nnext\"\nD=\"first\nsecond\"\nE=\nF=a#b\nG=a b # c\nnot valid\nA=3\nH='open\n"))
	got := map[string]string{}
	for _, p := range pairs {
		got[p.Key] = p.Value
	}
	for k, want := range map[string]string{"A": "3", "B": "two $X", "C": "line\nnext", "D": "first\nsecond", "E": "", "F": "a#b", "G": "a b"} {
		if got[k] != want {
			t.Errorf("%s=%q, want %q", k, got[k], want)
		}
	}
	if len(notes) < 2 {
		t.Fatal(notes)
	}
	for _, n := range notes {
		if strings.Contains(n.Message, "open") || strings.Contains(n.Message, "not valid") {
			t.Fatal("diagnostic quotes the file")
		}
	}
}

func TestSensitivityHeuristic(t *testing.T) {
	for key, value := range map[string]string{"DB_PASSWORD": "abc", "URL": "postgres://u:p@h/db", "API_KEY": "k", "X": "ghp_abcdefghijklmnop"} {
		if !LooksSensitive(key, value) {
			t.Errorf("%s not detected", key)
		}
	}
	for key, value := range map[string]string{"LOG_LEVEL": "debug", "URL": "postgres://${USER}:${PASS}@h/db", "TOKEN_TTL": "300s", "DB_PASSWORD": "${secret.DB}", "ORIGIN": "http://localhost:80"} {
		if LooksSensitive(key, value) {
			t.Errorf("%s flagged", key)
		}
	}
	for _, item := range Values([]Variable{{Key: "OFF", Value: new(string), Type: Plain}}) {
		t.Fatalf("disabled variable used: %+v", item)
	}
	got := Inherit([]string{"PATH=/bin", "STACKPILOT_TOKEN=x", "PWD=/x", "CUSTOM=1"}, "minimal")
	if len(got) != 1 || got["PATH"] != "/bin" || len(Inherit([]string{"CUSTOM=1", "STACKPILOT_TOKEN=x"}, "developer")) != 1 {
		t.Fatal(got)
	}
}
