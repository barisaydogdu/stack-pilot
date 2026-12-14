package server

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"stackpilot/internal/command"
	"stackpilot/internal/discovery"
	"stackpilot/internal/filesystem"
	"stackpilot/internal/httpapi"
)

func projectRoutes(r chi.Router, roots filesystem.Roots) {
	result := func(w http.ResponseWriter, value any, err error) {
		if err == nil {
			httpapi.JSON(w, 200, value)
			return
		}
		status := 422
		if errors.Is(err, filesystem.ErrDenied) {
			status = 403
		}
		if errors.Is(err, filesystem.ErrMissing) {
			status = 404
		}
		httpapi.Error(w, status, "directory_unavailable", err.Error(), nil)
	}
	r.Post("/api/v1/filesystem/directories", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Path   string `json:"path"`
			Hidden bool   `json:"show_hidden"`
		}
		if !httpapi.Decode(w, r, &input) {
			return
		}
		listing, err := roots.List(input.Path, input.Hidden)
		result(w, listing, err)
	})
	r.Post("/api/v1/projects/detect", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Path string `json:"path"`
		}
		if !httpapi.Decode(w, r, &input) {
			return
		}
		metadata, err := discovery.Detect(r.Context(), roots, input.Path)
		result(w, metadata, err)
	})
	r.Post("/api/v1/projects/references", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Path  string   `json:"path"`
			Files []string `json:"environment_files"`
		}
		if !httpapi.Decode(w, r, &input) {
			return
		}
		root, _, err := roots.Open(input.Path)
		if err != nil {
			result(w, nil, err)
			return
		}
		defer root.Close()
		available := map[string]bool{}
		for _, name := range input.Files {
			if !filesystem.ValidReference(name) {
				httpapi.Error(w, 422, "invalid_reference", "Use a relative file path without traversal", nil)
				return
			}
			available[name] = filesystem.Exists(root, name)
		}
		result(w, available, nil)
	})
	r.Post("/api/v1/commands/parse", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Command string `json:"command"`
		}
		if !httpapi.Decode(w, r, &input) {
			return
		}
		parsed, err := command.Parse(input.Command)
		if err != nil {
			httpapi.Error(w, 422, "invalid_command", err.Error(), nil)
			return
		}
		httpapi.JSON(w, 200, parsed)
	})
}
