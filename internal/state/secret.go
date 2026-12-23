package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const (
	SecretAsk    = "ask"
	SecretAlways = "always"
	SecretNever  = "never"
)

var SecretPermissions = []string{SecretAsk, SecretAlways, SecretNever}

const (
	UseRefused   = "refused"
	UseRunning   = "running"
	UseFinished  = "finished"
	UseCancelled = "cancelled"
	UseUnknown   = "unknown"
)

func SecretUseRef(id int64) string { return "u" + strconv.FormatInt(id, 10) }

type Secret struct {
	Name       string
	Note       string
	Permission string
	Value      []byte
	LastUsed   string
}

type SecretRef struct {
	Env  string `json:"env"`
	Name string `json:"name"`
}

type SecretUse struct {
	ID        int64
	TaskID    int64
	AttemptID int64
	Who       string
	Secrets   []SecretRef
	Command   []string
	Purpose   string
	Answer    string
	State     string
	Reason    string
	ExitCode  *int
	Output    []byte
	AskedAt   string
	StartedAt string
	EndedAt   string
}

const secretColumns = `name, note, permission, value,
	COALESCE((SELECT u.started_at FROM secret_use u, json_each(u.secrets) j WHERE j.value ->> '$.name' = secret.name AND u.started_at != '' ORDER BY u.id DESC LIMIT 1), '')`

func scanSecret(row interface{ Scan(...any) error }) (Secret, error) {
	var s Secret
	err := row.Scan(&s.Name, &s.Note, &s.Permission, &s.Value, &s.LastUsed)
	return s, err
}

func (s *Store) Secrets(ctx context.Context) ([]Secret, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+secretColumns+` FROM secret ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Secret
	for rows.Next() {
		sec, err := scanSecret(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sec)
	}
	return out, rows.Err()
}

var errNoSecret = fmt.Errorf("%w: no secret of that name; `hand secret list` shows the names", ErrNotFound)

func (s *Store) RunnerCache(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM cache`).Scan(&n)
	return n > 0, err
}

func (s *Store) SetSecret(ctx context.Context, name string, sealed []byte, note *string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := s.stamp()
		kind := "secret.added"
		var had int
		if err := tx.QueryRow(`SELECT count(*) FROM secret WHERE name = ?`, name).Scan(&had); err != nil {
			return err
		}
		if had > 0 {
			kind = "secret.value"
		}
		if _, err := tx.Exec(`INSERT INTO secret(name, note, value, created_at, updated_at) VALUES (?, COALESCE(?, ''), ?, ?, ?)
			ON CONFLICT(name) DO UPDATE SET note = COALESCE(?, note), value = excluded.value, updated_at = excluded.updated_at`,
			name, note, sealed, now, now, note); err != nil {
			return err
		}
		return emit(tx, now, kind, 0, name)
	})
}

func (s *Store) AllowSecret(ctx context.Context, name, permission string) error {
	if !slices.Contains(SecretPermissions, permission) {
		return fmt.Errorf("%w: a secret is at %s", ErrInvalid, strings.Join(SecretPermissions, ", "))
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := s.stamp()
		res, err := tx.Exec(`UPDATE secret SET permission = ?, updated_at = ? WHERE name = ?`, permission, now, name)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return cmpErr(err, errNoSecret)
		}
		return emit(tx, now, "secret.permission", 0, name+" "+permission)
	})
}

