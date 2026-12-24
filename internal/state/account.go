package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const DefaultAccount = "default"

type AccountDefault struct{ Project, Harness, Name string }

type AccountDefaults []AccountDefault

func (d AccountDefaults) Named(project, harness string) string {
	for _, c := range d {
		if c.Project == project && c.Harness == harness {
			return c.Name
		}
	}
	return ""
}

func AccountLabel(harness, account string) string {
	if account == "" || account == DefaultAccount {
		return harness
	}
	return harness + " (" + account + ")"
}

func limitAccount(account string) string {
	if account == DefaultAccount {
		return ""
	}
	return account
}

func (s *Store) AccountDefaults(ctx context.Context) (AccountDefaults, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project, harness, name FROM account_default ORDER BY project, harness`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out AccountDefaults
	for rows.Next() {
		var d AccountDefault
		if err := rows.Scan(&d.Project, &d.Harness, &d.Name); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) SetAccountDefault(ctx context.Context, project, harness, name string) (string, error) {
	if name != "" && !ValidProjectName(name) {
		return "", fmt.Errorf("%w: account %q must be %s", ErrInvalid, name, projectName)
	}
	var old string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		kind, detail := "fleet.account_set", ""
		if project != "" {
			kind, detail = "project.account_set", project+" "
			var one int
			if err := tx.QueryRow(`SELECT 1 FROM project WHERE name = ?`, project).Scan(&one); errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: project %s", ErrNotFound, project)
			} else if err != nil {
				return err
			}
		}
		if err := tx.QueryRow(`SELECT name FROM account_default WHERE project = ? AND harness = ?`, project, harness).Scan(&old); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if old == name {
			return nil
		}
		query, args := `INSERT INTO account_default(project, harness, name) VALUES (?, ?, ?) ON CONFLICT(project, harness) DO UPDATE SET name = excluded.name`, []any{project, harness, name}
		if name == "" {
			query, args = `DELETE FROM account_default WHERE project = ? AND harness = ?`, args[:2]
		}
		if _, err := tx.Exec(query, args...); err != nil {
			return err
		}
		return emit(tx, s.stamp(), kind, 0, detail+harness+" "+dash(old)+" "+dash(name))
	})
	return old, err
}
