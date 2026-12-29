package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const ofAttempt = `task_id IS (SELECT task_id FROM attempt WHERE id = ?)`

const (
	memoryNotedQuery   = `SELECT kind, substr(detail, ?) FROM event WHERE ` + ofAttempt + ` AND kind IN ('attempt.memory', 'attempt.switched') AND detail LIKE ? ORDER BY seq DESC LIMIT 1`
	checkNotedQuery    = `SELECT kind, at, substr(detail, ?) FROM event WHERE ` + ofAttempt + ` AND kind IN ('attempt.unchecked', 'attempt.unreadable', 'attempt.checked') AND detail LIKE ? ORDER BY seq DESC LIMIT 1`
	contextMarksQuery  = `SELECT kind, substr(detail, ?) FROM event WHERE ` + ofAttempt + ` AND kind IN ('attempt.context', 'attempt.context_unknown') AND detail LIKE ?`
	attemptBeforeQuery = `SELECT seq, at, kind, COALESCE(task_id, 0), detail, rule FROM event WHERE ` + ofAttempt + ` AND kind LIKE 'attempt.%' AND kind NOT IN ('attempt.context', 'attempt.context_unknown', 'attempt.turn_started', 'attempt.memory', 'attempt.capped', 'attempt.unchecked', 'attempt.unreadable', 'attempt.checked') AND (detail = ? OR detail LIKE ?) AND seq < ? ORDER BY seq DESC LIMIT 1`
	turnStartQuery     = `SELECT at, kind FROM event WHERE ` + ofAttempt + ` AND kind IN ('attempt.running', 'attempt.quiet', 'attempt.idle', 'attempt.blocked', 'attempt.limited', 'attempt.sent', 'attempt.keys', 'attempt.long') AND detail LIKE ? ORDER BY seq DESC`
	touchedCountQuery  = `SELECT count(DISTINCT task_id) FROM event NOT INDEXED WHERE seq > ?`
	touchedQuery       = `SELECT task_id FROM event NOT INDEXED WHERE seq > ? AND task_id IS NOT NULL GROUP BY task_id ORDER BY max(seq) DESC LIMIT ?`
	taskEventsQuery    = `SELECT seq, at, kind, task_id, detail FROM (
		SELECT seq, at, kind, COALESCE(task_id, 0) AS task_id, detail FROM event WHERE task_id = ? ORDER BY seq DESC LIMIT ?
	) ORDER BY seq`
	attemptEventsQuery = `SELECT seq, at, kind, task_id, detail FROM event WHERE task_id = ? AND detail LIKE ? ORDER BY seq`
)

type Event struct {
	Seq    int64
	At     string
	Kind   string
	TaskID int64
	Detail string
	Rule   string
}

func emit(tx *sql.Tx, at, kind string, taskID int64, detail string) error {
	return emitRule(tx, at, kind, taskID, detail, "")
}

func emitRule(tx *sql.Tx, at, kind string, taskID int64, detail, rule string) error {
	var task any
	if taskID != 0 {
		task = taskID
	}
	_, err := tx.Exec(`INSERT INTO event(at, kind, task_id, detail, rule) VALUES (?, ?, ?, ?, ?)`, at, kind, task, detail, rule)
	return err
}

