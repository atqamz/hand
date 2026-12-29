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
	var newest Reading
	var written time.Time
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), prefix) || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		r, ok := readUsage(filepath.Join(dir, e.Name()))
		info, err := e.Info()
		if !ok || err != nil || !r.Reset.After(now) || r.Reset.Sub(now) > farAhead {
			continue
		}
		readings = append(readings, r)
		if at := info.ModTime(); written.IsZero() || at.After(written) || at.Equal(written) && r.Reset.After(newest.Reset) {
			newest, written = r, at
		}
	}
	if written.IsZero() {
		return Reading{}, false, nil
	}
	for _, r := range readings {
		if r.Reset.Sub(newest.Reset).Abs() <= sameWeek && r.Used > newest.Used {
			newest.Used = r.Used
		}
	}
	return newest, true, nil
}

func MarkWarned(root string, s Share) (bool, error) {
	dir := filepath.Join(root, usageDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	name := "warned." + s.Harness + "." + s.Account + "." + strconv.FormatInt(s.Until.Unix(), 10)
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, f.Close()
}
