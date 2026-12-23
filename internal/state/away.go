package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const luvusAwayQuery = `SELECT kind FROM event WHERE kind IN ('luvus.away', 'luvus.back') ORDER BY seq DESC LIMIT 1`

func luvusToldAway(tx *sql.Tx) (bool, error) {
	var kind string
	err := tx.QueryRow(luvusAwayQuery).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return kind == "luvus.away", err
}

func (s *Store) AlertLuvusAway(ctx context.Context, text, link string) (bool, error) {
	var raised bool
	err := s.tx(ctx, func(tx *sql.Tx) error {
		told, err := luvusToldAway(tx)
		if err != nil || told {
			return err
		}
		if err := emit(tx, s.stamp(), "luvus.away", 0, text); err != nil {
			return err
		}
		raised = true
		_, err = insertAlert(tx, s.now().UTC(), sql.NullInt64{}, "supervisor.blocked", "supervisor", text, link)
		return err
	})
	return raised, err
}

func (s *Store) LuvusBack(ctx context.Context) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		told, err := luvusToldAway(tx)
		if err != nil || !told {
			return err
		}
		return emit(tx, s.stamp(), "luvus.back", 0, "")
	})
}

type OperatorReport struct {
	Seq     int64
	Attempt int64
	Report  Report
}

func (s *Store) ReportsForOperator(ctx context.Context, after int64) ([]OperatorReport, error) {
	since := s.now().UTC().Add(-AlertWindow).Format(time.RFC3339Nano)
	rows, err := s.db.QueryContext(ctx, `SELECT e.seq, r.attempt_id, r.id, r.status, r.body FROM report r
		JOIN event e ON e.task_id = r.task_id AND e.kind = 'attempt.reported' AND instr(e.detail || ' ', ': r' || r.id || ' ') > 0
		WHERE e.seq > ? AND e.at >= ? AND r.next = ? AND r.acked_at = ''
		AND NOT EXISTS (SELECT 1 FROM decision d WHERE d.task_id = r.task_id AND d.status = ?)
		AND NOT EXISTS (SELECT 1 FROM alert a WHERE a.event_seq = e.seq)
		ORDER BY e.seq`, after, since, NextOperator, DecisionOpen)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OperatorReport
	for rows.Next() {
		var o OperatorReport
		if err := rows.Scan(&o.Seq, &o.Attempt, &o.Report.ID, &o.Report.Status, &o.Report.Body); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) AlertReport(ctx context.Context, seq int64, ref, text, link string) (bool, error) {
	var inserted bool
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := insertAlert(tx, s.now().UTC(), sql.NullInt64{Int64: seq, Valid: true}, "attempt.blocked", ref, text, link)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		inserted = n > 0
		return err
	})
	return inserted, err
}
