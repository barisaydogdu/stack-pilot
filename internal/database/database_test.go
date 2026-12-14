package database

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestInitializationAndMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "local ?#.db")
	for range 2 {
		db, err := Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		for query, want := range map[string]int{"PRAGMA foreign_keys": 1, "PRAGMA busy_timeout": 5000, "SELECT count(*) FROM schema_migrations": 2, "SELECT count(*) FROM workspaces": 0} {
			var n int
			if err = db.QueryRowContext(t.Context(), query).Scan(&n); err != nil || n != want {
				t.Fatalf("%s got %d, %v", query, n, err)
			}
		}
		db.Close()
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("database permissions: %v %v", info, err)
	}
	if _, err := Open(t.Context(), t.TempDir()); err == nil {
		t.Fatal("directory accepted as database")
	}
}

func TestMigrationRollback(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = migrate(t.Context(), db, fstest.MapFS{"001_bad.sql": {Data: []byte("CREATE TABLE partial(id TEXT); INVALID SQL;")}})
	if err == nil {
		t.Fatal("bad migration succeeded")
	}
	var count int
	err = db.QueryRowContext(t.Context(), "SELECT count(*) FROM sqlite_master WHERE name='partial'").Scan(&count)
	if err != nil || count != 0 {
		t.Fatal("partial migration persisted", err)
	}
}
