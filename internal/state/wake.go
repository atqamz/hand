package state

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const (
	NextSupervisor = "supervisor"
	NextOperator   = "operator"
	NextTask       = "task"
	NextOutside    = "outside"
	NextNone       = "none"
)

const (
	RuleStuck   = "stuck"
	RuleDone    = "done"
	RuleAsked   = "asked"
	RuleUnasked = "unasked"
	RuleTask    = "task"
	RuleUntil   = "until"
	RuleWorking = "working"
	RuleUnsure  = "unsure"
	RuleHanded  = "handed"
)

type Facts struct {
	Status   string
	Next     string
	Decision bool
	TaskOpen bool
	Booked   bool
	Turn     bool
	Handed   bool
}

type wakeRule struct {
	name  string
	wake  bool
	match func(Facts) bool
}

var wakeRules = []wakeRule{
	{RuleStuck, true, func(f Facts) bool { return f.Status == ReportStuck || f.Next == NextSupervisor }},
	{RuleHanded, false, func(f Facts) bool { return f.Handed }},
	{RuleDone, true, func(f Facts) bool { return f.Status == ReportDone }},
	{RuleAsked, false, func(f Facts) bool { return f.Next == NextOperator && f.Decision }},
	{RuleUnasked, true, func(f Facts) bool { return f.Next == NextOperator && !f.Decision }},
	{RuleTask, false, func(f Facts) bool { return f.Next == NextTask && f.TaskOpen }},
	{RuleUntil, false, func(f Facts) bool { return f.Next == NextOutside && f.Booked }},
	{RuleWorking, false, func(f Facts) bool { return f.Status == ReportProgress && f.Next == NextNone && f.Turn }},
	{RuleUnsure, true, func(Facts) bool { return true }},
}

var knownNext = []string{"", NextSupervisor, NextOperator, NextTask, NextOutside, NextNone}

func Decide(f Facts) (rule string, wake bool) {
	if !slices.Contains(knownNext, f.Next) || f.Status != "" && !slices.Contains(reportStatuses, f.Status) {
		return RuleUnsure, true
	}
	for _, r := range wakeRules {
		if r.match(f) {
			return r.name, r.wake
		}
	}
	return RuleUnsure, true
}

func RuleWakes(rule string) bool {
	for _, r := range wakeRules {
		if r.name == rule {
			return r.wake
		}
	}
	return true
}

func noWakeRules() []string {
	var out []string
	for _, r := range wakeRules {
		if !r.wake {
			out = append(out, r.name)
		}
	}
	return out
}

func WakeEvent(kind, rule string) bool {
	if rule == RuleReminded || kind == "attempt.limited" && rule == RuleShare || !slices.Contains(WakeKinds, kind) {
		return false
	}
	return kind != "attempt.reported" && kind != "decision.answered" || rule == "" || RuleWakes(rule)
}

func (e Event) Wakes() bool {
	if e.Kind == "attempt.reported" && e.Rule == "" {
		return !strings.HasSuffix(e.Detail, " "+ReportProgress)
	}
	return WakeEvent(e.Kind, e.Rule)
}

func ParseNext(s string) (string, error) {
	who, task, isTask := strings.Cut(s, ":")
	switch {
	case isTask && who == NextTask:
		if n, err := strconv.ParseInt(strings.TrimPrefix(task, "t"), 10, 64); err == nil && n > 0 && strings.HasPrefix(task, "t") {
			return NextTask + ":" + TaskRef(n), nil
		}
	case !isTask && slices.Contains(knownNext[1:], s) && s != NextTask:
		return s, nil
	}
	return "", fmt.Errorf("%w: --next %q must be supervisor, operator, task:tN, outside or none", ErrInvalid, s)
}

func nextWho(next string) (string, int64) {
	who, task, ok := strings.Cut(next, ":")
	if !ok {
		return who, 0
	}
	n, _ := strconv.ParseInt(strings.TrimPrefix(task, "t"), 10, 64)
	return who, n
}

func NextTaskID(next string) int64 {
	if who, id := nextWho(next); who == NextTask {
		return id
	}
	return 0
}

func reportFacts(tx *sql.Tx, taskID int64, status, next, untilAt string, turn bool) (Facts, error) {
	who, other := nextWho(next)
	f := Facts{Status: status, Next: who, Turn: turn}
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM decision WHERE task_id = ? AND status = ?`, taskID, DecisionOpen).Scan(&n); err != nil {
		return f, err
	}
	f.Decision = n > 0
	if other != 0 {
		var st string
		err := tx.QueryRow(`SELECT status FROM task WHERE id = ?`, other).Scan(&st)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return f, err
		}
		f.TaskOpen = err == nil && (st == StatusInbox || st == StatusActive)
	}
	if untilAt != "" {
		if err := tx.QueryRow(`SELECT count(*) FROM timer WHERE task_id = ? AND waits = 1 AND status = ?`, taskID, TimerArmed).Scan(&n); err != nil {
			return f, err
		}
		f.Booked = n > 0
	}
	return f, nil
}

func wakeWaiters(tx *sql.Tx, taskID int64, now string) error {
	rows, err := tx.Query(`SELECT r.id, r.task_id, r.attempt_id FROM report r JOIN attempt a ON a.id = r.attempt_id
		WHERE r.next = ? AND a.status IN (?, ?) AND r.id = (SELECT max(id) FROM report WHERE attempt_id = r.attempt_id)
		AND NOT EXISTS (SELECT 1 FROM event d WHERE d.kind = 'attempt.sent' AND d.task_id = ? AND d.detail LIKE 'a%: r' || r.id || ', %') ORDER BY r.id`,
		NextTask+":"+TaskRef(taskID), AttemptLaunching, AttemptRunning, taskID)
	if err != nil {
		return err
	}
	type waiter struct{ report, task, attempt int64 }
	var ws []waiter
	for rows.Next() {
		var w waiter
		if err := rows.Scan(&w.report, &w.task, &w.attempt); err != nil {
			rows.Close()
			return err
		}
		ws = append(ws, w)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, w := range ws {
		if err := emitRule(tx, now, "report.due", w.task, AttemptRef(w.attempt)+": "+ReportRef(w.report)+" waited on "+TaskRef(taskID), RuleTask); err != nil {
			return err
		}
	}
	return nil
}
