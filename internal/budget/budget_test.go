package budget

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

func env(t *testing.T) (func(string) string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return func(name string) string {
		if name == "SECONDHAND_HOME" {
			return root
		}
		return ""
	}, root
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRefusesABadFile(t *testing.T) {
	getenv, root := env(t)
	if entries, err := Load(getenv); entries != nil || err != nil {
		t.Fatalf("no file: %v %v", entries, err)
	}
	for _, c := range []struct {
		text string
		want []Entry
	}{
		{"\ufeff{\"claude\":{\"default\":20,\"work\":20.5}}", []Entry{{Harness, "default", 20}, {Harness, "work", 20.5}}},
		{`{"claude":{"work":100}}`, []Entry{{Harness, "work", 100}}},
		{`{}`, nil},
		{``, nil},
		{`[]`, nil},
		{`{"codex":{"work":20}}`, nil},
		{`{"claude":20}`, nil},
		{`{"claude":{"work":0}}`, nil},
		{`{"claude":{"work":-5}}`, nil},
		{`{"claude":{"work":150}}`, nil},
		{`{"claude":{"work":"20"}}`, nil},
		{`{"claude":{"work":null}}`, nil},
		{`{"claude":{"Work":20}}`, nil},
		{`{"claude":{"work":20,"work":30}}`, nil},
		{`{"claude":{"work":20},"claude":{"work":30}}`, nil},
	} {
		write(t, filepath.Join(root, File), c.text)
		entries, err := Load(getenv)
		good := c.want != nil || c.text == `{}`
		if good != (err == nil) || !slices.Equal(entries, c.want) || err != nil && !errors.Is(err, state.ErrInvalid) {
			t.Errorf("%q: %v %v", c.text, entries, err)
		}
	}
}

func TestSetKeepsTheOtherEntries(t *testing.T) {
	getenv, root := env(t)
	write(t, filepath.Join(root, "accounts.json"), `{"claude":{"work":"`+filepath.ToSlash(filepath.Join(root, "work"))+`"}}`)
	for _, step := range []func() error{
		func() error { return Set(getenv, Harness, "", 20) },
		func() error { return Set(getenv, Harness, "work", 30) },
		func() error { return Set(getenv, Harness, "work", 40) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := Load(getenv)
	if want := []Entry{{Harness, "default", 20}, {Harness, "work", 40}}; err != nil || !slices.Equal(entries, want) {
		t.Fatalf("%v %v", entries, err)
	}
	for _, err := range []error{Set(getenv, Harness, "other", 20), Set(getenv, Harness, "work", 0), Set(getenv, "codex", "work", 20)} {
		if err == nil {
			t.Error("Set took a wrong value")
		}
	}
	if err := Remove(getenv, Harness, "default"); err != nil {
		t.Fatal(err)
	}
	if entries, _ := Load(getenv); !slices.Equal(entries, []Entry{{Harness, "work", 40}}) {
		t.Fatalf("after Remove: %v", entries)
	}
	faulty := `{"claude":{"work":150}}`
	write(t, filepath.Join(root, File), faulty)
	if Set(getenv, Harness, "work", 20) == nil || Remove(getenv, Harness, "work") == nil {
		t.Error("a faulty file was written over")
	}
	if b, _ := os.ReadFile(filepath.Join(root, File)); string(b) != faulty {
		t.Errorf("the faulty file became %s", b)
	}
}

func TestReadTakesTheHighestOfTheCurrentWeek(t *testing.T) {
	_, root := env(t)
	now := time.Now().Truncate(time.Second)
	reset := now.Add(48 * time.Hour)
	record := func(account, session string, used float64, reset time.Time) {
		t.Helper()
		if err := Record(root, account, session, Reading{used, reset}, now); err != nil {
			t.Fatal(err)
		}
	}
	read := func(at time.Time) (float64, bool) {
		t.Helper()
		r, ok, err := Read(root, "work", at)
		if err != nil {
			t.Fatal(err)
		}
		return r.Used, ok
	}
	age := func(session string, by time.Duration) {
		t.Helper()
		if err := os.Chtimes(filepath.Join(root, usageDir, "claude.work."+session+".json"), now.Add(-by), now.Add(-by)); err != nil {
			t.Fatal(err)
		}
	}
	record("work", "idle", 40, reset)
	age("idle", time.Hour)
	record("work", "idle", 40, reset)
	if info, err := os.Stat(filepath.Join(root, usageDir, "claude.work.idle.json")); err != nil || now.Sub(info.ModTime()) < 30*time.Minute {
		t.Errorf("a repeated number rewrote the file: %v %v", info, err)
	}
	record("work", "late", 30, reset.Add(time.Second))
	record("work-2", "other", 90, reset)
	record("", "own", 80, reset)
	if used, ok := read(now); !ok || used != 40 {
		t.Errorf("late lower number: %v %v", used, ok)
	}
	record("work", "late", 55, reset)
	if used, ok := read(now); !ok || used != 55 {
		t.Errorf("higher number: %v %v", used, ok)
	}
	if used, ok := read(reset.Add(time.Minute)); ok {
		t.Errorf("an ended week still counts: %v", used)
	}
	record("work", "next", 3, reset.Add(week))
	if used, ok := read(reset.Add(-time.Minute)); !ok || used != 3 {
		t.Errorf("the next week: %v %v", used, ok)
	}
	record("work", "far", 1, now.Add(30*24*time.Hour))
	if used, ok := read(reset.Add(-time.Minute)); !ok || used != 3 {
		t.Errorf("a reset a month ahead hid the week: %v %v", used, ok)
	}
	for _, session := range []string{"", "../x", "a.b"} {
		if Record(root, "work", session, Reading{1, reset}, now) == nil {
			t.Errorf("session %q was taken", session)
		}
	}
	age("idle", usageKept+time.Hour)
	record("work", "sweeps", 4, reset.Add(week))
	if _, err := os.Stat(filepath.Join(root, usageDir, "claude.work.idle.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file of a week ago is still there: %v", err)
	}
}

func TestTheHoldEndsWhenMoreOpensThanWasUsed(t *testing.T) {
	getenv, root := env(t)
	write(t, filepath.Join(root, File), `{"claude":{"work":20}}`)
	write(t, filepath.Join(root, "accounts.json"), `{"claude":{"work":"`+filepath.ToSlash(filepath.Join(root, "work"))+`"}}`)
	midweek, weekend := at(time.UTC, 9, 30, 14, 0), at(time.UTC, 10, 3, 10, 0)
	for i, c := range []struct {
		name       string
		used       float64
		reset, now time.Time
		held       bool
		opens      time.Time
		status     string
	}{
		{"the next day", 50, midweek, at(time.UTC, 9, 25, 12, 0), true, at(time.UTC, 9, 28, 0, 0), "50% used, 48% open: held until Mon 00:00 (68% opens)"},
		{"two days on", 70, midweek, at(time.UTC, 9, 25, 12, 0), true, at(time.UTC, 9, 29, 0, 0), "70% used, 48% open: held until Tue 00:00 (88% opens)"},
		{"the whole week used", 100, midweek, at(time.UTC, 9, 29, 12, 0), true, midweek, "100% used, 88% open: held until Wed 14:00 (8% opens)"},
		{"a reset on a saturday opens nothing", 100, weekend, at(time.UTC, 10, 2, 12, 0), true, at(time.UTC, 10, 5, 0, 0), "100% used, 100% open: held until Mon 00:00 (20% opens)"},
		{"a new week on a saturday", 100, weekend, at(time.UTC, 10, 3, 12, 0), true, at(time.UTC, 10, 5, 0, 0), "0% used, 0% open: held until Mon 00:00 (20% opens)"},
		{"a new week on a workday", 100, midweek, at(time.UTC, 9, 30, 15, 0), false, time.Time{}, "no reading yet, not held"},
		{"below the share", 47, midweek, at(time.UTC, 9, 25, 12, 0), false, time.Time{}, "47% of the week used, 48% open until Mon 00:00"},
	} {
		dir := filepath.Join(root, usageDir)
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := Record(root, "work", "s"+string(rune('a'+i)), Reading{c.used, c.reset}, c.now); err != nil {
			t.Fatal(err)
		}
		s, held, err := Held(getenv, Harness, "work", c.now)
		if err != nil || held != c.held || !s.Opens.Equal(c.opens) || s.Status() != c.status {
			t.Errorf("%s: held %v until %s, %q, %v", c.name, held, s.Opens, s.Status(), err)
		}
	}
	if _, held, err := Held(getenv, "codex", "work", midweek); held || err != nil {
		t.Errorf("codex: %v %v", held, err)
	}
}

func TestALateLowerNumberDoesNotOpenAHeldShare(t *testing.T) {
	getenv, root := env(t)
	write(t, filepath.Join(root, File), `{"claude":{"default":20}}`)
	reset, now := at(time.UTC, 9, 30, 14, 0), at(time.UTC, 9, 25, 12, 0)
	for i, used := range []float64{50, 40, 47} {
		if err := Record(root, "", "s"+string(rune('a'+i)), Reading{used, reset.Add(time.Duration(i) * time.Second)}, now); err != nil {
			t.Fatal(err)
		}
		if s, held, err := Held(getenv, Harness, "", now); !held || err != nil || s.Used != 50 {
			t.Errorf("after %v%%: %+v %v %v", used, s, held, err)
		}
	}
}

func TestTwoReadingsAtOnceKeepTheHigher(t *testing.T) {
	_, root := env(t)
	now := time.Now()
	reset := now.Add(48 * time.Hour)
	for round := range 20 {
		session := "s" + string(rune('a'+round))
		var wg sync.WaitGroup
		for _, used := range []float64{10, 60, 20, 50, 30, 40} {
			wg.Go(func() {
				if err := Record(root, "work", session, Reading{used, reset}, now); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if r, ok := readUsage(filepath.Join(root, usageDir, "claude.work."+session+".json")); !ok || r.Used != 60 {
			t.Fatalf("round %d kept %v %v", round, r.Used, ok)
		}
	}
}

func TestAWarningIsStoredBeforeItsMarkAndOnceForAPiece(t *testing.T) {
	_, root := env(t)
	until := at(time.UTC, 9, 30, 14, 0)
	calls := 0
	for _, c := range []struct {
		name   string
		until  time.Time
		err    error
		stored bool
		calls  int
	}{
		{"the store fails", until, errors.New("busy"), false, 1},
		{"the next tick", until, nil, true, 2},
		{"again", until, nil, false, 2},
		{"a reset that moved by a minute", until.Add(time.Minute), nil, false, 2},
		{"the next piece", until.Add(24 * time.Hour), nil, true, 3},
	} {
		stored, err := Warn(root, Share{Entry: Entry{Harness, "work", 20}, Until: c.until}, func() error { calls++; return c.err })
		if stored != c.stored || !errors.Is(err, c.err) || calls != c.calls {
			t.Errorf("%s: stored %v, %v, %d calls", c.name, stored, err, calls)
		}
	}
}
