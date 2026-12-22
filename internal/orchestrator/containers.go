package orchestrator

import (
	"context"
	"strings"
	"time"

	"stackpilot/internal/dependency"
	"stackpilot/internal/process"
	"stackpilot/internal/service"
)

// containerTimeout bounds a requested container's own Docker health gate.
const containerTimeout = 60000

// Preserved explains why a container keeps running after a shutdown plan.
type Preserved struct {
	ID     string `json:"service_id"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// lifecycle reports whether StackPilot has any lifecycle for this mode.
func lifecycle(n service.Service) bool { return n.Mode == "local" || n.Docker != nil }

// observed services are managed elsewhere. StackPilot only checks them.
func observed(n service.Service) bool { return n.Mode == "external" || n.Mode == "remote" }

// controllable includes a process that StackPilot started before a
// configuration change moved its service to another mode.
func controllable(n service.Service, r process.Status) bool {
	return lifecycle(n) || observed(n) && r.PID != nil
}

// startable is the permission for automatic dependency startup.
func startable(n service.Service) bool {
	return n.Mode == "local" || n.Docker != nil && n.Docker.Managed() && n.Docker.AutoStart
}

// up is the Running startup condition. A container can additionally require
// its own Docker health check.
func up(n service.Service, r process.Status) bool {
	if observed(n) {
		return true
	}
	return r.State == "running" && (n.Docker == nil || !n.Docker.NativeHealth || r.Container != nil && r.Container.Health == "healthy")
}

// waiting describes the runtime half of an unmet gate. A nonempty failure
// cannot be fixed by waiting.
func waiting(n service.Service, r process.Status) (reason, failure string) {
	if n.Mode == "remote" {
		return "remote endpoint", ""
	}
	if n.Docker == nil {
		return "managed process", ""
	}
	name := "container " + n.Docker.Name
	if r.State == "missing" {
		return "", "The registered container no longer exists. Reconnect it"
	}
	if r.State != "running" {
		if !n.Docker.Managed() {
			return name + " (Monitor Only, start it in Docker)", ""
		}
		if !n.Docker.AutoStart {
			return name + " (automatic startup is disabled)", ""
		}
		return name + " (" + r.State + ")", ""
	}
	if n.Docker.NativeHealth {
		if r.Container.Health == "not_configured" {
			return "", "The container has no Docker health check. Choose another readiness strategy"
		}
		return "Docker health of " + n.Docker.Name + " (" + r.Container.Health + ")", ""
	}
	return name, ""
}

// neighbors reads every other workspace that shares a container with this one.
func (m *Engine) neighbors(ctx context.Context, s Snapshot) ([]Snapshot, error) {
	workspace := ""
	for _, n := range s.Nodes {
		if n.Docker != nil {
			workspace = n.WorkspaceID
			break
		}
	}
	if workspace == "" {
		return nil, nil
	}
	ids, err := m.services.Sharing(ctx, workspace)
	if err != nil {
		return nil, err
	}
	var result []Snapshot
	for _, id := range ids {
		other, err := m.read(ctx, id)
		if err != nil {
			return nil, err
		}
		result = append(result, other)
	}
	return result, nil
}

// needed marks every target reachable from an active service, including
// links captured by running executions. origin explains one such path.
func needed(s Snapshot, v view, skip map[string]bool) map[string]string {
	origin := map[string]string{}
	var queue []string
	for _, id := range s.IDs {
		if v.runtime[id].Active() && !skip[id] {
			queue = append(queue, id)
		}
	}
	seen := map[string]bool{}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		for _, target := range links(s, v, id) {
			if origin[target] == "" {
				origin[target] = s.Nodes[id].Name
			}
			queue = append(queue, target)
		}
	}
	return origin
}

// holdsLocked collects reasons that forbid an automatic stop from outside the
// current plan. Any doubt preserves the container.
func (m *Engine) holdsLocked(s Snapshot, others []Snapshot, self *active) map[string]string {
	holds := map[string]string{}
	busy := map[string]bool{}
	for _, a := range m.running {
		if a != self {
			for resource := range a.members {
				busy[resource] = true
			}
		}
	}
	blocked := map[string]string{}
	for _, o := range others {
		users := needed(o, m.viewLocked(o), nil)
		for _, n := range o.Nodes {
			if n.Docker == nil {
				continue
			}
			if by := users[n.ID]; by != "" {
				blocked[n.Resource()] = "Required by " + by + " in another workspace"
			} else if !n.Docker.AutoStop && blocked[n.Resource()] == "" {
				blocked[n.Resource()] = "Another workspace registers this container without automatic shutdown"
			}
		}
	}
	for _, n := range s.Nodes {
		if n.Docker == nil {
			continue
		}
		if busy[n.Resource()] {
			holds[n.ID] = "Needed by another active operation"
		} else if reason := blocked[n.Resource()]; reason != "" {
			holds[n.ID] = reason
		}
	}
	return holds
}

// keep returns the policy that preserves a container, or an empty string when
// StackPilot verifiably started this exact run and may stop it automatically.
func keep(n service.Service, v view) string {
	r := v.runtime[n.ID]
	switch {
	case !n.Docker.Managed():
		return "Monitor Only"
	case r.State == "unavailable" || r.State == "unknown":
		return "Docker state is unavailable, so ownership cannot be verified"
	case r.Ownership != "stackpilot":
		return "Already running before StackPilot started this workspace, or restarted outside it"
	case r.Execution == "" || v.automatic[n.ID] != r.Execution:
		return "Started manually"
	case !n.Docker.AutoStop:
		return "Automatic shutdown is disabled"
	}
	return v.holds[n.ID]
}

func preserved(s Snapshot, p *Plan, v view, stop, roots map[string]bool) {
	for _, id := range s.IDs {
		n := s.Nodes[id]
		if n.Docker == nil || stop[id] || !v.runtime[id].Active() {
			continue
		}
		reason := keep(n, v)
		if reason == "" {
			reason = "Not part of this action"
			if p.Action == "stop_unused" || p.Action == "stop_all" {
				reason = "Still required by another running service"
			}
		}
		p.Preserved = append(p.Preserved, Preserved{id, n.Name, reason})
	}
}

// release rechecks everything that may have changed since the preview, right
// before an automatic container stop.
func (q *scheduler) release(ctx context.Context, n service.Service) (string, error) {
	others, err := q.neighbors(ctx, q.Snapshot)
	if err != nil {
		return "", err
	}
	q.mu.Lock()
	v := q.viewLocked(q.Snapshot)
	v.holds = q.holdsLocked(q.Snapshot, others, q.running[q.op.ID])
	reason := keep(n, v)
	if reason == "" {
		if by := needed(q.Snapshot, v, q.stopping)[n.ID]; by != "" {
			reason = "Required by " + by
		}
	}
	q.mu.Unlock()
	if reason != "" {
		return "preserved: " + reason, nil
	}
	return q.services.Release(ctx, n, v.runtime[n.ID].Execution)
}

// dependents names active consumers of a container in every workspace.
func (m *Engine) dependents(ctx context.Context, n service.Service) ([]string, error) {
	s, err := m.read(ctx, n.WorkspaceID)
	if err != nil {
		return nil, err
	}
	others, err := m.neighbors(ctx, s)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var names []string
	for _, o := range append([]Snapshot{s}, others...) {
		users := needed(o, m.viewLocked(o), nil)
		for _, x := range o.Nodes {
			if by := users[x.ID]; by != "" && x.Resource() == n.Resource() {
				if x.WorkspaceID != n.WorkspaceID {
					by += " in another workspace"
				}
				names = append(names, by)
			}
		}
	}
	return names, nil
}

func (m *Engine) confirmImpact(n service.Service, action string) error {
	if n.Docker == nil || action == "start" {
		return nil
	}
	ctx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
	defer cancel()
	names, err := m.dependents(ctx, n)
	if err != nil {
		return err
	}
	if len(names) > 0 {
		return service.InUse("Preview and confirm the impact first. This container is required by " + strings.Join(names, ", "))
	}
	return nil
}

// warn adds cross-workspace impact to an explicit stop or restart preview.
func warn(p *Plan, s Snapshot, v view, roots map[string]bool) {
	for id := range roots {
		if reason := v.holds[id]; strings.HasPrefix(reason, "Required by") {
			p.Warnings = append(p.Warnings, s.Nodes[id].Name+" is shared. "+reason)
		}
	}
}

func rootGate(id string) dependency.Edge {
	return dependency.Edge{ID: "root:" + id, Target: id, Kind: "required", Condition: "running", Timeout: containerTimeout, Enabled: true}
}