func closeAll(tx *sql.Tx, taskID int64, now, kind string, ref func(int64) string, q string, args ...any) error {
	rows, err := tx.Query(q, args...)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	slices.Sort(ids)
	for _, id := range ids {
		if err := emit(tx, now, kind, taskID, ref(id)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) RecentEvents(ctx context.Context, limit int) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, at, kind, task_id, detail, rule FROM (
		SELECT seq, at, kind, COALESCE(task_id, 0) AS task_id, detail, rule FROM event WHERE kind != 'supervisor.replied' ORDER BY seq DESC LIMIT ?
	) ORDER BY seq`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Seq, &e.At, &e.Kind, &e.TaskID, &e.Detail, &e.Rule); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s *Store) RecentEventsOf(ctx context.Context, kinds []string, limit int) ([]Event, error) {
	if len(kinds) == 0 || limit < 1 {
		return nil, fmt.Errorf("%w: give kinds and a limit of at least 1", ErrInvalid)
	}
	args := make([]any, 0, len(kinds)+1)
	for _, k := range kinds {
		args = append(args, k)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT seq, at, kind, task_id, detail FROM (
		SELECT seq, at, kind, COALESCE(task_id, 0) AS task_id, detail FROM event WHERE kind IN (`+strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",")+`) ORDER BY seq DESC LIMIT ?
	) ORDER BY seq`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Seq, &e.At, &e.Kind, &e.TaskID, &e.Detail); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s *Store) CountEventsOf(ctx context.Context, kinds []string, since time.Time) (int, error) {
	if len(kinds) == 0 {
		return 0, fmt.Errorf("%w: give kinds", ErrInvalid)
	}
	args := make([]any, 0, len(kinds)+1)
	for _, k := range kinds {
		args = append(args, k)
	}
	args = append(args, since.UTC().Format("2006-01-02T15:04:05"))
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM event WHERE kind IN (`+strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",")+`) AND at >= ?`, args...).Scan(&n)
	return n, err
}

func (s *Store) NoteLuvus(ctx context.Context, kind, detail string) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return emit(tx, s.stamp(), "luvus."+kind, 0, detail) })
}

func (s *Store) NoteSkills(ctx context.Context, kind, detail string) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return emit(tx, s.stamp(), "skills."+kind, 0, detail) })
}

func (s *Store) NoteMCPService(ctx context.Context, kind, detail string) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return emit(tx, s.stamp(), "mcp."+kind, 0, detail) })
}

func (s *Store) InboxPruned(ctx context.Context, detail string) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return emit(tx, s.stamp(), "inbox.pruned", 0, detail) })
}

func (s *Store) GcRemoved(ctx context.Context, detail string) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return emit(tx, s.stamp(), "gc.removed", 0, detail) })
}

func (s *Store) SwitchFailed(ctx context.Context, version string) (bool, error) {
	var n int
	prefix := version + ": "
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM event WHERE kind = 'luvus.failed' AND substr(detail, 1, ?) = ?`, len(prefix), prefix).Scan(&n)
	return n > 0, err
}

func (s *Store) LatestEvent(ctx context.Context, kind string) (Event, bool, error) {
	var e Event
	err := s.db.QueryRowContext(ctx, `SELECT seq, at, kind, COALESCE(task_id, 0), detail, rule FROM event WHERE kind = ? ORDER BY seq DESC LIMIT 1`, kind).Scan(&e.Seq, &e.At, &e.Kind, &e.TaskID, &e.Detail, &e.Rule)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, nil
	}
	return e, err == nil, err
}

func (s *Store) LastAttemptEvent(ctx context.Context, attemptID int64) (string, error) {
	e, _, err := lastAttemptEvent(ctx, s.db, attemptID)
	return e.Kind, err
}

func (s *Store) AttemptEndEvent(ctx context.Context, attemptID int64) (Event, bool, error) {
	var e Event
	err := s.db.QueryRowContext(ctx, `SELECT seq, at, kind, COALESCE(task_id, 0), detail, rule FROM event WHERE kind IN ('attempt.failed', 'attempt.exited', 'attempt.interrupted') AND detail LIKE ? ORDER BY seq DESC LIMIT 1`, AttemptRef(attemptID)+": %").Scan(&e.Seq, &e.At, &e.Kind, &e.TaskID, &e.Detail, &e.Rule)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, nil
	}
	return e, err == nil, err
}

