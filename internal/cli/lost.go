package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/state"
)

type lostError struct{ text string }

func (e lostError) Error() string { return state.ErrNotFound.Error() + ": " + e.text }

func (e lostError) Unwrap() error { return state.ErrNotFound }

func (r *runner) namingBackup(err error) error {
	if !errors.Is(err, state.ErrNoFleet) {
		return err
	}
	if home, homeErr := resolveHome(r.env, r.home, r.getwd); homeErr == nil {
		if lost, ok := r.lostDatabase(home); ok {
			return lost
		}
	}
	return err
}

func databaseGone(home string) bool {
	fi, err := os.Stat(filepath.Join(home, "hand.db"))
	return errors.Is(err, fs.ErrNotExist) || err == nil && fi.Size() == 0
}

func (r *runner) refuseEmptyFleet() error {
	lost, ok := r.lostDatabase(r.home)
	if !ok {
		return nil
	}
	return fmt.Errorf("%w: %s. `hand init` made no new fleet. To start an empty fleet on purpose, rename %s, for example to backups.old, then run `hand init` again", state.ErrConflict, lost.text, fleet.Backups(r.home))
}

func (r *runner) databaseAt(home string) error {
	if databaseGone(home) {
		if lost, ok := r.lostDatabase(home); ok {
			return lost
		}
	}
	_, err := os.Stat(filepath.Join(home, "hand.db"))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: no hand home at %s; run `hand init`", state.ErrNotFound, home)
	}
	return err
}

func (r *runner) lostDatabase(home string) (lostError, bool) {
	db := filepath.Join(home, "hand.db")
	how := "holds no fleet"
	switch fi, err := os.Stat(db); {
	case errors.Is(err, fs.ErrNotExist):
		how = "is missing"
	case err != nil:
		return lostError{}, false
	case fi.Size() == 0:
		how = "is empty"
	}
	backup, at, ok := fleet.NewestBackup(home)
	if !ok {
		return lostError{}, false
	}
	age := max(r.env.Now().Sub(at), 0).Truncate(time.Minute)
	if age >= time.Hour {
		age = age.Truncate(time.Hour)
	}
	return lostError{fmt.Sprintf("the database of the fleet at %s %s; its newest backup is %s, made %s ago. To restore it, as in \"Restore a backup\" of docs/update.md: run `hand board stop`, then `hand watch stop` in %s, move hand.db, hand.db-wal and hand.db-shm there, those that exist, into a new folder and keep them, copy the backup to %s, run `hand open`, and start the supervisor again", home, how, backup, state.Span(age), home, db)}, true
}
