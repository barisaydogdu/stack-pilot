package workspace

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"strings"
	"time"

	"golang.org/x/text/cases"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"stackpilot/internal/events"
	"stackpilot/internal/process"
	"stackpilot/internal/service"
)

type Repository struct{ db *sql.DB }

func NewRepository(db *sql.DB) *Repository { return &Repository{db} }

const columns = "id,name,description,root_directory,icon,color,is_pinned,created_at,updated_at,last_opened_at"
const selected = columns + ",(SELECT count(*) FROM services WHERE workspace_id=workspaces.id)"
const timestamp = "2006-01-02T15:04:05.000000000Z"

func key(s string) string { return cases.Fold().String(s) }

func scan(row interface{ Scan(...any) error }) (Workspace, error) {
	var w Workspace
	var created, updated string
	var opened *string
	err := row.Scan(&w.ID, &w.Name, &w.Description, &w.RootDirectory, &w.Icon, &w.Color, &w.Pinned, &created, &updated, &opened, &w.ServiceCount)
	if errors.Is(err, sql.ErrNoRows) {
		return w, ErrNotFound
	}
	if err != nil {
		return w, err
	}
	if w.CreatedAt, err = time.Parse(timestamp, created); err != nil {
		return w, err
	}
	if w.UpdatedAt, err = time.Parse(timestamp, updated); err != nil {
		return w, err
	}
	if opened != nil {
		t, err := time.Parse(timestamp, *opened)
		if err != nil {
			return w, err
		}
		w.LastOpenedAt = &t
	}
	return w, nil
}

func (r *Repository) get(ctx context.Context, id string) (Workspace, error) {
	return scan(r.db.QueryRowContext(ctx, "SELECT "+selected+" FROM workspaces WHERE id=?", id))
}

func (r *Repository) list(ctx context.Context, search, sort string) ([]Workspace, error) {
	var order string
	switch sort {
	case "", "recent":
		order = "is_pinned DESC,last_opened_at DESC,created_at DESC"
	case "name":
		order = "name_key"
	case "name_desc":
		order = "name_key DESC"
	case "created":
		order = "created_at DESC"
	case "oldest":
		order = "created_at"
	case "opened":
		order = "last_opened_at DESC,created_at DESC"
	case "pinned":
		order = "is_pinned DESC,name_key"
	default:
		return nil, ErrSort
	}
	query := "SELECT " + selected + " FROM workspaces"
	var args []any
	if q := strings.TrimSpace(search); q != "" {
		query += " WHERE instr(name_key,?)>0 OR instr(lower(description),lower(?))>0 OR instr(lower(root_directory),lower(?))>0"
		args = []any{key(q), q, q}
	}
	rows, err := r.db.QueryContext(ctx, query+" ORDER BY "+order+",id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Workspace{}
	for rows.Next() {
		w, err := scan(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, w)
	}
	return result, rows.Err()
}

func writeError(err error) error {
	var dbErr *sqlite.Error
	if errors.As(err, &dbErr) && dbErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
		return ErrDuplicate
	}
	return err
}

func (r *Repository) insert(ctx context.Context, w Workspace) error {
	return insertWorkspace(ctx, r.db, w)
}
func insertWorkspace(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, w Workspace) error {
	_, err := db.ExecContext(ctx, "INSERT INTO workspaces ("+columns+",name_key) VALUES (?,?,?,?,?,?,?,?,?,?,?)",
		w.ID, w.Name, w.Description, w.RootDirectory, w.Icon, w.Color, w.Pinned, w.CreatedAt.Format(timestamp), w.UpdatedAt.Format(timestamp), nil, key(w.Name))
	return writeError(err)
}

func (r *Repository) update(ctx context.Context, id string, change func(*Workspace) error) (Workspace, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Workspace{}, err
	}
	defer tx.Rollback()
	w, err := scan(tx.QueryRowContext(ctx, "SELECT "+selected+" FROM workspaces WHERE id=?", id))
	if err != nil {
		return w, err
	}
	if err = change(&w); err != nil {
		return w, err
	}
	var opened any
	if w.LastOpenedAt != nil {
		opened = w.LastOpenedAt.Format(timestamp)
	}
	_, err = tx.ExecContext(ctx, `UPDATE workspaces SET name=?,name_key=?,description=?,root_directory=?,icon=?,color=?,is_pinned=?,updated_at=?,last_opened_at=? WHERE id=?`,
		w.Name, key(w.Name), w.Description, w.RootDirectory, w.Icon, w.Color, w.Pinned, w.UpdatedAt.Format(timestamp), opened, id)
	if err != nil {
		return w, writeError(err)
	}
	return w, tx.Commit()
}

func (r *Repository) delete(ctx context.Context, id string, runtime *process.Manager) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = runtime.CheckIdle("", id); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM workspaces WHERE id=?", id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		runtime.Forget("", id)
		runtime.Logs.Hub.Publish(events.Identity{Workspace: id}, "workspace.removed", nil, 0)
	}
	return err
}

func (r *Repository) duplicate(ctx context.Context, id string, runtime *process.Manager) (Workspace, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Workspace{}, err
	}
	defer tx.Rollback()
	w, err := scan(tx.QueryRowContext(ctx, "SELECT "+selected+" FROM workspaces WHERE id=?", id))
	if err != nil {
		return Workspace{}, err
	}
	w.ID = rand.Text()
	w.Pinned = false
	w.LastOpenedAt = nil
	w.CreatedAt = time.Now().UTC()
	w.UpdatedAt = w.CreatedAt
	base := []rune(w.Name)
	for n := 1; ; n++ {
		w.Name = copyName(base, n)
		err = insertWorkspace(ctx, tx, w)
		if !errors.Is(err, ErrDuplicate) {
			break
		}
	}
	if err != nil {
		return Workspace{}, err
	}
	if err = service.CopyWorkspace(ctx, tx, id, w.ID); err != nil {
		return Workspace{}, err
	}
	if err = tx.Commit(); err != nil {
		return Workspace{}, err
	}
	runtime.Logs.Hub.Publish(events.Identity{Workspace: w.ID}, "workspace.duplicated", nil, 0)
	return w, nil
}

// Insert validates and writes a workspace inside the caller's transaction.
func Insert(ctx context.Context, tx *sql.Tx, c Changes) (Workspace, error) {
	w, err := prepare(c)
	if err != nil {
		return w, err
	}
	return w, insertWorkspace(ctx, tx, w)
}
