package state

import (
	"context"
	"database/sql"
	"errors"
)

func (s *Store) PRReports(ctx context.Context, number string) ([]Report, error) {
	rows, err := s.db.QueryContext(ctx, reportSelect+` WHERE instr(body, ?) > 0 OR instr(lower(body), 'review') > 0 ORDER BY id DESC`, "/pull/"+number)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Report
	for rows.Next() {
		r, err := scanReport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) TasksOnBranch(ctx context.Context, branch string) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT task_id FROM attempt WHERE branch = ? AND branch != ''`, branch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) NewestPRDecision(ctx context.Context, url string) (Decision, bool, error) {
	d, err := scanDecision(s.db.QueryRowContext(ctx, decisionSelect+` WHERE lower(pr_url) = lower(?) ORDER BY id DESC LIMIT 1`, url))
	if errors.Is(err, sql.ErrNoRows) {
		return Decision{}, false, nil
	}
	return d, err == nil, err
}

func (s *Store) NotePRCheck(ctx context.Context, taskID int64, detail string) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return emit(tx, s.stamp(), "pr.checked", taskID, detail) })
}
