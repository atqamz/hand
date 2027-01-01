package state

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
)

const (
	RuleReminded = "reminded"
	LaunchKeys   = " at launch"
	remindedNote = "; Hand reminds it"
	noReminder   = "; Hand sends it no reminder: "
	reminderSent = "reminder, "
)

type Reminder struct {
	AttemptID int64
	Seq       int64
}

func mayRemind(tx *sql.Tx, a Attempt) (bool, error) {
	prefix := AttemptRef(a.ID) + ": %"
	var kind, detail string
	err := tx.QueryRow(`SELECT kind, detail FROM event WHERE task_id = ? AND kind IN ('attempt.sent', 'attempt.keys') AND detail LIKE ? ORDER BY seq DESC LIMIT 1`, a.TaskID, prefix).Scan(&kind, &detail)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if kind == "attempt.keys" && !strings.HasSuffix(detail, LaunchKeys) {
		return false, nil
	}
	var n int
	err = tx.QueryRow(`SELECT count(*) FROM event h WHERE h.task_id = ? AND h.kind = 'attempt.quiet' AND h.rule = ? AND h.detail LIKE ? AND NOT EXISTS (
		SELECT 1 FROM event e WHERE e.task_id = h.task_id AND e.seq > h.seq AND e.detail LIKE ?
		AND (e.kind = 'attempt.reported' OR e.kind = 'attempt.sent' AND e.detail NOT LIKE ?))`,
		a.TaskID, RuleReminded, prefix, prefix, prefix+reminderSent+"%").Scan(&n)
	return n == 0, err
}

func (s *Store) EndReminder(ctx context.Context, attemptID int64, bytes int, why string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, attemptID)
		if err != nil {
			return err
		}
		if why != "" {
			if err := emit(tx, s.stamp(), "order.failed", a.TaskID, AttemptRef(attemptID)+": send reminder: "+why); err != nil {
				return err
			}
			return s.tell(tx, RunnerItem{Name: "unsent", Attempt: attemptID, Detail: why})
		}
		detail := reminderSent + strconv.Itoa(bytes) + " bytes"
		if err := emit(tx, s.stamp(), "attempt.sent", a.TaskID, AttemptRef(attemptID)+": "+detail); err != nil {
			return err
		}
		return s.tell(tx, RunnerItem{Name: "sent", Attempt: attemptID, Detail: detail})
	})
}

func (s *Store) LostReminders(ctx context.Context, after int64) ([]Reminder, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT CAST(substr(h.detail, 2, instr(h.detail, ':') - 2) AS INTEGER), h.seq FROM event h
		WHERE h.seq > ? AND +h.kind = 'attempt.quiet' AND h.rule = ? AND NOT EXISTS (SELECT 1 FROM attempt a WHERE a.id = CAST(substr(h.detail, 2) AS INTEGER) AND a.runner_id != 0)
		AND NOT EXISTS (SELECT 1 FROM event d
			WHERE d.task_id = h.task_id AND d.seq > h.seq AND d.kind IN ('attempt.sent', 'order.failed')
			AND d.detail LIKE substr(h.detail, 1, instr(h.detail, ':')) || '% reminder%')
		ORDER BY h.seq`, after, RuleReminded)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reminder
	for rows.Next() {
		var r Reminder
		if err := rows.Scan(&r.AttemptID, &r.Seq); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ReminderFailed(ctx context.Context, attemptID, after int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE `+ofAttempt+` AND seq > ? AND kind = 'order.failed' AND detail LIKE ?`,
		attemptID, after, AttemptRef(attemptID)+": send reminder: %").Scan(&n)
	return n > 0, err
}
