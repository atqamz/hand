package state

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"time"
)

const (
	MaxAlertText = 200
	AlertKeep    = 7 * 24 * time.Hour
	AlertWindow  = 24 * time.Hour
)

type Alert struct {
	Seq       int64
	At        time.Time
	Kind      string
	Ref       string
	TaskID    int64
	Text      string
	Link      string
	FetchedAt time.Time
	AckedAt   time.Time
}

func (a Alert) Delay() (time.Duration, bool) {
	if a.AckedAt.IsZero() {
		return 0, false
	}
	return a.AckedAt.Sub(a.At), true
}

func (s *Store) RecordAlert(ctx context.Context, kind, ref, text, link string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := insertAlert(tx, s.now().UTC(), sql.NullInt64{}, kind, ref, text, link)
		return err
	})
}

func (s *Store) AlertStuckWake(ctx context.Context, cursor int64, text, link string) (bool, error) {
	return s.alertSupervisor(ctx, -cursor-1, text, link)
}

func (s *Store) AlertSupervisorEnded(ctx context.Context, id int64, text, link string) (bool, error) {
	var seq int64
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM event WHERE kind IN ('supervisor.interrupted', 'supervisor.exited', 'supervisor.stopped') AND detail LIKE ?`, SupervisorRef(id)+": %").Scan(&seq); err != nil || seq == 0 {
		return false, err
	}
	return s.alertSupervisor(ctx, seq, text, link)
}

func (s *Store) alertSupervisor(ctx context.Context, key int64, text, link string) (bool, error) {
	var raised bool
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := insertAlert(tx, s.now().UTC(), sql.NullInt64{Int64: key, Valid: true}, "supervisor.blocked", "supervisor", text, link)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		raised = n > 0
		return err
	})
	return raised, err
}

func insertAlert(tx *sql.Tx, now time.Time, eventSeq sql.NullInt64, kind, ref, text, link string) (sql.Result, error) {
	if _, err := tx.Exec(`DELETE FROM alert WHERE at < ?`, now.Add(-AlertKeep).Format(time.RFC3339Nano)); err != nil {
		return nil, err
	}
	var task sql.NullInt64
	if len(ref) > 1 {
		var q string
		switch ref[0] {
		case 't':
			q = `SELECT id FROM task WHERE id = ?`
		case 'd':
			q = `SELECT task_id FROM decision WHERE id = ?`
		case 'a':
			q = `SELECT task_id FROM attempt WHERE id = ?`
		}
		if id, err := strconv.ParseInt(ref[1:], 10, 64); q != "" && err == nil {
			if err := tx.QueryRow(q, id).Scan(&task); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
	}
	return tx.Exec(`INSERT INTO alert(at, kind, ref, task_id, text, link, event_seq) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(event_seq) DO NOTHING`,
		now.Format(time.RFC3339Nano), kind, ref, task, cleanDeviceText(text, MaxAlertText), link, eventSeq)
}

func (s *Store) LatestAlertSeq(ctx context.Context) (int64, error) {
	var seq int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'alert'), 0)`).Scan(&seq)
	return seq, err
}

func (s *Store) AlertsAfter(ctx context.Context, after int64, limit int) ([]Alert, error) {
	return s.alerts(ctx, `WHERE seq > ? AND at >= ? ORDER BY seq LIMIT ?`, after, s.now().UTC().Add(-AlertWindow).Format(time.RFC3339Nano), limit)
}

func (s *Store) Alerts(ctx context.Context) ([]Alert, error) {
	return s.alerts(ctx, `WHERE at >= ? ORDER BY seq DESC`, s.now().UTC().Add(-AlertKeep).Format(time.RFC3339Nano))
}

func (s *Store) alerts(ctx context.Context, tail string, args ...any) ([]Alert, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, at, kind, ref, COALESCE(task_id, 0), text, link, fetched_at, acked_at FROM alert `+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Alert
	for rows.Next() {
		var a Alert
		var at, fetched, acked string
		if err := rows.Scan(&a.Seq, &at, &a.Kind, &a.Ref, &a.TaskID, &a.Text, &a.Link, &fetched, &acked); err != nil {
			return nil, err
		}
		a.At, _ = time.Parse(time.RFC3339Nano, at)
		a.FetchedAt, _ = time.Parse(time.RFC3339Nano, fetched)
		a.AckedAt, _ = time.Parse(time.RFC3339Nano, acked)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) FetchedAlerts(ctx context.Context, first, last int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE alert SET fetched_at = ? WHERE seq BETWEEN ? AND ? AND fetched_at = ''`, s.stamp(), first, last)
		return err
	})
}

func (s *Store) AckAlerts(ctx context.Context, upTo int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE alert SET acked_at = ? WHERE seq <= ? AND fetched_at != '' AND acked_at = ''`, s.stamp(), upTo)
		return err
	})
}

var AlertEventKinds = []string{"decision.asked", "attempt.exited", "attempt.interrupted", "attempt.failed", "supervisor.resume_held"}

var runnerAlertKinds = []string{"attempt.blocked", "attempt.limited", "attempt.quiet"}

const runnerAlerts = ` AND (kind NOT IN ('attempt.blocked', 'attempt.limited', 'attempt.quiet') OR rule != '` + RuleReminded + `' AND EXISTS (
	SELECT 1 FROM attempt a WHERE a.id = CAST(substr(event.detail, 2) AS INTEGER) AND a.runner_id != 0 AND a.status IN ('launching', 'running')
	AND NOT (event.kind = 'attempt.blocked' AND ` + workedSince + `)))`

func (s *Store) AlertEventsAfterCursor(ctx context.Context, limit int) ([]Event, error) {
	window := s.now().UTC().Add(-AlertWindow).Format(time.RFC3339Nano)
	err := s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE alert_cursor SET event_seq = max(event_seq, COALESCE((SELECT max(seq) FROM event WHERE at < ? AND rule != ?), 0))`, window, planExportRule)
		return err
	})
	if err != nil {
		return nil, err
	}
	var after int64
	if err := s.db.QueryRowContext(ctx, `SELECT event_seq FROM alert_cursor`).Scan(&after); err != nil {
		return nil, err
	}
	return s.eventsAfter(ctx, runnerAlerts, after, slices.Concat(AlertEventKinds, runnerAlertKinds), limit)
}

func (s *Store) RecordEventAlert(ctx context.Context, seq int64, kind, ref, text, link string) (bool, error) {
	var inserted bool
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := insertAlert(tx, s.now().UTC(), sql.NullInt64{Int64: seq, Valid: true}, kind, ref, text, link)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		inserted = n > 0
		if err != nil {
			return err
		}
		return advanceAlertCursor(tx, seq)
	})
	return inserted, err
}

func (s *Store) SkipAlertEvent(ctx context.Context, seq int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return advanceAlertCursor(tx, seq) })
}

func advanceAlertCursor(tx *sql.Tx, seq int64) error {
	_, err := tx.Exec(`UPDATE alert_cursor SET event_seq = max(event_seq, ?)`, seq)
	return err
}
