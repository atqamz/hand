package state

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"time"
)

type Unwatched struct {
	Tasks  []int64
	Since  time.Time
	Idle   time.Duration
	Stalls int
	Last   time.Time
	Far    Timer
	FarIn  time.Duration
	At     time.Time
}

func (s *Store) Unwatched(ctx context.Context, managed bool) (Unwatched, error) {
	return s.UnwatchedSeeing(ctx, managed, nil, false)
}

func (s *Store) UnwatchedSeeing(ctx context.Context, managed bool, busy map[int64]bool, shareFault bool) (Unwatched, error) {
	now := s.now()
	watched, err := s.attemptWatched(ctx, now, busy, shareFault)
	if err != nil || watched {
		return Unwatched{At: now}, err
	}
	var open int
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM decision WHERE status = ?`, DecisionOpen).Scan(&open)
	if err != nil || open > 0 {
		return Unwatched{At: now}, err
	}
	var timers []Timer
	waiting := map[int64]bool{}
	if managed {
		if timers, err = s.TimersAt(ctx, now); err != nil {
			return Unwatched{At: now}, err
		}
		for _, t := range timers {
			if t.Waits {
				waiting[t.TaskID] = true
			}
		}
		timers = slices.DeleteFunc(timers, func(t Timer) bool { return t.Waits })
		if slices.ContainsFunc(timers, func(t Timer) bool { return !t.Beyond }) {
			return Unwatched{At: now}, nil
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM task WHERE status = ? ORDER BY id`, StatusActive)
	if err != nil {
		return Unwatched{}, err
	}
	defer rows.Close()
	u := Unwatched{At: now}
	if len(timers) > 0 {
		u.Far = timers[0]
		u.FarIn = u.Far.Due.Sub(now)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return Unwatched{}, err
		}
		if !waiting[id] {
			u.Tasks = append(u.Tasks, id)
		}
	}
	if err := rows.Err(); err != nil || len(u.Tasks) == 0 {
		return Unwatched{At: now}, err
	}
	var seq int64
	var since string
	if err := s.db.QueryRowContext(ctx, `SELECT seq, at FROM event WHERE kind NOT IN ('supervisor.stalled', 'supervisor.delivered', 'supervisor.replied', 'supervisor.limited', 'supervisor.limit_cleared', 'supervisor.turned', 'supervisor.unheard', 'limit.lifted', 'model.changed') ORDER BY seq DESC LIMIT 1`).Scan(&seq, &since); err != nil {
		return Unwatched{}, err
	}
	if u.Since, err = time.Parse(time.RFC3339Nano, since); err != nil {
		return Unwatched{}, err
	}
	var last string
	err = s.db.QueryRowContext(ctx, `SELECT at, (SELECT count(*) FROM event WHERE kind = 'supervisor.stalled' AND seq > ?1) FROM event WHERE kind = 'supervisor.stalled' AND seq > ?1 ORDER BY seq DESC LIMIT 1`, seq).Scan(&last, &u.Stalls)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return Unwatched{}, err
	default:
		if u.Last, err = time.Parse(time.RFC3339Nano, last); err != nil {
			return Unwatched{}, err
		}
	}
	u.Idle = now.Sub(u.Since)
	return u, nil
}

func (s *Store) attemptWatched(ctx context.Context, now time.Time, busy map[int64]bool, shareFault bool) (bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.harness, a.status, a.runner_id, COALESCE((SELECT kind FROM event WHERE task_id = a.task_id AND (detail = 'a' || a.id OR detail LIKE 'a' || a.id || ':%') AND kind IN ('attempt.running', 'attempt.working', 'attempt.sent', 'attempt.keys', 'attempt.blocked', 'attempt.limited', 'attempt.idle', 'attempt.quiet') ORDER BY seq DESC LIMIT 1), '') FROM attempt a WHERE a.status IN (?, ?)`, AttemptLaunching, AttemptRunning)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	limited := map[string]string{}
	var remote []int64
	for rows.Next() {
		var id, runner int64
		var name, status, last string
		if err := rows.Scan(&id, &name, &status, &runner, &last); err != nil {
			return false, err
		}
		working, seen := busy[id]
		ended := last == "attempt.blocked" || last == "attempt.limited" || last == "attempt.idle" || last == "attempt.quiet"
		if status == AttemptLaunching || working || !seen && !ended {
			return true, nil
		}
		if last == "attempt.limited" && runner != 0 {
			remote = append(remote, id)
		} else if last == "attempt.limited" {
			limited[AttemptRef(id)] = name
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	for _, id := range remote {
		if e, _, err := lastAttemptEvent(ctx, s.db, id); err != nil {
			return false, err
		} else if e.Kind == "attempt.limited" && now.Before(stampedReset(e.Detail)) {
			return true, nil
		}
	}
	if len(limited) == 0 {
		return false, nil
	}
	limits, err := limitRows(ctx, s.db, ``)
	if err != nil {
		return false, err
	}
	for _, l := range limits {
		share := l.Provider == shareProvider
		if l.Woken || share && shareFault || !share && !now.Before(l.Until) {
			continue
		}
		for _, ref := range l.Stopped {
			if limited[ref] == l.Harness {
				return true, nil
			}
		}
	}
	return false, nil
}

func (u Unwatched) IdleFor() string {
	m := int(u.Idle / time.Minute)
	switch {
	case m < 1:
		return "<1m"
	case m < 60:
		return strconv.Itoa(m) + "m"
	case m%60 == 0:
		return strconv.Itoa(m/60) + "h"
	}
	return strconv.Itoa(m/60) + "h" + strconv.Itoa(m%60) + "m"
}
