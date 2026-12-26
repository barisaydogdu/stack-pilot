package git

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"stackpilot/internal/httpapi"
	"stackpilot/internal/service"
)

func (m *Manager) reply(w http.ResponseWriter, value any, err error) {
	switch {
	case err == nil:
		httpapi.JSON(w, 200, value)
	case errors.Is(err, errMissing):
		httpapi.Error(w, 404, "repository_not_found", err.Error(), nil)
	case errors.Is(err, errFile):
		httpapi.Error(w, 404, "git_file_not_found", err.Error(), nil)
	case errors.Is(err, errObject):
		httpapi.Error(w, 404, "git_object_not_found", err.Error(), nil)
	case errors.Is(err, service.ErrMissing):
		httpapi.Error(w, 404, "service_not_found", err.Error(), nil)
	case errors.Is(err, service.ErrWorkspace):
		httpapi.Error(w, 404, "workspace_not_found", err.Error(), nil)
	case errors.Is(err, ErrUnavailable):
		httpapi.Error(w, 503, "git_unavailable", err.Error(), nil)
	case errors.Is(err, ErrTimeout):
		httpapi.Error(w, 504, "git_timeout", err.Error(), nil)
	default:
		httpapi.Error(w, 422, "git_failed", explain(err), nil)
	}
}

func number(r *http.Request, key string, standard, low, high int) int {
	n, err := strconv.Atoi(cmp.Or(r.URL.Query().Get(key), strconv.Itoa(standard)))
	if err != nil {
		return standard
	}
	return max(low, min(n, high))
}

// Register adds routes that accept identities only: never a path, a revision
// expression or an option.
func (m *Manager) Register(r chi.Router) {
	everything := func(Associate) bool { return true }
	r.Get("/api/v1/git/repositories", func(w http.ResponseWriter, r *http.Request) {
		httpapi.JSON(w, 200, m.Report(r.Context(), everything))
	})
	r.Post("/api/v1/git/refresh", func(w http.ResponseWriter, r *http.Request) {
		if !m.Available() {
			m.reply(w, nil, ErrUnavailable)
			return
		}
		if err := m.discover(r.Context(), true); err != nil {
			m.reply(w, nil, err)
			return
		}
		m.each(r.Context(), func(*repo) bool { return true })
		httpapi.JSON(w, 200, m.Report(r.Context(), everything))
	})
	r.Get("/api/v1/workspaces/{id}/git", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		_, names, err := m.catalog.Services(r.Context())
		if _, ok := names[id]; err == nil && !ok {
			err = service.ErrWorkspace
		}
		if err != nil {
			m.reply(w, nil, err)
			return
		}
		httpapi.JSON(w, 200, m.Report(r.Context(), func(a Associate) bool { return a.Workspace == id }))
	})
	r.Get("/api/v1/services/{id}/git", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if !m.services.Scope(r.Context(), "", map[string]bool{id: true}) {
			m.reply(w, nil, service.ErrMissing)
			return
		}
		httpapi.JSON(w, 200, m.Report(r.Context(), func(a Associate) bool { return a.ID == id }))
	})
	with := func(fn func(context.Context, *http.Request, *repo) (any, error)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			found, err := m.find(chi.URLParam(r, "repository"))
			var value any
			if err == nil {
				value, err = fn(r.Context(), r, found)
			}
			m.reply(w, value, err)
		}
	}
	const item = "/api/v1/git/repositories/{repository}"
	r.Get(item+"/status", with(func(_ context.Context, _ *http.Request, r *repo) (any, error) {
		v, _ := m.read(r)
		return v, nil
	}))
	r.Post(item+"/refresh", with(func(ctx context.Context, _ *http.Request, r *repo) (any, error) {
		if err := m.refresh(ctx, r); err != nil {
			return nil, err
		}
		v, _ := m.read(r)
		return v, nil
	}))
	r.Get(item+"/changes", with(func(_ context.Context, _ *http.Request, r *repo) (any, error) {
		v, files := m.read(r)
		if files == nil {
			files = []File{}
		}
		return map[string]any{"counts": v.Counts, "files": files[:min(len(files), maxFiles)], "truncated": len(files) > maxFiles, "checked_at": v.Checked}, nil
	}))
	r.Get(item+"/conflicts", with(func(_ context.Context, _ *http.Request, r *repo) (any, error) {
		v, files := m.read(r)
		list := []File{}
		for _, f := range files {
			if f.Conflicted && len(list) < maxFiles {
				list = append(list, f)
			}
		}
		return map[string]any{"operation": v.Operation, "files": list}, nil
	}))
	r.Get(item+"/commits", with(func(ctx context.Context, q *http.Request, r *repo) (any, error) {
		list, more, err := m.commits(ctx, r, number(q, "skip", 0, 0, maximumDepth), number(q, "limit", defaultPage, 1, maximumPage))
		return map[string]any{"commits": list, "more": more}, err
	}))
	r.Get(item+"/stashes", with(func(ctx context.Context, _ *http.Request, r *repo) (any, error) {
		list, err := m.stashes(ctx, r)
		return map[string]any{"stashes": list}, err
	}))
	r.Get(item+"/diff", with(func(ctx context.Context, q *http.Request, r *repo) (any, error) {
		return m.worktreeDiff(ctx, r, q.URL.Query().Get("file"), q.URL.Query().Get("staged") == "true")
	}))
	r.Get(item+"/objects/{hash}/files", with(func(ctx context.Context, q *http.Request, r *repo) (any, error) {
		files, cut, err := m.objectFiles(ctx, r, chi.URLParam(q, "hash"))
		return map[string]any{"files": files, "truncated": cut}, err
	}))
	r.Get(item+"/objects/{hash}/diff", with(func(ctx context.Context, q *http.Request, r *repo) (any, error) {
		return m.objectDiff(ctx, r, chi.URLParam(q, "hash"), q.URL.Query().Get("file"))
	}))
}
