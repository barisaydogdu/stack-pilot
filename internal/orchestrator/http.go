package orchestrator

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"stackpilot/internal/dependency"
	"stackpilot/internal/docker"
	"stackpilot/internal/environment"
	"stackpilot/internal/events"
	"stackpilot/internal/health"
	"stackpilot/internal/httpapi"
	"stackpilot/internal/process"
	"stackpilot/internal/profile"
	"stackpilot/internal/service"
)

func reply(w http.ResponseWriter, status int, data any, err error) {
	if err == nil {
		if status == 204 {
			w.WriteHeader(status)
		} else {
			httpapi.JSON(w, status, data)
		}
		return
	}
	var cycle *dependency.Cycle
	var used service.InUse
	var container *docker.Error
	var fields profile.Fields
	var invalidFields service.Fields
	var invalid *environment.Invalid
	switch {
	case errors.As(err, &fields):
		httpapi.Error(w, 422, "profile_validation_failed", fields.Error(), fields)
	case errors.As(err, &invalid):
		httpapi.JSON(w, 422, map[string]any{"error": map[string]any{"code": "environment_invalid", "message": err.Error(), "problems": invalid.Problems}})
	case errors.Is(err, service.ErrEnvironment), errors.Is(err, service.ErrEndpoint):
		httpapi.Error(w, 404, "not_found", err.Error(), nil)
	case errors.As(err, &invalidFields):
		httpapi.Error(w, 422, "remote_validation_failed", "Check the remote configuration", invalidFields)
	case errors.Is(err, profile.ErrMissing):
		httpapi.Error(w, 404, "profile_not_found", err.Error(), nil)
	case errors.Is(err, profile.ErrDuplicate):
		httpapi.Error(w, 409, "profile_name_taken", err.Error(), map[string]string{"name": err.Error()})
	case errors.As(err, &container):
		httpapi.Error(w, container.Status, container.Code, container.Message, nil)
	case errors.As(err, &cycle):
		httpapi.JSON(w, 422, map[string]any{"error": map[string]any{"code": "circular_dependency", "message": err.Error(), "cycle": cycle.Names, "service_ids": cycle.IDs}})
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, service.ErrWorkspace), errors.Is(err, service.ErrMissing):
		httpapi.Error(w, 404, "not_found", "Record not found", nil)
	case errors.As(err, &used), errors.Is(err, errStale), errors.Is(err, process.ErrTrust):
		httpapi.Error(w, 409, "operation_conflict", err.Error(), nil)
	default:
		httpapi.Error(w, 422, "invalid_configuration", err.Error(), nil)
	}
}

func (m *Engine) Register(r chi.Router) {
	const ws = "/api/v1/workspaces/{id}/"
	const item = "/api/v1/services/{id}/"
	for _, path := range []string{"graph", "dependencies", "dependencies/validate", "health", "operations", "plans"} {
		handler := func(w http.ResponseWriter, r *http.Request) {
			id := chi.URLParam(r, "id")
			ctx := r.Context()
			if r.Method == "POST" && path != "dependencies/validate" {
				var req Request
				if !httpapi.Decode(w, r, &req) {
					return
				}
				res, err := m.preview(ctx, id, req, path == "operations")
				status := 200
				if path == "operations" {
					status = 202
				}
				reply(w, status, res, err)
				return
			}
			read := m.base
			if path == "health" {
				read = m.read
			}
			s, err := read(ctx, id)
			if err != nil {
				reply(w, 0, nil, err)
				return
			}
			switch path {
			case "graph":
				reply(w, 200, s, nil)
			case "dependencies":
				reply(w, 200, s.Edges, nil)
			case "dependencies/validate":
				err = s.validate()
				if err == nil {
					for _, c := range s.Checks {
						if c.Enabled {
							if err = c.Validate(s.Endpoints[c.Endpoint]); err != nil {
								break
							}
						}
					}
				}
				if err == nil {
					for _, d := range s.Edges {
						if d.Blocking() && !s.Nodes[d.Target].Enabled {
							err = errors.New(s.Nodes[d.Source].Name + " requires disabled service " + s.Nodes[d.Target].Name)
							break
						}
					}
				}
				reply(w, 200, map[string]bool{"valid": true}, err)
			case "health":
				m.mu.Lock()
				results := m.viewLocked(s).results
				m.mu.Unlock()
				reply(w, 200, results, nil)
			case "operations":
				reply(w, 200, m.operations(id, ""), nil)
			}
		}
		if path != "plans" && path != "dependencies/validate" {
			r.Get(ws+path, handler)
		}
		if path == "plans" || path == "operations" || path == "dependencies/validate" {
			r.Post(ws+path, handler)
		}
	}
	const op = "/api/v1/operations/{id}"
	r.Get(op, m.operation)
	r.Post(op+"/cancel", m.operation)
	r.Post(op+"/retry", m.operation)
	for _, path := range []string{"dependencies", "health-checks"} {
		r.Get(item+path, m.config)
		r.Post(item+path, m.config)
		base := "/api/v1/" + path + "/{id}"
		r.Patch(base, m.config)
		r.Delete(base, m.config)
	}
	r.Put(item+"dependencies", m.config)
	r.Get(item+"dependents", m.config)
	r.Post("/api/v1/health-checks/{id}/test", m.config)
	m.registerProfiles(r)
	m.registerRemote(r)
}

