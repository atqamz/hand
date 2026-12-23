package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/fsx"
	"github.com/atqamz/hand/internal/state"
)

const (
	HomeFile = "fleet.home"
	homeLock = ".fleet.home.lock"
)

type HomesRecord struct {
	Homes   []string `json:"homes"`
	Current string   `json:"current"`
}

func ReadHomes(home string) (HomesRecord, error) {
	path := filepath.Join(home, HomeFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return HomesRecord{}, nil
	}
	if err != nil {
		return HomesRecord{}, err
	}
	var rec HomesRecord
	if err := json.Unmarshal(b, &rec); err != nil || rec.Current == "" {
		return HomesRecord{}, nil
	}
	return rec, nil
}

func WriteHomes(home, current string) error {
	if current == "" {
		current = home
	}
	unlock, err := lockHomes(home)
	if err != nil {
		return err
	}
	defer unlock()
	rec, err := ReadHomes(home)
	if err != nil {
		return err
	}
	if rec.Current != "" && rec.Current != current && sameDir(rec.Current, current) {
		current = rec.Current
	}
	if rec.Current == current && slices.Contains(rec.Homes, current) {
		return nil
	}
	homes := make([]string, 0, len(rec.Homes)+2)
	add := func(dir string) {
		if dir != "" && !slices.Contains(homes, dir) {
			homes = append(homes, dir)
		}
	}
	for _, dir := range rec.Homes {
		add(dir)
	}
	add(rec.Current)
	add(current)
	rec.Homes, rec.Current = homes, current
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return writeSynced(filepath.Join(home, HomeFile), append(b, '\n'))
}

func lockHomes(home string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(home, homeLock), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockHeld(f, true); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = flock.Release(f) }, nil
}

func writeSynced(path string, data []byte) error {
	if err := fsx.WriteFile(path, 0o600, func(w io.Writer) error { _, err := w.Write(data); return err }); err != nil {
		return err
	}
	return fsx.SyncDir(filepath.Dir(path))
}

func RefuseCopies(id string, homes []string) error {
	for _, home := range homes {
		db := filepath.Join(home, "hand.db")
		info, err := os.Stat(db)
		switch {
		case absent(err):
			continue
		case err != nil:
			return fmt.Errorf("cannot look for a copy at %s: %v; fix that folder's access, or move the fleet", home, err)
		case !info.Mode().IsRegular():
			continue
		}
		other, err := copyID(db)
		switch {
		case err != nil:
			return fmt.Errorf("cannot read %s to tell whether it is a copy of fleet %s: %v; move or delete that file", db, id, err)
		case other == id:
			return fmt.Errorf("fleet %s is also at %s, so one of the two homes is a copy; delete one of them", id, home)
		}
	}
	return nil
}

func copyID(db string) (string, error) {
	f, _, err := readFleet(db)
	return f.ID, err
}

func readFleet(db string) (state.Fleet, bool, error) {
	st, err := state.OpenRead(db)
	if err != nil {
		var again error
		if st, again = state.OpenReadImmutable(db); again != nil {
			return state.Fleet{}, false, err
		}
	}
	defer st.Close()
	f, err := st.Fleet(context.Background())
	if errors.Is(err, state.ErrNotFound) || err != nil && strings.Contains(err.Error(), "no such table") {
		return state.Fleet{}, false, nil
	}
	return f, err == nil, err
}
