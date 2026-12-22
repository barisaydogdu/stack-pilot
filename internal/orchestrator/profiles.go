package orchestrator

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"stackpilot/internal/dependency"
	"stackpilot/internal/environment"
	"stackpilot/internal/events"
	"stackpilot/internal/health"
	"stackpilot/internal/httpapi"
	"stackpilot/internal/profile"
	"stackpilot/internal/service"
)

func (r Request) profile() bool { return strings.HasPrefix(r.Action, "profile_") }

// applies reports whether the action changes the applied profile.
func (r Request) applies() bool {
	return r.Action == "profile_start" || r.Action == "profile_apply" || r.Action == "profile_restart"
}

// overlay adjusts saved links to the modes and conditions of a profile.
func overlay(s Snapshot, c service.Configuration) Snapshot {
	s.config, s.conflicts = c, map[string]string{}
	s.Checks = maps.Clone(s.Checks)
	items := make([]service.Service, 0, len(s.IDs))
	nodes := map[string]service.Service{}
	for _, id := range s.IDs {
		n := c.Overlay(s.Nodes[id])
		nodes[id] = n
		items = append(items, n)
		if n.Mode == "remote" {
			for _, ep := range s.Nodes[id].Endpoints {
				delete(s.Checks, ep.ID)
			}
			for _, ep := range c.Remote().Of(id) {
				if check, ok := health.RemoteCheck(ep); ok {
					s.Checks[ep.ID] = check
				}
			}
			if problem := c.RemoteProblem(n); problem != "" {
				s.conflicts[id] = problem
			}
		}
	}
	s.full = dependency.Overlay(items, s.Edges)
	h := sha256.New()
	fmt.Fprintln(h, s.Revision)
	c.Digest(h)
	s.Revision = fmt.Sprintf("%x", h.Sum(nil))
	edges := []dependency.Edge{}
	index := map[[3]string]int{}
	for _, d := range s.Edges {
		target, source := nodes[d.Target], s.Nodes[d.Source].Name
		if nodes[d.Source].Mode == "remote" {
			continue // What a remote service needs is not our concern.
		}
		if d.Enabled && d.Kind != "informational" {
			if d.Kind == "optional" && target.Excluded != "" {
				d.Enabled = false
				edges = append(edges, d)
				continue
			}
			condition := c.Profile.Service(d.Target).Condition
			if condition == "" {
				condition = d.Condition
			}
			if target.Mode == "remote" {
				d, condition = remoteGate(s, target, source, d, condition)
			} else if condition == "ready" && d.Condition == "running" {
				d.Endpoint = checked(s, target)
				if d.Endpoint == "" {
					s.conflicts[d.Target] = target.Name + " needs an enabled health check before " + source + " can wait for Ready"
				}
			} else if condition == "running" {
				d.Endpoint = ""
			}
			d.Condition = condition
			if target.Mode == "external" {
				d.Auto = false
				if d.Condition == "running" {
					s.conflicts[d.Target] = source + " waits for the process of " + target.Name + ", which this profile runs externally. Choose the Ready condition and configure a health check"
				}
			} else if target.Mode == "local" && target.BaseMode() != "local" {
				d.Auto = true
			}
		}
		key := [3]string{d.Source, d.Target, d.Endpoint}
		if at, ok := index[key]; ok {
			// Two links can end on the same gate. Keep the stricter one.
			if d.Blocking() && !edges[at].Blocking() {
				edges[at] = d
			}
			continue
		}
		index[key] = len(edges)
		edges = append(edges, d)
	}
	s.Graph = dependency.Overlay(items, edges)
	return s
}

// checked prefers the primary endpoint with an enabled health check.
func checked(s Snapshot, n service.Service) string {
	id := ""
	for _, ep := range n.Endpoints {
		if s.Checks[ep.ID].Enabled && (id == "" || ep.Primary) {
			id = ep.ID
		}
	}
	return id
}

// reach returns the services that a start from these roots can involve.
func reach(s Snapshot, roots []string) map[string]bool {
	seen := map[string]bool{}
	expanded := map[string]bool{}
	queue := slices.Clone(roots)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if expanded[id] {
			continue
		}
		expanded[id], seen[id] = true, true
		for _, d := range s.Out[id] {
			if !d.Enabled || d.Kind == "informational" {
				continue
			}
			seen[d.Target] = true
			if d.Auto && startable(s.Nodes[d.Target]) {
				queue = append(queue, d.Target)
			}
		}
	}
	return seen
}

