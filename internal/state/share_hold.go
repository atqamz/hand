package state

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	RuleShare     = "share"
	shareProvider = "share"
	realLimits    = ` provider != '` + shareProvider + `'`
)

func shareLabel(harness, account string) string {
	return harness + " (" + cmp.Or(account, DefaultAccount) + ")"
}

func waitForShare(ctx context.Context, tx *sql.Tx, at, harness, account, ref string) error {
	account = limitAccount(account)
	rows, err := limitRows(ctx, tx, limitKey, harness, shareProvider, account)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		_, err := tx.Exec(`INSERT INTO harness_limit(harness, provider, account, line, since, until, stopped, woken_at) VALUES (?, ?, ?, '', ?, '', ?, '')`,
			harness, shareProvider, account, at, ref)
		return err
	}
	refs, err := stillWait(ctx, tx, rows[0])
	if err != nil {
		return err
	}
	if !slices.Contains(refs, ref) {
		refs = append(refs, ref)
	}
	_, err = tx.Exec(`UPDATE harness_limit SET stopped = ?, woken_at = ''`+limitKey, strings.Join(refs, " "), harness, shareProvider, account)
	return err
}

type shareReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryRow(string, ...any) *sql.Row
}

func (s *Store) ShareWaits(ctx context.Context, harness, account string) ([]string, error) {
	rows, err := limitRows(ctx, s.db, limitKey, harness, shareProvider, limitAccount(account))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return stillWait(ctx, s.db, rows[0])
}

func stillWait(ctx context.Context, tx shareReader, l Limit) ([]string, error) {
	var refs []string
	for _, ref := range l.Stopped {
		note, err := waitsForShare(ctx, tx, ref, l.Since)
		if err != nil {
			return nil, err
		}
		if note != "" {
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

func dropSpareTasks(ctx context.Context, tx *sql.Tx, harness, spare string) error {
	rows, err := limitRows(ctx, tx, ` WHERE harness = ? AND provider = ?`, harness, shareProvider)
	if err != nil {
		return err
	}
	var noted, others []string
	for _, l := range rows {
		if l.Account == spare {
			noted = l.Stopped
		} else if !l.Woken {
			others = append(others, l.Stopped...)
		}
	}
	left := slices.DeleteFunc(slices.Clone(noted), func(ref string) bool {
		return strings.HasPrefix(ref, "t") && slices.Contains(others, ref)
	})
	switch len(left) {
	case len(noted):
		return nil
	case 0:
		_, err = tx.Exec(`DELETE FROM harness_limit`+limitKey, harness, shareProvider, spare)
	default:
		_, err = tx.Exec(`UPDATE harness_limit SET stopped = ?`+limitKey, strings.Join(left, " "), harness, shareProvider, spare)
	}
	return err
}

func (s *Store) NoteHeldSend(ctx context.Context, attemptID int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, attemptID)
		if err != nil {
			return err
		}
		at := s.stamp()
		if err := emit(tx, at, "limit.held", a.TaskID, AttemptRef(a.ID)+": message not sent, "+shareLabel(a.Harness, a.Account)+" is at your own share"); err != nil {
			return err
		}
		return waitForShare(ctx, tx, at, a.Harness, a.Account, AttemptRef(a.ID))
	})
}

func (s *Store) NoteHeldStart(ctx context.Context, taskID int64, harness, account string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		at := s.stamp()
		if err := emit(tx, at, "limit.held", taskID, TaskRef(taskID)+": no worker started, "+shareLabel(harness, limitAccount(account))+" is at your own share"); err != nil {
			return err
		}
		return waitForShare(ctx, tx, at, harness, account, TaskRef(taskID))
	})
}

func (s *Store) NoteHeldTurnEnd(ctx context.Context, attemptID int64) (waits bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		waits = false
		a, err := getAttempt(tx, attemptID)
		if err != nil {
			return err
		}
		if !a.Live() {
			return fmt.Errorf("%w: attempt %s is %s", ErrConflict, AttemptRef(a.ID), a.Status)
		}
		if id, _, _, _, err := newReport(tx, a); err != nil || id != 0 {
			return err
		}
		waits = true
		at := s.stamp()
		if err := emitRule(tx, at, "attempt.limited", a.TaskID, AttemptRef(a.ID)+": waits at your own share", RuleShare); err != nil {
			return err
		}
		return waitForShare(ctx, tx, at, a.Harness, a.Account, AttemptRef(a.ID))
	})
	return waits && err == nil, err
}

