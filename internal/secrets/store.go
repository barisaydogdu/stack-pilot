// Package secrets keeps secret values out of SQLite. A reference names where
// a value lives: the system keyring, backend memory or a host variable.
package secrets

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/zalando/go-keyring"
)

const (
	Keyring     = "keyring"
	Session     = "session"
	Environment = "environment"
)

var (
	ErrMissing     = errors.New("Secret value is not set. Session values expire when StackPilot stops")
	ErrUnavailable = errors.New("The system keyring is unavailable or locked. Unlock it or use a session-only secret")
)

// Backend is persistent secure storage.
type Backend interface {
	Get(id string) (string, error)
	Set(id, value string) error
	Delete(id string) error
}

// System talks to the freedesktop Secret Service over the user's session bus.
type System struct{}

const service = "StackPilot"

func (System) Get(id string) (string, error) { return keyring.Get(service, id) }
func (System) Set(id, value string) error    { return keyring.Set(service, id, value) }
func (System) Delete(id string) error        { return keyring.Delete(service, id) }

type Reference struct {
	ID          string `json:"id"`
	Workspace   string `json:"workspace_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Storage     string `json:"storage"`
	Variable    string `json:"variable"`
	Created     string `json:"created_at"`
	Updated     string `json:"updated_at"`
}

// Store has no operation that lists values.
type Store struct {
	backend Backend // nil when persistent storage is turned off
	timeout time.Duration
	lookup  func(string) (string, bool)
	mu      sync.Mutex
	session map[string]string
	cache   map[string]string
}

func New(backend Backend) *Store {
	return &Store{backend: backend, timeout: 10 * time.Second, lookup: os.LookupEnv, session: map[string]string{}, cache: map[string]string{}}
}

// call bounds a keyring request, which can otherwise wait for an unlock
// prompt. A late result is discarded.
func call[T any](s *Store, ctx context.Context, f func() (T, error)) (T, error) {
	type reply struct {
		value T
		err   error
	}
	var zero T
	done := make(chan reply, 1)
	go func() { v, err := f(); done <- reply{v, err} }()
	timer := time.NewTimer(s.timeout)
	defer timer.Stop()
	select {
	case r := <-done:
		if errors.Is(r.err, keyring.ErrNotFound) {
			return zero, ErrMissing
		}
		if r.err != nil {
			return zero, ErrUnavailable
		}
		return r.value, nil
	case <-timer.C:
		return zero, ErrUnavailable
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// Persistent reports whether the keyring answers. It stores nothing.
func (s *Store) Persistent(ctx context.Context) bool {
	if s.backend == nil {
		return false
	}
	_, err := call(s, ctx, func() (string, error) { return s.backend.Get("availability-check") })
	return err == nil || errors.Is(err, ErrMissing)
}

// Get returns a value for process launch or comparison. fresh bypasses the
// in-memory copy of a keyring value.
func (s *Store) Get(ctx context.Context, r Reference, fresh bool) (string, error) {
	switch r.Storage {
	case Environment:
		if v, ok := s.lookup(r.Variable); ok {
			return v, nil
		}
		return "", errors.New("Host variable " + r.Variable + " is not set in StackPilot's environment")
	case Session:
		s.mu.Lock()
		defer s.mu.Unlock()
		if v, ok := s.session[r.ID]; ok {
			return v, nil
		}
		return "", ErrMissing
	}
	if s.backend == nil {
		return "", ErrUnavailable
	}
	s.mu.Lock()
	v, ok := s.cache[r.ID]
	s.mu.Unlock()
	if ok && !fresh {
		return v, nil
	}
	v, err := call(s, ctx, func() (string, error) { return s.backend.Get(r.ID) })
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		delete(s.cache, r.ID)
		return "", err
	}
	s.cache[r.ID] = v
	return v, nil
}

// Set writes a value. It never falls back to a weaker storage.
func (s *Store) Set(ctx context.Context, r Reference, value string) error {
	switch r.Storage {
	case Environment:
		return errors.New("Change the host variable outside StackPilot")
	case Session:
		s.mu.Lock()
		s.session[r.ID] = value
		s.mu.Unlock()
		return nil
	}
	if s.backend == nil {
		return ErrUnavailable
	}
	if _, err := call(s, ctx, func() (struct{}, error) { return struct{}{}, s.backend.Set(r.ID, value) }); err != nil {
		return err
	}
	s.mu.Lock()
	s.cache[r.ID] = value
	s.mu.Unlock()
	return nil
}

func (s *Store) Delete(ctx context.Context, r Reference) error {
	s.mu.Lock()
	if r.Storage == Session {
		delete(s.session, r.ID)
	} else {
		delete(s.cache, r.ID)
	}
	s.mu.Unlock()
	if r.Storage != Keyring || s.backend == nil {
		return nil
	}
	_, err := call(s, ctx, func() (struct{}, error) { return struct{}{}, s.backend.Delete(r.ID) })
	if errors.Is(err, ErrMissing) {
		return nil
	}
	return err
}

// Status describes availability without reading the keyring.
func (s *Store) Status(r Reference) string {
	if r.Storage == Keyring {
		if s.backend == nil {
			return "unavailable"
		}
		return "stored"
	}
	if _, err := s.Get(context.Background(), r, false); err != nil {
		return "missing"
	}
	return "available"
}

// ValidVariable rejects names that StackPilot reserves for itself.
func ValidVariable(name string) bool {
	return !strings.HasPrefix(name, "STACKPILOT_") || strings.HasPrefix(name, "STACKPILOT_SECRET_")
}
