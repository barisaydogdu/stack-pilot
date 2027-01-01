package orchestrator

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"stackpilot/internal/dependency"
	"stackpilot/internal/endpoint"
	"stackpilot/internal/environment"
	"stackpilot/internal/health"
	"stackpilot/internal/httpapi"
	"stackpilot/internal/service"
)

// Protect keeps remote checks away from this backend's own port.
func (m *Engine) Protect(port int) { m.health.Own = port }

func remoteName(s Snapshot) string {
	if env := s.config.Remote(); env != nil {
		return env.Name
	}
	return ""
}

func fromEnvironment(c service.Configuration) string {
	previous := c
	previous.Profile = nil
	for i := range c.Profiles {
		if c.Profiles[i].ID == c.Applied {
			previous.Profile = &c.Profiles[i]
		}
	}
	if env := previous.Remote(); env != nil {
		return env.Name
	}
	return ""
}

// remoteGate turns a startup link into an availability check. A process link
// cannot apply to a remote service, so its readiness check takes over.
func remoteGate(s Snapshot, target service.Service, source string, d dependency.Edge, condition string) (dependency.Edge, string) {
	d.Auto = false
	wanted := ""
	if d.Endpoint != "" {
		wanted = s.Endpoints[d.Endpoint].Key
	}
	d.Endpoint = ""
	found := false
	for _, ep := range target.Endpoints {
		if wanted != "" && ep.Key != wanted {
			continue
		}
		found = true
		if s.Checks[ep.ID].Enabled && (d.Endpoint == "" || ep.Primary) {
			d.Endpoint = ep.ID
		}
	}
	switch {
	case len(target.Endpoints) == 0: // RemoteProblem already explains this.
	case !found:
		s.conflicts[target.ID] = "The " + remoteName(s) + " environment does not define the endpoint " + wanted + " of " + target.Name + ", which " + source + " requires"
	case d.Endpoint == "" && condition == "ready":
		s.conflicts[target.ID] = source + " waits for " + target.Name + " to be ready, but its " + remoteName(s) + " endpoint has no readiness check"
	}
	if d.Endpoint != "" {
		return d, "ready"
	}
	return d, "running"
}

// skipped explains which configured dependencies stay out of a plan because
// they are needed only by a remote service.
func skipped(s Snapshot, roots []string, included map[string]bool) []Item {
	list := []Item{}
	if s.full == nil {
		return list
	}
	type visit struct{ id, behind string }
	queue := []visit{}
	for _, id := range roots {
		queue = append(queue, visit{id: id})
	}
	seen := map[string]bool{}
	for len(queue) > 0 {
		v := queue[0]
		queue = queue[1:]
		if seen[v.id] {
			continue
		}
		seen[v.id] = true
		if v.behind != "" && !included[v.id] {
			list = append(list, Item{ID: v.id, Name: s.Nodes[v.id].Name, Reason: "Needed only by " + v.behind + ", which is remote"})
		}
		if s.Nodes[v.id].Mode == "remote" {
			v.behind = s.Nodes[v.id].Name
		}
		for _, d := range s.full.Out[v.id] {
			if d.Enabled && d.Kind != "informational" && (v.behind != "" || included[d.Target]) {
				queue = append(queue, visit{d.Target, v.behind})
			}
		}
	}
	slices.SortFunc(list, func(a, b Item) int { return strings.Compare(a.Name, b.Name) })
	return list
}

func remoteItem(s Snapshot, st Step) Item {
	item := Item{ID: st.ID, Name: st.Name, Reason: "Availability is not checked"}
	for _, ep := range s.Nodes[st.ID].Endpoints {
		if item.Endpoint == "" || ep.Primary {
			item.Endpoint = endpoint.Address{Protocol: ep.Protocol, Host: ep.Host, Port: ep.Port}.HostPort()
		}
	}
	for _, d := range st.Gates {
		if d.Condition == "ready" {
			item.Reason = "Availability is checked first"
		}
	}
	return item
}

