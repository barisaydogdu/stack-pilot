package orchestrator

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"stackpilot/internal/dependency"
	"stackpilot/internal/events"
)

type completion struct {
	id, result string
	err        error
}

type gate struct {
	deadline time.Time
	ready    bool
	failure  string
}

type scheduler struct {
	*Engine
	Snapshot
	op       Operation
	steps    map[string]*Step
	gates    map[string]*gate
	created  map[string]string
	launched map[string]bool
	workers  int
	results  chan completion
	next     time.Time
	demand   map[string]bool
	invalid  bool
	stopping map[string]bool // stop steps, whose own needs no longer count
	before   map[string]string
	verified map[string]bool     // remote services whose gates have passed
	held     bool                // a remote failure protected running services
	behind   map[string][]string // stop steps that a retiring local process still needs
}

func succeeded(state string) bool {
	return slices.Contains([]string{"succeeded", "already_running", "satisfied", "unchecked", "preserved"}, state)
}

func (m *Engine) run(ctx context.Context, s Snapshot, op Operation) {
	op.Steps = slices.Clone(op.Steps)
	op.Warnings = slices.Clone(op.Warnings)
	q := &scheduler{Engine: m, Snapshot: s, op: op, steps: map[string]*Step{}, gates: map[string]*gate{}, created: map[string]string{}, launched: map[string]bool{}, stopping: map[string]bool{}, before: map[string]string{}, verified: map[string]bool{}, results: make(chan completion, m.services.Parallelism())}
	for i := range op.Steps {
		t := &op.Steps[i]
		q.steps[t.ID] = t
		q.stopping[t.ID] = t.Intent == "stop" || t.Intent == "handoff" || t.Intent == "retire"
		for _, d := range t.Gates {
			q.gates[d.ID] = &gate{}
		}
	}
	q.behind = q.shielded()
	sub := m.hub.Subscribe(ctx, events.Filter{Workspace: op.Workspace, Types: map[string]bool{"service.status.changed": true, "health.changed": true, "service.configuration.changed": true, "dependency.changed": true, "health.configuration.changed": true, "workspace.removed": true, "environment.updated": true, "profile.updated": true, "profile.deleted": true, "remote.environment.updated": true, "remote.endpoint.updated": true}})
	defer sub.Close()
	defer m.health.Demand(op.ID, nil)
	q.checkRevision(ctx)
	for {
		samples := m.health.Samples()
		q.next = time.Now().Add(time.Hour)
		q.demand = map[string]bool{}
		changed := false
		for i := range q.op.Steps {
			t := &q.op.Steps[i]
			if t.Finished != 0 || t.State == "starting" || t.State == "stopping" {
				continue
			}
			before, msg := t.State, t.Message
			switch {
			case ctx.Err() != nil:
				q.finish(t, "cancelled", "Pending work cancelled")
			case q.invalid:
				q.finish(t, "failed", errStale.Error())
			case t.Problem != "":
				q.finish(t, "failed", t.Problem)
			default:
				q.advance(ctx, t)
			}
			changed = changed || before != t.State || msg != t.Message
		}
		m.health.Demand(op.ID, q.demand)
		if q.op.Done == len(q.steps) {
			break
		}
		if changed {
			m.publish(q.op, false)
			continue
		}
		if ctx.Err() != nil {
			if q.workers > 0 {
				q.complete(<-q.results)
			}
			continue
		}
		select {
		case <-ctx.Done():
		case c := <-q.results:
			q.complete(c)
			m.publish(q.op, false)
		case <-time.After(time.Until(q.next)):
		case <-samples:
		case <-sub.Ready:
			batch, _, lost := sub.Drain()
			for _, e := range batch {
				if e.Type != "service.status.changed" && e.Type != "health.changed" {
					lost = true
				}
			}
			if lost {
				q.checkRevision(ctx)
			}
		}
	}
	q.finalize(ctx)
}

func (q *scheduler) checkRevision(ctx context.Context) {
	fresh, err := q.read(ctx, q.op.Workspace)
	q.invalid = err != nil || fresh.Revision != q.Revision
}

