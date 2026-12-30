package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Hand struct {
	Seq        int64
	ReportID   int64
	DecisionID int64
	TaskID     int64
	Target     int64
	Attempt    int64
	At         string
	To         int64
}

func (h Hand) Ref() string {
	if h.DecisionID != 0 {
		return DecisionRef(h.DecisionID)
	}
	return ReportRef(h.ReportID)
}

const handEnded = `SELECT 1 FROM event
		WHERE kind IN ('attempt.sent', 'order.failed') AND task_id = CAST(substr(r.next, 7) AS INTEGER)
		AND (detail LIKE 'a%: r' || r.id || ', %' OR detail LIKE 'a%: send r' || r.id || ': %')`

const wasHanded = `SELECT 1 FROM event
		WHERE task_id = r.task_id AND kind = 'attempt.reported' AND rule = 'handed' AND detail LIKE 'a%: r' || r.id || ' %'`

const answerEnded = `SELECT 1 FROM event
		WHERE kind IN ('attempt.sent', 'order.failed') AND task_id = e.task_id
		AND (detail LIKE 'a%: ' || e.detail || ', %' OR detail LIKE 'a%: send ' || e.detail || ': %')`

const pendingHandQuery = `SELECT CAST(substr(r.next, 7) AS INTEGER) FROM report r WHERE r.id = ?
	AND EXISTS (` + wasHanded + `)
	AND NOT EXISTS (` + handEnded + `)`

const undeliveredQuery = `SELECT count(*) FROM report r WHERE r.id = ?
	AND EXISTS (` + wasHanded + `)
	AND NOT EXISTS (SELECT 1 FROM event
		WHERE kind = 'attempt.sent' AND task_id = CAST(substr(r.next, 7) AS INTEGER) AND detail LIKE 'a%: r' || r.id || ', %')`

const pendingHandsQuery = `SELECT e.seq, r.id, 0, r.task_id, CAST(substr(r.next, 7) AS INTEGER), 0, r.created_at,
	COALESCE((SELECT CAST(substr(h.detail, instr(h.detail, ' to a') + 5) AS INTEGER) FROM event h
		WHERE h.kind = 'report.handed' AND h.task_id = r.task_id AND h.detail LIKE 'r' || r.id || ' to %'), 0)
	FROM event e JOIN report r ON r.id = CAST(substr(e.detail, instr(e.detail, ': r') + 3) AS INTEGER)
	WHERE e.seq > ? AND +e.kind = 'attempt.reported' AND e.rule = 'handed' AND NOT EXISTS (` + handEnded + `)
	UNION ALL
	SELECT e.seq, 0, CAST(substr(e.detail, 2) AS INTEGER), e.task_id, e.task_id,
	COALESCE((SELECT CAST(substr(t.detail, instr(t.detail, ' to a') + 5) AS INTEGER) FROM event t
		WHERE t.task_id = e.task_id AND t.kind = 'decision.routed' AND t.detail LIKE e.detail || ' to a%'), 0), e.at,
	COALESCE((SELECT CAST(substr(h.detail, instr(h.detail, ' to a') + 5) AS INTEGER) FROM event h
		WHERE h.task_id = e.task_id AND h.kind = 'decision.handed' AND h.detail LIKE e.detail || ' to a%'), 0)
	FROM event e WHERE e.seq > ? AND +e.kind = 'decision.answered' AND e.rule = 'handed' AND NOT EXISTS (` + answerEnded + `)
	ORDER BY 1`

