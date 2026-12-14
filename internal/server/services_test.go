package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
	"testing"
)

func TestServices(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.db")
	h, closeDB := testAPI(t, path)
	createWorkspace := func(name string) workspace.Workspace {
		return decode[workspace.Workspace](t, call(t, h, "POST", endpoint, `{"name":"`+name+`"}`, 201))
	}
	one, two := createWorkspace("One"), createWorkspace("Two")
	first, second := endpoint+"/"+one.ID+"/services", endpoint+"/"+two.ID+"/services"
	const base = "/api/v1/services/"
	file := filepath.Join(dir, ".env.dev")
	if err := os.WriteFile(file, []byte("SECRET=never"), 0600); err != nil {
		t.Fatal(err)
	}
	config := service.Config{Name: " API ", Directory: dir, Executable: "make", Arguments: []string{"run", "dev"}, Mode: "local", Enabled: true, ProjectType: "go", Category: "backend", EnvironmentFiles: []string{".env.dev", "config/.env"}, Tags: []string{"core"}, Endpoints: []service.Endpoint{{Name: "Web", Protocol: "http", Host: "localhost", Port: 8080, Primary: true}, {Name: "RPC", Protocol: "grpc", Host: "localhost", Port: 8080}}}
	post := func(url string, status int) service.Service {
		raw, _ := json.Marshal(config)
		res := call(t, h, "POST", url, string(raw), status)
		if status != 201 {
			return service.Service{}
		}
		return decode[service.Service](t, res)
	}
	original := post(first, 201)
	if original.Name != "API" || !original.References[0].Exists || original.References[1].Exists {
		t.Fatal(original)
	}
	config.Name = "api"
	post(first, 409)
	post(second, 201)
	config.Name = "Worker"
	config.Endpoints = []service.Endpoint{}
	worker := post(first, 201)
	if worker.Endpoints == nil {
		t.Fatal(worker)
	}
	call(t, h, "POST", second, `{"name":"IDE","execution_mode":"external"}`, 201)
	config.Directory = filepath.Join(dir, "missing")
	post(first, 422)
	item := base + original.ID
	for _, patch := range []string{
		`{"endpoints":[{"name":"web","protocol":"http","port":0,"host":"localhost"}]}`,
		`{"endpoints":[{"name":"web","protocol":"http","port":65536,"host":"localhost"}]}`,
		`{"endpoints":[{"name":"web","protocol":"http","port":80,"host":"a"},{"name":"WEB","protocol":"tcp","port":81,"host":"b"}]}`,
		`{"endpoints":[{"name":"a","protocol":"tcp","port":80,"host":"a","is_primary":true},{"name":"b","protocol":"tcp","port":81,"host":"b","is_primary":true}]}`,
		`{"endpoints":[{"name":"test","protocol":"bad","host":"bad url","port":8080}]}`,
		`{"name":"  "}`, `{"execution_mode":"docker"}`, `{"environment_files":["../.env"]}`, `{"executable":""}`,
	} {
		call(t, h, "PATCH", item, patch, 422)
	}
	updated := decode[service.Service](t, call(t, h, "PATCH", item, `{"description":"Updated","enabled":false}`, 200))
	if updated.Enabled || len(updated.Endpoints) != 2 || updated.Endpoints[0].ID != original.Endpoints[0].ID || !updated.Endpoints[0].Primary || updated.Arguments[1] != "dev" {
		t.Fatal(updated)
	}
	copy := decode[service.Service](t, call(t, h, "POST", item+"/duplicate", "", 201))
	if copy.ID == original.ID || copy.Endpoints[0].ID == updated.Endpoints[0].ID || copy.References[0].ID == updated.References[0].ID || copy.Name != "API Copy" {
		t.Fatal(copy)
	}
	cloned := decode[workspace.Workspace](t, call(t, h, "POST", endpoint+"/"+one.ID+"/duplicate", "", 201))
	if cloned.ServiceCount != 3 {
		t.Fatal(cloned)
	}
	closeDB()
	h, closeDB = testAPI(t, path)
	defer closeDB()
	clonedItems := decode[[]service.Service](t, call(t, h, "GET", endpoint+"/"+cloned.ID+"/services", "", 200))
	if len(clonedItems) != 3 || clonedItems[0].ID == original.ID || clonedItems[0].References[0].ID == original.References[0].ID || clonedItems[0].Endpoints[0].ID == original.Endpoints[0].ID {
		t.Fatal(clonedItems)
	}
	call(t, h, "DELETE", item, "", 204)
	call(t, h, "GET", item, "", 404)
	call(t, h, "DELETE", endpoint+"/"+one.ID, "", 204)
	call(t, h, "GET", base+worker.ID, "", 404)
	call(t, h, "GET", first, "", 404)
	if got := decode[[]service.Service](t, call(t, h, "GET", second, "", 200)); len(got) != 2 {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "SECRET=never" {
		t.Fatal("source changed")
	}
}

func TestMissingDirectory(t *testing.T) {
	dir := t.TempDir()
	h, closeDB := testAPI(t, filepath.Join(dir, "test.db"))
	defer closeDB()
	w := decode[workspace.Workspace](t, call(t, h, "POST", endpoint, `{"name":"A"}`, 201))
	path := filepath.Join(dir, "project")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	s := decode[service.Service](t, call(t, h, "POST", endpoint+"/"+w.ID+"/services", `{"name":"app","executable":"make","working_directory":"`+path+`"}`, 201))
	if err := os.Rename(path, path+"2"); err != nil {
		t.Fatal(err)
	}
	url := "/api/v1/services/" + s.ID
	if !decode[service.Service](t, call(t, h, "GET", url, "", 200)).DirectoryMissing {
		t.Fatal("missing warning")
	}
	call(t, h, "PATCH", url, `{"enabled":false}`, 200)
	call(t, h, "PATCH", url, `{"working_directory":"`+path+`2"}`, 200)
}
