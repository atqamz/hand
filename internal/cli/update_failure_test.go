package cli_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/update"
)

func TestAFailingHourlyUpdateStaysVisibleUntilAnUpdateWorks(t *testing.T) {
	sweepFast(t)
	h := newHarness(t)
	h.ok("init")
	h.vars["PATH"] = t.TempDir()
	log := filepath.Join(t.TempDir(), "notify.log")
	fakebin.Install(t, h.vars["PATH"], "hand-notify", "notifyenv", map[string]string{"log": log})
	if err := os.WriteFile(filepath.Join(h.home, "routing.json"), []byte(`{"notify":["hand-notify"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "hand")
	if runtime.GOOS == "windows" {
		target += ".exe"
	}
	if err := fakebin.WriteExecutable(target, []byte("old hand\n")); err != nil {
		t.Fatal(err)
	}
	oldTarget := cli.UpdateHooks.Target
	cli.UpdateHooks.Target = target
	t.Cleanup(func() { cli.UpdateHooks.Target = oldTarget })
	row := func() [2]string {
		t.Helper()
		out, _, _ := h.run("doctor")
		return checkRows(t, out)["update"]
	}
	auto := func() {
		t.Helper()
		if out, errOut, code := h.run("update", "--channel", "edge", "--auto"); code == 0 {
			t.Fatalf("the update worked: %q %q", out, errOut)
		}
	}
	alerts := func() []string {
		t.Helper()
		rows, err := openStore(t, h).Alerts(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range rows {
			out = append(out, a.Kind+" "+a.Ref+" "+a.Text)
		}
		return out
	}

	h.vars["HAND_INSTALL_BASE"] = "http://127.0.0.1:1"
	lock, err := os.OpenFile(filepath.Join(h.vars["SECONDHAND_HOME"], "update.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := flock.Lock(lock, false); !ok || err != nil {
		t.Fatalf("lock = %v, %v", ok, err)
	}
	auto()
	_ = flock.Release(lock)
	if got := row(); got[0] != "" {
		t.Fatalf("an update that another one put off is a failure: %q", got)
	}

	auto()
	if got := row(); got[0] != "warn" || !strings.Contains(got[1], "2026-09-26T00:00:00Z") || !strings.Contains(got[1], "127.0.0.1:1") {
		t.Fatalf("update row = %q", got)
	}
	_, stop, errOut := startBoardLive(t, h, "127.0.0.1")
	eventually(t, func() bool { return strings.Contains(errOut(), "update: failed at 2026-09-26T00:00:00Z: ") })
	stop()
	for range 2 {
		h.advance(time.Hour)
		auto()
	}
	if got := alerts(); len(got) != 0 {
		t.Fatalf("alerts for three runs within two hours = %q", got)
	}
	h.advance(4 * time.Hour)
	auto()
	h.advance(time.Hour)
	auto()
	if got := alerts(); len(got) != 1 || !strings.HasPrefix(got[0], "update.failed update the hourly update has failed since ") || strings.Contains(got[0], "127.0.0.1") {
		t.Fatalf("alerts = %q", got)
	}
	if b, _ := os.ReadFile(log); strings.Count(string(b), "\n") != 1 || !strings.Contains(string(b), "update.failed|update|") {
		t.Fatalf("notify calls = %q", b)
	}

	h.vars["HAND_INSTALL_BASE"] = handRelease(t, "0.16.0", "edge", "0123456789ab", "")
	h.ok("update", "--channel", "edge")
	if got := row(); got[0] != "" {
		t.Fatalf("update row after an update worked = %q", got)
	}

	h.vars["HAND_INSTALL_BASE"] = "http://127.0.0.1:1"
	auto()
	h.advance(10 * time.Hour)
	auto()
	if got := alerts(); len(got) != 1 {
		t.Fatalf("alerts after two runs on both sides of a sleep = %q", got)
	}
	auto()
	if got := alerts(); len(got) != 2 {
		t.Fatalf("alerts for the next run of failures = %q", got)
	}
}

func TestWhoHearsOfAFailingUpdate(t *testing.T) {
	t.Parallel()
	stopped := errors.New("no network")
	setup := func(t *testing.T, commands ...string) (*harness, []string, func() []string, func(update.Report, error)) {
		h := newHarness(t)
		h.vars["PATH"] = t.TempDir()
		dir := t.TempDir()
		log := filepath.Join(dir, "notify.log")
		h.home = filepath.Join(dir, "home")
		if err := os.Mkdir(h.home, 0o700); err != nil {
			t.Fatal(err)
		}
		fakebin.Install(t, h.vars["PATH"], "hand-notify", "notifyenv", map[string]string{"log": log, "fail": filepath.Join(dir, "broken")})
		var homes []string
		for i, command := range commands {
			home := h.home
			if i > 0 {
				home = t.TempDir()
			}
			h.ok("--home", home, "init")
			if err := os.WriteFile(filepath.Join(home, "routing.json"), []byte(`{"notify":["hand-notify","`+command+`"]}`), 0o644); err != nil {
				t.Fatal(err)
			}
			homes = append(homes, home)
		}
		calls := func() []string {
			b, _ := os.ReadFile(log)
			return strings.Fields(strings.ReplaceAll(string(b), " ", "_"))
		}
		note := func(rep update.Report, err error) {
			cli.NoteUpdate(h.env(io.Discard, io.Discard), h.vars["SECONDHAND_HOME"], rep, err)
			h.advance(time.Hour)
		}
		return h, homes, calls, note
	}
	newer := func(t *testing.T, home string, by int) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(home, "hand.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", state.SchemaVersion+by)); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("a step that nothing retries is told after six hours, once", func(t *testing.T) {
		t.Parallel()
		_, _, calls, note := setup(t, "a")
		note(update.Report{Status: "updated", Failed: true, Failures: []string{"the board did not start"}}, cli.ErrUpdateSteps)
		for range 5 {
			note(update.Report{Status: "up to date"}, nil)
		}
		if got := calls(); len(got) != 0 {
			t.Fatalf("calls within six hours = %q", got)
		}
		for range 4 {
			note(update.Report{Status: "up to date"}, nil)
		}
		if got := calls(); len(got) != 1 {
			t.Fatalf("calls = %q", got)
		}
	})

	stamp := func(at time.Time) string { return at.UTC().Local().Format("2006-01-02 15:04") }
	feed := func(t *testing.T, h *harness) []string {
		t.Helper()
		rows, err := openStore(t, h).Alerts(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, row := range rows {
			texts = append(texts, row.Text)
		}
		return texts
	}
	step := func(at time.Time) string {
		return "a step of the hourly update failed at " + stamp(at) + " and is still open; run `hand doctor`"
	}
	failing := func(steps ...string) update.Report {
		return update.Report{Status: "up to date", Failed: true, Failures: steps}
	}

	t.Run("steps that are due together give one alert, and a later one its own", func(t *testing.T) {
		t.Parallel()
		h, _, _, note := setup(t, "a")
		first := h.env(io.Discard, io.Discard).Now()
		note(failing("the Luvus switch of x failed", "the Luvus switch of y failed"), cli.ErrUpdateSteps)
		for range 7 {
			note(update.Report{Status: "up to date"}, nil)
		}
		second := h.env(io.Discard, io.Discard).Now()
		note(failing("the Luvus switch of z failed"), cli.ErrUpdateSteps)
		for range 8 {
			note(update.Report{Status: "up to date"}, nil)
		}
		if got, want := feed(t, h), []string{step(second), step(first)}; !slices.Equal(got, want) {
			t.Fatalf("alerts = %q, want %q", got, want)
		}
	})

	t.Run("a step alert that nobody took is sent again", func(t *testing.T) {
		t.Parallel()
		_, homes, calls, note := setup(t, "a")
		broken := filepath.Join(filepath.Dir(homes[0]), "broken")
		if err := os.WriteFile(broken, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		newer(t, homes[0], 1)
		note(failing("the Luvus switch of x failed"), cli.ErrUpdateSteps)
		for range 7 {
			note(update.Report{Status: "up to date"}, nil)
		}
		if err := os.Remove(broken); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			note(update.Report{Status: "up to date"}, nil)
		}
		if got := calls(); len(got) != 3 {
			t.Fatalf("calls = %q", got)
		}
	})

	t.Run("an alert for both kinds names the date of the stopped runs", func(t *testing.T) {
		t.Parallel()
		h, _, _, note := setup(t, "a")
		note(failing("the Luvus switch of x failed"), cli.ErrUpdateSteps)
		note(update.Report{Status: "up to date"}, nil)
		since := h.env(io.Discard, io.Discard).Now()
		note(update.Report{}, stopped)
		note(update.Report{}, stopped)
		h.advance(12 * time.Hour)
		note(update.Report{}, stopped)
		note(update.Report{}, stopped)
		if got, want := feed(t, h), []string{"the hourly update has failed since " + stamp(since) + "; run `hand doctor`"}; !slices.Equal(got, want) {
			t.Fatalf("alerts = %q, want %q", got, want)
		}
	})

	t.Run("one send for each distinct command", func(t *testing.T) {
		t.Parallel()
		_, _, calls, note := setup(t, "a", "a", "b")
		for range 9 {
			note(update.Report{}, stopped)
		}
		if got := calls(); len(got) != 2 {
			t.Fatalf("calls = %q", got)
		}
	})

	t.Run("an alert that nobody took is sent again", func(t *testing.T) {
		t.Parallel()
		_, homes, calls, note := setup(t, "a")
		broken := filepath.Join(filepath.Dir(homes[0]), "broken")
		if err := os.WriteFile(broken, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		newer(t, homes[0], 1)
		for range 8 {
			note(update.Report{}, stopped)
		}
		if got := calls(); len(got) != 2 {
			t.Fatalf("calls of a command that fails = %q", got)
		}
		if err := os.Remove(broken); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			note(update.Report{}, stopped)
		}
		newer(t, homes[0], 0)
		note(update.Report{}, stopped)
		if got := calls(); len(got) != 3 {
			t.Fatalf("calls once the command works = %q", got)
		}
	})

	t.Run("an alert that one fleet took is not sent again", func(t *testing.T) {
		t.Parallel()
		h, homes, calls, note := setup(t, "a", "b")
		if err := os.WriteFile(filepath.Join(filepath.Dir(homes[0]), "broken"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		newer(t, homes[1], 1)
		for range 10 {
			note(update.Report{}, stopped)
		}
		if got := calls(); len(got) != 2 {
			t.Fatalf("calls = %q", got)
		}
		if rows, err := openStore(t, h).Alerts(context.Background()); err != nil || len(rows) != 1 {
			t.Fatalf("alerts = %v, %v", rows, err)
		}
	})
}
