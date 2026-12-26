package monitoring

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"stackpilot/internal/httpapi"
	"stackpilot/internal/service"
)

var ranges = map[string]time.Duration{"1m": time.Minute, "5m": 5 * time.Minute, "15m": 15 * time.Minute, "30m": 30 * time.Minute, "1h": time.Hour}

type historyResponse struct {
	Range  string   `json:"range"`
	From   int64    `json:"from"`
	To     int64    `json:"to"`
	Step   int64    `json:"step_ms"`
	Series []Series `json:"series"`
}

func (m *Manager) reply(w http.ResponseWriter, value any, err error) {
	var fields Fields
	switch {
	case err == nil:
		httpapi.JSON(w, 200, value)
	case errors.As(err, &fields):
		httpapi.Error(w, 422, "monitoring_validation_failed", fields.Error(), fields)
	case errors.Is(err, service.ErrMissing):
		httpapi.Error(w, 404, "service_not_found", err.Error(), nil)
	case errors.Is(err, service.ErrWorkspace):
		httpapi.Error(w, 404, "workspace_not_found", err.Error(), nil)
	default:
		m.log.Error("monitoring request failed", "request_id", w.Header().Get("X-Request-ID"), "error", err)
		httpapi.Error(w, 500, "internal_error", "Unable to read monitoring data", nil)
	}
}

func span(w http.ResponseWriter, r *http.Request) (string, time.Duration, bool) {
	name := cmp.Or(r.URL.Query().Get("range"), "5m")
	d, ok := ranges[name]
	if !ok {
		httpapi.Error(w, 422, "invalid_range", "Choose 1m, 5m, 15m, 30m or 1h", nil)
	}
	return name, d, ok
}

type source struct{ kind, id, name, key string }

// totalPoints bounds one response. More series get fewer points each.
const totalPoints = 9000

func (m *Manager) read(name string, d time.Duration, sources []source) historyResponse {
	now := time.Now()
	h := historyResponse{Range: name, From: now.Add(-d).UnixMilli(), To: now.UnixMilli(), Series: []Series{}}
	limit := maxPoints
	if len(sources) > 0 {
		limit = min(limit, totalPoints/len(sources))
	}
	for _, s := range sources {
		points, breaks, step := m.history.query(s.key, now, d, limit)
		h.Step = step.Milliseconds()
		h.Series = append(h.Series, Series{Kind: s.kind, ID: s.id, Name: s.name, Points: points, Restarts: breaks})
	}
	return h
}

func (m *Manager) Register(r chi.Router) {
	r.Get("/api/v1/monitoring/host", func(w http.ResponseWriter, r *http.Request) { httpapi.JSON(w, 200, m.Host()) })
	r.Get("/api/v1/monitoring/overview", func(w http.ResponseWriter, r *http.Request) {
		o, err := m.Overview(r.Context(), "")
		m.reply(w, o, err)
	})
	r.Get("/api/v1/monitoring/history", func(w http.ResponseWriter, r *http.Request) {
		name, d, ok := span(w, r)
		if !ok {
			return
		}
		_, names, err := m.catalog.Services(r.Context())
		if err != nil {
			m.reply(w, nil, err)
			return
		}
		sources := []source{{"host", "host", "Host", "host"}}
		for id, title := range names {
			sources = append(sources, source{"workspace", id, title, "workspace/" + id})
		}
		slices.SortStableFunc(sources[1:], func(a, b source) int { return strings.Compare(a.name+a.id, b.name+b.id) })
		httpapi.JSON(w, 200, m.read(name, d, sources))
	})
	r.Get("/api/v1/workspaces/{id}/metrics", func(w http.ResponseWriter, r *http.Request) {
		o, err := m.Overview(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			m.reply(w, nil, err)
			return
		}
		m.reply(w, struct {
			Host Host `json:"host"`
			Workspace
		}{o.Host, o.Workspaces[0]}, nil)
	})
	r.Get("/api/v1/workspaces/{id}/metrics/history", func(w http.ResponseWriter, r *http.Request) {
		name, d, ok := span(w, r)
		if !ok {
			return
		}
		id := chi.URLParam(r, "id")
		items, names, err := m.catalog.Services(r.Context())
		if err == nil && names[id] == "" {
			err = service.ErrWorkspace
		}
		if err != nil {
			m.reply(w, nil, err)
			return
		}
		sources := []source{{"host", "host", "Host", "host"}, {"workspace", id, names[id], "workspace/" + id}}
		wanted := map[string]bool{}
		for _, key := range r.URL.Query()["service"] {
			wanted[key] = true
		}
		for _, s := range items {
			if s.WorkspaceID == id && wanted[s.ID] {
				sources = append(sources, sourceOf(s))
			}
		}
		httpapi.JSON(w, 200, m.read(name, d, sources))
	})
	const item = "/api/v1/services/{id}"
	r.Get(item+"/metrics", func(w http.ResponseWriter, r *http.Request) {
		_, u, err := m.find(r.Context(), chi.URLParam(r, "id"))
		m.reply(w, struct {
			ServiceUsage
			Peak
		}{u, m.history.peak(u.key())}, err)
	})
	r.Get(item+"/metrics/history", func(w http.ResponseWriter, r *http.Request) {
		name, d, ok := span(w, r)
		if !ok {
			return
		}
		s, _, err := m.find(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			m.reply(w, nil, err)
			return
		}
		httpapi.JSON(w, 200, m.read(name, d, []source{sourceOf(s)}))
	})
	r.Get(item+"/processes", func(w http.ResponseWriter, r *http.Request) {
		p, err := m.Processes(r.Context(), chi.URLParam(r, "id"))
		m.reply(w, p, err)
	})
	const settings = "/api/v1/monitoring/settings"
	type view struct {
		Settings
		Defaults Settings `json:"defaults"`
	}
	r.Get(settings, func(w http.ResponseWriter, r *http.Request) { httpapi.JSON(w, 200, view{m.Settings(), Defaults()}) })
	r.Patch(settings, func(w http.ResponseWriter, r *http.Request) {
		// Fields that the request omits keep their value.
		var raw json.RawMessage
		if !httpapi.Decode(w, r, &raw) {
			return
		}
		m.configuring.Lock()
		defer m.configuring.Unlock()
		s := m.Settings()
		d := json.NewDecoder(strings.NewReader(string(raw)))
		d.DisallowUnknownFields()
		if err := d.Decode(&s); err != nil {
			httpapi.Error(w, 400, "invalid_request", "Expected monitoring settings", nil)
			return
		}
		// Decoding a map replaces whole entries. Merge each rule as well.
		var partial struct{ Rules map[string]json.RawMessage }
		_ = json.Unmarshal(raw, &partial)
		s.Rules = m.Settings().Rules
		for key, text := range partial.Rules {
			rule := s.Rules[key]
			if json.Unmarshal(text, &rule) != nil {
				httpapi.Error(w, 400, "invalid_request", "Expected monitoring settings", nil)
				return
			}
			s.Rules[key] = rule
		}
		err := m.Configure(r.Context(), s)
		m.reply(w, view{s, Defaults()}, err)
	})
}

func sourceOf(s service.Service) source {
	if s.Docker != nil {
		return source{"container", s.ID, s.Name, s.Resource()}
	}
	return source{"service", s.ID, s.Name, "service/" + s.ID}
}
