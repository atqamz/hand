package cli_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
)

func TestAHeldResumeNoteIsSentAtMostOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		working     bool
		refused     bool
		unknown     bool
		secondStops bool
		notes       int
	}{
		"not into a running turn":                     {working: true, notes: 1},
		"again after Luvus typed nothing":             {refused: true, notes: 1},
		"not again when the outcome is unknown":       {unknown: true},
		"not by a later resume, which keeps its text": {secondStops: true, notes: 1},
	} {
		t.Run(name, func(t *testing.T) {
			setWait(t, cli.TrustGrace, 10*time.Millisecond)
			setWait(t, cli.SettleQuiet, 10*time.Millisecond)
			h, rt := newSupervisorFixture(t)
			startClaudeSupervisor(h)
			no, _ := claudeScreen(t, claudeRepository, "/home/me/app", "Opened from "+h.home)
			rt.srv.SetGeneration("gen-2")
			rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "idle", no })
			has(t, "resume", h.ok("supervisor", "resume"), "not pressed")
			if tc.secondStops {
				h.ok("supervisor", "stop")
				rt.set(func(rt *fakeRuntime) { rt.screen = "❯ \n" })
				h.ok("supervisor", "resume")
			}
			before := len(rt.prompts())
			var dropped atomic.Bool
			rt.set(func(rt *fakeRuntime) {
				rt.screen = "❯ \n"
				if tc.working {
					rt.status = "working"
				}
				if tc.refused {
					rt.promptFail, rt.promptFails = "agent_busy", 1
				}
			})
			if tc.unknown {
				rt.srv.Handle("agent.prompt", func(params json.RawMessage) (any, error) {
					if dropped.CompareAndSwap(false, true) {
						return nil, fakeuhp.Drop
					}
					return rt.prompt(params)
				})
			}
			h.run("supervisor", "send", "--text", "later")
			if tc.working {
				if got := rt.prompts()[before:]; len(got) != 0 {
					t.Fatalf("typed %q into a running turn", got)
				}
				rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
			}
			startWatch(t, &attemptFixture{h: h, rt: rt}, "--every", "30ms")
			eventually(t, func() bool { return slices.Contains(rt.prompts(), "later") })
			want := explains(rt) + 8
			eventually(t, func() bool { return explains(rt) >= want })
			var notes []string
			for _, p := range rt.prompts() {
				if isResumeNote(p) {
					notes = append(notes, p)
				}
			}
			if len(notes) != tc.notes || tc.notes == 1 && !strings.Contains(notes[0], "Before repeating") || rt.prompts()[len(rt.prompts())-1] != "later" {
				t.Fatalf("prompts = %q", rt.prompts())
			}
			if tc.secondStops && !strings.Contains(notes[0], "you are now s3") {
				t.Fatalf("note = %q", notes[0])
			}
			sent, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.resumed"}, 10)
			if err != nil || len(sent) != tc.notes {
				t.Fatalf("supervisor.resumed = %v, %v", sent, err)
			}
		})
	}
}