// inspect resolves environments for the planned services and compares live
// executions. Stop actions need neither.
func (m *Engine) inspect(ctx context.Context, s Snapshot, r Request) (map[string]*environment.Resolution, map[string]service.Drift) {
	resolved, drift := map[string]*environment.Resolution{}, map[string]service.Drift{}
	if strings.HasPrefix(r.Action, "stop") || r.Action == "profile_stop" {
		return resolved, drift
	}
	roots := r.IDs
	if r.profile() {
		roots = s.IDs
	} else if roots == nil {
		roots = s.IDs
	}
	for id := range reach(s, roots) {
		n := s.Nodes[id]
		if r.profile() {
			d := m.services.Drift(ctx, s.config, n)
			if d.Live {
				drift[id] = d
				if d.Target != nil {
					resolved[id] = d.Target
				}
				continue
			}
		}
		if n.Mode == "local" && n.Enabled {
			resolved[id] = m.services.Environment(ctx, s.config, n, service.Draft{})
		}
	}
	return resolved, drift
}

type Item struct {
	ID     string `json:"service_id"`
	Name   string `json:"name"`
	Reason string `json:"reason,omitempty"`
	// Address of a remote service.
	Endpoint string   `json:"endpoint,omitempty"`
	Keys     []string `json:"changed_keys,omitempty"`
}

// Transition groups the impact of a profile action.
type Transition struct {
	From     string `json:"from_profile_id"`
	FromName string `json:"from_name"`
	To       string `json:"to_profile_id"`
	ToName   string `json:"to_name"`
	Start    []Item `json:"start"`
	Stop     []Item `json:"stop"`
	Restart  []Item `json:"restart"`
	Keep     []Item `json:"keep"`
	External []Item `json:"external"`
	Remote   []Item `json:"remote"`
	// Remote environments before and after the transition.
	FromEnvironment string `json:"from_remote_environment,omitempty"`
	ToEnvironment   string `json:"to_remote_environment,omitempty"`
	Conflicts       []Item `json:"conflicts"`
}

const baseName = "Base workspace"

func profileName(c service.Configuration, id string) string {
	for _, p := range c.Profiles {
		if p.ID == id {
			return p.Name
		}
	}
	return baseName
}

// owned reports whether StackPilot started this exact execution for a
// profile or as a dependency. Everything else counts as manual.
func owned(v view, id string) bool {
	execution := v.runtime[id].Execution
	return execution != "" && (v.profiled[id] == execution || v.automatic[id] == execution)
}