func (q *scheduler) finish(t *Step, state, msg string) {
	t.State = state
	t.Message = msg
	t.Finished = time.Now().UnixMilli()
	if t.Started == 0 {
		t.Started = t.Finished
	}
	q.op.Done++
	if succeeded(state) {
		q.op.Successful++
	} else if t.Optional && state != "cancelled" {
		q.op.Warnings = append(q.op.Warnings, "Optional "+t.Name+" unavailable. "+msg)
	}
}

func (q *scheduler) advance(ctx context.Context, t *Step) {
	if t.Started == 0 {
		t.Started = time.Now().UnixMilli()
	}
	if !q.launched[t.ID] {
		var waiting []string
		if q.op.applies() && (t.Intent == "stop" || t.Intent == "handoff" || t.Intent == "restart") {
			// Check the new remote targets before disturbing what works.
			pending, failed := q.remotes()
			if failed != "" {
				q.held = true
				state := "blocked"
				if t.Intent == "stop" {
					state = "preserved"
				}
				q.finish(t, state, "Kept running. "+failed)
				return
			}
			waiting = append(waiting, pending...)
		}
		for _, id := range q.behind[t.ID] {
			switch dep := q.steps[id]; {
			case dep.Finished == 0:
				waiting = append(waiting, dep.Name)
			case dep.State != "satisfied":
				q.finish(t, "preserved", "Kept running. The local process of "+dep.Name+" still needs it")
				return
			}
		}
		if t.Intent != "stop" && t.Intent != "handoff" && t.Mode != "remote" {
			// A transition frees ports and connections before it launches.
			for _, other := range q.op.Steps {
				if other.Intent == "stop" && other.Finished == 0 && len(q.behind[other.ID]) == 0 {
					waiting = append(waiting, other.Name+" to stop")
				}
			}
		}
		for _, d := range t.Needs {
			dep := q.steps[d.Target]
			if t.Intent == "stop" {
				dep = q.steps[d.Source]
				if dep == nil {
					continue
				}
				if dep.State == "failed" || dep.State == "blocked" {
					q.finish(t, "blocked", "Could not stop "+dep.Name)
					return
				}
				if dep.Finished == 0 {
					waiting = append(waiting, dep.Name)
				}
				continue
			}
			g := q.gates[d.ID]
			if g.failure != "" {
				q.finish(t, "blocked", dep.Name+" → "+g.failure)
				return
			}
			if !g.ready {
				if dep.Finished != 0 {
					q.finish(t, "blocked", dep.Name+" → "+dep.Message)
					return
				}
				waiting = append(waiting, dep.Name)
				continue
			}
			if !q.available(d) {
				q.finish(t, "blocked", dep.Name+" became unavailable before launch")
				return
			}
		}
		if len(waiting) > 0 {
			slices.Sort(waiting)
			waiting = slices.Compact(waiting)
			t.State = "waiting"
			t.Message = "Waiting for " + strings.Join(waiting, ", ")
			return
		}
		if t.Intent == "check" || t.Intent == "retire" || t.Intent == "reuse" && q.services.Status(q.Nodes[t.ID]).State == "running" {
			q.launched[t.ID] = true
		} else {
			if q.workers >= cap(q.results) {
				t.State = "pending"
				t.Message = "Waiting for launch capacity"
				return
			}
			action := t.Intent
			if action == "reuse" {
				action = "start"
			}
			if action == "handoff" {
				action = "stop"
			}
			t.State = "starting"
			if action == "stop" {
				t.State = "stopping"
			}
			t.Message = ""
			t.Attempts++
			q.workers++
			n, root := q.Nodes[t.ID], t.Root
			q.before[t.ID] = q.services.Status(n).Execution
			go func() {
				var result string
				var err error
				if n.Docker != nil && action == "stop" && !root {
					result, err = q.release(ctx, n)
				} else {
					result, err = q.services.Execute(ctx, n, action)
				}
				q.results <- completion{n.ID, result, err}
			}()
			return
		}
	}
	q.observe(t)
}

