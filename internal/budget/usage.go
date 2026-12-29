package budget

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/fsx"
)

const (
	usageDir  = "usage"
	sameWeek  = time.Minute
	usageKept = week
	farAhead  = week + 24*time.Hour
)

var sessionName = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

type Reading struct {
	Used  float64
	Reset time.Time
}

type usageFile struct {
	Used  *float64 `json:"used"`
	Reset int64    `json:"resets_at"`
}

func readUsage(path string) (Reading, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Reading{}, false
	}
	var f usageFile
	if json.Unmarshal(b, &f) != nil || f.Used == nil || *f.Used < 0 || f.Reset <= 0 {
		return Reading{}, false
	}
	return Reading{*f.Used, time.Unix(f.Reset, 0)}, true
}

func Record(root, account, session string, r Reading, now time.Time) error {
	account = named(account)
	if !validName(account) || !sessionName.MatchString(session) || r.Used < 0 || math.IsInf(r.Used, 0) || r.Reset.Unix() <= 0 {
		return errors.New("not a usage reading")
	}
	dir := filepath.Join(root, usageDir)
	path := filepath.Join(dir, Harness+"."+account+"."+session+".json")
	unlock, err := locked(root)
	if err != nil {
		return err
	}
	defer unlock()
	if old, ok := readUsage(path); ok && old.Reset.Sub(r.Reset).Abs() <= sameWeek && old.Used >= r.Used {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sweep(dir, now)
	b, err := json.Marshal(usageFile{&r.Used, r.Reset.Unix()})
	if err != nil {
		return err
	}
	return fsx.WriteFile(path, 0o600, func(w io.Writer) error {
		_, err := w.Write(b)
		return err
	})
}

func sweep(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) > usageKept {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func Read(root, account string, now time.Time) (Reading, bool, error) {
	dir := filepath.Join(root, usageDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return Reading{}, false, nil
	}
	if err != nil {
		return Reading{}, false, err
	}
	prefix := Harness + "." + named(account) + "."
	var readings []Reading
	var newest, past Reading
	var written time.Time
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), prefix) || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		r, ok := readUsage(filepath.Join(dir, e.Name()))
		info, err := e.Info()
		if !ok || err != nil || r.Reset.Sub(now) > farAhead {
			continue
		}
		if !r.Reset.After(now) {
			if r.Reset.After(past.Reset) && now.Sub(r.Reset) < week {
				past = r
			}
			continue
		}
		readings = append(readings, r)
		if at := info.ModTime(); written.IsZero() || at.After(written) || at.Equal(written) && r.Reset.After(newest.Reset) {
			newest, written = r, at
		}
	}
	if written.IsZero() {
		return past, false, nil
	}
	for _, r := range readings {
		if r.Reset.Sub(newest.Reset).Abs() <= sameWeek && r.Used > newest.Used {
			newest.Used = r.Used
		}
	}
	return newest, true, nil
}

func Warn(root string, s Share, store func() error) (stored bool, err error) {
	unlock, err := locked(root)
	if err != nil {
		return false, err
	}
	defer unlock()
	dir := filepath.Join(root, usageDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	prefix := "warned." + s.Harness + "." + s.Account + "."
	for _, e := range entries {
		text, ok := strings.CutPrefix(e.Name(), prefix)
		if until, err := strconv.ParseInt(text, 10, 64); ok && err == nil && SamePiece(time.Unix(until, 0), s.Until) {
			return false, nil
		}
	}
	if err := store(); err != nil {
		return false, err
	}
	return true, os.WriteFile(filepath.Join(dir, prefix+strconv.FormatInt(s.Until.Unix(), 10)), nil, 0o600)
}

func SamePiece(a, b time.Time) bool { return a.Sub(b).Abs() <= sameWeek }
