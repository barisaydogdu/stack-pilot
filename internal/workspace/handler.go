package workspace

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"stackpilot/internal/httpapi"
	"stackpilot/internal/process"
)

type Handler struct {
	service *Service
	logger  *slog.Logger
}

func (h Handler) respond(w http.ResponseWriter, r *http.Request, status int, result any, err error) {
	var validation ValidationError
	switch {
	case err == nil:
		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}
		httpapi.JSON(w, status, result)
	case errors.As(err, &validation):
		httpapi.Error(w, 422, "workspace_validation_failed", validation.Error(), validation)
	case errors.Is(err, process.ErrActive):
		httpapi.Error(w, 409, "process_active", err.Error(), nil)
	case errors.Is(err, ErrDuplicate):
		httpapi.Error(w, 409, "workspace_name_taken", "Workspace name already exists", map[string]string{"name": "A workspace with this name already exists"})
	case errors.Is(err, ErrNotFound):
		httpapi.Error(w, 404, "workspace_not_found", "Workspace not found", nil)
	case errors.Is(err, ErrSort):
		httpapi.Error(w, 400, "invalid_sort", "Unknown sort order", nil)
	default:
		if r.Context().Err() != nil {
			return
		}
		h.logger.ErrorContext(r.Context(), "workspace operation failed", "request_id", w.Header().Get("X-Request-ID"), "error", err)
		httpapi.Error(w, 500, "internal_error", "Could not complete the workspace operation", nil)
	}
}

func (h Handler) save(w http.ResponseWriter, r *http.Request) {
	var c *Changes
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&c)
	if err == nil {
		if extra := decoder.Decode(new(any)); extra != io.EOF {
			if extra == nil {
				extra = errors.New("trailing value")
			}
			err = extra
		}
	}
	if err != nil || c == nil || r.Method == http.MethodPatch && *c == (Changes{}) {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			httpapi.Error(w, 413, "body_too_large", "Request body too large", nil)
			return
		}
		httpapi.Error(w, 400, "invalid_request", "Expected a JSON object with workspace fields", nil)
		return
	}
	if r.Method == http.MethodPost {
		item, err := h.service.Create(r.Context(), *c)
		h.respond(w, r, 201, item, err)
	} else {
		item, err := h.service.Update(r.Context(), chi.URLParam(r, "id"), *c)
		h.respond(w, r, 200, item, err)
	}
}

func Routes(s *Service, logger *slog.Logger) http.Handler {
	h := Handler{s, logger}
	router := chi.NewRouter()
	router.Get("/", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		items, err := s.List(r.Context(), q.Get("search"), q.Get("sort"))
		h.respond(w, r, 200, items, err)
	})
	router.Post("/", h.save)
	router.Patch("/{id}", h.save)
	router.Get("/{id}", func(w http.ResponseWriter, r *http.Request) {
		item, err := s.Get(r.Context(), chi.URLParam(r, "id"))
		h.respond(w, r, 200, item, err)
	})
	router.Delete("/{id}", func(w http.ResponseWriter, r *http.Request) {
		err := s.Delete(r.Context(), chi.URLParam(r, "id"))
		h.respond(w, r, 204, nil, err)
	})
	router.Post("/{id}/open", func(w http.ResponseWriter, r *http.Request) {
		item, err := s.Open(r.Context(), chi.URLParam(r, "id"))
		h.respond(w, r, 200, item, err)
	})
	router.Post("/{id}/duplicate", func(w http.ResponseWriter, r *http.Request) {
		item, err := s.Duplicate(r.Context(), chi.URLParam(r, "id"))
		h.respond(w, r, 201, item, err)
	})
	return router
}
