package state

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	RunnerPaired      = "paired"
	RunnerConnected   = "connected"
	RunnerUnreachable = "unreachable"
)

const MaxRunnerName = MaxDeviceName

const RunnerSilentAfter = 45 * time.Second

const RunnerSilentAlert = "runner.unreachable"

type Runner struct {
	ID       int64
	Name     string
	Device   int64
	LastSeen string
	Version  string
	State    string
	Through  int64
}

func (r Runner) detail() string { return strconv.FormatInt(r.ID, 10) + " " + r.Name }

const runnerSelect = `SELECT id, name, device, last_seen, version, state, through FROM runner`

func scanRunner(row scanner) (Runner, error) {
	var r Runner
	return r, row.Scan(&r.ID, &r.Name, &r.Device, &r.LastSeen, &r.Version, &r.State, &r.Through)
}

func ValidRunnerName(s string) bool {
	if s == "" || len(s) > MaxRunnerName {
		return false
	}
	for _, c := range s {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

const RunnerUpdate = "run `hand update` on the older of the two, then restart `hand runner run`"

func (r Runner) OtherBuild(build string) bool { return r.Version != "" && r.Version != build }

func (s *Store) RefusedRunner(ctx context.Context, id int64, version string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		r, err := getRunner(tx, "id", id)
		if err != nil || r.Version == version {
			return err
		}
		if _, err := tx.Exec(`UPDATE runner SET version = ? WHERE id = ?`, version, id); err != nil {
			return err
		}
		return emit(tx, s.stamp(), "runner.refused", 0, r.detail()+" needs update: it runs "+version)
	})
}

func (s *Store) heard(r Runner) Runner {
	if r.State != RunnerConnected {
		return r
	}
	if at, err := time.Parse(time.RFC3339Nano, r.LastSeen); err != nil || s.now().Sub(at) >= RunnerSilentAfter {
		r.State = RunnerUnreachable
	}
	return r
}

func getRunner(tx *sql.Tx, where string, arg any) (Runner, error) {
	r, err := scanRunner(tx.QueryRow(runnerSelect+` WHERE `+where+` = ?`, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return Runner{}, fmt.Errorf("%w: runner %v", ErrNotFound, arg)
	}
	return r, err
}

func (s *Store) AddRunner(ctx context.Context, name, login, secretHash string) (Runner, error) {
	if !ValidRunnerName(name) {
		return Runner{}, fmt.Errorf("%w: a runner name is 1 to %d lowercase letters, digits, - or _", ErrInvalid, MaxRunnerName)
	}
	if !strings.HasPrefix(login, "iroh:") || len(login) > 254 {
		return Runner{}, fmt.Errorf("%w: a runner is bound to the peer ID it paired from", ErrInvalid)
	}
	if len(secretHash) != 64 {
		return Runner{}, fmt.Errorf("%w: a device secret is stored as a 64-character hash", ErrInvalid)
	}
	r := Runner{Name: name, State: RunnerPaired}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := s.stamp()
		if err := tx.QueryRow(`INSERT INTO device(name, login, secret_hash, paired_at, kind) VALUES (?, ?, ?, ?, ?) RETURNING id`, name, login, secretHash, now, DeviceRunner).Scan(&r.Device); err != nil {
			return err
		}
		err := tx.QueryRow(`INSERT INTO runner(name, device) VALUES (?, ?) RETURNING id`, name, r.Device).Scan(&r.ID)
		if isUnique(err) {
			return fmt.Errorf("%w: runner %s exists", ErrConflict, name)
		}
		if err != nil {
			return err
		}
		return emit(tx, now, "runner.added", 0, r.detail())
	})
	if err != nil {
		return Runner{}, err
	}
	return r, nil
}

func (s *Store) Runners(ctx context.Context) ([]Runner, error) {
	rows, err := s.db.QueryContext(ctx, runnerSelect+` ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Runner
	for rows.Next() {
		r, err := scanRunner(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s.heard(r))
	}
	return out, rows.Err()
}

func (s *Store) Runner(ctx context.Context, id int64) (Runner, error) {
	r, err := scanRunner(s.db.QueryRowContext(ctx, runnerSelect+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Runner{}, fmt.Errorf("%w: runner %d", ErrNotFound, id)
	}
	return s.heard(r), err
}

func (s *Store) RunnerNamed(ctx context.Context, name string) (Runner, error) {
	r, err := scanRunner(s.db.QueryRowContext(ctx, runnerSelect+` WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return Runner{}, fmt.Errorf("%w: runner %s", ErrNotFound, name)
	}
	return s.heard(r), err
}

func (s *Store) SetRunnerState(ctx context.Context, id int64, state, version string) (Runner, error) {
	if state != RunnerConnected && state != RunnerUnreachable {
		return Runner{}, fmt.Errorf("%w: a runner is set %s or %s", ErrInvalid, RunnerConnected, RunnerUnreachable)
	}
	var r Runner
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if r, err = getRunner(tx, "id", id); err != nil {
			return err
		}
		if version == "" {
			version = r.Version
		}
		now := s.stamp()
		if r.State == state && r.Version == version {
			if state != RunnerConnected {
				return nil
			}
			r.LastSeen = now
			_, err := tx.Exec(`UPDATE runner SET last_seen = ? WHERE id = ?`, now, id)
			return err
		}
		seen := r.LastSeen
		if state == RunnerConnected {
			seen = now
		}
		if _, err := tx.Exec(`UPDATE runner SET state = ?, version = ?, last_seen = ? WHERE id = ?`, state, version, seen, id); err != nil {
			return err
		}
		r.State, r.Version, r.LastSeen = state, version, seen
		return emit(tx, now, "runner."+state, 0, r.detail())
	})
	if err != nil {
		return Runner{}, err
	}
	return r, nil
}

