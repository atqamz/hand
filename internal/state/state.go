package state

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/flock"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

//go:embed task_retitle.sql
var taskRetitleSchema string

//go:embed report_task.sql
var reportTaskSchema string

//go:embed mcp_default.sql
var mcpDefaultSchema string

//go:embed attempt_legacy_drop.sql
var attemptLegacyDropSchema string

//go:embed alert_event.sql
var alertEventSchema string

//go:embed decision_pr.sql
var decisionPRSchema string

//go:embed report_next.sql
var reportNextSchema string

//go:embed harness_limit.sql
var harnessLimitSchema string

//go:embed decision_multi.sql
var decisionMultiSchema string

//go:embed decision_files.sql
var decisionFilesSchema string

//go:embed runner.sql
var runnerSchema string

//go:embed supervisor_hold.sql
var supervisorHoldSchema string

//go:embed usage.sql
var usageSchema string

//go:embed runner_order.sql
var runnerOrderSchema string

//go:embed event_task.sql
var eventTaskSchema string

//go:embed runner_cache.sql
var runnerCacheSchema string

//go:embed attempt_reader.sql
var attemptReaderSchema string

//go:embed account.sql
var accountSchema string

//go:embed account_spare.sql
var accountSpareSchema string

//go:embed attempt_spare.sql
var attemptSpareSchema string

//go:embed report_file.sql
var reportFileSchema string

//go:embed plan_drop.sql
var planDropSchema string

//go:embed secret.sql
var secretSchema string

//go:embed project_change.sql
var projectChangeSchema string

var migrations = []string{taskRetitleSchema, reportTaskSchema, mcpDefaultSchema, attemptLegacyDropSchema, alertEventSchema, decisionPRSchema, reportNextSchema, harnessLimitSchema, decisionMultiSchema, runnerSchema, supervisorHoldSchema, usageSchema, runnerOrderSchema, eventTaskSchema, runnerCacheSchema, attemptReaderSchema, secretSchema, planDropSchema, decisionFilesSchema, accountSchema, accountSpareSchema, attemptSpareSchema, reportFileSchema, projectChangeSchema}

const MinSchemaVersion = 28

const SchemaVersion = 52

const lastMigrating = "0.16.0"

const LockWait = 10 * time.Second

var uriPath = strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
	ErrInvalid  = errors.New("invalid")
)

type Store struct {
	db     *sql.DB
	now    func() time.Time
	home   string
	schema int
}

func Open(path string, now func() time.Time) (*Store, error) {
	if v, ok := headerVersion(path); ok && v > SchemaVersion {
		return nil, fmt.Errorf("%w: %s has schema %d, newer than this hand (%d)", ErrInvalid, path, v, SchemaVersion)
	} else if ok && v != 0 && v < MinSchemaVersion {
		return nil, tooOld(path+" has", v)
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	defer flock.Release(lock)
	if _, err := flock.Lock(lock, true); err != nil {
		return nil, err
	}
	if useTemplate {
		copyTemplate(path)
	}
	return openDatabase(path, now)
}

func openDatabase(path string, now func() time.Time) (*Store, error) {
	dsn := "file:" + uriPath.Replace(path) + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(" + strconv.FormatInt(LockWait.Milliseconds(), 10) + ")&_pragma=journal_mode(WAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, now: now, home: filepath.Dir(path)}
	if err := s.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func headerVersion(path string) (int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	b := make([]byte, 64)
	if _, err := io.ReadFull(f, b); err != nil || string(b[:16]) != "SQLite format 3\x00" {
		return 0, false
	}
	if w, err := os.Stat(path + "-wal"); err == nil && w.Size() > 0 {
		return 0, false
	}
	return int(binary.BigEndian.Uint32(b[60:64])), true
}

func tooOld(what string, v int) error {
	return fmt.Errorf("%w: %s schema %d, older than this hand reads (%d to %d); hand %s is the last release that migrates it", ErrInvalid, what, v, MinSchemaVersion, SchemaVersion, lastMigrating)
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate(ctx context.Context) error {
	var v int
	if err := s.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v == SchemaVersion {
		return nil
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := migrateTx(tx, s.home, s.stamp()); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
	return err
}

func migrateTx(tx *sql.Tx, home, now string) error {
	var v int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	switch {
	case v == SchemaVersion:
		return nil
	case v > SchemaVersion:
		return fmt.Errorf("%w: state schema %d is newer than this hand (%d)", ErrInvalid, v, SchemaVersion)
	case v != 0 && v < MinSchemaVersion:
		return tooOld("state", v)
	}
	if v == 0 {
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
		v = MinSchemaVersion
	}
	for ; v < SchemaVersion; v++ {
		step := migrations[v-MinSchemaVersion]
		if step == planDropSchema {
			if err := exportPlans(tx, home, now); err != nil {
				return fmt.Errorf("could not write the plans of %s to files, so its state is unchanged: %w; make its plans/ folder writable or free disk space, then run the command again", home, err)
			}
		}
		if _, err := tx.Exec(step); err != nil {
			return err
		}
	}
	rows, err := tx.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	broken := rows.Next()
	if err := rows.Close(); err != nil {
		return err
	}
	if broken {
		return fmt.Errorf("%w: migrating to schema %d would break a foreign key", ErrInvalid, SchemaVersion)
	}
	_, err = tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, SchemaVersion))
	return err
}

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Explain(err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return Explain(err)
	}
	return Explain(tx.Commit())
}

func (s *Store) Age(stamp string) time.Duration {
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return 0
	}
	return max(s.now().Sub(at), 0)
}

func (s *Store) stamp() string { return s.now().UTC().Format(time.RFC3339Nano) }

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
