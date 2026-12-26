package service

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"stackpilot/internal/docker"
	"stackpilot/internal/environment"
	"stackpilot/internal/httpapi"
	"stackpilot/internal/process"
	"stackpilot/internal/profile"
)

func Register(r chi.Router, m *Manager, logger *slog.Logger) {
	respond := func(w http.ResponseWriter, status int, result any, err error) {
		var fields Fields
		var used InUse
		var launch process.LaunchError
		var container *docker.Error
		var invalid *environment.Invalid
		var variables environment.Fields
		switch {
		case err == nil:
			if status == 204 {
				w.WriteHeader(status)
			} else {
				httpapi.JSON(w, status, result)
			}
		case errors.Is(err, errTerminalDirectory):
			httpapi.Error(w, 422, "terminal_directory", err.Error(), nil)
		case errors.Is(err, errTerminalDesktop), errors.Is(err, errTerminalMissing), errors.Is(err, errTerminalStart):
			httpapi.Error(w, 503, "terminal_unavailable", err.Error(), nil)
		case errors.As(err, &container):
			httpapi.Error(w, container.Status, container.Code, container.Message, nil)
		case errors.As(err, &invalid):
			httpapi.JSON(w, 422, map[string]any{"error": map[string]any{"code": "environment_invalid", "message": err.Error(), "service_name": invalid.Service, "problems": invalid.Problems}})
		case errors.As(err, &variables):
			httpapi.Error(w, 422, "environment_validation_failed", variables.Error(), variables)
		case errors.Is(err, profile.ErrMissing):
			httpapi.Error(w, 404, "profile_not_found", err.Error(), nil)
		case errors.As(err, &launch):
			httpapi.Error(w, 422, "launch_failed", err.Error(), nil)
		case errors.As(err, &used):
			httpapi.Error(w, 409, "service_in_use", err.Error(), nil)
		case conflict(err):
			httpapi.Error(w, 409, "process_conflict", err.Error(), nil)
		case errors.Is(err, process.ErrClosing):
			httpapi.Error(w, 503, "shutting_down", err.Error(), nil)
		case errors.As(err, &fields):
			httpapi.Error(w, 422, "service_validation_failed", fields.Error(), fields)
		case errors.Is(err, ErrEnvironment), errors.Is(err, ErrEndpoint):
			httpapi.Error(w, 404, "not_found", err.Error(), nil)
		case errors.Is(err, ErrMissing):
			httpapi.Error(w, 404, "service_not_found", err.Error(), nil)
		case errors.Is(err, ErrWorkspace):
			httpapi.Error(w, 404, "workspace_not_found", err.Error(), nil)
		case errors.Is(err, ErrDuplicate):
			httpapi.Error(w, 409, "service_name_taken", err.Error(), map[string]string{"name": err.Error()})
		default:
			logger.Error("service configuration error", "request_id", w.Header().Get("X-Request-ID"), "error", err)
			httpapi.Error(w, 500, "internal_error", "Unable to save or load service configuration", nil)
		}
	}
	m.registerRuntime(r, respond)
	m.registerDocker(r, respond)
	m.registerEnvironment(r, respond)
	const collection = "/api/v1/workspaces/{id}/services"
	const item = "/api/v1/services/{id}"
	r.Get(collection, func(w http.ResponseWriter, r *http.Request) {
		list, err := m.List(r.Context(), chi.URLParam(r, "id"))
		respond(w, 200, list, err)
	})
	r.Post(collection, func(w http.ResponseWriter, r *http.Request) {
		var c Changes
		if !httpapi.Decode(w, r, &c) {
			return
		}
		s, err := m.Create(r.Context(), chi.URLParam(r, "id"), c)
		respond(w, 201, s, err)
	})
	r.Get(item, func(w http.ResponseWriter, r *http.Request) {
		s, err := m.Get(r.Context(), chi.URLParam(r, "id"))
		respond(w, 200, s, err)
	})
	r.Patch(item, func(w http.ResponseWriter, r *http.Request) {
		var c Changes
		if !httpapi.Decode(w, r, &c) {
			return
		}
		if c == (Changes{}) {
			httpapi.Error(w, 400, "invalid_request", "Supply fields to update", nil)
			return
		}
		s, err := m.Update(r.Context(), chi.URLParam(r, "id"), c)
		respond(w, 200, s, err)
	})
	r.Delete(item, func(w http.ResponseWriter, r *http.Request) {
		err := m.Delete(r.Context(), chi.URLParam(r, "id"))
		respond(w, 204, nil, err)
	})
	r.Post(item+"/terminal", func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != 0 {
			httpapi.Error(w, 400, "invalid_request", "Open a terminal without a request body", nil)
			return
		}
		respond(w, 204, nil, m.openTerminal(r.Context(), chi.URLParam(r, "id")))
	})
	r.Post(item+"/duplicate", func(w http.ResponseWriter, r *http.Request) {
		s, err := m.Duplicate(r.Context(), chi.URLParam(r, "id"))
		respond(w, 201, s, err)
	})
}
