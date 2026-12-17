package orchestrator

import (
	"slices"
)

func impact(p *Plan, s Snapshot, v view, id string, roots map[string]bool) {
	for key := range s.Closure([]string{id}, true) {
		if !roots[key] && v.runtime[key].PID != nil {
			p.Warnings = append(p.Warnings, s.Nodes[key].Name+" depends on "+s.Nodes[id].Name+" and may lose connectivity")
		}
	}
}

// Include the live configuration and claims captured by running executions.
// Keep the entire chain below every survivor, including manual processes.
func links(s Snapshot, v view, id string) []string {
	result := slices.Clone(v.claims[id])
	for _, e := range s.Out[id] {
		if e.Enabled && e.Kind != "informational" {
			result = append(result, e.Target)
		}
	}
	return result
}

func protect(s Snapshot, v view, candidates, explicit map[string]bool) {
	var queue []string
	for id, r := range v.runtime {
		if r.PID != nil && !candidates[id] {
			queue = append(queue, id)
		}
	}
	seen := map[string]bool{}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if seen[id] || explicit[id] {
			continue
		}
		seen[id] = true
		delete(candidates, id)
		queue = append(queue, links(s, v, id)...)
	}
}

func shutdownPlan(s Snapshot, p Plan, v view, order []string, roots map[string]bool) Plan {
	stop := map[string]bool{}
	for id := range roots {
		stop[id] = true
	}
	switch p.Action {
	case "stop_dependents":
		stop = s.Closure(p.IDs, true)
	case "stop_unused":
		queue := slices.Clone(p.IDs)
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			for _, target := range links(s, v, id) {
				r := v.runtime[target]
				if !stop[target] && r.PID != nil && r.Execution != "" && v.automatic[target] == r.Execution {
					stop[target] = true
					queue = append(queue, target)
				}
			}
		}
		protect(s, v, stop, roots)
	}
	for _, id := range slices.Backward(order) {
		n := s.Nodes[id]
		if !stop[id] || n.Mode != "local" || v.runtime[id].PID == nil && !roots[id] {
			p.Excluded = append(p.Excluded, id)
			continue
		}
		if roots[id] && p.Action != "stop_all" {
			impact(&p, s, v, id, stop)
		}
		t := Step{ID: id, Name: n.Name, Root: roots[id], Intent: "stop", Mode: n.Mode, Shared: s.Shared(id), State: "pending"}
		for _, d := range s.In[id] {
			if d.Blocking() && stop[d.Source] {
				t.Needs = append(t.Needs, d)
			}
		}
		p.Steps = append(p.Steps, t)
	}
	return p
}

func (q *scheduler) rollback() {
	q.mu.Lock()
	v := q.viewLocked(q.Snapshot)
	candidates := map[string]bool{}
	a := q.running[q.op.ID]
	for id, execution := range q.created {
		if execution == "" || v.runtime[id].Execution != execution {
			continue
		}
		if v.automatic[id] != execution || q.retained[id] == execution {
			continue
		}
		candidates[id] = true
		for _, other := range q.running {
			if other != a && other.members[id] {
				delete(candidates, id)
			}
		}
	}
	protect(q.Snapshot, v, candidates, nil)
	for id := range candidates {
		a.exclusive[id] = true
	}
	q.mu.Unlock()
	order, _ := q.Order(q.IDs)
	for _, id := range slices.Backward(order) {
		if !candidates[id] {
			continue
		}
		if _, err := q.services.Execute(q.ctx, q.Nodes[id], "stop"); err != nil {
			q.op.Warnings = append(q.op.Warnings, "Cleanup stopped at "+q.Nodes[id].Name+". "+err.Error())
			break
		}
	}
}