// profilePlan builds on the ordinary startup plan. The same scheduler
// executes the result.
func profilePlan(s Snapshot, r Request, v view) (Plan, error) {
	c := s.config
	r.IDs = nil
	t := &Transition{From: c.Applied, FromName: profileName(c, c.Applied), To: r.Profile, ToName: profileName(c, r.Profile),
		Start: []Item{}, Stop: []Item{}, Restart: []Item{}, Keep: []Item{}, External: []Item{}, Remote: []Item{}, Conflicts: []Item{}}
	h := sha256.New()
	fmt.Fprintln(h, s.Revision, c.Applied, r.Manual)
	for _, id := range s.IDs {
		status := v.runtime[id]
		fmt.Fprintln(h, id, status.Execution, status.State, v.automatic[id], v.profiled[id], v.claims[id], v.holds[id], v.drift[id].Keys, v.drift[id].Command, v.drift[id].Mode)
	}
	revision := fmt.Sprintf("%x", h.Sum(nil))
	if r.Revision != "" && r.Revision != revision {
		return Plan{Request: r}, errStale
	}
	if _, err := s.Order(s.IDs); err != nil {
		return Plan{Request: r}, err
	}
	var roots []string
	if c.Profile != nil {
		roots = c.Profile.Roots()
	}
	stopping := r.Action == "profile_stop"
	if !stopping && !r.applies() {
		return Plan{Request: r}, errors.New("Choose a supported action")
	}
	if (stopping || r.Action == "profile_restart") && c.Applied != r.Profile {
		return Plan{Request: r}, service.InUse(t.ToName + " is not the applied profile")
	}
	if len(roots) == 0 && c.Profile != nil && !stopping {
		return Plan{Request: r}, errors.New("Select at least one root service in this profile")
	}
	target := reach(s, roots)
	p := Plan{Request: r, Steps: []Step{}, Warnings: []string{}}
	if !stopping {
		v.observe = true
		v.restart = map[string]bool{}
		for id, d := range v.drift {
			drifted := d.Required() && !d.Mode
			if drifted && r.Action != "profile_start" || r.Action == "profile_restart" && target[id] && owned(v, id) {
				v.restart[id] = true
			}
		}
		request := Request{Action: "start", IDs: roots}
		if c.Profile == nil {
			// The base workspace selects nothing. Only restart what differs.
			for id := range v.restart {
				if v.runtime[id].State == "running" {
					request.IDs = append(request.IDs, id)
				}
			}
			slices.Sort(request.IDs)
		}
		if len(request.IDs) > 0 {
			started, err := plan(s, request, v)
			if err != nil {
				return started, err
			}
			if c.Profile == nil {
				started = only(started, v.restart)
			}
			p.Steps, p.Warnings, p.Excluded = started.Steps, append(p.Warnings, started.Warnings...), started.Excluded
			p.Environment, p.Skipped = started.Environment, started.Skipped
		}
		if c.Profile == nil {
			for _, id := range s.IDs {
				target[id] = true
			}
		}
	}
	// Decide what may stop. Survivors keep their whole dependency chain.
	stop, explicit := map[string]bool{}, map[string]bool{}
	reasons := map[string]string{}
	for _, id := range s.IDs {
		n := s.Nodes[id]
		if !v.runtime[id].Active() {
			continue
		}
		if v.drift[id].Mode {
			explicit[id] = true
			continue
		}
		leaves := !target[id] && r.Action == "profile_apply" || stopping && (target[id] || v.profiled[id] == v.runtime[id].Execution)
		if !leaves {
			continue
		}
		if n.Docker != nil {
			if reasons[id] = keep(n, v); reasons[id] == "" {
				stop[id] = true
			}
		} else if owned(v, id) || r.Manual {
			stop[id] = true
		} else {
			reasons[id] = "Started manually"
		}
	}
	candidates := map[string]bool{}
	for id := range stop {
		candidates[id] = true
	}
	for id := range explicit {
		candidates[id] = true
	}
	protect(s, v, candidates, explicit)
	for id := range stop {
		if !candidates[id] {
			delete(stop, id)
			reasons[id] = "Required by another running service"
		}
	}
	affected := maps.Clone(stop)
	maps.Copy(affected, explicit)
	maps.Copy(affected, v.restart)
	for i := range p.Steps {
		st := &p.Steps[i]
		if explicit[st.ID] {
			st.Intent = "handoff"
			if st.Mode == "remote" {
				st.Intent = "retire"
			}
			delete(explicit, st.ID)
		}
		switch st.Intent {
		case "handoff", "restart":
			impact(&p, s, v, st.ID, affected)
		case "retire":
			// Consumers switch first. Only one that keeps running with a local
			// address of its own can still be affected.
			for _, d := range s.In[st.ID] {
				if !affected[d.Source] && v.runtime[d.Source].Active() {
					p.Warnings = append(p.Warnings, s.Nodes[d.Source].Name+" keeps running and may still use the local address of "+st.Name)
				}
			}
		}
	}
	for id := range explicit {
		stop[id] = true
	}
	p.Steps = append(stops(s, stop), p.Steps...)
	if stopping && len(p.Steps) == 0 {
		return p, errors.New("Nothing to stop. No running service belongs to this profile")
	}
	if r.Action == "profile_start" && c.Applied != r.Profile {
		for id, d := range v.drift {
			if d.Required() && (target[id] || d.Mode) {
				return p, service.InUse("Switching to " + t.ToName + " affects running services. Preview and apply the profile instead")
			}
		}
	}
	p.IDs = roots
	if p.IDs == nil {
		p.IDs = []string{}
	}
	p.Revision = revision
	summarize(s, &p, t, v, stop, reasons)
	t.ToEnvironment, t.FromEnvironment = p.Environment, fromEnvironment(c)
	p.Transition = t
	return p, nil
}

