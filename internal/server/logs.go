package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"
	"stackpilot/internal/events"
	"stackpilot/internal/httpapi"
	"stackpilot/internal/logstream"
	"stackpilot/internal/service"
)

type entry struct {
	*events.Event
	Matches [][2]int `json:"matches,omitempty"`
}
type page struct {
	Entries    []entry  `json:"entries"`
	Instance   string   `json:"instance_id"`
	Through    uint64   `json:"through"`
	Next       uint64   `json:"next_cursor"`
	More       bool     `json:"has_more"`
	Truncated  bool     `json:"history_truncated"`
	Executions []string `json:"executions,omitempty"`
}

func logRoutes(router chi.Router, m *service.Manager) {
	// Limit concurrent snapshots (including exports held by slow readers).
	slots := make(chan struct{}, 6)
	history := func(w http.ResponseWriter, r *http.Request) {
		v, err := url.ParseQuery(r.URL.RawQuery)
		workspace, id := chi.URLParam(r, "workspace"), chi.URLParam(r, "service")
		if err != nil || workspace != "" && v.Has("workspace_id") || id != "" && (v.Has("service_id") || v.Has("workspace_id")) {
			httpapi.Error(w, 422, "invalid_scope", "Check log scope", nil)
			return
		}
		if workspace != "" {
			v.Set("workspace_id", workspace)
		}
		if id != "" {
			v.Set("service_id", id)
		}
		q, err := logstream.ParseQuery(v)
		if err != nil {
			httpapi.Error(w, 422, "invalid_filter", err.Error(), nil)
			return
		}
		if !m.Scope(r.Context(), q.Scope.Workspace, q.Scope.Services) {
			httpapi.Error(w, 404, "invalid_scope", "Workspace or service not found", nil)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			httpapi.Error(w, 429, "busy", "Too many log searches", nil)
			return
		}
		store := m.Logs()
		if v.Has("instance_id") && v.Get("instance_id") != store.Hub.Instance {
			httpapi.Error(w, 409, "expired_cursor", "Backend restarted. Reload retained history.", nil)
			return
		}
		snap := store.Snapshot(q.Scope)
		if format := v.Get("format"); format != "" {
			export(w, r, q, snap.Rows, format)
			return
		}
		p := page{Instance: store.Hub.Instance, Through: snap.Through, Entries: []entry{}, Truncated: snap.Evicted > q.After}
		if len(q.Scope.Services) == 1 {
			for i := len(snap.Rows) - 1; i >= 0; i-- {
				run := snap.Rows[i].Execution
				if len(p.Executions) == 0 || p.Executions[len(p.Executions)-1] != run {
					p.Executions = append(p.Executions, run)
				}
			}
		}
		size := 0
		for i := range snap.Rows {
			if r.Context().Err() != nil {
				return
			}
			idx := i
			if !q.Forward {
				idx = len(snap.Rows) - 1 - i
			}
			e := snap.Rows[idx]
			if !q.Match(e) {
				continue
			}
			if len(p.Entries) >= q.Limit || size+e.Size > 4<<20 {
				p.More = true
				break
			}
			p.Entries = append(p.Entries, entry{e, q.Highlights(e.Data.(*logstream.Record))})
			size += e.Size
			p.Next = e.Sequence
		}
		if !q.Forward {
			slices.Reverse(p.Entries)
		}
		httpapi.JSON(w, 200, p)
	}
	for _, path := range []string{"/logs", "/services/{service}/logs", "/workspaces/{workspace}/logs"} {
		router.Get("/api/v1"+path, history)
	}
}

func export(w http.ResponseWriter, r *http.Request, q logstream.Query, rows []*events.Event, format string) {
	mime := map[string]string{"text": "text/plain; charset=utf-8", "json": "application/json", "jsonl": "application/x-ndjson"}
	ext := format
	if format == "text" {
		ext = "log"
	}
	w.Header().Set("Content-Type", mime[format])
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="stackpilot-retained-%s.%s"`, time.Now().UTC().Format(time.DateOnly), ext))
	enc := json.NewEncoder(w)
	first := true
	if format == "json" {
		fmt.Fprint(w, "[")
	}
	for _, e := range rows {
		if r.Context().Err() != nil {
			return
		}
		if !q.Match(e) {
			continue
		}
		if format == "text" {
			d := e.Data.(*logstream.Record)
			if _, err := fmt.Fprintf(w, "%s %s/%s %s %s %s %s %s\n", e.Timestamp.Format(time.RFC3339Nano), e.Workspace, e.Service, d.Name, e.Execution, d.Stream, d.Level, d.Text()); err != nil {
				return
			}
		} else {
			if format == "json" && !first {
				fmt.Fprint(w, ",")
			}
			if enc.Encode(e) != nil {
				return
			}
		}
		first = false
	}
	if format == "json" {
		fmt.Fprint(w, "]")
	}
}
