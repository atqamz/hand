package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/flock"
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
	h.advance(time.Hour)
	auto()
	if got := alerts(); len(got) != 0 {
		t.Fatalf("alerts after an hour = %q", got)
	}
	h.advance(6 * time.Hour)
	auto()
	h.advance(time.Hour)
	auto()
	if got := alerts(); len(got) != 1 || !strings.HasPrefix(got[0], "update.failed update the hourly update fails since ") || strings.Contains(got[0], "127.0.0.1") {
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
