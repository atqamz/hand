package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"
)

type Hand struct {
	Seq      int64
	ReportID int64
	TaskID   int64
	Target   int64
	At       string
	To       int64
}

const handEnded = `SELECT 1 FROM event
		WHERE kind IN ('attempt.sent', 'order.failed') AND task_id = CAST(substr(r.next, 7) AS INTEGER)
		AND (detail LIKE 'a%: r' || r.id || ', %' OR detail LIKE 'a%: send r' || r.id || ': %')`

const wasHanded = `SELECT 1 FROM event
		WHERE task_id = r.task_id AND kind = 'attempt.reported' AND rule = 'handed' AND detail LIKE 'a%: r' || r.id || ' %'`

const pendingHandQuery = `SELECT CAST(substr(r.next, 7) AS INTEGER) FROM report r WHERE r.id = ?
	AND EXISTS (` + wasHanded + `)
	AND NOT EXISTS (` + handEnded + `)`

const undeliveredQuery = `SELECT count(*) FROM report r WHERE r.id = ?
	AND EXISTS (` + wasHanded + `)
	AND NOT EXISTS (SELECT 1 FROM event
		WHERE kind = 'attempt.sent' AND task_id = CAST(substr(r.next, 7) AS INTEGER) AND detail LIKE 'a%: r' || r.id || ', %')`

const pendingHandsQuery = `SELECT e.seq, r.id, r.task_id, CAST(substr(r.next, 7) AS INTEGER), r.created_at,
	COALESCE((SELECT CAST(substr(h.detail, instr(h.detail, ' to a') + 5) AS INTEGER) FROM event h
		WHERE h.kind = 'report.handed' AND h.task_id = r.task_id AND h.detail LIKE 'r' || r.id || ' to %'), 0)
	FROM event e JOIN report r ON r.id = CAST(substr(e.detail, instr(e.detail, ': r') + 3) AS INTEGER)
	WHERE e.seq > ? AND +e.kind = 'attempt.reported' AND e.rule = 'handed' AND NOT EXISTS (` + handEnded + `)
	ORDER BY e.seq`

func (s *Store) PendingHands(ctx context.Context, after int64) ([]Hand, error) {
	rows, err := s.db.QueryContext(ctx, pendingHandsQuery, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Hand
	for rows.Next() {
		var h Hand
		if err := rows.Scan(&h.Seq, &h.ReportID, &h.TaskID, &h.Target, &h.At, &h.To); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) StartHand(ctx context.Context, h Hand, to int64) (string, error) {
	why := ""
	err := s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, to)
		if err != nil {
			return err
		}
		ref, report := AttemptRef(to), ReportRef(h.ReportID)
		var started, messaged int
		if err := tx.QueryRow(`SELECT count(*) FROM event WHERE kind = 'report.handed' AND task_id = ? AND detail LIKE ?`, h.TaskID, report+" to %").Scan(&started); err != nil {
			return err
		}
		if started > 0 {
			return fmt.Errorf("%w: report %s is already handed", ErrConflict, report)
		}
		if err := tx.QueryRow(`SELECT count(*) FROM event WHERE kind IN ('attempt.sent', 'attempt.keys') AND task_id = ? AND detail LIKE ? AND detail NOT LIKE ? AND seq > ?`, a.TaskID, ref+": %", ref+": "+reminderSent+"%", h.Seq).Scan(&messaged); err != nil {
			return err
		}
		if messaged > 0 {
			why = ref + " got another message after the report"
			return nil
		}
		return emit(tx, s.stamp(), "report.handed", h.TaskID, report+" to "+ref)
	})
	return why, err
}

func (s *Store) EndHand(ctx context.Context, reportID, to int64, bytes int, why string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, to)
		if err != nil {
			return err
		}
		if why != "" {
			return emit(tx, s.stamp(), "order.failed", a.TaskID, AttemptRef(to)+": send "+ReportRef(reportID)+": "+why)
		}
		return emit(tx, s.stamp(), "attempt.sent", a.TaskID, AttemptRef(to)+": "+ReportRef(reportID)+", "+strconv.Itoa(bytes)+" bytes")
	})
}

func (s *Store) HandedTo(ctx context.Context, reportID int64) (string, error) {
	var to string
	err := s.db.QueryRowContext(ctx, `SELECT substr(d.detail, 1, instr(d.detail, ':') - 1) FROM report r
		JOIN event d ON d.kind = 'attempt.sent' AND d.task_id = CAST(substr(r.next, 7) AS INTEGER) AND d.detail LIKE 'a%: r' || r.id || ', %'
		WHERE r.id = ? AND r.next LIKE 'task:t%'`, reportID).Scan(&to)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return to, err
}

func (s *Store) HandNote(ctx context.Context, reportID int64) (string, error) {
	to, err := s.HandedTo(ctx, reportID)
	if err != nil || to != "" {
		if to != "" {
			to = ", sent to " + to
		}
		return to, err
	}
	var task int64
	err = s.db.QueryRowContext(ctx, pendingHandQuery, reportID).Scan(&task)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return ", to be sent to " + TaskRef(task), nil
}

func (s *Store) Undelivered(ctx context.Context, reportID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, undeliveredQuery, reportID).Scan(&n)
	return n > 0, err
}

func (s *Store) UnansweredMessage(ctx context.Context, attemptID int64) (time.Time, error) {
	ref := AttemptRef(attemptID)
	var at string
	err := s.db.QueryRowContext(ctx, `SELECT at FROM event h WHERE `+ofAttempt+` AND kind = 'attempt.sent' AND detail LIKE ? AND NOT EXISTS (
		SELECT 1 FROM event e WHERE e.task_id = h.task_id AND e.seq > h.seq AND e.detail LIKE ?
		AND e.kind IN ('attempt.quiet', 'attempt.idle', 'attempt.limited', 'attempt.blocked', 'attempt.sent', 'attempt.keys'))
		ORDER BY seq DESC LIMIT 1`, attemptID, ref+": %", ref+": %").Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339Nano, at)
}