// only keeps selected steps and links between them.
func only(p Plan, ids map[string]bool) Plan {
	p.Steps = slices.DeleteFunc(p.Steps, func(t Step) bool { return !ids[t.ID] })
	for i := range p.Steps {
		p.Steps[i].Needs = slices.DeleteFunc(p.Steps[i].Needs, func(d dependency.Edge) bool { return !ids[d.Target] })
	}
	return p
}

// stops lists shutdown steps, dependents first.
func stops(s Snapshot, stop map[string]bool) []Step {
	order, _ := s.Order(s.IDs)
	steps := []Step{}
	for _, id := range slices.Backward(order) {
		if !stop[id] {
			continue
		}
		n := s.Nodes[id]
		t := Step{ID: id, Name: n.Name, Mode: n.Mode, Root: n.Docker == nil, Intent: "stop", Shared: s.Shared(id), State: "pending"}
		for _, d := range s.In[id] {
			if d.Blocking() && stop[d.Source] {
				t.Needs = append(t.Needs, d)
			}
		}
		steps = append(steps, t)
	}
	return steps
}

func summarize(s Snapshot, p *Plan, t *Transition, v view, stop map[string]bool, reasons map[string]string) {
	listed := map[string]bool{}
	for _, st := range p.Steps {
		listed[st.ID] = true
		item := Item{ID: st.ID, Name: st.Name, Keys: v.drift[st.ID].Keys}
		if v.drift[st.ID].Command {
			item.Reason = "Startup command changed"
		}
		if st.Problem != "" {
			t.Conflicts = append(t.Conflicts, Item{ID: st.ID, Name: st.Name, Reason: st.Problem})
		}
		switch st.Intent {
		case "start":
			t.Start = append(t.Start, item)
		case "restart":
			t.Restart = append(t.Restart, item)
		case "reuse":
			t.Keep = append(t.Keep, item)
		case "stop", "handoff", "retire":
			if s.Nodes[st.ID].Mode == "remote" {
				item.Reason = "Changes to Remote. The local process stops after its consumers have switched"
			} else if v.drift[st.ID].Mode {
				item.Reason = "Changes to " + mode(s.Nodes[st.ID].Mode) + ". Start it yourself afterwards"
			}
			item.Keys = nil
			t.Stop = append(t.Stop, item)
		}
		if s.Nodes[st.ID].Mode == "external" {
			t.External = append(t.External, Item{ID: st.ID, Name: st.Name, Reason: "Managed outside StackPilot"})
		} else if s.Nodes[st.ID].Mode == "remote" {
			t.Remote = append(t.Remote, remoteItem(s, st))
		} else if st.Intent == "check" {
			t.Keep = append(t.Keep, Item{ID: st.ID, Name: st.Name, Reason: "Observed only"})
		}
	}
	for _, id := range s.IDs {
		if listed[id] || !v.runtime[id].Active() {
			continue
		}
		item := Item{ID: id, Name: s.Nodes[id].Name, Reason: reasons[id]}
		t.Keep = append(t.Keep, item)
		if reasons[id] != "" {
			p.Preserved = append(p.Preserved, Preserved{id, item.Name, item.Reason})
		}
	}
}

func mode(m string) string {
	return map[string]string{"external": "External", "docker": "Docker", "local": "Local", "remote": "Remote"}[m]
}

// settle records the outcome of a profile action.
func (q *scheduler) settle() {
	if !q.op.applies() {
		return
	}
	state, kind := "applied", "profile.applied"
	if t := q.op.Transition; q.held && t != nil && t.From != t.To && !slices.ContainsFunc(q.op.Steps, func(s Step) bool { return s.Attempts > 0 }) {
		// Remote validation failed before anything changed.
		if err := q.services.RestoreApplied(context.WithoutCancel(q.ctx), q.op.Workspace, t.To, t.From, q.Snapshot.config.State); err == nil {
			q.op.Warnings = append(q.op.Warnings, t.FromName+" stays applied. No running service was changed")
			q.hub.Publish(events.Identity{Workspace: q.op.Workspace}, "profile.application.failed", map[string]string{"profile_id": t.To, "operation_id": q.op.ID, "state": "unchanged"}, 256)
			return
		}
	}
	if !strings.HasPrefix(q.op.State, "completed") {
		state, kind = "partial", "profile.application.failed"
	}
	ctx := context.WithoutCancel(q.ctx)
	if err := q.services.FinishApplied(ctx, q.op.Workspace, q.op.Profile, state); err != nil {
		q.op.Warnings = append(q.op.Warnings, "The profile state could not be saved")
	}
	q.hub.Publish(events.Identity{Workspace: q.op.Workspace}, kind, map[string]string{"profile_id": q.op.Profile, "operation_id": q.op.ID, "state": state}, 256)
}