func (m *Engine) operation(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ops := m.operations("", id)
	if len(ops) == 0 {
		reply(w, 0, nil, sql.ErrNoRows)
		return
	}
	op := ops[0]
	if r.Method == "GET" {
		reply(w, 200, op, nil)
		return
	}
	var options struct {
		Cleanup bool `json:"stop_new"`
		Failed  bool `json:"failed_only"`
	}
	if r.ContentLength != 0 && !httpapi.Decode(w, r, &options) {
		return
	}
	if strings.HasSuffix(r.URL.Path, "/cancel") {
		reply(w, 202, map[string]string{"state": "cancelling", "operation_id": id}, m.abort(id, options.Cleanup))
		return
	}
	if op.Completed == 0 {
		reply(w, 0, nil, service.InUse("Wait for completion first"))
		return
	}
	req := op.Request
	req.Revision = ""
	if req.profile() {
		// Applying again reuses completed steps and repeats only the rest.
		req.IDs = nil
		if req.Action == "profile_restart" {
			req.Action = "profile_apply"
		}
	} else if options.Failed {
		req.IDs = []string{}
		for _, t := range op.Steps {
			if t.Root && t.State != "succeeded" && t.State != "already_running" {
				req.IDs = append(req.IDs, t.ID)
			}
		}
		if req.Action == "stop_all" {
			req.Action = "stop"
		}
	}
	result, err := m.preview(r.Context(), op.Workspace, req, true)
	reply(w, 202, result, err)
}

func (m *Engine) config(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tx, err := m.services.Database().BeginTx(ctx, nil)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	defer tx.Rollback()
	id := chi.URLParam(r, "id")
	path := r.URL.Path
	isHealth := strings.Contains(path, "/health-checks")
	collection := strings.HasPrefix(path, "/api/v1/services/")
	var owner, workspace string
	query := "SELECT id,workspace_id FROM services WHERE id=?"
	if !collection {
		query = "SELECT source_service_id,workspace_id FROM service_dependencies WHERE id=?"
		if isHealth {
			query = "SELECT h.service_id,s.workspace_id FROM health_checks h JOIN services s ON s.id=h.service_id WHERE h.id=?"
		}
	}
	if err = tx.QueryRowContext(ctx, query, id).Scan(&owner, &workspace); err != nil {
		reply(w, 0, nil, err)
		return
	}
	s, err := load(ctx, tx, workspace)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	edges := append([]dependency.Edge{}, s.Out[owner]...)
	checks := []health.Check{}
	var check health.Check
	for _, c := range s.Checks {
		if c.Service == owner {
			checks = append(checks, c)
			if c.ID == id {
				check = c
			}
		}
	}
	if r.Method == "GET" {
		if isHealth {
			reply(w, 200, checks, nil)
			return
		}
		if strings.HasSuffix(path, "/dependents") {
			edges = append([]dependency.Edge{}, s.In[owner]...)
		}
		reply(w, 200, edges, nil)
		return
	}
	if strings.HasSuffix(path, "/test") {
		if !check.Enabled {
			reply(w, 0, nil, errors.New("Enable the health check before testing"))
			return
		}
		tx.Rollback()
		reply(w, 200, m.health.Test(ctx, m.target(s, check, m.services.Status(s.Nodes[owner]))), nil)
		return
	}
	status := 200
	if r.Method == "POST" {
		status = 201
	} else if r.Method == "DELETE" {
		status = 204
	}
	var result any
	kind := "dependency.changed"
	if isHealth {
		kind = "health.configuration.changed"
		if collection {
			check.Config = health.Defaults()
		}
		orig := check
		if r.Method != "DELETE" && !httpapi.Decode(w, r, &check) {
			return
		}
		check.ID = orig.ID
		check.Created = orig.Created
		err = writeCheck(ctx, tx, s, owner, &check, r.Method == "DELETE")
		result = check
	} else {
		idx := slices.IndexFunc(edges, func(e dependency.Edge) bool { return e.ID == id })
		switch r.Method {
		case "PUT":
			if !httpapi.Decode(w, r, &edges) {
				return
			}
			if edges == nil {
				reply(w, 0, nil, errors.New("Supply an array of dependencies"))
				return
			}
		case "DELETE":
			edges = slices.Delete(edges, idx, idx+1)
		case "POST":
			e := dependency.Edge{Enabled: true, Timeout: 30000, Kind: "required", Condition: "running"}
			if !httpapi.Decode(w, r, &e) {
				return
			}
			e.ID = ""
			idx = len(edges)
			edges = append(edges, e)
		case "PATCH":
			if !httpapi.Decode(w, r, &edges[idx]) {
				return
			}
			edges[idx].ID = id
		}
		err = writeEdges(ctx, tx, s, owner, edges)
		result = edges
		if r.Method == "POST" || r.Method == "PATCH" {
			result = edges[idx]
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err == nil {
		m.hub.Publish(events.Identity{Workspace: workspace, Service: owner}, kind, map[string]string{"method": r.Method}, 128)
	}
	reply(w, status, result, err)
}