type SilentRunner struct {
	Runner Runner
	RunnerHoldings
}

func (s *Store) SilentRunners(ctx context.Context) ([]SilentRunner, error) {
	runners, err := s.Runners(ctx)
	if err != nil {
		return nil, err
	}
	var out []SilentRunner
	for _, r := range runners {
		if r.State != RunnerUnreachable {
			continue
		}
		h, err := s.RunnerHoldings(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, SilentRunner{Runner: r, RunnerHoldings: h})
	}
	return out, nil
}

type RunnerHoldings struct {
	Live      []Attempt
	Uncleaned []Attempt
	Orders    []Order
	Files     []ReportFile
}

func (s *Store) RunnerHoldings(ctx context.Context, id int64) (RunnerHoldings, error) {
	var h RunnerHoldings
	attempts, err := s.queryAttempts(ctx, attemptSelect+` WHERE runner_id = ? AND (status IN (?, ?) OR cleaned_at = '') ORDER BY id`, id, AttemptLaunching, AttemptRunning)
	if err != nil {
		return h, err
	}
	for _, a := range attempts {
		if a.Live() {
			h.Live = append(h.Live, a)
		} else {
			h.Uncleaned = append(h.Uncleaned, a)
		}
	}
	if h.Orders, err = s.OpenOrders(ctx, id); err != nil {
		return h, err
	}
	h.Files, err = reportFiles(dbQueryer{ctx, s.db}, `f.state = ? AND (SELECT runner_id FROM attempt WHERE id = r.attempt_id) = ?`, FileWaiting, id)
	return h, err
}

func (s *Store) RemoveRunner(ctx context.Context, id int64) (Runner, []Attempt, int, error) {
	var r Runner
	var ended []Attempt
	var dropped int
	err := s.tx(ctx, func(tx *sql.Tx) error {
		ended, dropped = nil, 0
		var err error
		if r, err = getRunner(tx, "id", id); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT id, status FROM attempt WHERE runner_id = ? AND status IN (?, ?) ORDER BY id`, id, AttemptLaunching, AttemptRunning)
		if err != nil {
			return err
		}
		defer rows.Close()
		var live []Attempt
		for rows.Next() {
			var a Attempt
			if err := rows.Scan(&a.ID, &a.Status); err != nil {
				return err
			}
			live = append(live, a)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, a := range live {
			to := AttemptInterrupted
			if a.Status == AttemptLaunching {
				to = AttemptFailed
			}
			a, err = s.endTx(tx, a.ID, to, "runner "+r.Name+" removed", nil)
			if err != nil {
				return err
			}
			ended = append(ended, a)
		}
		if err := s.loseFilesTx(tx, r); err != nil {
			return err
		}
		if err := tx.QueryRow(`SELECT COUNT(*) FROM runner_order WHERE runner = ? AND answered_at = ''`, id).Scan(&dropped); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM runner_order WHERE runner = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM runner WHERE id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM device WHERE id = ?`, r.Device); err != nil {
			return err
		}
		return emit(tx, s.stamp(), "runner.removed", 0, r.detail())
	})
	if err != nil {
		return Runner{}, nil, 0, err
	}
	return r, ended, dropped, nil
}

func (s *Store) AlertSilentRunner(ctx context.Context, id int64, watching time.Time, text, link string) (bool, error) {
	var raised bool
	err := s.tx(ctx, func(tx *sql.Tx) error {
		raised = false
		r, err := getRunner(tx, "id", id)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil || s.heard(r).State != RunnerUnreachable {
			return err
		}
		heardAt, err := time.Parse(time.RFC3339Nano, r.LastSeen)
		now := s.now().UTC()
		if err != nil || now.Sub(heardAt) >= AlertKeep || now.Sub(watching) < RunnerSilentAfter {
			return nil
		}
		ref := "runner:" + r.Name
		var last string
		err = tx.QueryRow(`SELECT at FROM alert WHERE kind = ? AND ref = ? ORDER BY seq DESC LIMIT 1`, RunnerSilentAlert, ref).Scan(&last)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if at, err := time.Parse(time.RFC3339Nano, last); err == nil && at.Sub(heardAt) >= RunnerSilentAfter && !at.After(now) {
			return nil
		}
		raised = true
		_, err = insertAlert(tx, now, sql.NullInt64{}, RunnerSilentAlert, ref, text, link)
		return err
	})
	if err != nil {
		return false, err
	}
	return raised, nil
}

func (s *Store) RunnerWithSecret(ctx context.Context, deviceID int64, secretHash string) (Runner, string, bool, error) {
	var stored, login string
	var r Runner
	err := s.db.QueryRowContext(ctx, `SELECT d.secret_hash, d.login, r.id, r.name, r.device, r.last_seen, r.version, r.state, r.through FROM runner r JOIN device d ON d.id = r.device WHERE d.id = ? AND d.kind = 'runner'`, deviceID).
		Scan(&stored, &login, &r.ID, &r.Name, &r.Device, &r.LastSeen, &r.Version, &r.State, &r.Through)
	if errors.Is(err, sql.ErrNoRows) {
		return Runner{}, "", false, nil
	}
	if err != nil {
		return Runner{}, "", false, err
	}
	if subtle.ConstantTimeCompare([]byte(stored), []byte(secretHash)) != 1 {
		return Runner{}, "", false, nil
	}
	return s.heard(r), login, true, nil
}