func (s *Store) RemoveSecret(ctx context.Context, name string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM secret WHERE name = ?`, name)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return cmpErr(err, errNoSecret)
		}
		return emit(tx, s.stamp(), "secret.removed", 0, name)
	})
}

func cmpErr(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}

func (s *Store) RequestSecretUse(ctx context.Context, u SecretUse, open func(name string, sealed []byte) (string, error), hold func(id int64) error) (SecretUse, []string, error) {
	var values []string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		values = nil
		u.AskedAt = s.stamp()
		u.State = UseRefused
		if u.Reason == "" {
			closed, err := taskClosed(tx, u.TaskID)
			if err != nil {
				return err
			}
			if closed {
				u.State, u.Reason = UseCancelled, "task-closed"
			}
		}
		if u.Reason == "" {
			var err error
			if values, u.Reason, err = grantSecrets(tx, u.Secrets, open); err != nil {
				return err
			}
		}
		if u.Reason == "" {
			u.State, u.Answer, u.StartedAt = UseRunning, SecretAlways, u.AskedAt
		} else {
			u.EndedAt = u.AskedAt
		}
		secrets, err := json.Marshal(append([]SecretRef{}, u.Secrets...))
		if err != nil {
			return err
		}
		command, err := json.Marshal(append([]string{}, u.Command...))
		if err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO secret_use(task_id, attempt_id, who, secrets, command, purpose, answer, state, reason, asked_at, started_at, ended_at)
			VALUES (NULLIF(?, 0), NULLIF(?, 0), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			u.TaskID, u.AttemptID, u.Who, string(secrets), string(command), u.Purpose, u.Answer, u.State, u.Reason, u.AskedAt, u.StartedAt, u.EndedAt)
		if err != nil {
			return err
		}
		if u.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		kind, detail := "secret."+u.State, SecretUseRef(u.ID)
		if u.State == UseRunning {
			kind = "secret.started"
			if err := hold(u.ID); err != nil {
				return err
			}
		} else {
			detail += " " + u.Reason
		}
		for _, ref := range u.Secrets {
			detail += " " + ref.Name
		}
		return emit(tx, u.AskedAt, kind, u.TaskID, detail)
	})
	if err != nil {
		return SecretUse{}, nil, err
	}
	return u, values, nil
}

func grantSecrets(tx *sql.Tx, refs []SecretRef, open func(string, []byte) (string, error)) ([]string, string, error) {
	rank := []string{"unknown-name", "never", "no-value", "needs-answer"}
	worst := len(rank)
	values := make([]string, len(refs))
	for i, ref := range refs {
		var permission string
		var sealed []byte
		err := tx.QueryRow(`SELECT permission, value FROM secret WHERE name = ?`, ref.Name).Scan(&permission, &sealed)
		reason := ""
		switch {
		case errors.Is(err, sql.ErrNoRows):
			reason = "unknown-name"
		case err != nil:
			return nil, "", err
		case permission == SecretNever:
			reason = "never"
		default:
			value, err := open(ref.Name, sealed)
			switch {
			case sealed == nil || err != nil:
				reason = "no-value"
			case permission != SecretAlways:
				reason = "needs-answer"
			default:
				values[i] = value
			}
		}
		if reason != "" {
			worst = min(worst, slices.Index(rank, reason))
		}
	}
	if worst < len(rank) {
		return nil, rank[worst], nil
	}
	return values, "", nil
}

func taskClosed(tx *sql.Tx, id int64) (bool, error) {
	if id == 0 {
		return false, nil
	}
	var status string
	if err := tx.QueryRow(`SELECT status FROM task WHERE id = ?`, id).Scan(&status); err != nil {
		return false, err
	}
	return status == StatusDone || status == StatusAbandoned, nil
}

func (s *Store) FinishSecretUse(ctx context.Context, id int64, reason string, exit *int, sealed []byte) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var task int64
		if err := tx.QueryRow(`SELECT COALESCE(task_id, 0) FROM secret_use WHERE id = ? AND state = ?`, id, UseRunning).Scan(&task); err != nil {
			return err
		}
		closed, err := taskClosed(tx, task)
		if err != nil {
			return err
		}
		if closed || task == 0 {
			sealed = nil
		}
		now := s.stamp()
		if _, err := tx.Exec(`UPDATE secret_use SET state = ?, reason = ?, exit_code = ?, output = ?, ended_at = ? WHERE id = ?`, UseFinished, reason, exit, sealed, now, id); err != nil {
			return err
		}
		detail := SecretUseRef(id) + " " + reason
		if exit != nil {
			detail += " " + strconv.Itoa(*exit)
		}
		return emit(tx, now, "secret.finished", task, detail)
	})
}

func (s *Store) LoseSecretUses(ctx context.Context, held func(id int64) (bool, error)) error {
	var running int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM secret_use WHERE state = ?`, UseRunning).Scan(&running); err != nil || running == 0 {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, COALESCE(task_id, 0) FROM secret_use WHERE state = ? ORDER BY id`, UseRunning)
		if err != nil {
			return err
		}
		var ids, tasks []int64
		for rows.Next() {
			var id, task int64
			if err := rows.Scan(&id, &task); err != nil {
				rows.Close()
				return err
			}
			ids, tasks = append(ids, id), append(tasks, task)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		now := s.stamp()
		for i, id := range ids {
			if alive, err := held(id); err != nil || alive {
				if err != nil {
					return err
				}
				continue
			}
			if _, err := tx.Exec(`UPDATE secret_use SET state = ?, reason = 'lost', ended_at = ? WHERE id = ?`, UseUnknown, now, id); err != nil {
				return err
			}
			if err := emit(tx, now, "secret.lost", tasks[i], SecretUseRef(id)); err != nil {
				return err
			}
		}
		return nil
	})
}

const useColumns = `id, COALESCE(task_id, 0), COALESCE(attempt_id, 0), who, secrets, command, purpose, answer, state, reason, exit_code, output, asked_at, started_at, ended_at`

func scanUse(row interface{ Scan(...any) error }) (SecretUse, error) {
	var u SecretUse
	var secrets, command string
	var exit sql.NullInt64
	if err := row.Scan(&u.ID, &u.TaskID, &u.AttemptID, &u.Who, &secrets, &command, &u.Purpose, &u.Answer, &u.State, &u.Reason, &exit, &u.Output, &u.AskedAt, &u.StartedAt, &u.EndedAt); err != nil {
		return u, err
	}
	if exit.Valid {
		code := int(exit.Int64)
		u.ExitCode = &code
	}
	if err := json.Unmarshal([]byte(secrets), &u.Secrets); err != nil {
		return u, err
	}
	return u, json.Unmarshal([]byte(command), &u.Command)
}

func (s *Store) SecretUse(ctx context.Context, id int64) (SecretUse, error) {
	u, err := scanUse(s.db.QueryRowContext(ctx, `SELECT `+useColumns+` FROM secret_use WHERE id = ? AND kind = 'run'`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return u, fmt.Errorf("%w: no use %s", ErrNotFound, SecretUseRef(id))
	}
	return u, err
}

func (s *Store) SecretUses(ctx context.Context, name string) ([]SecretUse, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+useColumns+` FROM secret_use WHERE kind = 'run' AND (? = '' OR EXISTS (SELECT 1 FROM json_each(secret_use.secrets) j WHERE j.value ->> '$.name' = ?)) ORDER BY id`, name, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SecretUse
	for rows.Next() {
		u, err := scanUse(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func dropSecretOutputs(tx *sql.Tx, taskID int64, now string) error {
	if err := closeAll(tx, taskID, now, "secret.output_removed", SecretUseRef, `SELECT id FROM secret_use WHERE task_id = ? AND output IS NOT NULL`, taskID); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE secret_use SET output = NULL WHERE task_id = ?`, taskID)
	return err
}
