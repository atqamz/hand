package state

import (
	"context"
	"database/sql"
)

const (
	CappedMemory = "reached its memory limit"
	CappedTasks  = "reached its limit"
)

const (
	cappedQuery = `SELECT count(*) FROM event WHERE ` + ofAttempt + ` AND kind = 'attempt.capped' AND detail LIKE ?`
	staleCapped = ` AND NOT (event.kind = 'attempt.capped' AND EXISTS (SELECT 1 FROM attempt a WHERE a.id = CAST(substr(event.detail, 2) AS INTEGER) AND (a.status = 'stopped' OR a.cleaned_at != '')))`
)

func (s *Store) NoteAttemptCapped(ctx context.Context, id int64, pid int, limit, rest string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, id)
		if err != nil || !a.Live() || a.PID != pid {
			return err
		}
		said := AttemptRef(id) + ": " + limit
		var noted int
		if err := tx.QueryRow(cappedQuery, id, said+" %").Scan(&noted); err != nil || noted > 0 {
			return err
		}
		return emit(tx, s.stamp(), "attempt.capped", a.TaskID, said+rest)
	})
}
