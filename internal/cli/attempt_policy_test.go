package cli_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

func TestAttemptStartRefusesBelowTheMemoryFloor(t *testing.T) {
	fx := newAttemptFixture(t)
	t.Setenv("HAND_TEST_AS_HAND", "1")
	fx.start()
	fx.h.ok("task", "add", "app", "Second")
	fx.h.ok("task", "start", "t2")
	old := *cli.AvailableMemory
	t.Cleanup(func() { *cli.AvailableMemory = old })
	*cli.AvailableMemory = func() (int64, bool) { return 100, true }
	if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(`{"worker":{"min_free_mib":1000}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	start := []string{"attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2"}
	_, errOut, code := fx.h.run(start...)
	if code != 2 {
		t.Fatalf("code=%d stderr=%q, want 2", code, errOut)
	}
	for _, want := range []string{"worker.min_free_mib", "100 MiB", "1000 MiB", "live workers: a1 (t1)", "--anyway"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr=%q missing %q", errOut, want)
		}
	}
	if _, err := os.Stat(fx.h.worktree("t2-a2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("worktree created under the memory floor: %v", err)
	}
	if list := fx.h.ok("attempt", "list"); strings.Contains(list, "a2") {
		t.Fatalf("attempt started under the memory floor: %q", list)
	}
	started := fx.h.ok(append([]string{"attempt", "start", "--anyway"}, start[2:]...)...)
	if !strings.Contains(started, "status: running") {
		t.Fatalf("start with --anyway = %q", started)
	}
	if _, err := os.Stat(fx.h.worktree("t2-a2")); err != nil {
		t.Fatalf("--anyway created no worktree: %v", err)
	}
}

func TestAttemptStartMemoryFloorBoundaries(t *testing.T) {
	old := *cli.AvailableMemory
	t.Cleanup(func() { *cli.AvailableMemory = old })
	for _, tc := range []struct {
		name, routing string
		avail         int64
		ok            bool
		anyway        bool
		wantCode      int
		wantProbe     bool
	}{
		{"at floor", `{"worker":{"min_free_mib":1000}}`, 1000, true, false, 0, true},
		{"above floor", `{"worker":{"min_free_mib":1000}}`, 1500, true, false, 0, true},
		{"unknown probe", `{"worker":{"min_free_mib":1000}}`, 0, false, false, 0, true},
		{"off by default", `{}`, 0, true, false, 0, false},
		{"anyway", `{"worker":{"min_free_mib":1000}}`, 10, true, true, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			t.Setenv("HAND_TEST_AS_HAND", "1")
			if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(tc.routing), 0o644); err != nil {
				t.Fatal(err)
			}
			probed := false
			*cli.AvailableMemory = func() (int64, bool) {
				probed = true
				return tc.avail, tc.ok
			}
			args := []string{"attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief}
			if tc.anyway {
				args = append(args, "--anyway")
			}
			args = append(args, "t1")
			_, errOut, code := fx.h.run(args...)
			if code != tc.wantCode {
				t.Fatalf("code=%d stderr=%q, want %d", code, errOut, tc.wantCode)
			}
			if probed != tc.wantProbe {
				t.Errorf("memory probe called = %v, want %v", probed, tc.wantProbe)
			}
			if _, err := os.Stat(fx.h.worktree("t1-a1")); err != nil {
				t.Fatalf("worktree not created: %v", err)
			}
		})
	}
}

func TestAttemptStartRemovesDisplayOnlyWhenDisabled(t *testing.T) {
	for _, tc := range []struct {
		name, routing string
		keep          bool
	}{
		{"default", `{}`, true},
		{"display true", `{"worker":{"display":true}}`, true},
		{"display false", `{"worker":{"display":false}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			t.Setenv("HAND_TEST_AS_HAND", "1")
			fx.rt.env = append(fx.rt.env, "DISPLAY=:77", "WAYLAND_DISPLAY=wayland-77")
			if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(tc.routing), 0o644); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "env")
			dir := t.TempDir()
			fakebin.Install(t, dir, "claude", "env", map[string]string{"out": out})
			fx.h.vars["PATH"] = dir
			fx.start()
			eventually(t, func() bool { return envWritten(out) })
			env, _ := readScratchEnv(t, out)
			wantDisplay, wantWayland := ":77", "wayland-77"
			if !tc.keep {
				wantDisplay, wantWayland = "", ""
			}
			if env["DISPLAY"] != wantDisplay {
				t.Errorf("DISPLAY = %q, want %q", env["DISPLAY"], wantDisplay)
			}
			if env["WAYLAND_DISPLAY"] != wantWayland {
				t.Errorf("WAYLAND_DISPLAY = %q, want %q", env["WAYLAND_DISPLAY"], wantWayland)
			}
			sent := fx.rt.lastSent().Command
			if got := slices.Contains(sent, "--no-display"); got == tc.keep {
				t.Errorf("--no-display present = %v, keep display = %v; command %q", got, tc.keep, sent)
			}
		})
	}
}

func TestAttemptStartRefusesAtAUsageLimitAndAnotherHarnessStarts(t *testing.T) {
	fx := newAttemptFixture(t)
	t.Setenv("HAND_TEST_AS_HAND", "1")
	fx.start()
	until := fx.h.clock().Add(3*time.Hour + 20*time.Minute).UTC()
	st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.NoteAttemptLimited(context.Background(), 1, "You've hit your limit (~"+until.Format(time.RFC3339)+")", "anthropic", until); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	fx.h.ok("task", "add", "app", "Second")
	fx.h.ok("task", "start", "t2")
	claude := []string{"attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2"}
	_, errOut, code := fx.h.run(claude...)
	if code != 2 {
		t.Fatalf("code=%d stderr=%q, want 2", code, errOut)
	}
	for _, want := range []string{"claude is at its usage limit", "resets " + until.Format(time.RFC3339), "(in 3h20m)", "installed without a limit: ", "codex", "--anyway"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr=%q missing %q", errOut, want)
		}
	}
	if free := errOut[strings.Index(errOut, "installed without a limit: "):]; strings.Contains(strings.SplitN(free, ";", 2)[0], "claude") {
		t.Errorf("the limited harness is offered as free: %q", errOut)
	}
	if _, err := os.Stat(fx.h.worktree("t2-a2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("worktree created at a limit: %v", err)
	}
	other := fx.h.ok("attempt", "start", "--harness", "codex", "--model", "acme-coder-1", "--effort", "high", "--prompt-file", fx.brief, "t2")
	if !strings.Contains(other, "status: running") {
		t.Fatalf("start on another harness = %q", other)
	}
	fx.h.ok("task", "add", "app", "Third")
	fx.h.ok("task", "start", "t3")
	forced := fx.h.ok(append([]string{"attempt", "start", "--anyway"}, append(claude[2:len(claude)-1], "t3")...)...)
	if !strings.Contains(forced, "status: running") {
		t.Fatalf("start with --anyway = %q", forced)
	}
}
