package service

import (
	"context"

	"stackpilot/internal/logstream"
)

func (m *Manager) Logs() *logstream.Store { return m.runtime.Logs }

// Scope checks membership without inspecting project directories.
func (m *Manager) Scope(ctx context.Context, workspace string, ids map[string]bool) bool {
	var found int
	if workspace != "" && m.db.QueryRowContext(ctx, "SELECT 1 FROM workspaces WHERE id=?", workspace).Scan(&found) != nil {
		return false
	}
	for id := range ids {
		var owner string
		if m.db.QueryRowContext(ctx, "SELECT workspace_id FROM services WHERE id=?", id).Scan(&owner) != nil || workspace != "" && owner != workspace {
			return false
		}
	}
	return true
}