// consumedLocked limits remote traffic to services that something local uses.
func (m *Engine) consumedLocked(s Snapshot, id string) bool {
	for _, a := range m.running {
		if a.workspace == s.Nodes[id].WorkspaceID && a.members[id] {
			return true
		}
	}
	for _, d := range s.In[id] {
		if d.Enabled && m.services.Status(s.Nodes[d.Source]).Active() {
			return true
		}
	}
	for _, n := range s.Nodes {
		if n.Mode == "local" && m.services.Status(n).Active() && slices.ContainsFunc(s.config.Usages(n.ID), func(u service.Usage) bool { return u.Reference.Service == s.Nodes[id].Key }) {
			return true
		}
	}
	return false
}

// remotes reports required remote services that are not verified yet, or the
// first one that failed.
func (q *scheduler) remotes() (waiting []string, failed string) {
	for i := range q.op.Steps {
		t := &q.op.Steps[i]
		if t.Mode != "remote" || t.Optional || t.Intent == "stop" {
			continue
		}
		if t.Finished != 0 && !succeeded(t.State) {
			return nil, t.Name + ": " + t.Message
		}
		if !q.verified[t.ID] {
			waiting = append(waiting, t.Name)
		}
	}
	return waiting, ""
}

// shielded maps stop steps to the retiring services that depend on them. A
// local process keeps its dependencies until its consumers have switched.
func (q *scheduler) shielded() map[string][]string {
	result := map[string][]string{}
	for _, t := range q.op.Steps {
		if t.Intent != "retire" || q.full == nil {
			continue
		}
		seen := map[string]bool{t.ID: true}
		queue := []string{t.ID}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			for _, d := range q.full.Out[id] {
				if !d.Enabled || d.Kind == "informational" || seen[d.Target] {
					continue
				}
				seen[d.Target] = true
				queue = append(queue, d.Target)
				if st := q.steps[d.Target]; st != nil && st.Intent == "stop" {
					result[d.Target] = append(result[d.Target], t.ID)
				}
			}
		}
	}
	return result
}

// retire stops the local process of a service that is now remote. Consumers
// switch first, and a consumer that could not switch keeps it alive.
func (q *scheduler) retire(t *Step, n service.Service) {
	var waiting []string
	for i := range q.op.Steps {
		other := &q.op.Steps[i]
		consumer := slices.ContainsFunc(other.Needs, func(d dependency.Edge) bool { return d.Target == t.ID })
		if other.ID == t.ID || other.Intent != "restart" && !(consumer && other.Intent != "stop") {
			continue
		}
		if other.Finished == 0 {
			waiting = append(waiting, other.Name)
		} else if other.Intent == "restart" && !succeeded(other.State) && q.services.Status(q.Nodes[other.ID]).Active() {
			q.finish(t, "preserved", "The local process keeps running because "+other.Name+" did not switch")
			return
		}
	}
	if len(waiting) > 0 {
		t.State, t.Message = "checking", "Waiting for "+strings.Join(waiting, ", ")+" to switch"
		return
	}
	if q.workers >= cap(q.results) {
		t.State, t.Message = "checking", "Waiting for capacity"
		return
	}
	t.State, t.Message = "stopping", ""
	t.Attempts++
	q.workers++
	go func() {
		result, err := q.services.Execute(q.ctx, n, "stop")
		q.results <- completion{n.ID, result, err}
	}()
}

type endpointView struct {
	service.Resolved
	Check *health.Result `json:"check,omitempty"`
}

// Mapping is one environment variable that references a service. The variable
// itself stays the only stored definition.
type Mapping struct {
	Key       string  `json:"key"`
	Scope     string  `json:"scope"`
	Reference string  `json:"reference"`
	Exact     bool    `json:"exact"`
	Service   string  `json:"target_service_id"`
	Name      string  `json:"target_name"`
	Endpoint  string  `json:"target_endpoint_key"`
	Field     string  `json:"field"`
	Value     *string `json:"value"`
	Problem   string  `json:"problem,omitempty"`
	// Winner is the source of the value that the process receives.
	Winner     string `json:"effective_source"`
	Overridden bool   `json:"overridden"`
}

type consumer struct {
	ID         string   `json:"service_id"`
	Name       string   `json:"name"`
	Mode       string   `json:"execution_mode"`
	Keys       []string `json:"keys"`
	Dependency string   `json:"dependency,omitempty"`
	Running    bool     `json:"running"`
	Restart    bool     `json:"restart_required"`
}

