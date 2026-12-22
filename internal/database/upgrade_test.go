package database

import (
	"database/sql"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"stackpilot/internal/endpoint"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/process"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
	"stackpilot/migrations"
)

func TestPhaseOneUpgradeAndAtomicCopies(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "user.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	sql1, err := migrations.Files.ReadFile("001_workspaces.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err = migrate(ctx, old, fstest.MapFS{"001_workspaces.sql": {Data: sql1}}); err != nil {
		t.Fatal(err)
	}
	stamp := "2026-01-01T00:00:00.000000000Z"
	_, err = old.ExecContext(ctx, `INSERT INTO workspaces(id,name,name_key,description,root_directory,icon,color,is_pinned,created_at,updated_at,last_opened_at)
 VALUES('one','Existing','existing','Original',?,'layers','#818CF8',1,?,?,?)`, dir, stamp, stamp, stamp)
	if err != nil {
		t.Fatal(err)
	}
	old.Close()
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	roots, err := filesystem.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	runtime := process.New(roots, time.Second, 1)
	w := workspace.NewService(workspace.NewRepository(db), runtime)
	original, err := w.Get(ctx, "one")
	if err != nil || original.ServiceCount != 0 || !original.Pinned || original.LastOpenedAt == nil || original.Description != "Original" || original.RootDirectory != dir {
		t.Fatal(original, err)
	}
	m := service.New(db, roots, runtime)
	name, exe := "App", "make"
	ep := []service.Endpoint{{Name: "Web", Protocol: "http", Host: "localhost", Port: 3000}}
	config := service.Changes{Name: &name, Directory: &dir, Executable: &exe, Endpoints: &ep, EnvironmentFiles: &[]string{".env.dev"}}
	app, err := m.Create(ctx, "one", config)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `CREATE TRIGGER reject_reference BEFORE INSERT ON service_environment_files
 BEGIN SELECT RAISE(ABORT,'reference failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	name = "New"
	ep[0].Port = 1234
	if _, err = m.Create(ctx, "one", config); err == nil {
		t.Fatal("partial creation accepted")
	}
	if _, err = m.Update(ctx, app.ID, config); err == nil {
		t.Fatal("partial update accepted")
	}
	if _, err = w.Duplicate(ctx, "one"); err == nil {
		t.Fatal("partial workspace copy accepted")
	}
	items, err := w.List(ctx, "", "")
	if err != nil || len(items) != 1 || items[0].ServiceCount != 1 {
		t.Fatal(items, err)
	}
	got, err := m.Get(ctx, app.ID)
	if err != nil || got.Name != "App" || len(got.Endpoints) != 1 || got.Endpoints[0].Port != 3000 || len(got.EnvironmentFiles) != 1 {
		t.Fatal(got, err)
	}
	got, err = m.Update(ctx, app.ID, service.Changes{Endpoints: &[]service.Endpoint{}, EnvironmentFiles: &[]string{}, Arguments: &[]string{}})
	if err != nil || len(got.Endpoints) != 0 || got.EnvironmentFiles == nil || got.Arguments == nil {
		t.Fatal(got, err)
	}
}

func TestPhaseTwoUpgradeRequiresReview(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "phase2.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	old := fstest.MapFS{}
	for _, name := range []string{"001_workspaces.sql", "002_services.sql"} {
		data, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: data}
	}
	if err = migrate(ctx, db, old); err != nil {
		t.Fatal(err)
	}
	stamp := "2026-01-01T00:00:00.000000000Z"
	_, err = db.ExecContext(ctx, `INSERT INTO workspaces(id,name,name_key,description,root_directory,icon,color,is_pinned,created_at,updated_at)
 VALUES('one','Example','example','',?,'layers','#818CF8',0,?,?)`, dir, stamp, stamp)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO services(id,workspace_id,name,name_key,description,category,project_type,execution_mode,working_directory,executable,arguments_json,browser_url,tags_json,enabled,created_at,updated_at)
 VALUES('old','one','API','api','','backend','go','local',?,'make','["run","dev"]','','[]',1,?,?)`, dir, stamp, stamp)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	roots, err := filesystem.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	services := service.New(db, roots, process.New(roots, time.Second, 1))
	s, err := services.Get(ctx, "old")
	if err != nil || s.Trusted || s.Directory != dir || s.Executable != "make" || len(s.Arguments) != 2 || s.Arguments[1] != "dev" {
		t.Fatal(s, err)
	}
}

