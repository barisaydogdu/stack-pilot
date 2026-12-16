package service

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"stackpilot/internal/httpapi"
)

func (m *Manager) registerRuntime(r chi.Router, respond func(http.ResponseWriter, int, any, error)) {
	const workspace = "/api/v1/workspaces/{id}"
	const item = "/api/v1/services/{id}"
	r.Post(item+"/trust", func(w http.ResponseWriter, r *http.Request) {
		var review struct {
			Updated time.Time `json:"updated_at"`
		}
		if !httpapi.Decode(w, r, &review) {
			return
		}
		respond(w, 204, nil, m.trust(r.Context(), chi.URLParam(r, "id"), review.Updated))
	})
	r.Get(workspace+"/runtime", func(w http.ResponseWriter, r *http.Request) {
		states, err := m.snapshots(r.Context(), chi.URLParam(r, "id"), r.URL.Query().Get("details"))
		respond(w, 200, states, err)
	})
	single := func(action string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength != 0 {
				httpapi.Error(w, 400, "invalid_request", "No body expected", nil)
				return
			}
			state, err := m.snapshot(r.Context(), chi.URLParam(r, "id"), action)
			respond(w, 200, state, err)
		}
	}
	r.Get(item+"/runtime", single(""))
	bulk := func(action string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var input struct {
				Action string   `json:"action"`
				IDs    []string `json:"service_ids"`
			}
			if action == "" {
				if !httpapi.Decode(w, r, &input) {
					return
				}
				if !oneOf(input.Action, "start stop restart") || len(input.IDs) == 0 {
					httpapi.Error(w, 422, "invalid_selection", "Choose a lifecycle action and at least one service", nil)
					return
				}
			} else {
				if r.ContentLength != 0 {
					httpapi.Error(w, 400, "invalid_request", "No body expected", nil)
					return
				}
				input.Action = action
			}
			results, err := m.bulk(r.Context(), chi.URLParam(r, "id"), input.Action, input.IDs)
			respond(w, 200, results, err)
		}
	}
	for _, action := range []string{"start", "stop", "restart"} {
		r.Post(item+"/"+action, single(action))
		r.Post(workspace+"/"+action, bulk(action))
	}
	r.Post(workspace+"/services/actions", bulk(""))
}
