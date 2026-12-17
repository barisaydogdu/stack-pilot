package service

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"stackpilot/internal/process"
)

func (s Service) launchConfig() process.Config {
	return process.Config{
		ID: s.ID, Name: s.Name, Workspace: s.WorkspaceID, Mode: s.Mode, Directory: s.Directory,
		Executable: s.Executable, Arguments: s.Arguments, Enabled: s.Enabled, Trusted: s.Trusted,
	}
}

func (m *Manager) snapshot(ctx context.Context, id, action string) (process.Status, error) {
	s, err := m.record(ctx, id)
	if err != nil {
		return process.Status{}, err
	}
	if action != "" {
		if _, err = m.act(ctx, s, action); err != nil {
			return process.Status{}, err
		}
		// An edit may have committed during a slow stop or restart.
		s, err = m.record(ctx, id)
		if err != nil {
			return process.Status{}, err
		}
	}
	return m.runtime.Status(s.launchConfig(), true), nil
}

func (m *Manager) snapshots(ctx context.Context, workspace, details string) ([]process.Status, error) {
	items, err := m.saved(ctx, workspace)
	if err != nil {
		return nil, err
	}
	states := make([]process.Status, 0, len(items))
	for _, s := range items {
		states = append(states, m.runtime.Status(s.launchConfig(), s.ID == details))
	}
	return states, nil
}

// Bind approval to the exact record the user reviewed, even across tabs.
func (m *Manager) trust(ctx context.Context, id string, reviewed time.Time) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s, err := scan(tx.QueryRowContext(ctx, selection+"WHERE id=?", id))
	if err != nil {
		return err
	}
	if s.Mode != "local" {
		return process.ErrExternal
	}
	if !s.UpdatedAt.Equal(reviewed) {
		return process.ErrTrust
	}
	if _, err = tx.ExecContext(ctx, "UPDATE services SET trusted=1 WHERE id=?", id); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *Manager) act(ctx context.Context, s Service, action string) (string, error) {
	if s.Mode != "local" {
		return "", process.ErrExternal
	}
	var end func(string)
	if m.Guard != nil {
		var err error
		end, err = m.Guard(s, action)
		if err != nil {
			return "", err
		}
	}
	result, err := m.Execute(ctx, s, action)
	if end != nil {
		end(result)
	}
	return result, err
}

func (m *Manager) Database() *sql.DB               { return m.db }
func (m *Manager) Parallelism() int                { return m.runtime.Parallelism() }
func (m *Manager) Status(s Service) process.Status { return m.runtime.Status(s.launchConfig(), false) }

func (m *Manager) Execute(ctx context.Context, s Service, action string) (string, error) {
	return m.runtime.Do(ctx, s.launchConfig(), action, func(ctx context.Context) (process.Config, error) {
		fresh, err := m.record(ctx, s.ID)
		if err == nil && !s.UpdatedAt.Equal(fresh.UpdatedAt) {
			return process.Config{}, process.ErrTrust
		}
		return fresh.launchConfig(), err
	})
}

type outcome struct {
	ID      string `json:"service_id"`
	Result  string `json:"result"`
	Message string `json:"message,omitempty"`
}

func (m *Manager) bulk(ctx context.Context, workspace, action string, ids []string) ([]outcome, error) {
	items, err := m.saved(ctx, workspace)
	if err != nil {
		return nil, err
	}
	if ids != nil {
		index := make(map[string]Service, len(items))
		for _, s := range items {
			index[s.ID] = s
		}
		items = nil
		for _, id := range ids {
			s, ok := index[id]
			if !ok {
				return nil, Fields{"service_ids": "Choose distinct services from this workspace"}
			}
			delete(index, id)
			items = append(items, s)
		}
	}
	results := make([]outcome, len(items))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(len(items), m.runtime.Parallelism()) {
		wg.Go(func() {
			for i := range jobs {
				s := items[i]
				result, err := m.act(ctx, s, action)
				o := outcome{ID: s.ID, Result: result}
				if err != nil {
					o.Result = "failed"
					o.Message = "Unable to complete operation"
					var launch process.LaunchError
					if errors.As(err, &launch) || conflict(err) || errors.Is(err, process.ErrClosing) {
						o.Message = err.Error()
					}
					if errors.Is(err, process.ErrDisabled) || errors.Is(err, process.ErrExternal) {
						o.Result = "skipped"
					}
				}
				results[i] = o
			}
		})
	}
	for i := range items {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return results, nil
}

func conflict(err error) bool {
	var used InUse
	return errors.As(err, &used) || errors.Is(err, process.ErrActive) || errors.Is(err, process.ErrDisabled) || errors.Is(err, process.ErrExternal) || errors.Is(err, process.ErrTrust) || errors.Is(err, process.ErrCleanup)
}
