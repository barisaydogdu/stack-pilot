package workspace

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type Service struct{ repo *Repository }

func NewService(repo *Repository) *Service                               { return &Service{repo} }
func (s *Service) Get(ctx context.Context, id string) (Workspace, error) { return s.repo.get(ctx, id) }
func (s *Service) List(ctx context.Context, q, order string) ([]Workspace, error) {
	return s.repo.list(ctx, q, order)
}
func (s *Service) Delete(ctx context.Context, id string) error { return s.repo.delete(ctx, id) }

func apply(w *Workspace, c Changes) error {
	fields := ValidationError{}
	if c.Name != nil {
		w.Name = strings.TrimSpace(*c.Name)
	}
	if w.Name == "" {
		fields["name"] = "Workspace name is required"
	} else if utf8.RuneCountInString(w.Name) > 80 || strings.ContainsRune(w.Name, 0) {
		fields["name"] = "Use a valid name of up to 80 characters"
	}
	if c.Description != nil {
		w.Description = *c.Description
	}
	if utf8.RuneCountInString(w.Description) > 500 || strings.ContainsRune(w.Description, 0) {
		fields["description"] = "Use a description of up to 500 characters"
	}
	if c.RootDirectory != nil {
		w.RootDirectory = *c.RootDirectory
		if w.RootDirectory != "" {
			info, err := os.Stat(w.RootDirectory)
			if err != nil || !info.IsDir() {
				fields["root_directory"] = "Enter an existing directory"
			}
		}
	}
	if c.Icon != nil {
		w.Icon = *c.Icon
	}
	switch w.Icon {
	case "layers", "code", "box", "globe", "database", "terminal", "rocket", "folder":
	default:
		fields["icon"] = "Select a workspace icon"
	}
	if c.Color != nil {
		w.Color = *c.Color
	}
	if ok, _ := regexp.MatchString("^#[a-fA-F0-9]{6}$", w.Color); !ok {
		fields["color"] = "Use a six-digit hex color"
	}
	if c.Pinned != nil {
		w.Pinned = *c.Pinned
	}
	if len(fields) > 0 {
		return fields
	}
	return nil
}

func (s *Service) Create(ctx context.Context, c Changes) (Workspace, error) {
	now := time.Now().UTC()
	w := Workspace{ID: rand.Text(), CreatedAt: now, UpdatedAt: now, Icon: "layers", Color: "#818CF8"}
	if err := apply(&w, c); err != nil {
		return w, err
	}
	return w, s.repo.insert(ctx, w)
}

func (s *Service) Update(ctx context.Context, id string, c Changes) (Workspace, error) {
	return s.repo.update(ctx, id, func(w *Workspace) error {
		w.UpdatedAt = time.Now().UTC()
		return apply(w, c)
	})
}

func (s *Service) Open(ctx context.Context, id string) (Workspace, error) {
	return s.repo.update(ctx, id, func(w *Workspace) error {
		now := time.Now().UTC()
		w.LastOpenedAt = &now
		w.UpdatedAt = now
		return nil
	})
}

func (s *Service) Duplicate(ctx context.Context, id string) (Workspace, error) {
	original, err := s.Get(ctx, id)
	if err != nil {
		return Workspace{}, err
	}
	base := []rune(original.Name)
	for n := 1; ; n++ {
		suffix := " Copy"
		if n > 1 {
			suffix = fmt.Sprintf(" Copy %d", n)
		}
		name := string(base[:min(len(base), 80-len(suffix))]) + suffix
		duplicate, err := s.Create(ctx, Changes{Name: &name, Description: &original.Description, RootDirectory: &original.RootDirectory, Icon: &original.Icon, Color: &original.Color})
		if !errors.Is(err, ErrDuplicate) {
			return duplicate, err
		}
	}
}
