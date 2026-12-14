package database

import (
	"database/sql"
	"path/filepath"
	"testing"
	"testing/fstest"

	"stackpilot/internal/filesystem"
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
	w := workspace.NewService(workspace.NewRepository(db))
	original, err := w.Get(ctx, "one")
	if err != nil || original.ServiceCount != 0 || !original.Pinned || original.LastOpenedAt == nil || original.Description != "Original" || original.RootDirectory != dir {
		t.Fatal(original, err)
	}
	roots, err := filesystem.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := service.New(db, roots)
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
