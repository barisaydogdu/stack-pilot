package service

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"stackpilot/internal/environment"
	"stackpilot/internal/httpapi"
)

type environmentView struct {
	Inheritance string                 `json:"inheritance"`
	Variables   []environment.Variable `json:"variables"`
	Secrets     []secretView           `json:"secrets"`
	Runtime     []environment.Entry    `json:"runtime"`
	Revision    string                 `json:"revision"`
}

func (m *Manager) environmentView(ctx context.Context, workspace, service string) (environmentView, error) {
	c, err := m.Configuration(ctx, workspace, Base)
	if err != nil {
		return environmentView{}, err
	}
	list := c.scope("", service)
	v := environmentView{Inheritance: c.Inheritance, Variables: list, Secrets: m.secretViews(c), Runtime: []environment.Entry{}, Revision: revision(list)}
	if service != "" {
		v.Runtime = environment.Resolve([]environment.Layer{{Source: environment.Runtime, Values: environment.HostValues(m.overrides.get(service))}}, nil).Entries
	}
	return v, nil
}

func profileParam(r *http.Request) string {
	switch id := r.URL.Query().Get("profile"); id {
	case "":
		return Active
	case "base":
		return Base
	default:
		return id
	}
}

func (m *Manager) registerEnvironment(r chi.Router, respond func(http.ResponseWriter, int, any, error)) {
	const workspace = "/api/v1/workspaces/{id}/environment"
	const item = "/api/v1/services/{id}/environment"
	r.Get(workspace, func(w http.ResponseWriter, r *http.Request) {
		v, err := m.environmentView(r.Context(), chi.URLParam(r, "id"), "")
		respond(w, 200, v, err)
	})
	r.Put(workspace, func(w http.ResponseWriter, r *http.Request) {
		var u environmentUpdate
		if !httpapi.Decode(w, r, &u) {
			return
		}
		id := chi.URLParam(r, "id")
		err := m.saveEnvironment(r.Context(), id, "", u)
		var v environmentView
		if err == nil {
			v, err = m.environmentView(r.Context(), id, "")
		}
		respond(w, 200, v, err)
	})
	r.Get(workspace+"/overview", func(w http.ResponseWriter, r *http.Request) {
		v, err := m.overview(r.Context(), chi.URLParam(r, "id"), profileParam(r))
		respond(w, 200, v, err)
	})
	r.Post(workspace+"/parse", func(w http.ResponseWriter, r *http.Request) {
		var in source
		if !httpapi.Decode(w, r, &in) {
			return
		}
		pairs, notes, err := m.read(r.Context(), chi.URLParam(r, "id"), in)
		respond(w, 200, map[string]any{"variables": describePairs(pairs), "diagnostics": notes}, err)
	})
	r.Post(workspace+"/import", func(w http.ResponseWriter, r *http.Request) {
		var in importRequest
		if !httpapi.Decode(w, r, &in) {
			return
		}
		respond(w, 204, nil, m.importVariables(r.Context(), chi.URLParam(r, "id"), in))
	})
	service := func(w http.ResponseWriter, r *http.Request) (Service, bool) {
		s, err := m.record(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			respond(w, 0, nil, err)
		}
		return s, err == nil
	}
	r.Get(item, func(w http.ResponseWriter, r *http.Request) {
		if s, ok := service(w, r); ok {
			v, err := m.environmentView(r.Context(), s.WorkspaceID, s.ID)
			respond(w, 200, v, err)
		}
	})
	r.Put(item, func(w http.ResponseWriter, r *http.Request) {
		s, ok := service(w, r)
		var u environmentUpdate
		if !ok || !httpapi.Decode(w, r, &u) {
			return
		}
		if u.Inheritance != nil {
			respond(w, 0, nil, Fields{"inheritance": "Set inheritance on the workspace"})
			return
		}
		err := m.saveEnvironment(r.Context(), s.WorkspaceID, s.ID, u)
		var v environmentView
		if err == nil {
			v, err = m.environmentView(r.Context(), s.WorkspaceID, s.ID)
		}
		respond(w, 200, v, err)
	})
	r.Put(item+"/runtime", func(w http.ResponseWriter, r *http.Request) {
		s, ok := service(w, r)
		var in struct {
			Variables map[string]*string `json:"variables"`
		}
		if !ok || !httpapi.Decode(w, r, &in) {
			return
		}
		// A null value removes one override. Values stay in memory only, so a
		// credential needs no reference here.
		values := m.overrides.get(s.ID)
		if values == nil {
			values = map[string]string{}
		}
		list := []environment.Variable{}
		for k, v := range in.Variables {
			list = append(list, environment.Variable{Key: k, Value: v, Reviewed: true})
			if delete(values, k); v != nil {
				values[k] = *v
			}
		}
		if err := environment.Validate(list, nil, nil); err != nil {
			respond(w, 0, nil, err)
			return
		}
		m.overrides.set(s.ID, values)
		m.announce(context.WithoutCancel(r.Context()), s.WorkspaceID, "environment.updated", map[string]any{"scope": environment.Runtime, "service_id": s.ID})
		v, err := m.environmentView(r.Context(), s.WorkspaceID, s.ID)
		respond(w, 200, v, err)
	})
	r.Get(item+"/effective", func(w http.ResponseWriter, r *http.Request) {
		v, err := m.effective(r.Context(), chi.URLParam(r, "id"), profileParam(r), nil)
		respond(w, 200, v, err)
	})
	r.Post(item+"/validate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Profile   *string                 `json:"profile_id"`
			Variables *[]environment.Variable `json:"variables"`
		}
		if r.ContentLength != 0 && !httpapi.Decode(w, r, &in) {
			return
		}
		id := Active
		if in.Profile != nil {
			id = *in.Profile
		}
		v, err := m.effective(r.Context(), chi.URLParam(r, "id"), id, &Draft{Service: in.Variables})
		respond(w, 200, v, err)
	})
	const collection = "/api/v1/workspaces/{id}/secrets"
	r.Get(collection, func(w http.ResponseWriter, r *http.Request) {
		c, err := m.Configuration(r.Context(), chi.URLParam(r, "id"), Base)
		respond(w, 200, m.secretViews(c), err)
	})
	r.Post(collection, func(w http.ResponseWriter, r *http.Request) {
		var in secretInput
		if !httpapi.Decode(w, r, &in) {
			return
		}
		v, err := m.createSecret(r.Context(), chi.URLParam(r, "id"), in)
		respond(w, 201, v, err)
	})
	r.Get("/api/v1/secret-storage", func(w http.ResponseWriter, r *http.Request) {
		httpapi.JSON(w, 200, map[string]bool{"persistent": m.Secrets.Persistent(r.Context())})
	})
	const secret = "/api/v1/secrets/{id}"
	r.Patch(secret, func(w http.ResponseWriter, r *http.Request) {
		var in secretInput
		if !httpapi.Decode(w, r, &in) {
			return
		}
		v, err := m.updateSecret(r.Context(), chi.URLParam(r, "id"), in)
		respond(w, 200, v, err)
	})
	r.Delete(secret, func(w http.ResponseWriter, r *http.Request) {
		respond(w, 204, nil, m.deleteSecret(r.Context(), chi.URLParam(r, "id")))
	})
	r.Post(secret+"/verify", func(w http.ResponseWriter, r *http.Request) {
		ref, _, err := m.secret(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		result := map[string]any{"available": true, "message": "The value is available"}
		if _, err = m.Secrets.Get(r.Context(), ref, true); err != nil {
			result = map[string]any{"available": false, "message": err.Error()}
		}
		respond(w, 200, result, nil)
	})
}