func (s *Store) ContextMarks(ctx context.Context, attemptID int64) (map[int64]bool, bool, error) {
	rows, err := s.db.QueryContext(ctx, contextMarksQuery, len(AttemptRef(attemptID))+3, attemptID, AttemptRef(attemptID)+": %")
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	marks, unknown := map[int64]bool{}, false
	for rows.Next() {
		var kind, detail string
		if err := rows.Scan(&kind, &detail); err != nil {
			return nil, false, err
		}
		if kind == "attempt.context_unknown" {
			unknown = true
		} else if mark, _, _ := strings.Cut(detail, ":"); mark != "" {
			if n, err := strconv.ParseInt(mark, 10, 64); err == nil {
				marks[n] = true
			}
		}
	}
	return marks, unknown, rows.Err()
}

func (s *Store) AttemptSignal(ctx context.Context, attemptID int64) (Event, bool, error) {
	return lastAttemptEvent(ctx, s.db, attemptID)
}

const Refused = "will not clear by itself: "

func Refusal(e Event) (string, bool) {
	_, rest, _ := strings.Cut(e.Detail, ": ")
	switch e.Kind {
	case "attempt.limited":
		return strings.CutPrefix(rest, Refused)
	case "attempt.quiet", "attempt.idle":
		if strings.HasPrefix(rest, "turn ended") {
			_, cause, ok := strings.Cut(rest, ": "+Refused)
			return cause, ok
		}
	}
	return "", false
}

func (s *Store) LastLimit(ctx context.Context, attemptID int64) (string, error) {
	prefix := AttemptRef(attemptID) + ": "
	var detail string
	err := s.db.QueryRowContext(ctx, `SELECT detail FROM event WHERE kind = 'attempt.limited' AND rule != '`+RuleShare+`' AND detail LIKE ? ORDER BY seq DESC LIMIT 1`, prefix+"%").Scan(&detail)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return strings.TrimPrefix(detail, prefix), err
}

func (s *Store) AttemptSignals(ctx context.Context) (map[int64]Event, error) {
	live, err := s.LiveAttempts(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]Event, len(live))
	for _, a := range live {
		e, ok, err := lastAttemptEvent(ctx, s.db, a.ID)
		if err != nil {
			return nil, err
		}
		if ok {
			out[a.ID] = e
		}
	}
	return out, nil
}

func (s *Store) LastKeys(ctx context.Context, ref string) (int64, error) {
	var seq int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM event WHERE kind IN ('attempt.keys', 'supervisor.keys') AND detail LIKE ?`, ref+": %").Scan(&seq)
	return seq, err
}

func lastAttemptEvent(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, attemptID int64) (Event, bool, error) {
	return attemptEventBefore(ctx, q, attemptID, 0)
}

func attemptEventBefore(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, attemptID, seq int64) (Event, bool, error) {
	if seq == 0 {
		seq = math.MaxInt64
	}
	ref := AttemptRef(attemptID)
	var e Event
	err := q.QueryRowContext(ctx, attemptBeforeQuery, attemptID, ref, ref+": %", seq).Scan(&e.Seq, &e.At, &e.Kind, &e.TaskID, &e.Detail, &e.Rule)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, nil
	}
	return e, err == nil, err
}

func (s *Store) TurnStart(ctx context.Context, attemptID int64) (time.Time, bool, error) {
	rows, err := s.db.QueryContext(ctx, turnStartQuery, attemptID, AttemptRef(attemptID)+": %")
	if err != nil {
		return time.Time{}, false, err
	}
	defer rows.Close()
	var start string
	var long bool
scan:
	for rows.Next() {
		var at, kind string
		if err := rows.Scan(&at, &kind); err != nil {
			return time.Time{}, false, err
		}
		switch kind {
		case "attempt.long":
			long = true
		case "attempt.sent", "attempt.keys":
			start = at
		case "attempt.running":
			if start == "" {
				start = at
			}
			break scan
		default:
			break scan
		}
	}
	if err := rows.Err(); err != nil || start == "" {
		return time.Time{}, long, err
	}
	t, err := time.Parse(time.RFC3339Nano, start)
	return t, long, err
}

func (s *Store) LastEventSeq(ctx context.Context) (int64, error) {
	var seq int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM event`).Scan(&seq)
	return seq, err
}

