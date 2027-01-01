package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	ReportProgress = "progress"
	ReportDone     = "done"
	ReportStuck    = "stuck"
)

const MaxReportBytes = 65536

var reportStatuses = []string{ReportProgress, ReportDone, ReportStuck}

type Report struct {
	ID        int64
	AttemptID int64
	TaskID    int64
	Status    string
	Body      string
	CreatedAt string
	AckedAt   string
	AckedBy   string
	Next      string
	UntilAt   string
	Reader    bool
}

func (r Report) Summary() string {
	for _, l := range strings.Split(r.Body, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}

type ReportFilter struct {
	AttemptID int64
	TaskID    int64
	Unacked   bool
	Oldest    bool
}

const fromReader = `COALESCE((SELECT reader FROM attempt WHERE id = attempt_id), 0) != 0`

const reportSelect = `SELECT id, COALESCE(attempt_id, 0), task_id, status, body, created_at, acked_at, acked_by, next, until_at, ` + fromReader + ` FROM report`

func scanReport(row scanner) (Report, error) {
	var r Report
	err := row.Scan(&r.ID, &r.AttemptID, &r.TaskID, &r.Status, &r.Body, &r.CreatedAt, &r.AckedAt, &r.AckedBy, &r.Next, &r.UntilAt, &r.Reader)
	return r, err
}

func (f ReportFilter) where() (string, []any) {
	var conds []string
	var args []any
	if f.AttemptID != 0 {
		conds, args = append(conds, "attempt_id = ?"), append(args, f.AttemptID)
	}
	if f.TaskID != 0 {
		conds, args = append(conds, "task_id = ?"), append(args, f.TaskID)
	}
	if f.Unacked {
		conds = append(conds, "acked_at = ''")
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func checkReport(status, body string) error {
	if !slices.Contains(reportStatuses, status) {
		return fmt.Errorf("%w: report status %q must be progress, done or stuck", ErrInvalid, status)
	}
	if strings.TrimSpace(body) == "" || len(body) > MaxReportBytes {
		return fmt.Errorf("%w: report body must be 1-%d bytes", ErrInvalid, MaxReportBytes)
	}
	return nil
}

func (s *Store) AddTaskReport(ctx context.Context, taskID int64, status, body string) (Report, error) {
	if err := checkReport(status, body); err != nil {
		return Report{}, err
	}
	r := Report{TaskID: taskID, Status: status, Body: body, CreatedAt: s.stamp()}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := requireOpenTask(tx, taskID); err != nil {
			return err
		}
		var n int64
		err := tx.QueryRow(`SELECT COALESCE((SELECT min(id) FROM attempt WHERE task_id = t.id), 0) FROM task t WHERE t.id = ?`, taskID).Scan(&n)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: task %s", ErrNotFound, TaskRef(taskID))
		}
		if err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("%w: task %s has attempt %s; a report on it comes from its attempt", ErrConflict, TaskRef(taskID), AttemptRef(n))
		}
		res, err := tx.Exec(`INSERT INTO report(task_id, status, body, created_at) VALUES (?, ?, ?, ?)`, r.TaskID, r.Status, r.Body, r.CreatedAt)
		if err != nil {
			return err
		}
		if r.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		return emit(tx, r.CreatedAt, "task.reported", r.TaskID, ReportRef(r.ID)+" "+status)
	})
	return r, err
}

func (s *Store) AddReport(ctx context.Context, attemptID int64, status, body string) (Report, error) {
	return s.AddReportNext(ctx, attemptID, status, body, "", time.Time{})
}

func (s *Store) AddReportNext(ctx context.Context, attemptID int64, status, body, next string, until time.Time, files ...ReportFile) (Report, error) {
	var r Report
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		r, err = s.addReportTx(tx, attemptID, status, body, next, until, false, "")
		r, err = s.addReportFiles(tx, r, err, files)
		return err
	})
	return r, err
}

func (s *Store) AddReportHanded(ctx context.Context, attemptID int64, status, body, next string, files ...ReportFile) (Report, error) {
	var r Report
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		r, err = s.addReportTx(tx, attemptID, status, body, next, time.Time{}, true, "")
		r, err = s.addReportFiles(tx, r, err, files)
		return err
	})
	return r, err
}

