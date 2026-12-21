package secrets

import (
	"errors"
	"strings"
	"testing"
)

type memory map[string]string

func (m memory) Get(id string) (string, error) {
	if v, ok := m[id]; ok {
		return v, nil
	}
	return "", errors.New("backend detail")
}
func (m memory) Set(id, value string) error { m[id] = value; return nil }
func (m memory) Delete(id string) error     { delete(m, id); return nil }

func TestStorage(t *testing.T) {
	backend := memory{}
	s := New(backend)
	kept, session := Reference{ID: "a", Storage: Keyring}, Reference{ID: "b", Storage: Session}
	for _, r := range []Reference{kept, session} {
		if err := s.Set(t.Context(), r, "value-"+r.ID); err != nil {
			t.Fatal(err)
		}
		if v, err := s.Get(t.Context(), r, true); err != nil || v != "value-"+r.ID {
			t.Fatal(v, err)
		}
	}
	if len(backend) != 1 {
		t.Fatal("session value reached the keyring")
	}
	if v, err := New(backend).Get(t.Context(), kept, true); err != nil || v != "value-a" {
		t.Fatal("keyring value lost after restart", err)
	}
	if _, err := New(backend).Get(t.Context(), session, true); err == nil {
		t.Fatal("session value survived a restart")
	}
	if err := s.Delete(t.Context(), kept); err != nil || len(backend) != 0 {
		t.Fatal(err)
	}
	if _, err := s.Get(t.Context(), kept, true); err == nil || strings.Contains(err.Error(), "backend detail") {
		t.Fatal(err)
	}
}

func TestNoSilentFallback(t *testing.T) {
	s := New(nil)
	if s.Persistent(t.Context()) {
		t.Fatal("reported persistent storage")
	}
	if err := s.Set(t.Context(), Reference{ID: "a", Storage: Keyring}, "x"); err == nil {
		t.Fatal("stored without a keyring")
	}
	t.Setenv("SHOP_DB", "from-host")
	if v, err := s.Get(t.Context(), Reference{Storage: Environment, Variable: "SHOP_DB"}, true); err != nil || v != "from-host" {
		t.Fatal(v, err)
	}
	if ValidVariable("STACKPILOT_TOKEN") || !ValidVariable("STACKPILOT_SECRET_DB") {
		t.Fatal("own settings can be referenced")
	}
}