func (q *scheduler) available(d dependency.Edge) bool {
	n := q.Nodes[d.Target]
	r := q.services.Status(n)
	if lifecycle(n) && r.State != "running" {
		return false
	}
	if d.Condition == "running" {
		return up(n, r)
	}
	if _, ok := q.services.Address(n, q.Endpoints[d.Endpoint]); !ok {
		return false
	}
	h := q.health.Result(q.target(q.Snapshot, q.Checks[d.Endpoint], r))
	return h.State == "healthy" && h.Error == "" && h.At.UnixMilli() >= q.op.Created
}

func (q *scheduler) observe(t *Step) {
	n := q.Nodes[t.ID]
	r := q.services.Status(n)
	if lifecycle(n) && r.State != "running" && t.Intent != "check" {
		kind := "Process"
		if n.Docker != nil {
			kind = "Container"
		}
		q.finish(t, "failed", kind+" is "+r.State+". Inspect its logs")
		return
	}
	var pending []string
	failure := ""
	optionalFailure := ""
	for _, d := range t.Gates {
		g := q.gates[d.ID]
		if g.failure != "" {
			if d.Kind == "optional" && !t.Optional {
				optionalFailure = g.failure
			} else {
				failure = g.failure
			}
			continue
		}
		if g.deadline.IsZero() {
			timeout := d.Timeout
			if c := q.Checks[d.Endpoint]; d.Condition == "ready" && c.Enabled {
				timeout = min(timeout, c.StartupTimeout)
			}
			g.deadline = time.Now().Add(time.Duration(timeout) * time.Millisecond)
		}
		if q.available(d) {
			g.ready = true
			continue
		}
		g.ready = false
		reason, dead := waiting(n, r)
		if d.Condition == "ready" {
			ep, published := q.services.Address(n, q.Endpoints[d.Endpoint])
			if n.Docker == nil || r.State == "running" {
				// An endpoint gate replaces the container's own Docker health.
				reason, dead = fmt.Sprintf("%s at %s:%d", ep.Name, ep.Host, ep.Port), ""
			}
			if !published {
				dead = "Container port " + ep.Container + " has no published host port"
			}
			h := q.health.Result(q.target(q.Snapshot, q.Checks[d.Endpoint], r))
			if h.Error != "" {
				reason += " · " + h.Error
			}
			if n.Mode == "remote" && h.State == "unhealthy" && h.At.UnixMilli() >= q.op.Created {
				// The failure threshold already covers retries.
				dead = reason
				if h.Advice != "" {
					dead += ". " + h.Advice
				}
			}
			q.demand[d.Endpoint] = true
		}
		if dead != "" || time.Now().After(g.deadline) {
			g.failure = dead
			if dead == "" {
				g.failure = fmt.Sprintf("Timeout after %d ms waiting for %s", g.deadline.UnixMilli()-t.Started, reason)
			}
			if t.Mode == "external" {
				g.failure += ". Managed externally. Start it manually or edit the endpoint."
			}
			if t.Mode == "remote" {
				g.failure = "Unavailable in " + remoteName(q.Snapshot) + ". " + g.failure
			}
			if d.Kind == "optional" && !t.Optional {
				optionalFailure = g.failure
			} else {
				failure = g.failure
			}
			continue
		}
		if g.deadline.Before(q.next) {
			q.next = g.deadline
		}
		pending = append(pending, reason)
	}
	if len(pending) > 0 {
		t.State = "checking"
		t.Message = "Waiting for " + strings.Join(pending, ", ")
		return
	}
	if failure != "" {
		q.finish(t, "failed", failure)
		return
	}
	if optionalFailure != "" {
		q.op.Warnings = append(q.op.Warnings, "Optional endpoint unavailable on "+t.Name+". "+optionalFailure)
	}
	q.verified[t.ID] = true
	if t.Intent == "retire" {
		q.retire(t, n)
		return
	}
	state := "succeeded"
	if t.Mode == "remote" && !slices.ContainsFunc(t.Gates, func(d dependency.Edge) bool { return d.Condition == "ready" && q.gates[d.ID].ready }) {
		state = "unchecked"
	} else if t.Intent == "reuse" {
		state = "already_running"
	} else if t.Intent == "check" {
		state = "satisfied"
	}
	q.finish(t, state, "")
}

