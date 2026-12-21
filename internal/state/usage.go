package state

import (
	"context"
	"database/sql"
	"fmt"
)

const (
	UsageAttempt    = "attempt"
	UsageSupervisor = "supervisor"
)

type Usage struct {
	Kind       string
	ID         int64
	TaskID     int64
	Model      string
	EndedAt    string
	Input      int64
	CacheWrite int64
	CacheRead  int64
	Output     int64
}

func (u Usage) Known() bool { return u.Input+u.CacheWrite+u.CacheRead+u.Output > 0 }

func (u Usage) Total() int64 { return u.Input + u.CacheWrite + u.CacheRead + u.Output }

func (u Usage) Ref() string {
	if u.Kind == UsageSupervisor {
		return SupervisorRef(u.ID)
	}
	return AttemptRef(u.ID)
}

func (s *Store) StoreUsage(ctx context.Context, u Usage) error {
	if u.Kind != UsageAttempt && u.Kind != UsageSupervisor {
		return fmt.Errorf("%w: usage kind %q", ErrInvalid, u.Kind)
	}
	if !u.Known() {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO usage(kind, id, task_id, model, ended_at, input, cache_write, cache_read, output) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(kind, id) DO UPDATE SET task_id = excluded.task_id, model = excluded.model, ended_at = excluded.ended_at, input = excluded.input, cache_write = excluded.cache_write, cache_read = excluded.cache_read, output = excluded.output`,
			u.Kind, u.ID, u.TaskID, u.Model, u.EndedAt, u.Input, u.CacheWrite, u.CacheRead, u.Output)
		return err
	})
}

func (s *Store) Usages(ctx context.Context) ([]Usage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, id, task_id, model, ended_at, input, cache_write, cache_read, output FROM usage ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Usage
	for rows.Next() {
		var u Usage
		if err := rows.Scan(&u.Kind, &u.ID, &u.TaskID, &u.Model, &u.EndedAt, &u.Input, &u.CacheWrite, &u.CacheRead, &u.Output); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) TaskUsage(ctx context.Context, taskID int64) (Usage, error) {
	var u Usage
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(input), 0), COALESCE(SUM(cache_write), 0), COALESCE(SUM(cache_read), 0), COALESCE(SUM(output), 0) FROM usage WHERE kind = ? AND task_id = ?`, UsageAttempt, taskID).
		Scan(&u.Input, &u.CacheWrite, &u.CacheRead, &u.Output)
	if err != nil {
		return Usage{}, err
	}
	return u, nil
}
