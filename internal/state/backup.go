package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"

	sqlite "modernc.org/sqlite"
)

type backuper interface {
	NewBackup(string) (*sqlite.Backup, error)
}

func (s *Store) Backup(ctx context.Context, path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("state: backup %s: %w", path, fs.ErrExist)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("state: backup %s: %w", path, err)
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("state: backup %s: %w", path, err)
	}
	defer conn.Close()
	err = conn.Raw(func(driverConn any) error {
		b, err := driverConn.(backuper).NewBackup("file:" + uriPath.Replace(path))
		if err != nil {
			return err
		}
		finished := false
		defer func() {
			if !finished {
				_ = b.Finish()
			}
		}()
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			more, err := b.Step(256)
			if err != nil {
				return err
			}
			if !more {
				break
			}
		}
		finished = true
		return b.Finish()
	})
	if err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("state: backup %s: %w", path, err)
	}
	if err := check(ctx, path); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func check(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+uriPath.Replace(path)+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&result); err != nil {
		return fmt.Errorf("state: backup %s: %w", path, err)
	}
	if result != "ok" {
		return fmt.Errorf("state: backup %s failed integrity_check: %s", path, result)
	}
	return nil
}
