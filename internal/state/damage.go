package state

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const damagedWords = "the database is damaged; move hand.db, hand.db-wal and hand.db-shm into a new folder and keep them, because they can hold newer data than a backup, then copy in the newest backup, which the restore points row of `hand doctor` names, as in \"Restore a backup\" of docs/update.md"

const trialWait = 1500 * time.Millisecond

func Explain(err error) error {
	var e *sqlite.Error
	if !errors.As(err, &e) {
		return err
	}
	var words string
	switch code := e.Code(); {
	case code&0xff == sqlite3.SQLITE_FULL || code == sqlite3.SQLITE_IOERR_SHMSIZE:
		words = "the disk that holds the database is full, or a size limit stops the file from growing; free some space, then look with `hand orient` at what the command already did before you run it again"
	case code&0xff == sqlite3.SQLITE_READONLY && code != sqlite3.SQLITE_READONLY_DBMOVED:
		words = "the database is read-only; make hand.db, hand.db-wal, hand.db-shm and their folder writable for this user, then look with `hand orient` at what the command already did before you run it again"
	case code&0xff == sqlite3.SQLITE_CORRUPT || code&0xff == sqlite3.SQLITE_NOTADB:
		words = damagedWords
	default:
		return err
	}
	return fmt.Errorf("%s (SQLite: %w)", words, err)
}

func (s *Store) Damage(ctx context.Context) error {
	var result string
	if err := s.db.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&result); err != nil {
		return Explain(err)
	}
	if result != "ok" {
		return fmt.Errorf("%s (SQLite: quick_check: %s)", damagedWords, strings.Join(strings.Fields(result), " "))
	}
	return nil
}

func (s *Store) TrialWrite(ctx context.Context) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return Explain(err)
	}
	defer conn.Close()
	wait := func(d time.Duration) error {
		_, err := conn.ExecContext(ctx, "PRAGMA busy_timeout = "+strconv.FormatInt(d.Milliseconds(), 10))
		return err
	}
	if err := wait(trialWait); err != nil {
		return Explain(err)
	}
	defer func() { _ = wait(LockWait) }()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return Explain(err)
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `UPDATE fleet SET name = name`)
	return Explain(err)
}
