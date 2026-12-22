package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"runtime"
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
		keysLost    bool
		readLost    bool
		turnStarts  bool
		opens       bool
		promptGone  bool
		keysGone    bool
		notes       int
		typed       int
	}{
		"not into a running turn":                     {working: true, notes: 1},
		"again after Luvus typed nothing":             {refused: true, notes: 1},
		"not again when the outcome is unknown":       {unknown: true},
		"not by a later resume, which keeps its text": {secondStops: true, notes: 1},
		"not again when typed keys get no answer":     {keysLost: true, typed: 1},
		"again when typing could not read the screen": {readLost: true, notes: 1},
		"not into a turn that starts meanwhile":       {turnStarts: true, notes: 1},
		"not into a screen that opens meanwhile":      {opens: true, notes: 1},
		"again when the prompt never reached Luvus":   {promptGone: true, notes: 1},
		"again when the keys never reached Luvus":     {keysGone: true, notes: 1},
	} {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" && (tc.promptGone || tc.keysGone) {
				t.Skip("makes Luvus unreachable by renaming a listening Unix socket")
			}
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
			var dropped, refused atomic.Bool
			rt.set(func(rt *fakeRuntime) {
				rt.screen = "❯ \n"
				if tc.working {
					rt.status = "working"
				}
				if tc.refused {
					rt.promptFail, rt.promptFails = "agent_busy", 1
				}
				if tc.turnStarts {
					rt.onRead = func() { rt.onRead = func() { rt.status = "working" } }
				}
				if tc.opens {
					rt.screens, rt.screen = []string{rt.screen}, no
				}
			})
			if tc.keysLost || tc.readLost || tc.keysGone {
				rt.srv.Handle("agent.prompt", func(params json.RawMessage) (any, error) {
					if bytes.Contains(params, []byte("[hand v1 resume]")) && !dropped.Load() {
						refused.Store(true)
						return nil, fakeuhp.Fail{Code: "agent_not_ready", Message: "no prompt input was queued"}
					}
					return rt.prompt(params)
				})
			}
			if tc.keysLost {
				rt.srv.Handle("agent.keys", func(params json.RawMessage) (any, error) {
					res, err := rt.keys(params)
					if dropped.CompareAndSwap(false, true) {
						return nil, fakeuhp.Drop
					}
					return res, err
				})
			}
			var asked atomic.Int32
			hide := func() {
				if err := os.Rename(rt.srv.Socket, rt.srv.Socket+".gone"); err != nil {
					t.Error(err)
				}
			}
			if tc.readLost || tc.keysGone {
				rt.srv.Handle("agent.read", func(params json.RawMessage) (any, error) {
					if refused.Load() && dropped.CompareAndSwap(false, true) {
						if tc.readLost {
							return nil, fakeuhp.Drop
						}
						hide()
					}
					return rt.read(params)
				})
			}
			if tc.promptGone {
				rt.srv.Handle("agent.explain", func(params json.RawMessage) (any, error) {
					asked.Add(1)
					return rt.explain(params)
				})
				rt.srv.Handle("agent.read", func(params json.RawMessage) (any, error) {
					if asked.Load() == 2 && dropped.CompareAndSwap(false, true) {
						hide()
					}
					return rt.read(params)
				})
			}
			if tc.unknown {
				rt.srv.Handle("agent.prompt", func(params json.RawMessage) (any, error) {
					if dropped.CompareAndSwap(false, true) {
						return nil, fakeuhp.Drop
					}
					return rt.prompt(params)
				})
			}
			h.run("supervisor", "send", "--text", "later")
			if tc.promptGone || tc.keysGone {
				if err := os.Rename(rt.srv.Socket+".gone", rt.srv.Socket); err != nil {
					t.Fatal(err)
				}
			}
			if tc.working || tc.turnStarts || tc.opens {
				if got := rt.prompts()[before:]; len(got) != 0 {
					t.Fatalf("typed %q into a running turn or an open screen", got)
				}
				rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "idle", "❯ \n" })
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
			if n := strings.Count(strings.Join(rt.keysSent(), ""), "you are now"); n != tc.typed {
				t.Fatalf("typed the note %d times key by key", n)
			}
			if tc.secondStops && !strings.Contains(notes[0], "you are now s3") {
				t.Fatalf("note = %q", notes[0])
			}
			sent, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.resumed"}, 10)
			if err != nil || len(sent) != tc.notes {
				t.Fatalf("supervisor.resumed = %v, %v", sent, err)
			}
			lost, err := openStore(t, h).EventsAfter(context.Background(), 0, []string{"supervisor.note_unknown"}, 10)
			if err != nil || (len(lost) == 1) != (tc.unknown || tc.keysLost) || len(lost) > 1 {
				t.Fatalf("supervisor.note_unknown = %v, %v", lost, err)
			}
		})
	}
}

func TestASwitchThatMeetsATrustScreenTypesNothing(t *testing.T) {
	setWait(t, cli.TrustGrace, 10*time.Millisecond)
	setWait(t, cli.SettleQuiet, 10*time.Millisecond)
	h, rt := newSupervisorFixture(t)
	startClaudeSupervisor(h)
	no, _ := claudeScreen(t, claudeRepository, "/home/me/app", "Opened from "+h.home)
	rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = "blocked", "❯ \n" })
	h.run("supervisor", "send", "--text", "queued")
	h.ok("supervisor", "switch", "--model", "opus", "--effort", "high")
	rt.set(func(rt *fakeRuntime) {
		rt.status = "idle"
		rt.onCreate = func(createCall) { rt.set(func(rt *fakeRuntime) { rt.screen = no }) }
	})
	before := len(rt.prompts())
	h.run("supervisor", "send", "--text", "second")
	if got := rt.prompts()[before:]; len(got) != 0 {
		t.Fatalf("typed %q into an open trust screen", got)
	}
}
