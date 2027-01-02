package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

func projectRow(tx *sql.Tx, name string) (Project, error) {
	p := Project{Name: name}
	err := tx.QueryRow(`SELECT repo, settings, created_at, retired_at FROM project WHERE name = ?`, name).Scan(&p.Repo, &p.Settings, &p.CreatedAt, &p.Retired)
	if errors.Is(err, sql.ErrNoRows) {
		return p, fmt.Errorf("%w: project %s", ErrNotFound, name)
	}
	return p, err
}

const heldShown = 10

func projectHeld(tx *sql.Tx, name string) error {
	var held []string
	list := func(query string, args []any, line func(*sql.Rows) (string, error)) error {
		rows, err := tx.Query(query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			s, err := line(rows)
			if err != nil {
				return err
			}
			held = append(held, s)
		}
		return rows.Err()
	}
	err := list(`SELECT a.id, a.task_id, a.status, a.worktree, COALESCE(r.name, '') FROM attempt a JOIN task t ON t.id = a.task_id LEFT JOIN runner r ON r.id = a.runner_id
		WHERE t.project = ? AND (a.status IN (?, ?) OR a.cleaned_at = '') ORDER BY a.id`, []any{name, AttemptLaunching, AttemptRunning}, func(rows *sql.Rows) (string, error) {
		var id, task int64
		var status, worktree, runner string
		if err := rows.Scan(&id, &task, &status, &worktree, &runner); err != nil {
			return "", err
		}
		ref, where := AttemptRef(id), ""
		if runner != "" {
			where = " on runner " + runner
		}
		if status == AttemptLaunching || status == AttemptRunning {
			return fmt.Sprintf("attempt %s of %s is %s%s (`hand attempt stop %s`, then `hand attempt clean %s`)", ref, TaskRef(task), status, where, ref, ref), nil
		}
		return fmt.Sprintf("worktree %s of %s is open%s (`hand attempt clean %s`)", worktree, ref, where, ref), nil
	})
	if err != nil {
		return err
	}
	err = list(`SELECT o.id, o.kind, r.name FROM runner_order o JOIN runner r ON r.id = o.runner
		WHERE o.answered_at = '' AND (json_extract(o.body, '$.project') = ? OR json_extract(o.body, '$.attempt') IN (SELECT a.id FROM attempt a JOIN task t ON t.id = a.task_id WHERE t.project = ?))
		ORDER BY o.id`, []any{name, name}, func(rows *sql.Rows) (string, error) {
		var id int64
		var kind, runner string
		if err := rows.Scan(&id, &kind, &runner); err != nil {
			return "", err
		}
		return fmt.Sprintf("order %s (%s) is queued on runner %s (wait for its answer, or `hand runner remove %s`)", OrderRef(id), kind, runner, runner), nil
	})
	if err != nil || len(held) == 0 {
		return err
	}
	if len(held) > heldShown {
		held = append(held[:heldShown], fmt.Sprintf("and %d more", len(held)-heldShown))
	}
	return fmt.Errorf("%w: project %s is in use, so nothing changed: %s", ErrConflict, name, strings.Join(held, "; "))
}

func (s *Store) MoveProject(ctx context.Context, name, repo, settings string) (from string, moved bool, err error) {
	if !filepath.IsAbs(repo) {
		return "", false, fmt.Errorf("%w: repo %q must be an absolute path", ErrInvalid, repo)
	}
	repo = filepath.Clean(repo)
	err = s.tx(ctx, func(tx *sql.Tx) error {
		p, err := projectRow(tx, name)
		if err != nil {
			return err
		}
		from, moved = s.resolved(p.Repo), false
		if s.stored(repo) == p.Repo {
			return nil
		}
		if err := projectHeld(tx, name); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE project SET repo = ?, settings = ? WHERE name = ?`, s.stored(repo), settings, name); err != nil {
			return err
		}
		moved = true
		return emit(tx, s.stamp(), "project.moved", 0, name+" "+from+" -> "+repo)
	})
	return from, moved, err
}

// ProjectBranches lists the branches that the project's past attempts were given.
func (s *Store) ProjectBranches(ctx context.Context, name string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT a.branch FROM attempt a JOIN task t ON t.id = a.task_id WHERE t.project = ? AND a.branch != '' ORDER BY a.branch`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var branch string
		if err := rows.Scan(&branch); err != nil {
			return nil, err
		}
		out = append(out, branch)
	}
	return out, rows.Err()
}

func (s *Store) RetireProject(ctx context.Context, name string) (retired bool, open []int64, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		retired, open = false, nil
		p, err := projectRow(tx, name)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT id FROM task WHERE project = ? AND status IN (?, ?) ORDER BY id`, name, StatusInbox, StatusActive)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			open = append(open, id)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if p.Retired != "" {
			return nil
		}
		if err := projectHeld(tx, name); err != nil {
			return err
		}
		now := s.stamp()
		if _, err := tx.Exec(`UPDATE project SET retired_at = ? WHERE name = ?`, now, name); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE task SET project_names = ? WHERE project = ? AND project_names = ''`, name, name); err != nil {
			return err
		}
		retired = true
		return emit(tx, now, "project.retired", 0, name)
	})
	return retired, open, err
}

func (s *Store) RestoreProject(ctx context.Context, name string) (restored bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		restored = false
		p, err := projectRow(tx, name)
		if err != nil || p.Retired == "" {
			return err
		}
		if _, err := tx.Exec(`UPDATE project SET retired_at = '' WHERE name = ?`, name); err != nil {
			return err
		}
		restored = true
		return emit(tx, s.stamp(), "project.restored", 0, name)
	})
	return restored, err
}

func retiredRefusal(name string) error {
	return fmt.Errorf("%w: project %s is off the list; run `hand project restore %s` first", ErrConflict, name, name)
}
