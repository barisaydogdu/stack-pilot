package service

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"stackpilot/internal/docker"
	"stackpilot/internal/httpapi"
)

func (m *Manager) registerDocker(r chi.Router, respond func(http.ResponseWriter, int, any, error)) {
	status := func(w http.ResponseWriter, r *http.Request) {
		result := struct {
			docker.Availability
			Registered int `json:"registered"`
		}{Availability: docker.Availability{State: "unavailable", Message: "Docker integration is not available"}}
		if m.docker != nil {
			result.Availability = m.docker.Refresh(r.Context())
		}
		err := m.db.QueryRowContext(r.Context(), "SELECT count(DISTINCT engine_id||'/'||container_id) FROM docker_services").Scan(&result.Registered)
		respond(w, 200, result, err)
	}
	r.Get("/api/v1/docker/status", status)
	// Refresh already retries a lost connection. Reconnect is its explicit form.
	r.Post("/api/v1/docker/reconnect", status)
	r.Get("/api/v1/docker/containers", func(w http.ResponseWriter, r *http.Request) {
		items, err := m.docker.List(r.Context())
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		result, err := m.associate(r.Context(), items)
		respond(w, 200, result, err)
	})
	r.Get("/api/v1/docker/containers/{container}", func(w http.ResponseWriter, r *http.Request) {
		item, err := m.docker.Inspect(r.Context(), chi.URLParam(r, "container"))
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		result, err := m.associate(r.Context(), []docker.Info{item})
		if err != nil {
			respond(w, 0, nil, err)
			return
		}
		respond(w, 200, result[0], nil)
	})
	r.Post("/api/v1/workspaces/{id}/docker-services", func(w http.ResponseWriter, r *http.Request) {
		var input Registration
		if !httpapi.Decode(w, r, &input) {
			return
		}
		s, err := m.RegisterContainer(r.Context(), chi.URLParam(r, "id"), input)
		respond(w, 201, s, err)
	})
	r.Patch("/api/v1/services/{id}/docker", func(w http.ResponseWriter, r *http.Request) {
		var input Permissions
		if !httpapi.Decode(w, r, &input) {
			return
		}
		if input == (Permissions{}) {
			httpapi.Error(w, 400, "invalid_request", "Supply fields to update", nil)
			return
		}
		s, err := m.Permit(r.Context(), chi.URLParam(r, "id"), input)
		respond(w, 200, s, err)
	})
	r.Post("/api/v1/services/{id}/docker/rebind", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Permissions
			Container string `json:"container_id"`
			Confirm   bool   `json:"confirm"`
		}
		if !httpapi.Decode(w, r, &input) {
			return
		}
		s, err := m.Rebind(r.Context(), chi.URLParam(r, "id"), input.Container, input.Confirm, input.Permissions)
		respond(w, 200, s, err)
	})
}
