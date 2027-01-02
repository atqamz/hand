package state

import (
	"cmp"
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
	rows, err := s.db.QueryContext(ctx, s.readCompat(`SELECT project, harness, name FROM account_default WHERE project NOT IN (SELECT name FROM project WHERE retired_at != '') ORDER BY project, harness`))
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
		var err error
		if old, err = accountName(tx, `SELECT name FROM account_default WHERE project = ? AND harness = ?`, project, harness); err != nil {
			return err
		}
		if old == name {
			return nil
		}
		if project == "" {
			spare, err := accountName(tx, `SELECT name FROM account_spare WHERE harness = ?`, harness)
			if err != nil {
				return err
			}
			if spare != "" && spare == cmp.Or(name, DefaultAccount) {
				return fmt.Errorf("%w: %s is the spare account of this fleet; turn the spare off first with `hand account spare %s --clear`", ErrInvalid, shareLabel(harness, spare), harness)
			}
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

func accountName(tx shareReader, query string, args ...any) (name string, err error) {
	if err := tx.QueryRow(query, args...).Scan(&name); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	return name, nil
}

func (s *Store) AccountSpare(ctx context.Context, harness string) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, `SELECT name FROM account_spare WHERE harness = ?`, harness).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

func (s *Store) LeftSpare(_ context.Context, a Attempt) (why, own string, err error) {
	return leftSpare(s.db, a)
}

func leftSpare(tx shareReader, a Attempt) (why, own string, err error) {
	if !a.Spare {
		return "", "", nil
	}
	spare, err := accountName(tx, `SELECT name FROM account_spare WHERE harness = ?`, a.Harness)
	if err != nil || spare == a.Account {
		return "", "", err
	}
	own, err = accountName(tx, `SELECT d.name FROM account_default d WHERE d.harness = ? AND d.project IN ('', (SELECT project FROM task WHERE id = ?)) ORDER BY d.project DESC LIMIT 1`, a.Harness, a.TaskID)
	if err != nil {
		return "", "", err
	}
	if own = cmp.Or(own, DefaultAccount); own == a.Account {
		return "", "", nil
	}
	now := "the spare is off now"
	if spare != "" {
		now = "the spare is " + shareLabel(a.Harness, spare) + " now"
	}
	return AttemptRef(a.ID) + " is on " + shareLabel(a.Harness, a.Account) + ", which was the spare account of this fleet; " + now, own, nil
}

func (s *Store) SetAccountSpare(ctx context.Context, harness, name string) (old string, err error) {
	return s.changeSpare(ctx, harness, name, "")
}

func (s *Store) DropAccountSpare(ctx context.Context, harness, name string) error {
	_, err := s.changeSpare(ctx, harness, "", name)
	return err
}

func (s *Store) changeSpare(ctx context.Context, harness, name, only string) (old string, err error) {
	if name != "" && name != DefaultAccount && !ValidProjectName(name) {
		return "", fmt.Errorf("%w: account %q must be %s", ErrInvalid, name, projectName)
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		own, err := accountName(tx, `SELECT name FROM account_default WHERE project = '' AND harness = ?`, harness)
		if err != nil {
			return err
		}
		if name != "" && name == cmp.Or(own, DefaultAccount) {
			return fmt.Errorf("%w: %s is the fleet's own account, so it cannot be its spare", ErrInvalid, shareLabel(harness, name))
		}
		if old, err = accountName(tx, `SELECT name FROM account_spare WHERE harness = ?`, harness); err != nil || old == name || only != "" && old != only {
			return err
		}
		query, args := `INSERT INTO account_spare(harness, name) VALUES (?, ?) ON CONFLICT(harness) DO UPDATE SET name = excluded.name`, []any{harness, name}
		if name == "" {
			query, args = `DELETE FROM account_spare WHERE harness = ?`, args[:1]
		}
		if _, err := tx.Exec(query, args...); err != nil {
			return err
		}
		if old != "" {
			if err := dropSpareTasks(ctx, tx, harness, limitAccount(old)); err != nil {
				return err
			}
		}
		return emit(tx, s.stamp(), "fleet.spare_set", 0, harness+" "+dash(old)+" "+dash(name))
	})
	return old, err
}
