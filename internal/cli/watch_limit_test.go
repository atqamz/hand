package cli_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

func limitWakes(fx *attemptFixture) []string {
	var wakes []string
	for _, p := range fx.rt.prompts() {
		if strings.Contains(p, "\nlimit.reset ") {
			wakes = append(wakes, p)
		}
	}
	return wakes
}

func TestWatchWakesTheSupervisorOnceWhenALimitResetsAlsoAfterARestart(t *testing.T) {
	fx, _ := stallFleet(t, `,"stall":"off"`)
	fx.start()
	fx.h.ok("task", "add", "app", "Second")
	fx.h.ok("task", "start", "t2")
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2")
	until := fx.h.clock().Add(3 * time.Hour)
	st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
	if err != nil {
		t.Fatal(err)
	}
	for id := int64(1); id <= 2; id++ {
		if err := st.NoteAttemptLimited(context.Background(), id, "You've hit your limit · resets 3am (UTC) (~"+until.Format(time.RFC3339)+")", "anthropic", until); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.Close()
	stop := startWatch(t, fx, "--every", "30ms")
	stallTick(t, fx)
	if got := limitWakes(fx); len(got) != 0 {
		t.Fatalf("wake before the reset: %q", got)
	}
	fx.h.advance(3*time.Hour + time.Minute)
	want := "[hand v1 wake]\nlimit.reset claude (anthropic) reset at " + until.Format(time.RFC3339) + ": waiting a1 (continues by itself), a2 (continues by itself)"
	eventually(t, func() bool { return len(limitWakes(fx)) >= 1 })
	stop()
	stop = startWatch(t, fx, "--every", "30ms")
	defer stop()
	stallTick(t, fx)
	if got := limitWakes(fx); len(got) != 1 || !strings.HasPrefix(got[0], want) {
		t.Fatalf("limit wakes = %q, want one starting %q", got, want)
	}
	if n := strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",limit.reset,"); n != 1 {
		t.Fatalf("%d limit.reset events", n)
	}
}

func TestWatchRecordsTheSameLimitBannerAgainAfterItsResetPassed(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	stop := startWatch(t, fx)
	defer stop()
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = claudeLimit })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool { return woken(fx, "attempt.limited") })
	fx.h.advance(24 * time.Hour)
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "working", "agent": "claude"})
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "done", "agent": "claude"})
	eventually(t, func() bool {
		return strings.Count(fx.h.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.limited,") == 2
	})
}
