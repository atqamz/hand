package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

func TestBoardReadsTheSessionsOfAFleetInUseBeforeAnyoneAsks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake opencode is a shell script")
	}
	h := newHarness(t)
	h.ok("init")
	used, idle := h, siblingFleet(t, h)
	if field(used.ok("init"), "id") < field(idle.ok("init"), "id") {
		used, idle = idle, used
	}
	for _, s := range []struct {
		h       *harness
		session string
		end     bool
	}{{used, "ses_live", false}, {idle, "ses_ended", true}} {
		st, err := state.Open(filepath.Join(s.h.home, "hand.db"), s.h.clock)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		sup, err := st.AddSupervisor(context.Background(), state.SupervisorSpec{Harness: "opencode", Model: "m", Effort: "low", Argv: []string{"opencode"}, Session: s.session})
		if err != nil {
			t.Fatal(err)
		}
		if s.end {
			if _, err := st.SupervisorRunning(context.Background(), sup.ID, state.Terminal{ServerGeneration: "1", TerminalID: "t", PaneID: "p", PID: 1, StartMarker: "m"}); err != nil {
				t.Fatal(err)
			}
			if _, err := st.EndSupervisor(context.Background(), sup.ID, state.AttemptExited, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	dir := t.TempDir()
	if err := fakebin.WriteExecutable(filepath.Join(dir, "opencode"), []byte("#!/bin/sh\necho \"$@\" >> \"$(dirname \"$0\")/called\"\n"+opencodeExport+"\n")); err != nil {
		t.Fatal(err)
	}
	h.vars["PATH"] = dir + ":/usr/bin:/bin"
	called := func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "called"))
		return string(b)
	}
	_, stop := startBoard(t, h, "127.0.0.1")
	eventually(t, func() bool { return strings.Contains(called(), "ses_live") })
	stop()
	if strings.Contains(called(), "ses_ended") {
		t.Fatalf("the board read a fleet that is not in use: %q", called())
	}
}
