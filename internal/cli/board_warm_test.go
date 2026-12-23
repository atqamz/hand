package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

func countedOpencode(t *testing.T, h *harness) func() string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake opencode is a shell script")
	}
	dir := t.TempDir()
	if err := fakebin.WriteExecutable(filepath.Join(dir, "opencode"), []byte("#!/bin/sh\necho \"$@\" >> \"$(dirname \"$0\")/called\"\n"+opencodeExport+"\n")); err != nil {
		t.Fatal(err)
	}
	h.vars["PATH"] = dir + ":/usr/bin:/bin"
	return func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "called"))
		return string(b)
	}
}

func TestBoardReadsTheSessionsOfAFleetInUseBeforeAnyoneAsks(t *testing.T) {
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
	called := countedOpencode(t, h)
	_, stop := startBoard(t, h, "127.0.0.1")
	eventually(t, func() bool { return strings.Contains(called(), "ses_live") })
	stop()
	if strings.Contains(called(), "ses_ended") {
		t.Fatalf("the board read a fleet that is not in use: %q", called())
	}
}

func TestBoardRecordsOneTakeoverAfterAReboot(t *testing.T) {
	h := newHarness(t)
	h.ok("init")
	called := countedOpencode(t, h)
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.AddSupervisor(context.Background(), state.SupervisorSpec{Harness: "opencode", Model: "m", Effort: "low", Argv: []string{"opencode"}, Session: "ses_live"}); err != nil {
		t.Fatal(err)
	}
	asHost(t, "desk", "boot-b")
	putMarker(t, h, "desk", "boot-a", time.Second)
	read, judged, claimed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	*cli.HostIdentity = func() (string, string) {
		pair := judged
		switch n := calls.Add(1); n {
		case 2:
			close(judged)
		case 3, 4:
			pair = claimed
			if n == 4 {
				close(claimed)
			}
		}
		select {
		case <-pair:
		case <-read:
		}
		return "desk", "boot-b"
	}
	release := sync.OnceFunc(func() { close(read) })
	defer release()
	_, stop := startBoard(t, h, "127.0.0.1")
	eventually(t, func() bool { return strings.Contains(called(), "ses_live") })
	release()
	eventually(t, func() bool { return eventCount(t, h.home, "fleet.took_over") > 0 })
	stop()
	if n := eventCount(t, h.home, "fleet.took_over"); n != 1 {
		t.Fatalf("the start of the board recorded %d takeovers, want 1", n)
	}
}
