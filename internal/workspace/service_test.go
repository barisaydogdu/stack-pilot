package workspace

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"stackpilot/internal/database"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/process"
)

func TestConcurrentPartialUpdates(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewService(NewRepository(db), process.New(filesystem.Roots{}, time.Second, 1))
	name, desc, pin := "Project", "Local", true
	w, err := s.Create(ctx, Changes{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	for _, patch := range []Changes{{Description: &desc}, {Pinned: &pin}} {
		go func() { _, err := s.Update(ctx, w.ID, patch); done <- err }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	got, err := s.Get(ctx, w.ID)
	if err != nil || got.Description != desc || !got.Pinned {
		t.Fatal("lost patch", got, err)
	}
	for range 2 {
		go func() { _, err := s.Duplicate(ctx, w.ID); done <- err }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	copies, err := s.List(ctx, "copy", "name")
	if err != nil || len(copies) != 2 || copies[0].ID == copies[1].ID || copies[0].Name == copies[1].Name {
		t.Fatal(copies, err)
	}
	if _, err = s.Create(ctx, Changes{Name: &name}); !errors.Is(err, ErrDuplicate) {
		t.Fatal("missing duplicate error", err)
	}
}
