package environment

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Owner addresses one persisted scope.
type Owner struct{ Workspace, Service, Profile string }

func (o Owner) scope() string {
	switch {
	case o.Service != "" && o.Profile != "":
		return ProfileService
	case o.Profile != "":
		return Profile
	case o.Service != "":
		return Service
	}
	return Workspace
}

// Fields maps input positions to messages.
type Fields map[string]string

func (Fields) Error() string { return "Environment validation failed" }

// Validate normalizes one scope. It rejects duplicates and unreviewed
// credentials before anything reaches SQLite. A value that was already saved
// needs no second confirmation.
func Validate(list, previous []Variable, secrets map[string]bool) error {
	fields := Fields{}
	saved := map[string]string{}
	for _, v := range previous {
		if v.Value != nil {
			saved[v.Key] = *v.Value
		} else {
			saved[v.Key] = "secret:" + v.Secret
		}
	}
	seen := map[string]bool{}
	if len(list) > MaxVariables {
		return Fields{"variables": fmt.Sprintf("Use at most %d variables per scope", MaxVariables)}
	}
	for i := range list {
		v := &list[i]
		at := fmt.Sprintf("variables.%d.", i)
		v.Key = strings.TrimSpace(v.Key)
		if v.Type == "" {
			v.Type = Plain
		}
		switch {
		case !ValidName(v.Key):
			fields[at+"key"] = "Use letters, digits and underscores. Do not start with a digit"
		case strings.HasPrefix(v.Key, "STACKPILOT_"):
			fields[at+"key"] = "The STACKPILOT_ prefix is reserved"
		case seen[v.Key]:
			fields[at+"key"] = v.Key + " is already defined in this scope"
		}
		seen[v.Key] = true
		if utf8.RuneCountInString(v.Description) > 500 {
			fields[at+"description"] = "Use at most 500 characters"
		}
		confidential := v.Type == Secret && saved[v.Key] != "secret:"+v.Secret || v.Type == Interpolated && v.Value != nil && strings.Contains(*v.Value, "${secret.") && saved[v.Key] != *v.Value
		if confidential && ClientExposed(v.Key) && !v.Reviewed {
			fields[at+"value"] = "Browsers can read this variable. Keep secrets in server-side services"
		}
		switch v.Type {
		case Secret:
			if v.Value != nil {
				fields[at+"value"] = "Store the value through a secret reference"
			}
			if !secrets[v.Secret] {
				fields[at+"secret_id"] = "Choose a secret from this workspace"
			}
		case Plain, Interpolated:
			if v.Secret != "" {
				fields[at+"secret_id"] = "Choose the secret type for a reference"
			}
			if v.Value == nil {
				break
			}
			if len(*v.Value) > maxValue || strings.ContainsRune(*v.Value, 0) || !utf8.ValidString(*v.Value) {
				fields[at+"value"] = "Use UTF-8 text of at most 64 KiB"
			} else if old, ok := saved[v.Key]; !(ok && old == *v.Value) && !v.Reviewed && LooksSensitive(v.Key, *v.Value) {
				fields[at+"value"] = "This looks like a credential. Use a secret reference or confirm that it is not sensitive"
			} else if v.Type == Interpolated {
				if p := syntax(*v.Value); p != "" {
					fields[at+"value"] = p
				}
			}
		default:
			fields[at+"type"] = "Choose plain, interpolated or secret"
		}
	}
	if len(fields) > 0 {
		return fields
	}
	return nil
}

func syntax(s string) string {
	r := &resolver{memo: map[node]outcome{}}
	out := r.expand(candidate{Value: Value{Key: ""}}, s, 0)
	if out.problem != nil && out.problem.Code == "invalid_expression" {
		return out.problem.Message
	}
	return ""
}

const columns = "id,scope,ifnull(service_id,''),ifnull(profile_id,''),name,value_type,value,ifnull(secret_id,''),description,required,enabled,created_at,updated_at"

// Load reads every scope of one workspace in display order.
func Load(ctx context.Context, tx *sql.Tx, workspace string) ([]Variable, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+columns+" FROM environment_variables WHERE workspace_id=? ORDER BY scope,service_id,profile_id,position", workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Variable{}
	for rows.Next() {
		var v Variable
		if err = rows.Scan(&v.ID, &v.Scope, &v.Service, &v.Profile, &v.Key, &v.Type, &v.Value, &v.Secret, &v.Description, &v.Required, &v.Enabled, &v.Created, &v.Updated); err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}

func Select(list []Variable, o Owner) []Variable {
	result := []Variable{}
	for _, v := range list {
		if v.Scope == o.scope() && v.Service == o.Service && v.Profile == o.Profile {
			result = append(result, v)
		}
	}
	return result
}

func same(a, b Variable) bool {
	return a.Type == b.Type && a.Secret == b.Secret && a.Description == b.Description && a.Required == b.Required && a.Enabled == b.Enabled &&
		(a.Value == nil) == (b.Value == nil) && (a.Value == nil || *a.Value == *b.Value)
}

// Replace writes one scope atomically inside the caller's transaction.
// Existing keys keep their IDs, and unchanged rows keep their timestamps.
func Replace(ctx context.Context, tx *sql.Tx, o Owner, previous, list []Variable) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM environment_variables WHERE workspace_id=? AND scope=? AND ifnull(service_id,'')=? AND ifnull(profile_id,'')=?", o.Workspace, o.scope(), o.Service, o.Profile); err != nil {
		return err
	}
	old := map[string]Variable{}
	for _, v := range previous {
		old[v.Key] = v
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for i, v := range list {
		v.ID, v.Created, v.Updated = rand.Text(), now, now
		if prev, ok := old[v.Key]; ok {
			v.ID, v.Created = prev.ID, prev.Created
			if same(prev, v) {
				v.Updated = prev.Updated
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO environment_variables(id,workspace_id,scope,service_id,profile_id,position,name,value_type,value,secret_id,description,required,enabled,created_at,updated_at)
 VALUES(?,?,?,nullif(?,''),nullif(?,''),?,?,?,?,nullif(?,''),?,?,?,?,?)`, v.ID, o.Workspace, o.scope(), o.Service, o.Profile, i, v.Key, v.Type, v.Value, v.Secret, v.Description, v.Required, v.Enabled, v.Created, v.Updated)
		if err != nil {
			return err
		}
	}
	return nil
}

// Values converts enabled definitions into candidates.
func Values(list []Variable) []Value {
	var result []Value
	for _, v := range list {
		if !v.Enabled {
			continue
		}
		id := v.ID
		if id == "" {
			id = "draft"
		}
		result = append(result, Value{Key: v.Key, Text: v.Value, Type: v.Type, Secret: v.Secret, Required: v.Required, Variable: id})
	}
	return result
}

// FileValues converts parsed pairs. Quoted literals stay plain.
func FileValues(pairs []Pair) []Value {
	var result []Value
	for _, p := range pairs {
		kind := Plain
		if !p.Literal && strings.Contains(p.Value, "${") {
			kind = Interpolated
		}
		result = append(result, Value{Key: p.Key, Text: &p.Value, Type: kind})
	}
	return result
}

// HostValues converts the filtered host environment.
func HostValues(host map[string]string) []Value {
	var result []Value
	for k, v := range host {
		result = append(result, Value{Key: k, Text: &v, Type: Plain})
	}
	return result
}