// Effective describes one service under the previewed profile.
type Effective struct {
	ID            string                   `json:"service_id"`
	Name          string                   `json:"name"`
	BaseMode      string                   `json:"base_mode"`
	Mode          string                   `json:"execution_mode"`
	Participation string                   `json:"participation"`
	Dependency    bool                     `json:"dependency"`
	Executable    string                   `json:"executable"`
	Arguments     []string                 `json:"arguments"`
	Directory     string                   `json:"working_directory"`
	Restart       bool                     `json:"restart_required"`
	Problem       string                   `json:"problem,omitempty"`
	Environment   *environment.Resolution  `json:"environment,omitempty"`
	Changes       []environment.Difference `json:"changes"`
	Endpoints     []service.Resolved       `json:"endpoints"`
}

type profilePreview struct {
	Plan
	Services []Effective `json:"services"`
}

// previewProfile adds the effective configuration to a transition plan. It
// starts nothing and saves nothing.
func (m *Engine) previewProfile(ctx context.Context, w string, r Request) (any, error) {
	result, err := m.preview(ctx, w, r, false)
	if err != nil {
		return nil, err
	}
	target, err := m.under(ctx, w, r.Profile)
	if err != nil {
		return nil, err
	}
	current, err := m.read(ctx, w)
	if err != nil {
		return nil, err
	}
	out := profilePreview{Plan: result.(Plan), Services: []Effective{}}
	problems := map[string]string{}
	for _, st := range out.Steps {
		problems[st.ID] = st.Problem
	}
	involved := reach(target, out.IDs)
	for _, id := range target.IDs {
		n := target.Nodes[id]
		e := Effective{ID: id, Name: n.Name, BaseMode: n.BaseMode(), Mode: n.Mode, Participation: target.config.Profile.Service(id).Participation,
			Executable: n.Executable, Arguments: n.Arguments, Directory: n.Directory, Problem: problems[id], Changes: []environment.Difference{}}
		e.Endpoints, _ = m.services.Resolver(target.config).All(ctx, id)
		if e.Problem == "" {
			e.Problem = target.conflicts[id]
		}
		e.Dependency = involved[id] && e.Participation != profile.Root
		if n.Mode == "local" {
			d := m.services.Drift(ctx, target.config, n)
			e.Restart = d.Required()
			if e.Environment = d.Target; e.Environment == nil {
				e.Environment = m.services.Environment(ctx, target.config, n, service.Draft{})
			}
			before := d.Launched
			if before == nil {
				before = m.services.Environment(ctx, current.config, current.Nodes[id], service.Draft{})
			}
			e.Changes = environment.Compare(before, e.Environment)
		}
		out.Services = append(out.Services, e)
	}
	return out, nil
}

type summary struct {
	profile.Profile
	Roots        int      `json:"root_count"`
	Dependencies int      `json:"dependency_count"`
	Overrides    int      `json:"override_count"`
	Problems     []string `json:"problems"`
}

type profileList struct {
	service.Settings
	Profiles []summary `json:"profiles"`
}

