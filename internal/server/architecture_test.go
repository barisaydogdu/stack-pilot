package server

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"stackpilot/internal/orchestrator"
	"stackpilot/internal/profile"
	"stackpilot/internal/service"
)

func (l *lab) architecture(query string) orchestrator.Architecture {
	return decode[orchestrator.Architecture](l.t, l.api("GET", l.base+"/architecture"+query, nil, 200))
}

func links(a orchestrator.Architecture, source string) map[string]service.Connection {
	result := map[string]service.Connection{}
	for _, c := range a.Connections {
		if c.Source == source {
			result[c.Target] = c
		}
	}
	return result
}

func TestArchitectureConnections(t *testing.T) {
	l := newLab(t)
	api, db, cache, ide := l.node("API", 18080, false), l.node("DB", 15432, false), l.node("Cache", 16379, false), l.node("IDE", 19000, true)
	l.edge(api, db, "required", 2000)
	l.workspaceEnv(set("SHARED_CACHE", "localhost:16379"))
	database := set("DATABASE_URL", "postgres://app:hunter2@localhost:15432/shop")
	database["not_sensitive"] = true
	l.serviceEnv(api.ID,
		database,
		set("IDE_URL", "${services."+ide.Key+".url}"),
		set("SELF", "http://localhost:18080"),
		set("UNKNOWN", "http://localhost:1"))
	l.serviceEnv(cache.ID, set("API_HOST", "127.0.0.1"), set("API_PORT", "18080"))

	body := l.api("GET", l.base+"/architecture", nil, 200)
	if bytes.Contains(body, []byte("hunter2")) || bytes.Contains(body, []byte("postgres://")) {
		t.Fatal("a variable value left the backend")
	}
	a := decode[orchestrator.Architecture](t, body)
	if len(a.Services) != 4 || len(a.Dependencies) != 1 || a.Profile != "" {
		t.Fatalf("%+v", a)
	}
	got := links(a, api.ID)
	if c := got[db.ID]; c.Kind != "address" || c.Shared || !slices.Equal(c.Variables, []string{"DATABASE_URL"}) || c.Endpoint != db.Endpoints[0].Key {
		t.Errorf("address: %+v", c)
	}
	if c := got[ide.ID]; c.Kind != "reference" || c.Shared || c.Endpoint != ide.Endpoints[0].Key {
		t.Errorf("reference: %+v", c)
	}
	if c := got[cache.ID]; !c.Shared {
		t.Errorf("shared: %+v", c)
	}
	if len(got) != 3 {
		t.Errorf("self or unknown address was linked: %+v", got)
	}
	if c := links(a, cache.ID)[api.ID]; c.Kind != "address" || !slices.Equal(c.Variables, []string{"API_HOST"}) {
		t.Errorf("host and port pair: %+v", c)
	}
	if got := links(a, ide.ID); len(got) != 0 {
		t.Errorf("workspace variables do not reach external services: %+v", got)
	}
	// Reading the architecture adds no dependency.
	if again := l.architecture(""); len(again.Dependencies) != 1 {
		t.Errorf("%+v", again.Dependencies)
	}
}

func TestArchitectureFilesAndAmbiguity(t *testing.T) {
	l := newLab(t)
	db := l.node("DB", 15432, false)
	if err := os.WriteFile(filepath.Join(l.dir, ".env"), []byte("DB=localhost:15432\nQUOTED='${services."+db.Key+".port}'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	api := decode[service.Service](t, l.api("POST", l.base+"/services", map[string]any{"name": "API", "working_directory": l.dir, "executable": "sleep", "arguments": []string{"60"}, "environment_files": []string{".env"}}, 201))
	c := links(l.architecture(""), api.ID)[db.ID]
	if c.Kind != "address" || c.Shared || !slices.Equal(c.Variables, []string{"DB"}) {
		t.Fatalf("%+v", c)
	}
	// A second service on the same address makes the match ambiguous.
	l.node("Other DB", 15432, false)
	if got := links(l.architecture(""), api.ID); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestArchitectureProfile(t *testing.T) {
	l := newLab(t)
	api, db := l.node("API", 18080, false), l.node("DB", 15432, false)
	l.edge(api, db, "optional", 2000)
	p := l.profile("Lean", []profile.Service{root(api.ID), {ID: db.ID, Participation: profile.Excluded}}, set("DB", "localhost:15432"))
	if a := l.architecture("?profile=base"); len(a.Connections) != 0 || !a.Dependencies[0].Enabled {
		t.Fatalf("%+v", a)
	}
	a := l.architecture("?profile=" + p.ID)
	if a.Profile != p.ID || a.Dependencies[0].Enabled || !links(a, api.ID)[db.ID].Shared {
		t.Fatalf("%+v", a)
	}
	for _, n := range a.Services {
		if n.Enabled != (n.ID == api.ID) {
			t.Errorf("%+v", n)
		}
	}
	l.api("GET", l.base+"/architecture?profile=missing", nil, 404)
}

// Docker assigns a new host port at every start, so the saved one is outdated.
func TestArchitectureContainerPort(t *testing.T) {
	l := newDockLab(t)
	id := l.engine.Add(postgres(1, "running"))
	db := l.register(l.base, id, auto)
	l.api("POST", "/api/v1/services/"+db.ID+"/restart", nil, 200)
	port := 0
	l.until("new host port", func() bool {
		port = l.architecture("").Services[0].Endpoints[0].Port
		return port != 0 && port != db.Endpoints[0].Port
	})
	api := l.node("API", 18080, false)
	l.serviceEnv(api.ID, set("DB", fmt.Sprintf("localhost:%d", port)))
	if c := links(l.architecture(""), api.ID)[db.ID]; c.Kind != "address" {
		t.Fatalf("%+v", c)
	}
}
