package state

import (
	"context"
	"strings"
	"unicode"

	"github.com/atqamz/hand/internal/redact"
)

const (
	FirstTurnNever = "the first turn never started"
	firstTurnLines = 20
)

func FirstTurnDetail(screen string) string {
	var kept []string
	for line := range strings.SplitSeq(redact.Text(screen), "\n") {
		if strings.ContainsFunc(line, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			kept = append(kept, strings.TrimRight(line, " \r"))
		}
	}
	tail := screenTail(strings.Join(kept[max(0, len(kept)-firstTurnLines):], "\n"))
	if tail == "" {
		return FirstTurnNever
	}
	return FirstTurnNever + "; last screen:\n" + tail
}

func FirstTurnScreen(detail string) (string, bool) {
	_, rest, _ := strings.Cut(detail, ": ")
	if !strings.HasPrefix(rest, FirstTurnNever) {
		return "", false
	}
	_, screen, _ := strings.Cut(rest, "\n")
	return screen, true
}

func (s *Store) FirstTurnStarted(ctx context.Context, attemptID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM event WHERE `+ofAttempt+` AND kind IN ('attempt.turn_started', 'attempt.working', 'attempt.quiet', 'attempt.idle', 'attempt.limited', 'attempt.long', 'attempt.reported') AND detail LIKE ?`, attemptID, AttemptRef(attemptID)+": %").Scan(&n)
	return n > 0, err
}

func (s *Store) SupervisorNeverStarted(ctx context.Context, sup Supervisor) (string, bool, error) {
	e, ok, err := s.LatestEvent(ctx, "supervisor.blocked")
	if err != nil || !ok || !strings.HasPrefix(e.Detail, SupervisorRef(sup.ID)+": ") {
		return "", false, err
	}
	screen, ok := FirstTurnScreen(e.Detail)
	return screen, ok, nil
}