func (s *Store) FireOpenShares(ctx context.Context, share func(harness, account string) (held bool, err error)) ([]string, error) {
	const shares = ` WHERE provider = '` + shareProvider + `'`
	rows, err := limitRows(ctx, s.db, shares)
	if err != nil {
		return nil, err
	}
	turned := map[string]bool{}
	for _, l := range rows {
		if held, err := share(l.Harness, l.Account); err == nil && held == l.Woken {
			turned[shareLabel(l.Harness, l.Account)] = held
		}
	}
	if len(turned) == 0 {
		return nil, nil
	}
	var fired []string
	err = s.tx(ctx, func(tx *sql.Tx) error {
		fired = nil
		rows, err := limitRows(ctx, tx, shares)
		if err != nil {
			return err
		}
		for _, l := range rows {
			label := shareLabel(l.Harness, l.Account)
			held, ok := turned[label]
			if !ok || held != l.Woken {
				continue
			}
			if held {
				refs, err := stillWait(ctx, tx, l)
				if err != nil {
					return err
				}
				if len(refs) == 0 {
					continue
				}
				if _, err := tx.Exec(`UPDATE harness_limit SET stopped = ?, woken_at = ''`+limitKey, strings.Join(refs, " "), l.Harness, l.Provider, l.Account); err != nil {
					return err
				}
				if err := emit(tx, s.stamp(), "limit.held", 0, "your own share of "+label+" is used up again: "+strings.Join(refs, ", ")+" still waiting"); err != nil {
					return err
				}
				continue
			}
			var workers, tasks []string
			for _, ref := range l.Stopped {
				note, err := waitsForShare(ctx, tx, ref, l.Since)
				if err != nil {
					return err
				}
				switch {
				case note == "":
				case strings.HasPrefix(ref, "t"):
					tasks = append(tasks, note)
				default:
					workers = append(workers, note)
				}
			}
			detail := "your own share of " + label + " is open again: "
			if len(workers) == 0 {
				detail += "no worker waits"
			} else {
				detail += "waiting " + strings.Join(workers, ", ")
			}
			if len(tasks) > 0 {
				detail += "; not started " + strings.Join(tasks, ", ")
			}
			at := s.stamp()
			if _, err := tx.Exec(`UPDATE harness_limit SET woken_at = ?`+limitKey, at, l.Harness, l.Provider, l.Account); err != nil {
				return err
			}
			if err := emitRule(tx, at, "limit.reset", 0, detail, RuleShare); err != nil {
				return err
			}
			fired = append(fired, detail)
		}
		return nil
	})
	return fired, err
}

func waitsForShare(ctx context.Context, tx shareReader, ref string, since time.Time) (string, error) {
	id, err := strconv.ParseInt(ref[1:], 10, 64)
	if err != nil {
		return "", nil
	}
	if strings.HasPrefix(ref, "t") {
		var n int
		err := tx.QueryRow(`SELECT count(*) FROM task t WHERE t.id = ? AND t.status = ? AND NOT EXISTS (SELECT 1 FROM attempt a WHERE a.task_id = t.id AND a.status IN (?, ?))
			AND NOT EXISTS (SELECT 1 FROM event e WHERE e.task_id = t.id AND e.kind = 'attempt.launching' AND e.seq > (
				SELECT max(h.seq) FROM event h WHERE h.task_id = t.id AND h.kind = 'limit.held' AND h.detail LIKE 't' || t.id || ': %'))`,
			id, StatusActive, AttemptLaunching, AttemptRunning).Scan(&n)
		if err != nil || n == 0 {
			return "", err
		}
		return ref, nil
	}
	a, err := getAttempt(tx, id)
	if errors.Is(err, ErrNotFound) || err == nil && !a.Live() {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var unsent int
	if err := tx.QueryRow(`SELECT count(*) FROM event h WHERE h.task_id = ? AND h.kind = 'limit.held' AND h.detail LIKE ? AND h.at >= ? AND NOT EXISTS (
		SELECT 1 FROM event e WHERE e.task_id = h.task_id AND e.seq > h.seq AND e.kind = 'attempt.sent' AND e.detail GLOB ?)`,
		a.TaskID, ref+": %", since.UTC().Format(time.RFC3339Nano), ref+": [0-9]*").Scan(&unsent); err != nil {
		return "", err
	}
	if unsent == 0 {
		e, _, err := lastAttemptEvent(ctx, tx, id)
		if err != nil || e.Kind != "attempt.limited" || e.Rule != RuleShare {
			return "", err
		}
	}
	why, _, err := leftSpare(tx, a)
	switch {
	case err != nil:
		return "", err
	case why != "":
		_, now, _ := strings.Cut(why, "; ")
		return ref + " (it ran on the spare account, and " + now + ": stop it, send nothing)", nil
	case unsent > 0:
		return ref + " (message not sent)", nil
	}
	return ref, nil
}