func (s *Store) AddReportNoted(ctx context.Context, attemptID int64, status, body, next, note string, files ...ReportFile) (Report, error) {
	var r Report
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		r, err = s.addReportTx(tx, attemptID, status, body, next, time.Time{}, false, ", "+note)
		r, err = s.addReportFiles(tx, r, err, files)
		return err
	})
	return r, err
}

func (s *Store) addReportTx(tx *sql.Tx, attemptID int64, status, body, next string, until time.Time, handed bool, note string) (Report, error) {
	if err := checkReport(status, body); err != nil {
		return Report{}, err
	}
	if next != "" {
		var err error
		if next, err = ParseNext(next); err != nil {
			return Report{}, err
		}
	}
	who, other := nextWho(next)
	if !until.IsZero() && who != NextOutside {
		return Report{}, fmt.Errorf("%w: --until needs --next outside", ErrInvalid)
	}
	r := Report{AttemptID: attemptID, Status: status, Body: body, CreatedAt: s.stamp(), Next: next}
	if !until.IsZero() {
		r.UntilAt = until.UTC().Format(time.RFC3339)
	}
	a, err := getAttempt(tx, attemptID)
	if err != nil {
		return Report{}, err
	}
	if a.Status != AttemptRunning {
		return Report{}, fmt.Errorf("%w: attempt %s is %s; only a running attempt can report", ErrConflict, AttemptRef(attemptID), a.Status)
	}
	r.TaskID = a.TaskID
	if other != 0 {
		if other == a.TaskID {
			return Report{}, fmt.Errorf("%w: --next task:%s names this attempt's own task", ErrInvalid, TaskRef(other))
		}
		var one int
		if err := tx.QueryRow(`SELECT 1 FROM task WHERE id = ?`, other).Scan(&one); errors.Is(err, sql.ErrNoRows) {
			return Report{}, fmt.Errorf("%w: task %s", ErrNotFound, TaskRef(other))
		} else if err != nil {
			return Report{}, err
		}
	}
	res, err := tx.Exec(`INSERT INTO report(attempt_id, task_id, status, body, created_at, next, until_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		r.AttemptID, r.TaskID, r.Status, r.Body, r.CreatedAt, r.Next, r.UntilAt)
	if err != nil {
		return Report{}, err
	}
	if r.ID, err = res.LastInsertId(); err != nil {
		return Report{}, err
	}
	if !until.IsZero() && status == ReportProgress {
		booked, err := s.bookUntil(tx, r, until)
		if err != nil {
			return Report{}, err
		}
		if !booked {
			r.UntilAt = ""
			if _, err := tx.Exec(`UPDATE report SET until_at = '' WHERE id = ?`, r.ID); err != nil {
				return Report{}, err
			}
		}
	}
	rule := ""
	if next != "" || status != ReportProgress {
		f, err := reportFacts(tx, a.TaskID, status, next, r.UntilAt, true)
		if err != nil {
			return Report{}, err
		}
		f.Handed = handed
		rule, _ = Decide(f)
	}
	if err := emitRule(tx, r.CreatedAt, "attempt.reported", r.TaskID, AttemptRef(attemptID)+": "+ReportRef(r.ID)+" "+status+note, rule); err != nil {
		return Report{}, err
	}
	return r, nil
}

func (s *Store) bookUntil(tx *sql.Tx, r Report, until time.Time) (bool, error) {
	note := ReportRef(r.ID) + " waits"
	if sum := strings.Join(strings.Fields(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, r.Summary())), " "); sum != "" {
		note += ": " + sum
	}
	if rs := []rune(note); len(rs) > 150 {
		note = string(rs[:150])
	}
	t, err := newTimer(TimerSpec{At: until, TaskID: r.TaskID, Note: note, Waits: true}, s.now())
	if err != nil {
		return false, err
	}
	if err := cancelWaits(tx, r.TaskID, r.CreatedAt); err != nil {
		return false, err
	}
	if err := s.armTimer(tx, &t); err != nil {
		if errors.Is(err, ErrConflict) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (s *Store) AckReport(ctx context.Context, id int64, by string) (Report, error) {
	if strings.TrimSpace(by) == "" || strings.ContainsAny(by, "\r\n") {
		return Report{}, fmt.Errorf("%w: acknowledged-by must be one non-empty line", ErrInvalid)
	}
	var out Report
	err := s.tx(ctx, func(tx *sql.Tx) error {
		r, err := scanReport(tx.QueryRow(reportSelect+` WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: report %s", ErrNotFound, ReportRef(id))
		}
		if err != nil {
			return err
		}
		if r.AckedAt != "" {
			return fmt.Errorf("%w: report %s is already acknowledged", ErrConflict, ReportRef(id))
		}
		now := s.stamp()
		if _, err := tx.Exec(`UPDATE report SET acked_at = ?, acked_by = ? WHERE id = ?`, now, by, id); err != nil {
			return err
		}
		r.AckedAt, r.AckedBy = now, by
		out = r
		return emit(tx, now, "report.acked", r.TaskID, ReportRef(id)+" by "+by)
	})
	return out, err
}

