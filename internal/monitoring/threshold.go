package monitoring

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// Warning describes one exceeded threshold. It never triggers an action.
type Warning struct {
	ID        string    `json:"id"`
	Rule      string    `json:"rule"`
	Level     string    `json:"level"`
	Workspace string    `json:"workspace_id,omitempty"`
	Service   string    `json:"service_id,omitempty"`
	Subject   string    `json:"subject"`
	Value     float64   `json:"value"`
	Limit     float64   `json:"threshold"`
	Unit      string    `json:"unit"`
	Since     time.Time `json:"since"`
	Triggered time.Time `json:"triggered_at"`
	Message   string    `json:"message"`
}

// observation is one evaluated value. A nil value was not measurable.
type observation struct {
	rule, subject, name string
	workspace, service  string
	execution           string
	value               *float64
}

type watch struct {
	seen                    observation
	pending, critical, calm time.Time // start of an uninterrupted condition
	active                  *Warning
	notified                time.Time
	silent                  bool // triggered during the cooldown
}

// alerts tracks sustained conditions. Only the sampling loop uses it.
type alerts struct{ watches map[string]*watch }

type change struct {
	warning  Warning
	resolved string // reason, empty while active
}

func beyond(d definition, value, limit float64) bool {
	if d.below {
		return value < limit
	}
	return value > limit
}

func recovered(d definition, value, limit float64) bool {
	if d.below {
		return value >= limit
	}
	return value <= limit
}

func since(at *time.Time, now time.Time, holds bool) time.Duration {
	if !holds {
		*at = time.Time{}
		return -1
	}
	if at.IsZero() {
		*at = now
	}
	return now.Sub(*at)
}

// evaluate returns state transitions only, so an unchanged warning is never
// announced twice.
func (a *alerts) evaluate(now time.Time, s Settings, list []observation) []change {
	changes := []change{}
	current := map[string]bool{}
	for _, o := range list {
		rule, d := s.Rules[o.rule], rules[o.rule]
		if !rule.Enabled {
			continue
		}
		key := o.rule + ":" + o.subject
		current[key] = true
		w := a.watches[key]
		if w != nil && w.seen.execution != o.execution {
			// Another process starts with a clean record.
			if w.active != nil && !w.silent {
				changes = append(changes, change{*w.active, "restarted"})
			}
			w = &watch{notified: w.notified}
			a.watches[key] = w
		}
		if w == nil {
			w = &watch{}
			a.watches[key] = w
		}
		w.seen = o
		if o.value == nil {
			// Missing data proves neither a problem nor a recovery.
			w.pending, w.critical, w.calm = time.Time{}, time.Time{}, time.Time{}
			continue
		}
		value := *o.value
		wait := every(rule.Duration)
		if o.rule == "service_memory_growth" {
			wait = 0 // The value already covers the whole duration.
		}
		high := since(&w.pending, now, beyond(d, value, rule.Warning))
		severe := since(&w.critical, now, beyond(d, value, rule.Critical))
		calm := since(&w.calm, now, recovered(d, value, rule.Recovery))
		level, limit, start := "", rule.Warning, w.pending
		if severe >= wait && severe >= 0 {
			level, limit, start = "critical", rule.Critical, w.critical
		} else if high >= wait && high >= 0 {
			level = "warning"
		}
		switch {
		case w.active != nil && calm >= 0 && calm >= wait:
			if !w.silent {
				changes = append(changes, change{*w.active, "recovered"})
			}
			w.active, w.silent = nil, false
		case w.active != nil:
			w.active.Value = value
			if level == "critical" && w.active.Level != level {
				w.active.Level, w.active.Limit, w.active.Triggered = level, limit, now
				w.active.Message = message(d, o, value, limit, rule)
				w.notified, w.silent = now, false // Escalation is always news.
				changes = append(changes, change{warning: *w.active})
			}
		case level != "":
			w.active = &Warning{ID: key, Rule: o.rule, Level: level, Workspace: o.workspace, Service: o.service, Subject: o.name, Value: value, Limit: limit, Unit: d.unit, Since: start.UTC(), Triggered: now.UTC(), Message: message(d, o, value, limit, rule)}
			w.silent = !w.notified.IsZero() && now.Sub(w.notified) < every(s.Cooldown)
			if !w.silent {
				w.notified = now
				changes = append(changes, change{warning: *w.active})
			}
		}
	}
	for key, w := range a.watches {
		if current[key] {
			continue
		}
		if w.active != nil && !w.silent {
			changes = append(changes, change{*w.active, "stopped"})
		}
		w.active = nil
		w.pending, w.critical, w.calm, w.silent = time.Time{}, time.Time{}, time.Time{}, false
		if now.Sub(w.notified) >= every(s.Cooldown) {
			delete(a.watches, key)
		}
	}
	return changes
}

func message(d definition, o observation, value, limit float64, r Rule) string {
	if o.rule == "service_memory_growth" {
		return fmt.Sprintf("Memory of %s grew by %.0f MiB within %d minutes. This can be normal caching", o.name, value, r.Duration/60)
	}
	side := "above"
	if d.below {
		side = "below"
	}
	unit := " " + d.unit
	if d.unit != "MiB" {
		unit = "%"
	}
	return fmt.Sprintf("%s of %s stayed %s %g%s for %d seconds", d.name, o.name, side, limit, unit, r.Duration)
}

func (a *alerts) list() []Warning {
	list := []Warning{}
	for _, w := range a.watches {
		if w.active != nil {
			list = append(list, *w.active)
		}
	}
	slices.SortFunc(list, func(x, y Warning) int {
		return cmp.Or(cmp.Compare(x.Level, y.Level), cmp.Compare(x.ID, y.ID))
	})
	return list
}