func (s *Store) PendingHands(ctx context.Context, after int64) ([]Hand, error) {
	rows, err := s.db.QueryContext(ctx, pendingHandsQuery, after, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Hand
	for rows.Next() {
		var h Hand
		if err := rows.Scan(&h.Seq, &h.ReportID, &h.DecisionID, &h.TaskID, &h.Target, &h.Attempt, &h.At, &h.To); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) HandTarget(ctx context.Context, task, want int64) (Attempt, string, error) {
	var a Attempt
	if want != 0 {
		named, err := s.Attempt(ctx, want)
		if err != nil || !named.Live() {
			return named, AttemptRef(want) + " is " + named.Status, err
		}
		a = named
	} else {
		live, err := s.LiveAttempts(ctx)
		if err != nil {
			return Attempt{}, "", err
		}
		var on []Attempt
		for _, l := range live {
			if l.TaskID == task {
				on = append(on, l)
			}
		}
		if len(on) != 1 {
			last, found, err := s.LatestAttempt(ctx, task)
			why := fmt.Sprintf("%s has %d live attempts, not one", TaskRef(task), len(on))
			if len(on) == 0 && found {
				why = AttemptRef(last.ID) + " is " + last.Status
			}
			return last, why, err
		}
		a = on[0]
	}
	e, _, err := s.AttemptSignal(ctx, a.ID)
	if err != nil {
		return a, "", err
	}
	ref := AttemptRef(a.ID)
	_, refused := Refusal(e)
	switch {
	case a.RunnerID != 0:
		return a, ref + " runs on another machine", nil
	case a.Reader:
		return a, ref + " is a reader and takes no input", nil
	case a.Status != AttemptRunning:
		return a, ref + " is " + a.Status, nil
	case refused || e.Kind == "attempt.limited" && e.Rule != RuleShare:
		return a, ref + " is stopped by a limit or an API error", nil
	case e.Kind == "attempt.blocked":
		return a, ref + " is blocked at a question", nil
	}
	why, _, err := s.LeftSpare(ctx, a)
	return a, why, err
}

func (s *Store) StartHand(ctx context.Context, h Hand, to int64) (string, error) {
	why := ""
	err := s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, to)
		if err != nil {
			return err
		}
		ref, what := AttemptRef(to), h.Ref()
		started, subject, own := "report.handed", "report", reminderSent+"*"
		if h.DecisionID != 0 {
			started, subject, own = "decision.handed", "answer", "r*"
		}
		var begun, messaged int
		if err := tx.QueryRow(`SELECT count(*) FROM event WHERE kind = ? AND task_id = ? AND detail LIKE ?`, started, h.TaskID, what+" to %").Scan(&begun); err != nil {
			return err
		}
		if begun > 0 {
			return fmt.Errorf("%w: %s %s is already handed", ErrConflict, subject, what)
		}
		if err := tx.QueryRow(`SELECT count(*) FROM event WHERE kind IN ('attempt.sent', 'attempt.keys') AND task_id = ? AND detail LIKE ? AND NOT (kind = 'attempt.sent' AND (detail GLOB ? OR detail GLOB ?)) AND seq > ?`,
			a.TaskID, ref+": %", ref+": "+own, ref+": d[0-9]*", h.Seq).Scan(&messaged); err != nil {
			return err
		}
		if messaged > 0 {
			why = ref + " got another message after the " + subject
			return nil
		}
		return emit(tx, s.stamp(), started, h.TaskID, what+" to "+ref)
	})
	return why, err
}

func (s *Store) EndHand(ctx context.Context, what string, to int64, bytes int, why string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, to)
		if err != nil {
			return err
		}
		if why != "" {
			return emit(tx, s.stamp(), "order.failed", a.TaskID, AttemptRef(to)+": send "+what+": "+why)
		}
		return emit(tx, s.stamp(), "attempt.sent", a.TaskID, AttemptRef(to)+": "+what+", "+strconv.Itoa(bytes)+" bytes")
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

func (s *Store) AnswerNote(ctx context.Context, decisionID int64) (string, error) {
	var to string
	var sent, failed bool
	err := s.db.QueryRowContext(ctx, `SELECT substr(t.detail, instr(t.detail, ' to ') + 4),
		EXISTS (SELECT 1 FROM event d WHERE d.task_id = e.task_id AND d.kind = 'attempt.sent' AND d.detail LIKE 'a%: ' || e.detail || ', %'),
		EXISTS (SELECT 1 FROM event d WHERE d.task_id = e.task_id AND d.kind = 'order.failed' AND d.detail LIKE 'a%: send ' || e.detail || ': %')
		FROM decision c JOIN event e ON e.task_id = c.task_id AND e.kind = 'decision.answered' AND e.rule = 'handed' AND e.detail = ?
		JOIN event t ON t.task_id = e.task_id AND t.kind = 'decision.routed' AND t.detail LIKE e.detail || ' to a%'
		WHERE c.id = ?`, DecisionRef(decisionID), decisionID).Scan(&to, &sent, &failed)
	switch {
	case errors.Is(err, sql.ErrNoRows) || err == nil && !sent && failed:
		return "", nil
	case err != nil:
		return "", err
	case sent:
		return ", sent to " + to, nil
	}
	return ", to be sent to " + to, nil
}

func (s *Store) AnswerNotes(ctx context.Context, taskID int64) (string, error) {
	ids, err := s.idList(ctx, `SELECT CAST(substr(e.detail, 2) AS INTEGER) FROM event e WHERE e.task_id = ? AND e.kind = 'decision.answered' AND e.rule = 'handed'
		AND NOT EXISTS (SELECT 1 FROM event d JOIN event r ON r.task_id = d.task_id AND r.seq > d.seq AND r.kind = 'attempt.reported'
			WHERE d.task_id = e.task_id AND d.kind = 'attempt.sent' AND d.detail LIKE 'a%: ' || e.detail || ', %')
		ORDER BY e.seq`, taskID)
	if err != nil {
		return "", err
	}
	out := ""
	for _, id := range ids {
		note, err := s.AnswerNote(ctx, id)
		if err != nil {
			return "", err
		}
		if note != "" {
			out += ", " + DecisionRef(id) + strings.TrimPrefix(note, ",")
		}
	}
	return out, nil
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
