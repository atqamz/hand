package budget

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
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
