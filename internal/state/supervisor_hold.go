package state

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

const (
	ResumeHoldWindow = 30 * time.Minute
	EndedTwice       = "ended twice without a finished turn"
	ResumeHoldLine   = "ended twice within 30 minutes without a finished turn"
)

var interruptEnds = `('supervisor.interrupted', 'supervisor.exited')`

func resumeHold(tx *sql.Tx, sup Supervisor, now time.Time) (string, error) {
	prev, err := scanSupervisor(tx.QueryRow(supervisorSelect+` WHERE id < ? AND (status != ? OR terminal_id != '') ORDER BY id DESC LIMIT 1`, sup.ID, AttemptFailed))
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	ended, perr := time.Parse(time.RFC3339Nano, prev.EndedAt)
	if d := now.Sub(ended); !prev.Interrupted() || prev.Session == "" || prev.Session != sup.Session || perr != nil || d < 0 || d > ResumeHoldWindow {
		return "", nil
	}
	var turns int
	err = tx.QueryRow(`SELECT COUNT(*) FROM event WHERE kind = 'supervisor.turned' AND seq > COALESCE((SELECT MAX(seq) FROM event WHERE kind IN `+interruptEnds+` AND detail LIKE ?), 0)`, SupervisorRef(prev.ID)+": %").Scan(&turns)
	if err != nil || turns > 0 {
		return "", err
	}
	return ResumeHoldLine, nil
}

func (s *Store) NoteSupervisorTurn(ctx context.Context, sup Supervisor) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var status string
		if err := tx.QueryRow(`SELECT status FROM supervisor WHERE id = ?`, sup.ID).Scan(&status); err != nil || status != AttemptRunning {
			return err
		}
		var kind, at string
		err := tx.QueryRow(`SELECT kind, at FROM event WHERE kind IN ('supervisor.delivered', 'supervisor.resumed', 'supervisor.turned') ORDER BY seq DESC LIMIT 1`).Scan(&kind, &at)
		if errors.Is(err, sql.ErrNoRows) || err == nil && kind == "supervisor.turned" {
			return nil
		}
		if err != nil {
			return err
		}
		when, e1 := time.Parse(time.RFC3339Nano, at)
		born, e2 := time.Parse(time.RFC3339Nano, sup.CreatedAt)
		if e1 != nil || e2 != nil || when.Before(born) {
			return nil
		}
		return emit(tx, s.stamp(), "supervisor.turned", 0, SupervisorRef(sup.ID)+": turn finished")
	})
}

func (s *Store) HeldResumeNote(ctx context.Context, id int64) (string, error) {
	prefix := SupervisorRef(id) + ": "
	var kind, detail string
	err := s.db.QueryRowContext(ctx, `SELECT kind, detail FROM event WHERE kind IN ('supervisor.note_held', 'supervisor.note_unknown', 'supervisor.resumed') AND detail LIKE ? ORDER BY seq DESC LIMIT 1`, prefix+"%").Scan(&kind, &detail)
	if errors.Is(err, sql.ErrNoRows) || err == nil && kind != "supervisor.note_held" {
		return "", nil
	}
	return strings.TrimPrefix(detail, prefix), err
}

func (s *Store) SupervisorLastEvent(ctx context.Context, sup Supervisor) (Event, bool, error) {
	var e Event
	err := s.db.QueryRowContext(ctx, `SELECT seq, at, kind, COALESCE(task_id, 0), detail, rule FROM event WHERE kind LIKE 'supervisor.%' AND kind NOT IN ('supervisor.interrupted', 'supervisor.exited', 'supervisor.resume_held', 'supervisor.note_held', 'supervisor.note_unknown') AND (detail NOT GLOB 's[0-9]*: *' OR detail LIKE ?) AND seq < COALESCE((SELECT MAX(seq) FROM event WHERE kind IN `+interruptEnds+` AND detail LIKE ?), 0) ORDER BY seq DESC LIMIT 1`, SupervisorRef(sup.ID)+": %", SupervisorRef(sup.ID)+": %").Scan(&e.Seq, &e.At, &e.Kind, &e.TaskID, &e.Detail, &e.Rule)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, nil
	}
	return e, err == nil, err
}

func (s *Store) AttemptLastBeforeEnd(ctx context.Context, id int64) (Event, bool, error) {
	var end int64
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM event WHERE kind IN ('attempt.interrupted', 'attempt.failed') AND detail LIKE ?`, AttemptRef(id)+": %").Scan(&end); err != nil || end == 0 {
		return Event{}, false, err
	}
	return attemptEventBefore(ctx, s.db, id, end)
}

const turnEndsQuery = `SELECT COUNT(*) FROM event WHERE task_id = ? AND kind IN ('attempt.quiet', 'attempt.idle') AND detail LIKE ?`

func endedTwice(tx *sql.Tx, a Attempt) (bool, error) {
	if a.Continues == 0 {
		return false, nil
	}
	prev, err := getAttempt(tx, a.Continues)
	if err != nil || prev.Status != AttemptInterrupted {
		return false, err
	}
	var turns int
	err = tx.QueryRow(turnEndsQuery, a.TaskID, AttemptRef(a.ID)+": turn ended%").Scan(&turns)
	return turns == 0, err
}