func TestPhaseFourUpgradeKeepsTrustedEndpoint(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "phase4.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{}
	for _, name := range []string{"001_workspaces.sql", "002_services.sql", "003_command_trust.sql"} {
		body, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = &fstest.MapFile{Data: body}
	}
	if err = migrate(ctx, old, files); err != nil {
		t.Fatal(err)
	}
	roots, err := filesystem.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	runtime := process.New(roots, time.Second, 1)
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = old.ExecContext(ctx, `INSERT INTO workspaces(id,name,name_key,description,root_directory,icon,color,is_pinned,created_at,updated_at) VALUES('existing','Project','project','',?,'layers','#818CF8',0,?,?)`, dir, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	exe := "sleep"
	endpoint := service.Endpoint{ID: "endpoint", Key: "api", Name: "API", Host: "127.0.0.1", Port: 8080, Protocol: "http"}
	n := service.Service{ID: "worker", Config: service.Config{Endpoints: []service.Endpoint{endpoint}}}
	legacyService(t, old, "existing", n.ID, "Worker", dir, stamp)
	if _, err = old.ExecContext(ctx, `INSERT INTO service_endpoints(id,service_id,position,name,name_key,protocol,host,port,path,is_primary) VALUES('endpoint','worker',0,'API','api','http','127.0.0.1',8080,'',0)`); err != nil {
		t.Fatal(err)
	}
	if _, err = old.ExecContext(ctx, "UPDATE services SET trusted=1 WHERE id=?", n.ID); err != nil {
		t.Fatal(err)
	}
	old.Close()
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := service.New(db, roots, runtime).Get(ctx, n.ID)
	if err != nil || !got.Trusted || got.Endpoints[0] != n.Endpoints[0] || got.Executable != exe {
		t.Fatal(got, err)
	}
}

func legacyService(t *testing.T, db *sql.DB, workspace, id, name, dir, stamp string) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), `INSERT INTO services(id,workspace_id,name,name_key,description,category,project_type,execution_mode,working_directory,executable,arguments_json,browser_url,tags_json,enabled,created_at,updated_at)
 VALUES(?,?,?,lower(?),'','backend','go','local',?,'sleep','[]','','[]',1,?,?)`, id, workspace, name, name, dir, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func TestPhaseFiveUpgradeKeepsLinksAndChecks(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "phase5.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{}
	for _, name := range []string{"001_workspaces.sql", "002_services.sql", "003_command_trust.sql", "004_dependencies.sql"} {
		body, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = &fstest.MapFile{Data: body}
	}
	if err = migrate(ctx, old, files); err != nil {
		t.Fatal(err)
	}
	stamp := "2026-01-01T00:00:00.000000000Z"
	if _, err = old.ExecContext(ctx, `INSERT INTO workspaces(id,name,name_key,description,root_directory,icon,color,is_pinned,created_at,updated_at) VALUES('w','Project','project','','','layers','#818CF8',0,?,?)`, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	legacyService(t, old, "w", "a", "App", dir, stamp)
	legacyService(t, old, "w", "b", "API", dir, stamp)
	for _, statement := range []string{
		`INSERT INTO service_endpoints(id,service_id,position,name,name_key,protocol,host,port,path,is_primary) VALUES('ep','b',0,'Web','web','http','127.0.0.1',8080,'',1)`,
		`INSERT INTO health_checks VALUES('h','b','ep','{"type":"tcp"}','x','x')`,
		`INSERT INTO service_dependencies VALUES('d','w','a','b','ep','required','ready',1,30000,1,'x','x')`,
	} {
		if _, err = old.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var links, checks, containers int
	if err = db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM service_dependencies),(SELECT count(*) FROM health_checks),(SELECT count(*) FROM docker_services)").Scan(&links, &checks, &containers); err != nil || links != 1 || checks != 1 || containers != 0 {
		t.Fatal(links, checks, containers, err)
	}
	roots, err := filesystem.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := service.New(db, roots, process.New(roots, time.Second, 1)).Get(ctx, "b")
	if err != nil || got.Docker != nil || got.Mode != "local" || got.Endpoints[0].ID != "ep" || got.Endpoints[0].Container != "" {
		t.Fatal(got, err)
	}
}

func TestPhaseSevenUpgradeAssignsKeys(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "phase7.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{}
	for _, name := range []string{"001_workspaces.sql", "002_services.sql", "003_command_trust.sql", "004_dependencies.sql", "005_docker_services.sql", "006_environments_profiles.sql"} {
		body, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = &fstest.MapFile{Data: body}
	}
	if err = migrate(ctx, old, files); err != nil {
		t.Fatal(err)
	}
	stamp := "2026-01-01T00:00:00.000000000Z"
	if _, err = old.ExecContext(ctx, `INSERT INTO workspaces(id,name,name_key,description,root_directory,icon,color,is_pinned,created_at,updated_at) VALUES('w','Project','project','','','layers','#818CF8',0,?,?)`, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	for id, name := range map[string]string{"a": "Order API", "b": "Order-API", "c": "ÖÇ", "d": "--Stock  v2--"} {
		legacyService(t, old, "w", id, name, dir, stamp)
	}
	for _, statement := range []string{
		`INSERT INTO service_endpoints(id,service_id,position,name,name_key,protocol,host,port,path,is_primary) VALUES('e1','a',0,'Public API','public api','http','127.0.0.1',8080,'',1),('e2','a',1,'public.api','public.api','http','127.0.0.1',8081,'',0)`,
		`INSERT INTO profiles(id,workspace_id,name,name_key,description,icon,color,is_default,created_at,updated_at) VALUES('p','w','Backend','backend','','layers','#818CF8',0,'x','x')`,
		`INSERT INTO profile_services(profile_id,service_id,workspace_id,participation,execution_mode,startup_condition,endpoints_json) VALUES('p','a','w','root','external','ready','[]')`,
	} {
		if _, err = old.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	roots, err := filesystem.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := service.New(db, roots, process.New(roots, time.Second, 1))
	c, err := m.Configuration(ctx, "w", "p")
	if err != nil {
		t.Fatal(err)
	}
	if o := c.Profile.Service("a"); o.Mode != "external" || o.Condition != "ready" || o.Participation != "root" || c.Profile.Remote != "" {
		t.Fatalf("the profile override changed: %+v", o)
	}
	keys := map[string]bool{}
	for _, s := range c.Services {
		if !endpoint.ValidKey(s.Key) || keys[s.Key] {
			t.Fatalf("invalid or repeated key %q for %s", s.Key, s.Name)
		}
		keys[s.Key] = true
		if s.ID == "a" && (len(s.Endpoints) != 2 || s.Endpoints[0].Key == s.Endpoints[1].Key || !endpoint.ValidKey(s.Endpoints[1].Key)) {
			t.Fatalf("%+v", s.Endpoints)
		}
		if s.ID == "d" && s.Key != "stock-v2" {
			t.Fatal(s.Key)
		}
	}
	if !keys["order-api"] {
		t.Fatal(keys)
	}
}
