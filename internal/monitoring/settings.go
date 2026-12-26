package monitoring

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Rule raises a warning after a value stayed beyond a limit. Below reverses
// the comparison for values where less is worse.
type Rule struct {
	Enabled  bool    `json:"enabled"`
	Warning  float64 `json:"warning"`
	Critical float64 `json:"critical"`
	Recovery float64 `json:"recovery"`
	Duration int     `json:"duration_seconds"`
}

type definition struct {
	name, unit string
	below      bool
	maximum    float64
	standard   Rule
}

// Rule names are stable API values.
var rules = map[string]definition{
	"service_cpu":           {"CPU", "percent of one core", false, 102400, Rule{true, 150, 300, 100, 30}},
	"service_memory":        {"Memory", "MiB", false, 1 << 22, Rule{true, 2048, 4096, 1536, 30}},
	"workspace_memory":      {"Workspace memory", "MiB", false, 1 << 22, Rule{true, 8192, 12288, 7168, 30}},
	"host_available_memory": {"Available host memory", "MiB", true, 1 << 22, Rule{true, 1024, 512, 1536, 30}},
	"disk_available":        {"Available disk space", "percent", true, 100, Rule{true, 10, 5, 12, 60}},
	"service_memory_growth": {"Sustained memory growth", "MiB", false, 1 << 22, Rule{true, 512, 2048, 128, 600}},
}

type Settings struct {
	Enabled   bool            `json:"enabled"`
	Native    int             `json:"native_interval_seconds"`
	Docker    int             `json:"docker_interval_seconds"`
	Ports     int             `json:"ports_interval_seconds"`
	Git       int             `json:"git_interval_seconds"`
	Retention int             `json:"retention_minutes"`
	Budget    int             `json:"history_budget_mib"`
	Cooldown  int             `json:"cooldown_seconds"`
	Rules     map[string]Rule `json:"rules"`
}

func Defaults() Settings {
	s := Settings{Enabled: true, Native: 2, Docker: 3, Ports: 5, Git: 10, Retention: 60, Budget: 16, Cooldown: 300, Rules: map[string]Rule{}}
	for key, d := range rules {
		s.Rules[key] = d.standard
	}
	return s
}

type Fields map[string]string

func (Fields) Error() string { return "Check the monitoring settings" }

func (s Settings) validate() error {
	bad := Fields{}
	between := func(key string, value, low, high int) {
		if value < low || value > high {
			bad[key] = fmt.Sprintf("Enter a value between %d and %d", low, high)
		}
	}
	between("native_interval_seconds", s.Native, 1, 60)
	between("docker_interval_seconds", s.Docker, 1, 60)
	between("ports_interval_seconds", s.Ports, 1, 300)
	between("git_interval_seconds", s.Git, 2, 3600)
	between("retention_minutes", s.Retention, 5, 60)
	between("history_budget_mib", s.Budget, 1, 128)
	between("cooldown_seconds", s.Cooldown, 0, 86400)
	for key, r := range s.Rules {
		d, ok := rules[key]
		at := "rules." + key
		switch {
		case !ok:
			bad[at] = "Unknown rule"
		case r.Warning < 0 || r.Critical < 0 || r.Recovery < 0 || max(r.Warning, r.Critical, r.Recovery) > d.maximum:
			bad[at] = fmt.Sprintf("Enter values between 0 and %g", d.maximum)
		case !d.below && (r.Critical < r.Warning || r.Recovery > r.Warning):
			bad[at] = "Use recovery ≤ warning ≤ critical"
		case d.below && (r.Critical > r.Warning || r.Recovery < r.Warning):
			bad[at] = "Use critical ≤ warning ≤ recovery"
		case r.Duration < 0 || r.Duration > 3600 || key == "service_memory_growth" && r.Duration < 120:
			bad[at] = "Enter a duration up to 3600 seconds. Memory growth needs at least 120"
		}
	}
	if len(bad) > 0 {
		return bad
	}
	return nil
}

func every(seconds int) time.Duration { return time.Duration(seconds) * time.Second }

func loadSettings(ctx context.Context, db *sql.DB) (Settings, error) {
	s := Defaults()
	var text string
	err := db.QueryRowContext(ctx, "SELECT configuration FROM monitoring_settings WHERE id=1").Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	// Unmarshal over the defaults, so later releases can add settings.
	if err = json.Unmarshal([]byte(text), &s); err == nil {
		err = s.validate()
	}
	if err != nil {
		return Defaults(), err
	}
	return s, nil
}

func saveSettings(ctx context.Context, db *sql.DB, s Settings) error {
	text, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "INSERT INTO monitoring_settings(id,configuration,updated_at) VALUES(1,?,strftime('%Y-%m-%dT%H:%M:%fZ','now')) ON CONFLICT(id) DO UPDATE SET configuration=excluded.configuration,updated_at=excluded.updated_at", string(text))
	return err
}