// Connection is the connectivity view of one service.
type Connection struct {
	ID          string         `json:"service_id"`
	Key         string         `json:"service_key"`
	Name        string         `json:"name"`
	Mode        string         `json:"execution_mode"`
	BaseMode    string         `json:"base_mode"`
	Environment string         `json:"remote_environment,omitempty"`
	Endpoints   []endpointView `json:"endpoints"`
	Problems    []string       `json:"problems"`
	Mappings    []Mapping      `json:"mappings"`
	Consumers   []consumer     `json:"consumers"`
	// Degraded names unavailable services that this running one depends on.
	Degraded []string `json:"degraded_dependencies"`
	Warnings []string `json:"warnings"`
	Restart  bool     `json:"restart_required"`
}

func unhealthy(r health.Result) bool { return r.State == "unhealthy" }

func (m *Engine) connections(ctx context.Context, w, profileID string) ([]Connection, error) {
	s, err := m.under(ctx, w, profileID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	v := m.viewLocked(s)
	m.mu.Unlock()
	resolver := m.services.Resolver(s.config)
	list := []Connection{}
	index := map[string]int{}
	for _, id := range s.IDs {
		n := s.Nodes[id]
		c := Connection{ID: id, Key: n.Key, Name: n.Name, Mode: n.Mode, BaseMode: n.BaseMode(), Endpoints: []endpointView{}, Mappings: []Mapping{}, Consumers: []consumer{}, Degraded: []string{}, Warnings: []string{}}
		if n.Mode == "remote" {
			c.Environment = remoteName(s)
		}
		found, problems := resolver.All(ctx, id)
		c.Problems = problems
		for _, ep := range found {
			view := endpointView{Resolved: ep}
			if check := s.Checks[ep.ID]; check.Enabled {
				r := v.results[ep.ID]
				view.Check = &r
			} else if n.Mode == "remote" {
				view.Check = &health.Result{State: "disabled", Availability: "unchecked"}
			}
			c.Endpoints = append(c.Endpoints, view)
		}
		index[id] = len(list)
		list = append(list, c)
	}
	for i := range list {
		c := &list[i]
		n := s.Nodes[c.ID]
		usages := s.config.Usages(c.ID)
		drift := m.services.Drift(ctx, s.config, n)
		c.Restart = drift.Required()
		var resolved *environment.Resolution
		if n.Mode == "local" && len(usages) > 0 {
			if resolved = drift.Target; resolved == nil {
				resolved = m.services.Environment(ctx, s.config, n, service.Draft{})
			}
		}
		used := map[string][]string{}
		for _, u := range usages {
			item := Mapping{Key: u.Variable.Key, Scope: u.Variable.Scope, Reference: u.Reference.String(), Exact: u.Exact, Endpoint: u.Reference.Endpoint, Field: u.Reference.Field, Name: u.Reference.Service}
			for _, target := range list {
				if target.Key == u.Reference.Service {
					item.Service, item.Name = target.ID, target.Name
				}
			}
			text, problem := resolver.Reference(ctx, u.Reference)
			if problem != nil {
				item.Problem = problem.Message
			} else {
				item.Value = &text
			}
			if resolved != nil {
				for _, e := range resolved.Entries {
					if e.Key == item.Key {
						item.Winner, item.Overridden = e.Source, e.Source != item.Scope
					}
				}
			}
			c.Mappings = append(c.Mappings, item)
			if item.Overridden || n.Mode != "local" {
				continue
			}
			if !slices.Contains(used[item.Service], item.Key) {
				used[item.Service] = append(used[item.Service], item.Key)
			}
			c.Warnings = append(c.Warnings, browserWarnings(n, item, s)...)
		}
		if n.Mode != "local" && slices.ContainsFunc(usages, func(u service.Usage) bool { return u.Variable.Scope != environment.Workspace }) {
			c.Warnings = append(c.Warnings, service.ModeNote(n.Mode))
		}
		for _, d := range s.Out[c.ID] {
			if d.Enabled {
				if _, ok := used[d.Target]; !ok {
					used[d.Target] = []string{}
				}
			}
		}
		active := v.runtime[c.ID].Active()
		for target, keys := range used {
			at, ok := index[target]
			if !ok {
				continue
			}
			x := consumer{ID: c.ID, Name: c.Name, Mode: n.Mode, Keys: keys, Running: active, Restart: c.Restart}
			for _, d := range s.Out[c.ID] {
				if d.Target == target && d.Enabled {
					x.Dependency = d.Kind
				}
			}
			list[at].Consumers = append(list[at].Consumers, x)
			if active && slices.ContainsFunc(list[at].Endpoints, func(e endpointView) bool { return e.Check != nil && unhealthy(*e.Check) }) {
				c.Degraded = append(c.Degraded, list[at].Name)
			}
			if x.Dependency == "" && list[at].Mode == "remote" {
				c.Warnings = append(c.Warnings, c.Name+" has no dependency on "+list[at].Name+", so its availability does not affect startup")
			}
		}
		slices.Sort(c.Degraded)
		slices.Sort(c.Warnings)
		c.Warnings = slices.Compact(c.Warnings)
	}
	for i := range list {
		slices.SortFunc(list[i].Consumers, func(a, b consumer) int { return strings.Compare(a.Name, b.Name) })
	}
	return list, nil
}

// browserWarnings covers limits that no environment variable can solve.
func browserWarnings(n service.Service, item Mapping, s Snapshot) []string {
	target := s.Nodes[item.Service]
	if !environment.ClientExposed(item.Key) || target.Mode != "remote" || item.Value == nil {
		return nil
	}
	list := []string{"Browsers call " + target.Name + " directly through " + item.Key + ". It must allow this origin (CORS), and its cookies may need different Domain and SameSite settings"}
	if slices.ContainsFunc(n.Endpoints, func(ep service.Endpoint) bool { return ep.Protocol == "https" }) && strings.HasPrefix(*item.Value, "http://") {
		list = append(list, "Browsers block "+item.Key+" as mixed content, because "+n.Name+" uses HTTPS and the target does not")
	}
	return list
}

type remoteView struct {
	Environments []service.RemoteEnvironment `json:"environments"`
	// Availability is observed since StackPilot started and never stored.
	Availability map[string]health.Result `json:"availability"`
}

func (m *Engine) remoteTarget(e service.RemoteEndpoint, env *service.RemoteEnvironment) health.Target {
	check, ok := health.RemoteCheck(e)
	if !ok {
		// Without a readiness check only the network path can be tested.
		check = health.Check{Config: health.RemoteDefaults(), ID: "path:" + e.ID, Service: e.Service, Endpoint: "path:" + e.ID}
		check.Type, check.TLS = "tcp", e.TLS
	}
	return health.Target{Check: check, Workspace: e.Workspace, Address: e.In(env)}
}

func (m *Engine) remoteEnvironments(ctx context.Context, w string) (remoteView, error) {
	list, err := m.services.RemoteEnvironments(ctx, w)
	result := remoteView{list, map[string]health.Result{}}
	for i := range list {
		for _, e := range list[i].Endpoints {
			r := health.Result{State: "disabled", Availability: "unchecked"}
			if !e.Approved {
				r.Availability = "not_approved"
			} else if e.Readiness != nil {
				r = m.health.Result(m.remoteTarget(e, &list[i]))
			}
			result.Availability[e.ID] = r
		}
	}
	return result, err
}

// testRemote accepts only the ID of a stored and approved endpoint.
func (m *Engine) testRemote(ctx context.Context, id string) (health.Result, error) {
	e, env, err := m.services.RemoteEndpoint(ctx, id)
	if err != nil {
		return health.Result{}, err
	}
	if !e.Approved {
		return health.Result{}, service.InUse("Review and approve this endpoint before StackPilot connects to it")
	}
	r := m.health.Test(ctx, m.remoteTarget(e, &env))
	if e.Readiness == nil && r.State == "healthy" {
		r.Availability = "unchecked"
		r.Advice = "The network connection works. Application readiness is not verified without a readiness check."
	}
	return r, nil
}

func (m *Engine) registerRemote(r chi.Router) {
	const collection = "/api/v1/workspaces/{id}/remote-environments"
	const item = "/api/v1/remote-environments/{id}"
	const endpoints = "/api/v1/services/{id}/remote-endpoints"
	const single = "/api/v1/remote-endpoints/{id}"
	id := func(r *http.Request) string { return chi.URLParam(r, "id") }
	r.Get(collection, func(w http.ResponseWriter, r *http.Request) {
		v, err := m.remoteEnvironments(r.Context(), id(r))
		reply(w, 200, v, err)
	})
	r.Post(collection, func(w http.ResponseWriter, r *http.Request) {
		var in service.RemoteEnvironmentInput
		if httpapi.Decode(w, r, &in) {
			e, err := m.services.CreateEnvironment(r.Context(), id(r), in)
			reply(w, 201, e, err)
		}
	})
	r.Get(item, func(w http.ResponseWriter, r *http.Request) {
		e, err := m.services.RemoteEnvironment(r.Context(), id(r))
		reply(w, 200, e, err)
	})
	r.Patch(item, func(w http.ResponseWriter, r *http.Request) {
		var in service.RemoteEnvironmentInput
		if httpapi.Decode(w, r, &in) {
			e, err := m.services.UpdateEnvironment(r.Context(), id(r), in)
			reply(w, 200, e, err)
		}
	})
	r.Delete(item, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 204, nil, m.services.DeleteEnvironment(r.Context(), id(r)))
	})
	r.Post(item+"/duplicate", func(w http.ResponseWriter, r *http.Request) {
		e, err := m.services.DuplicateEnvironment(r.Context(), id(r))
		reply(w, 201, e, err)
	})
	r.Get(endpoints, func(w http.ResponseWriter, r *http.Request) {
		s, err := m.services.Get(r.Context(), id(r))
		list := []service.RemoteEndpoint{}
		if err == nil {
			var all []service.RemoteEnvironment
			all, err = m.services.RemoteEnvironments(r.Context(), s.WorkspaceID)
			for _, env := range all {
				for _, e := range env.Endpoints {
					if e.Service == s.ID {
						list = append(list, e)
					}
				}
			}
		}
		reply(w, 200, list, err)
	})
	r.Post(endpoints, func(w http.ResponseWriter, r *http.Request) {
		var in service.RemoteInput
		if httpapi.Decode(w, r, &in) {
			e, err := m.services.CreateRemote(r.Context(), id(r), in)
			reply(w, 201, e, err)
		}
	})
	r.Patch(single, func(w http.ResponseWriter, r *http.Request) {
		var in service.RemoteInput
		if httpapi.Decode(w, r, &in) {
			e, err := m.services.UpdateRemote(r.Context(), id(r), in)
			reply(w, 200, e, err)
		}
	})
	r.Delete(single, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 204, nil, m.services.DeleteRemote(r.Context(), id(r)))
	})
	r.Post(single+"/test", func(w http.ResponseWriter, r *http.Request) {
		result, err := m.testRemote(r.Context(), id(r))
		reply(w, 200, result, err)
	})
	profileID := func(r *http.Request) string {
		switch p := r.URL.Query().Get("profile"); p {
		case "":
			return service.Active
		case "base":
			return service.Base
		default:
			return p
		}
	}
	r.Get("/api/v1/workspaces/{id}/connections", func(w http.ResponseWriter, r *http.Request) {
		list, err := m.connections(r.Context(), id(r), profileID(r))
		reply(w, 200, list, err)
	})
	r.Get("/api/v1/workspaces/{id}/architecture", func(w http.ResponseWriter, r *http.Request) {
		a, err := m.architecture(r.Context(), id(r), profileID(r))
		reply(w, 200, a, err)
	})
	r.Get("/api/v1/services/{id}/connections", func(w http.ResponseWriter, r *http.Request) {
		s, err := m.services.Get(r.Context(), id(r))
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
		list, err := m.connections(r.Context(), s.WorkspaceID, profileID(r))
		i := slices.IndexFunc(list, func(c Connection) bool { return c.ID == s.ID })
		if i < 0 {
			if err == nil {
				err = service.ErrMissing
			}
			reply(w, 0, nil, err)
			return
		}
		reply(w, 200, list[i], nil)
	})
}