func (q *scheduler) complete(c completion) {
	q.workers--
	t := q.steps[c.id]
	if c.err != nil {
		q.finish(t, "failed", c.err.Error())
		return
	}
	if t.Intent == "stop" {
		if reason, ok := strings.CutPrefix(c.result, "preserved: "); ok {
			q.finish(t, "preserved", reason)
			return
		}
		q.finish(t, "succeeded", "")
		return
	}
	q.launched[c.id] = true
	if t.Intent == "retire" {
		q.finish(t, "satisfied", "Local process stopped")
		return
	}
	if t.Intent == "handoff" {
		t.State = "checking"
		return
	}
	r := q.services.Status(q.Nodes[c.id])
	if c.result == "started" || c.result == "restarted" {
		q.created[c.id] = r.Execution
		resource := q.Nodes[c.id].Resource()
		q.mu.Lock()
		if before := q.before[c.id]; q.op.profile() && c.result == "restarted" && before != "" {
			// A profile restart keeps the ownership of the previous execution.
			for _, owner := range []map[string]string{q.auto, q.retained, q.profiled} {
				if owner[resource] == before {
					owner[resource] = r.Execution
				}
			}
			delete(q.created, c.id)
			// A restart does not adopt a container that was already running.
		} else if q.retained[resource] != r.Execution && (r.Container == nil || r.Ownership == "stackpilot") {
			q.auto[resource] = r.Execution
		}
		q.mu.Unlock()
	} else {
		t.Intent = "reuse"
	}
	t.State = "checking"
}

func (q *scheduler) finalize(ctx context.Context) {
	q.mu.Lock()
	a := q.running[q.op.ID]
	cleanup := ctx.Err() != nil && a.cleanup
	failed, success := false, false
	for _, t := range q.op.Steps {
		ok := succeeded(t.State)
		if t.Root && ok && t.State != "preserved" {
			success = true
		}
		if !ok && !t.Optional {
			failed = true
		}
		if t.Intent == "stop" || !lifecycle(q.Nodes[t.ID]) {
			continue
		}
		r := q.services.Status(q.Nodes[t.ID])
		if r.State != "running" {
			continue
		}
		if resource := q.Nodes[t.ID].Resource(); q.op.profile() && (q.created[t.ID] == r.Execution || q.auto[resource] == r.Execution) {
			q.profiled[resource] = r.Execution
		}
		// Start All leaves containers eligible for their shutdown policy.
		if t.Root && !(q.op.profile() && (t.Intent == "restart" || r.Container != nil)) && !cleanup && !(q.op.all && r.Container != nil) {
			resource := q.Nodes[t.ID].Resource()
			delete(q.auto, resource)
			q.retained[resource] = r.Execution
		}
		pin := q.pinned[t.ID]
		if pin.execution != r.Execution {
			pin = claim{execution: r.Execution}
		}
		for _, d := range q.Out[t.ID] {
			if d.Enabled && d.Kind != "informational" && !slices.Contains(pin.targets, d.Target) {
				pin.targets = append(pin.targets, d.Target)
			}
		}
		q.pinned[t.ID] = pin
	}
	q.mu.Unlock()
	switch {
	case ctx.Err() != nil:
		q.op.State = "cancelled"
		if cleanup {
			q.rollback()
		}
	case failed && success:
		q.op.State = "partially_failed"
	case failed:
		q.op.State = "failed"
	case len(q.op.Warnings) > 0:
		q.op.State = "completed_with_warnings"
	default:
		q.op.State = "completed"
	}
	q.settle()
	q.op.Completed = time.Now().UnixMilli()
	q.publish(q.op, true)
}