// profiles reports real counts from the dependency engine.
func (m *Engine) profiles(ctx context.Context, w string) (profileList, error) {
	c, err := m.services.Configuration(ctx, w, service.Base)
	if err != nil {
		return profileList{}, err
	}
	result := profileList{Settings: c.Settings, Profiles: []summary{}}
	for _, p := range c.Profiles {
		s, err := m.under(ctx, w, p.ID)
		if err != nil {
			return result, err
		}
		item := summary{Profile: p, Roots: len(p.Roots()), Overrides: len(p.Variables), Problems: []string{}}
		for _, x := range p.Services {
			item.Overrides += len(x.Variables)
		}
		included := reach(s, p.Roots())
		item.Dependencies = len(included) - item.Roots
		v := view{observe: true, environment: map[string]*environment.Resolution{}}
		for id := range included {
			if n := s.Nodes[id]; n.Mode == "local" {
				s.Nodes[id] = m.services.Inspect(n)
				v.environment[id] = m.services.Environment(ctx, s.config, n, service.Draft{})
			}
		}
		if item.Roots == 0 {
			item.Problems = append(item.Problems, "No root service selected")
		} else if started, err := plan(s, Request{Action: "start", IDs: p.Roots()}, v); err != nil {
			item.Problems = append(item.Problems, err.Error())
		} else {
			for _, st := range started.Steps {
				if st.Problem != "" {
					item.Problems = append(item.Problems, st.Problem)
				}
			}
		}
		result.Profiles = append(result.Profiles, item)
	}
	return result, nil
}

func (m *Engine) registerProfiles(r chi.Router) {
	const collection = "/api/v1/workspaces/{id}/profiles"
	const item = "/api/v1/profiles/{id}"
	r.Get(collection, func(w http.ResponseWriter, r *http.Request) {
		list, err := m.profiles(r.Context(), chi.URLParam(r, "id"))
		reply(w, 200, list, err)
	})
	r.Post(collection, func(w http.ResponseWriter, r *http.Request) {
		var c profile.Changes
		if !httpapi.Decode(w, r, &c) {
			return
		}
		p, err := m.services.CreateProfile(r.Context(), chi.URLParam(r, "id"), c)
		reply(w, 201, p, err)
	})
	r.Put(collection+"/selected", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID string `json:"profile_id"`
		}
		if !httpapi.Decode(w, r, &in) {
			return
		}
		reply(w, 204, nil, m.services.SelectProfile(r.Context(), chi.URLParam(r, "id"), in.ID))
	})
	r.Get(item, func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		workspace, err := m.services.ProfileOwner(r.Context(), id)
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
		c, err := m.services.Configuration(r.Context(), workspace, id)
		reply(w, 200, c.Profile, err)
	})
	r.Patch(item, func(w http.ResponseWriter, r *http.Request) {
		var c profile.Changes
		if !httpapi.Decode(w, r, &c) {
			return
		}
		p, err := m.services.UpdateProfile(r.Context(), chi.URLParam(r, "id"), c)
		reply(w, 200, p, err)
	})
	r.Delete(item, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 204, nil, m.services.DeleteProfile(r.Context(), chi.URLParam(r, "id")))
	})
	r.Post(item+"/duplicate", func(w http.ResponseWriter, r *http.Request) {
		p, err := m.services.DuplicateProfile(r.Context(), chi.URLParam(r, "id"))
		reply(w, 201, p, err)
	})
	action := func(name string, preview, base bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Action   string `json:"action"`
				Revision string `json:"revision"`
				Manual   bool   `json:"include_manual"`
			}
			if r.ContentLength != 0 && !httpapi.Decode(w, r, &in) {
				return
			}
			id, workspace := "", chi.URLParam(r, "id")
			if !base {
				id = workspace
				var err error
				if workspace, err = m.services.ProfileOwner(r.Context(), id); err != nil {
					reply(w, 0, nil, err)
					return
				}
			}
			req := Request{Action: "profile_" + name, Profile: id, Revision: in.Revision, Manual: in.Manual}
			if preview {
				req.Action = "profile_apply"
				if in.Action != "" {
					req.Action = "profile_" + in.Action
				}
				result, err := m.previewProfile(r.Context(), workspace, req)
				reply(w, 200, result, err)
				return
			}
			result, err := m.preview(r.Context(), workspace, req, true)
			reply(w, 202, result, err)
		}
	}
	for _, name := range []string{"start", "stop", "restart", "apply"} {
		r.Post(item+"/"+name, action(name, false, false))
	}
	r.Post(item+"/preview", action("", true, false))
	r.Post(collection+"/base/preview", action("", true, true))
	r.Post(collection+"/base/apply", action("apply", false, true))
}