func (s *Store) TouchedAfter(ctx context.Context, after int64, limit int) ([]int64, int, error) {
	if limit < 1 {
		return nil, 0, fmt.Errorf("%w: limit must be at least 1", ErrInvalid)
	}
	var total int
	if err := s.db.QueryRowContext(ctx, touchedCountQuery, after).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, touchedQuery, after, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	return ids, total, rows.Err()
}

var WakeKinds = []string{"attempt.blocked", "attempt.quiet", "attempt.limited", "attempt.reported", "attempt.exited", "attempt.interrupted", "attempt.failed", "decision.answered", "supervisor.stalled", "timer.fired", "report.due", "limit.reset", "order.failed", "attempt.capped", "attempt.unreadable"}

func (s *Store) NewestEventsAfter(ctx context.Context, after int64, first []string, limit int) ([]Event, int, int, error) {
	if limit < 1 {
		return nil, 0, 0, fmt.Errorf("%w: limit must be at least 1", ErrInvalid)
	}
	quiet := noWakeRules()
	in := `(kind IN (` + strings.TrimSuffix(strings.Repeat("?,", len(first)), ",") + `) AND rule != '` + RuleReminded + `' AND NOT (kind = 'attempt.limited' AND rule = '` + RuleShare + `') AND (kind NOT IN ('attempt.reported', 'decision.answered') OR rule NOT IN (` + strings.TrimSuffix(strings.Repeat("?,", len(quiet)), ",") + `)))`
	args := []any{after}
	for _, k := range first {
		args = append(args, k)
	}
	for _, k := range quiet {
		args = append(args, k)
	}
	var total, firstTotal int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(`+in+`), 0) FROM event WHERE seq > ? AND kind != 'supervisor.replied'`, append(args[1:], after)...).Scan(&total, &firstTotal); err != nil {
		return nil, 0, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT seq, at, kind, COALESCE(task_id, 0), detail, rule FROM event WHERE seq > ? AND kind != 'supervisor.replied' ORDER BY +`+in+` DESC, seq DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Seq, &e.At, &e.Kind, &e.TaskID, &e.Detail, &e.Rule); err != nil {
			return nil, 0, 0, err
		}
		events = append(events, e)
	}
	return events, total, firstTotal, rows.Err()
}

func (s *Store) EventsAfter(ctx context.Context, after int64, kinds []string, limit int) ([]Event, error) {
	return s.eventsAfter(ctx, ``, after, kinds, limit)
}

const workedSince = `EXISTS (SELECT 1 FROM event w WHERE w.task_id = a.task_id AND w.seq > event.seq AND +w.kind = 'attempt.working' AND w.detail LIKE 'a' || a.id || ':%')`

const staleWake = ` AND NOT EXISTS (SELECT 1 FROM attempt a WHERE (event.kind LIKE 'attempt.%' OR event.kind = 'report.due') AND event.detail LIKE 'a%' AND a.id = CAST(substr(event.detail, 2) AS INTEGER) AND (
	(event.kind IN ('attempt.blocked', 'attempt.unreadable') OR event.kind = 'attempt.quiet' AND event.detail NOT LIKE 'a%: api error: %') AND a.status NOT IN ('launching', 'running')
	OR event.kind IN ('attempt.limited', 'attempt.quiet', 'report.due') AND (a.status = 'stopped' OR a.cleaned_at != '')
	OR event.kind IN ('attempt.exited', 'attempt.interrupted', 'attempt.failed') AND a.cleaned_at != ''
	OR event.kind = 'attempt.blocked' AND ` + workedSince + `))
	AND NOT (event.kind = 'attempt.reported' AND EXISTS (SELECT 1 FROM report r WHERE r.id = CAST(substr(event.detail, instr(event.detail, ': r') + 3) AS INTEGER) AND r.acked_by = 'supervisor'))
	AND NOT (event.kind = 'timer.fired' AND EXISTS (SELECT 1 FROM event d WHERE d.task_id = event.task_id AND d.seq > event.seq AND +d.kind IN ('task.done', 'task.abandoned')))
	AND NOT (event.kind = 'attempt.limited' AND event.rule = '` + RuleShare + `')
	AND NOT (event.kind = 'limit.reset' AND event.rule != '` + RuleShare + `' AND event.detail NOT LIKE '%; supervisor s%' AND NOT EXISTS (SELECT 1 FROM attempt a WHERE a.status IN ('launching', 'running') AND event.detail || ' ' GLOB '* a' || a.id || '[ ,;]*' AND NOT ` + workedSince + `))`

func (s *Store) WakeEventsAfter(ctx context.Context, after int64, kinds []string, limit int) ([]Event, error) {
	return s.eventsAfter(ctx, staleWake+staleCapped, after, kinds, limit)
}

func eventsAfterQuery(where string, after int64, kinds []string, limit int) (string, []any) {
	q, args := `SELECT seq, at, kind, COALESCE(task_id, 0), detail, rule FROM event WHERE seq > ?`+where, []any{after}
	if len(kinds) > 0 {
		q += ` AND +kind IN (` + strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",") + `)`
		for _, k := range kinds {
			args = append(args, k)
		}
	}
	return q + ` ORDER BY seq LIMIT ?`, append(args, limit)
}

func (s *Store) eventsAfter(ctx context.Context, where string, after int64, kinds []string, limit int) ([]Event, error) {
	if limit < 1 {
		return nil, fmt.Errorf("%w: limit must be at least 1", ErrInvalid)
	}
	q, args := eventsAfterQuery(where, after, kinds, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Seq, &e.At, &e.Kind, &e.TaskID, &e.Detail, &e.Rule); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s *Store) DeliveredEvents(ctx context.Context, taskIDs ...int64) ([]Event, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(taskIDs))
	for _, id := range taskIDs {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT seq, at, kind, task_id, detail FROM event WHERE kind = 'task.delivered' AND task_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(taskIDs)), ",")+`) ORDER BY seq`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Seq, &e.At, &e.Kind, &e.TaskID, &e.Detail); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s *Store) TaskEvents(ctx context.Context, taskID int64, limit int) ([]Event, error) {
	if limit < 1 {
		return nil, fmt.Errorf("%w: limit must be at least 1", ErrInvalid)
	}
	rows, err := s.db.QueryContext(ctx, taskEventsQuery, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Seq, &e.At, &e.Kind, &e.TaskID, &e.Detail); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s *Store) AttemptEvents(ctx context.Context, taskID, attemptID int64, limit int) ([]Event, bool, error) {
	if limit < 1 {
		return nil, false, fmt.Errorf("%w: limit must be at least 1", ErrInvalid)
	}
	ref := AttemptRef(attemptID)
	names := regexp.MustCompile(`\b` + ref + `\b`)
	rows, err := s.db.QueryContext(ctx, attemptEventsQuery, taskID, "%"+ref+"%")
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Seq, &e.At, &e.Kind, &e.TaskID, &e.Detail); err != nil {
			return nil, false, err
		}
		if names.MatchString(e.Detail) {
			events = append(events, e)
		}
	}
	more := len(events) > limit
	if more {
		events = events[len(events)-limit:]
	}
	return events, more, rows.Err()
}

const NoteLost = "opencode did not take the resume note"

func (s *Store) SupervisorHold(ctx context.Context, sup Supervisor) (string, bool, error) {
	e, ok, err := s.LatestEvent(ctx, "supervisor.blocked")
	prefix := SupervisorRef(sup.ID) + ": "
	if err != nil || !ok || !strings.HasPrefix(e.Detail, prefix+NoteLost) {
		return "", false, err
	}
	return strings.TrimPrefix(e.Detail, prefix), true, nil
}
