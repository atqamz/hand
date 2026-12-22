package state

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	RunnerPaired      = "paired"
	RunnerConnected   = "connected"
	RunnerUnreachable = "unreachable"
)

const MaxRunnerName = MaxDeviceName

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
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) Runner(ctx context.Context, id int64) (Runner, error) {
	r, err := scanRunner(s.db.QueryRowContext(ctx, runnerSelect+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Runner{}, fmt.Errorf("%w: runner %d", ErrNotFound, id)
	}
	return r, err
}

func (s *Store) RunnerNamed(ctx context.Context, name string) (Runner, error) {
	r, err := scanRunner(s.db.QueryRowContext(ctx, runnerSelect+` WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return Runner{}, fmt.Errorf("%w: runner %s", ErrNotFound, name)
	}
	return r, err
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

func (s *Store) RemoveRunner(ctx context.Context, id int64) (Runner, error) {
	var r Runner
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if r, err = getRunner(tx, "id", id); err != nil {
			return err
		}
		var live int64
		err = tx.QueryRow(`SELECT id FROM attempt WHERE runner_id = ? AND status IN (?, ?) ORDER BY id LIMIT 1`, id, AttemptLaunching, AttemptRunning).Scan(&live)
		if err == nil {
			return fmt.Errorf("%w: runner %s has live attempt %s; stop it first with `hand attempt stop %s`", ErrConflict, r.Name, AttemptRef(live), AttemptRef(live))
		}
		if !errors.Is(err, sql.ErrNoRows) {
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
		return Runner{}, err
	}
	return r, nil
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
	return r, login, true, nil
}
