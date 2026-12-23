package state

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

const FirstTurnNever = "the first turn never started"

func FirstTurnNote(see string) string {
	return FirstTurnNever + "; see `" + see + "`"
}

func FirstTurnBlock(detail string) bool {
	_, rest, _ := strings.Cut(detail, ": ")
	return strings.HasPrefix(rest, FirstTurnNever)
}

func (s *Store) FirstTurnStarted(ctx context.Context, attemptID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE `+ofAttempt+` AND kind IN ('attempt.turn_started', 'attempt.working', 'attempt.quiet', 'attempt.idle', 'attempt.limited', 'attempt.long', 'attempt.reported') AND detail LIKE ?`, attemptID, AttemptRef(attemptID)+": %").Scan(&n)
	return n > 0, err
}

func (s *Store) LastInput(ctx context.Context, attemptID int64) (time.Time, error) {
	var at string
	err := s.db.QueryRowContext(ctx, `SELECT at FROM event WHERE `+ofAttempt+` AND kind IN ('attempt.sent', 'attempt.keys') AND detail LIKE ? ORDER BY seq DESC LIMIT 1`, attemptID, AttemptRef(attemptID)+": %").Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339Nano, at)
}

func (s *Store) SupervisorNeverStarted(ctx context.Context, sup Supervisor) (bool, error) {
	e, ok, err := s.LatestEvent(ctx, "supervisor.blocked")
	if err != nil || !ok || !strings.HasPrefix(e.Detail, SupervisorRef(sup.ID)+": ") {
		return false, err
	}
	return FirstTurnBlock(e.Detail), nil
}