func (s *Store) Report(ctx context.Context, id int64) (Report, error) {
	r, err := scanReport(s.db.QueryRowContext(ctx, reportSelect+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Report{}, fmt.Errorf("%w: report %s", ErrNotFound, ReportRef(id))
	}
	return r, err
}

func (s *Store) Reports(ctx context.Context, f ReportFilter, limit int) ([]Report, error) {
	if limit < 1 {
		return nil, fmt.Errorf("%w: limit must be at least 1", ErrInvalid)
	}
	where, args := f.where()
	query := `SELECT * FROM (` + reportSelect + where + ` ORDER BY id DESC LIMIT ?) ORDER BY id`
	if f.Oldest {
		query = reportSelect + where + ` ORDER BY id LIMIT ?`
	}
	rows, err := s.db.QueryContext(ctx, query, append(args, limit)...)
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

func (s *Store) LatestReport(ctx context.Context, f ReportFilter) (Report, bool, error) {
	where, args := f.where()
	r, err := scanReport(s.db.QueryRowContext(ctx, reportSelect+where+` ORDER BY id DESC LIMIT 1`, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return Report{}, false, nil
	}
	return r, err == nil, err
}

func (s *Store) UnackedReportTasks(ctx context.Context) (map[int64]bool, error) {
	return s.idSet(ctx, `SELECT DISTINCT task_id FROM report WHERE acked_at = ''`)
}

func (s *Store) DoneReportAttempts(ctx context.Context, attemptIDs []int64) (map[int64]bool, error) {
	list, err := json.Marshal(attemptIDs)
	if err != nil {
		return nil, err
	}
	return s.idSet(ctx, `SELECT DISTINCT attempt_id FROM report WHERE attempt_id IN (SELECT value FROM json_each(?)) AND status = ?`, string(list), ReportDone)
}

func (s *Store) ReportsMentioning(ctx context.Context, needles []string, taskIDs []int64) ([]Report, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	var args []any
	matches := make([]string, len(needles))
	for i, n := range needles {
		args = append(args, n)
		matches[i] = "instr(body, ?) > 0"
	}
	for _, id := range taskIDs {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, reportSelect+` WHERE (`+strings.Join(matches, " OR ")+`) AND task_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(taskIDs)), ",")+`) ORDER BY id`, args...)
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

func (s *Store) idSet(ctx context.Context, q string, args ...any) (map[int64]bool, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (s *Store) idList(ctx context.Context, q string, args ...any) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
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

func (s *Store) UnackedReportCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM report WHERE acked_at = ''`).Scan(&n)
	return n, err
}

const quietReportQuery = `SELECT id, status, next, until_at FROM report WHERE attempt_id = ? AND EXISTS (
	SELECT 1 FROM event WHERE task_id = ? AND kind = 'attempt.reported' AND detail LIKE ?
	AND seq > max(COALESCE((SELECT MAX(seq) FROM event WHERE task_id = ? AND kind IN ('attempt.quiet', 'attempt.idle') AND detail LIKE ?), 0),
		COALESCE((SELECT MAX(seq) FROM event WHERE task_id = ? AND kind = 'attempt.sent' AND (detail LIKE ? OR detail GLOB ?)), 0))
) ORDER BY id DESC LIMIT 1`

func newReport(tx *sql.Tx, a Attempt) (id int64, status, next, untilAt string, err error) {
	ref := AttemptRef(a.ID)
	err = tx.QueryRow(quietReportQuery, a.ID, a.TaskID, ref+": %", a.TaskID, ref+": %", a.TaskID, ref+": r%", ref+": d[0-9]*").Scan(&id, &status, &next, &untilAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return id, status, next, untilAt, err
}

func (s *Store) RecordQuiet(ctx context.Context, attemptID int64, apiError string) (kind, detail string, err error) {
	kind, detail, _, err = s.RecordTurnEnd(ctx, attemptID, apiError, false)
	return kind, detail, err
}

func (s *Store) RecordTurnEnd(ctx context.Context, attemptID int64, apiError string, remind bool) (kind, detail string, reminded bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if kind, detail, reminded, err = s.turnEndTx(ctx, tx, attemptID, apiError, remind); err != nil {
			return err
		}
		it := RunnerItem{Name: "quiet", Attempt: attemptID, Detail: apiError}
		if reminded {
			it.Status = RuleReminded
		}
		return s.tell(tx, it)
	})
	return kind, detail, reminded, err
}

func (s *Store) turnEndTx(ctx context.Context, tx *sql.Tx, attemptID int64, apiError string, remind bool) (kind, detail string, reminded bool, err error) {
	detail = "turn ended without a new report"
	refused := strings.HasPrefix(apiError, Refused)
	a, err := getAttempt(tx, attemptID)
	if err != nil {
		return "", "", false, err
	}
	if !a.Live() {
		return "", "", false, fmt.Errorf("%w: attempt %s is %s", ErrConflict, AttemptRef(attemptID), a.Status)
	}
	id, status, next, untilAt, err := newReport(tx, a)
	switch {
	case err != nil:
		return "", "", false, err
	case id != 0:
		detail = "turn ended; reported " + ReportRef(id) + " " + status
	case apiError != "" && !refused:
		detail = "api error: " + apiError
	}
	if refused {
		detail += ": " + apiError
	}
	last, _, err := lastAttemptEvent(ctx, tx, attemptID)
	if err != nil {
		return "", "", false, err
	}
	// attempt.working records the move out of a turn end, not a new report.
	worked := last.Kind == "attempt.working"
	if worked {
		if last, _, err = attemptEventBefore(ctx, tx, attemptID, last.Seq); err != nil {
			return "", "", false, err
		}
	}
	kind = "attempt.quiet"
	if last.Kind == "attempt.quiet" && !(worked && last.Rule == RuleReminded) || last.Kind == "attempt.idle" || last.Kind == "attempt.reported" && last.Wakes() {
		kind = "attempt.idle"
	}
	if remind && worked && id == 0 {
		for last.Kind == "attempt.idle" || last.Kind == "attempt.working" {
			if last, _, err = attemptEventBefore(ctx, tx, attemptID, last.Seq); err != nil {
				return "", "", false, err
			}
		}
		if last.Kind == "attempt.quiet" && last.Rule != RuleReminded {
			if first, err := mayRemind(tx, a); err != nil {
				return "", "", false, err
			} else if first {
				kind = "attempt.quiet"
			}
		}
	}
	rule, silent := "", id == 0
	if kind == "attempt.quiet" && apiError == "" {
		f, err := reportFacts(tx, a.TaskID, status, next, untilAt, false)
		if err != nil {
			return "", "", false, err
		}
		if err := tx.QueryRow(`SELECT count(*) FROM event WHERE kind = 'attempt.reported' AND task_id = ? AND rule = ? AND detail = ?`,
			a.TaskID, RuleHanded, AttemptRef(attemptID)+": "+ReportRef(id)+" "+status).Scan(&f.Handed); err != nil {
			return "", "", false, err
		}
		var wake bool
		if rule, wake = Decide(f); !wake {
			kind = "attempt.idle"
		} else if silent {
			left, _, err := leftSpare(tx, a)
			if err != nil {
				return "", "", false, err
			}
			if left != "" {
				detail += noReminder + left
			} else if remind {
				if reminded, err = mayRemind(tx, a); err != nil {
					return "", "", false, err
				}
				if reminded {
					rule, detail = RuleReminded, detail+remindedNote
				}
			}
		}
	}
	return kind, detail, reminded, emitRule(tx, s.stamp(), kind, a.TaskID, AttemptRef(attemptID)+": "+detail, rule)
}
