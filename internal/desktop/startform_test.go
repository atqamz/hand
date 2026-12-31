package desktop_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	startRow     = "Start a supervisor"
	startPress   = "Start supervisor"
	startRefusal = "claude exited 1 before its first turn"
)

var workWaits = desktop.Need{Kind: "nosup", Title: "Work is waiting for a supervisor", Word: "NO SUPERVISOR", Tone: "wait"}

func noSupervisor(st *desktop.Status) {
	st.Supervisor, st.AgentState, st.Pill, st.Line = nil, "", "", "no supervisor"
	st.ComposerHint = "No supervisor is running; your message waits."
}

func endedSupervisor(st *desktop.Status) {
	noSupervisor(st)
	st.Supervisor = &desktop.Supervisor{Ref: "s1", Harness: "claude", Model: "sonnet", Effort: "low", Status: "stopped"}
	st.ComposerHint = "s1 stopped: done; your message waits."
}

func unsupervised(t *testing.T, width, height int, dark bool, change func(*desktop.Status)) *heldWindow {
	t.Helper()
	f := menuFixture(t, func(f *fixture) {
		setStatus(f, func(st *desktop.Status) {
			change(st)
			st.Needs.Waiting = len(st.Needs.Items)
		})
		f.models[fleetID] = firstRunModels()
	})
	tl := f.timeline[fleetID]
	tl.Live, tl.Working = false, nil
	f.timeline[fleetID] = tl
	return opened(t, f, width, height, dark)
}

func (h *heldWindow) startRowAt() (ui.Rect, bool) {
	for _, text := range h.tt.Texts() {
		if strings.HasPrefix(text, "No supervisor: ") {
			if r, ok := h.tt.Find(text); ok && r.H > 0 {
				return r, true
			}
		}
	}
	return ui.Rect{}, false
}

func (h *heldWindow) chooseHigh() {
	h.t.Helper()
	h.click("default")
	h.click("high")
	h.wait()
}

func (h *heldWindow) starts(when string, want int) {
	h.t.Helper()
	if n := h.f.count("start:claude"); n != want {
		h.t.Fatalf("%s: %d starts, want %d", when, n, want)
	}
}

func resumeCut(t *testing.T, status, hold string) desktop.Status {
	t.Helper()
	st := resumableFixture(t).status[fleetID]
	sup := *st.Supervisor
	sup.Status, sup.ResumeHold = status, hold
	st.Supervisor = &sup
	st.Needs.Items = slices.DeleteFunc(slices.Clone(st.Needs.Items), func(n desktop.Need) bool { return n.Kind == "resume" })
	return st
}

func TestStartASupervisorIsTheFirstRowOfTheList(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(st *desktop.Status)
		row    bool
	}{
		"never started":  {noSupervisor, true},
		"ended":          {endedSupervisor, true},
		"nothing waits":  {func(st *desktop.Status) { noSupervisor(st); st.Needs = desktop.Needs{} }, true},
		"work waits":     {func(st *desktop.Status) { endedSupervisor(st); st.Needs.Items = append(st.Needs.Items, workWaits) }, true},
		"can resume":     {func(st *desktop.Status) { *st = resumableFixture(t).status[fleetID] }, false},
		"resume is cut":  {func(st *desktop.Status) { *st = resumeCut(t, "interrupted", "") }, false},
		"hold is cut":    {func(st *desktop.Status) { *st = resumeCut(t, "failed", heldReason) }, false},
		"failed, free":   {func(st *desktop.Status) { *st = resumeCut(t, "failed", "") }, true},
		"is starting":    {func(st *desktop.Status) { st.Supervisor.Status = "launching" }, false},
		"is running":     {func(*desktop.Status) {}, false},
		"held, can end":  {func(st *desktop.Status) { *st = heldFixture(t).status[fleetID] }, false},
		"no work, ended": {func(st *desktop.Status) { endedSupervisor(st); st.Needs = desktop.Needs{} }, true},
	} {
		t.Run(name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := unsupervised(t, width, height, dark, tc.change)
				if width < kit.BoardWidth {
					h.click("Needs")
				}
				row, ok := h.startRowAt()
				if ok != tc.row {
					t.Fatalf("a start row: %v, want %v in %q", ok, tc.row, brief(h.tt))
				}
				if h.tt.HasText("All clear") {
					t.Errorf("the list says all clear: %q", brief(h.tt))
				}
				if !ok {
					return
				}
				if n := countExact(h.tt, startRow); n == 0 {
					t.Errorf("no %q in %q", startRow, brief(h.tt))
				}
				for _, n := range h.app.Status.Needs.Items {
					if n.Kind != "nosup" && h.row(n).Y <= row.Y {
						t.Errorf("%s is above the start row", n.Ref)
					}
				}
			})
		})
	}
}

func TestAStartIsNotOfferedOverAStatusThatWasNotRead(t *testing.T) {
	reload := func(h *heldWindow) { h.app.Reload() }
	poll := func(h *heldWindow) { h.poll() }
	for name, tc := range map[string]struct {
		waits bool
		read  func(h *heldWindow)
		over  func(h *heldWindow, look func())
	}{
		"a failed read":             {false, reload, func(_ *heldWindow, look func()) { look() }},
		"a failed read, work waits": {true, reload, func(_ *heldWindow, look func()) { look() }},
		"a failed poll":             {false, poll, func(_ *heldWindow, look func()) { look() }},
		"a failed poll, work waits": {true, poll, func(_ *heldWindow, look func()) { look() }},
		"a read that brings nothing new": {false, reload, func(h *heldWindow, look func()) {
			h.f.fail, h.f.statusSame = nil, true
			h.poll()
			h.tt.Frame()
			look()
		}},
		"the read after it": {false, reload, func(h *heldWindow, look func()) {
			h.f.fail = nil
			answer := unanswered(h.t, h.f, queued(h.app), h.app.Reload)
			h.tt.Frame()
			look()
			answer()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := unsupervised(t, width, height, dark, func(st *desktop.Status) {
					noSupervisor(st)
					if tc.waits {
						st.Needs.Items = append([]desktop.Need{workWaits}, st.Needs.Items...)
						st.Needs.Worst = "nosup"
					}
				})
				rest := len(h.app.Status.Needs.Items)
				if tc.waits {
					rest--
				}
				if !h.sees(startPress) {
					t.Fatalf("no start before the read: %q", brief(h.tt))
				}
				if width < kit.BoardWidth {
					h.click("Needs")
				}
				offered := func(when string, want bool, waiting int) {
					t.Helper()
					if _, ok := h.startRowAt(); ok != want {
						t.Errorf("%s: a start row: %v, want %v in %q", when, ok, want, brief(h.tt))
					}
					if n, worst := desktop.ListWaits(h.app); n != waiting || tc.waits && (worst == "nosup") != want {
						t.Errorf("%s: the list counts %d, worst %q, want %d", when, n, worst, waiting)
					}
				}
				offered("before", true, rest+1)
				h.f.fail = errStopped
				tc.read(h)
				h.tt.Frame()
				tc.over(h, func() {
					offered("over the unread status", false, rest)
					for _, n := range h.app.Status.Needs.Items {
						if n.Kind != "nosup" {
							h.row(n)
						}
					}
					if width < kit.BoardWidth {
						h.click("Chat")
					}
					h.wait()
					if h.sees(startPress) {
						t.Errorf("the form still offers %q", startPress)
					}
				})
			})
		})
	}
}

func TestNoButtonStartsASupervisorAfterAFailedPoll(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*desktop.Status)
		press  func(h *heldWindow)
	}{
		{"start new", endedSupervisor, func(h *heldWindow) { h.click("Start new, same as s1") }},
		{"new session", func(st *desktop.Status) {
			endedSupervisor(st)
			st.Supervisor.Resumable = true
		}, func(h *heldWindow) {
			h.click("More")
			h.click("New session")
			h.press(ui.KeyEscape)
		}},
		{"new session beside Resume", func(st *desktop.Status) { *st = resumableFixture(t).status[fleetID] },
			func(h *heldWindow) { h.click("New session") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := unsupervised(t, width, height, dark, tc.change)
				h.f.statusErr = errStopped
				h.poll()
				h.wait()
				tc.press(h)
				h.wait()
				if n := h.f.count("control:start"); n != 0 {
					t.Fatalf("%d starts over a status that was not read", n)
				}
				h.f.statusErr = nil
				h.clock.Advance(4 * desktop.FocusedRefresh)
				h.wait()
				tc.press(h)
				h.wait()
				if n := h.f.count("control:start"); n != 1 {
					t.Errorf("%d starts after the next poll, want 1", n)
				}
			})
		})
	}
}

func TestAFailedPollKeepsTheStartFormAsItWas(t *testing.T) {
	for name, waits := range map[string]bool{"nothing waits": false, "work waits": true} {
		t.Run(name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := unsupervised(t, width, height, dark, func(st *desktop.Status) {
					noSupervisor(st)
					if waits {
						st.Needs.Items = append([]desktop.Need{workWaits}, st.Needs.Items...)
					}
				})
				failed := func(open string) {
					t.Helper()
					h.f.statusErr = errStopped
					h.poll()
					h.wait()
					h.open("")
					h.f.statusErr = nil
					h.clock.Advance(4 * desktop.FocusedRefresh)
					h.wait()
					h.open(open)
				}
				h.chooseHigh()
				failed("nosup:")
				h.click("Close")
				h.wait()
				h.open("")
				failed("")
				h.press(ui.KeyJ)
				h.wait()
				h.open("nosup:")
				h.click(startPress)
				h.wait()
				h.starts("after the next poll", 1)
				if _, _, effort := lastStart(h.f); effort != "high" {
					t.Errorf("the start took effort %q, want the choice kept", effort)
				}
			})
		})
	}
}

func TestAFailedStartSaysSoInTheCardAndKeepsTheChoices(t *testing.T) {
	eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := unsupervised(t, width, height, dark, noSupervisor)
		h.chooseHigh()
		h.f.action = &desktop.APIError{Status: 409, Code: "conflict", Message: startRefusal}
		h.click(startPress)
		h.wait()
		h.starts("a refused start", 1)
		card := h.within("The start failed", 0, float32(height))
		press, _ := h.tt.Find(startPress)
		if card.X > press.X+press.W || card.X+card.W < press.X {
			t.Errorf("the reason at %v is not in the card of %v", card, press)
		}
		mustText(t, h.tt, "The supervisor did not start", startRefusal)
		if n := countText(t, h.tt, startRefusal); n != 1 {
			t.Errorf("the reason is there %d times", n)
		}
		if _, _, effort := lastStart(h.f); effort != "high" {
			t.Fatalf("the start took effort %q", effort)
		}
		h.f.action = nil
		h.click(startPress)
		h.wait()
		h.starts("a second try", 2)
		if _, _, effort := lastStart(h.f); effort != "high" {
			t.Errorf("the second try took effort %q, want the choice kept", effort)
		}
		mustNotText(t, h.tt, startRefusal)
	})
}

func TestAStartThatRunsIsNotStartedAgain(t *testing.T) {
	eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := unsupervised(t, width, height, dark, noSupervisor)
		h.f.actionBlock, h.f.actionEntered = make(chan struct{}), make(chan struct{}, 4)
		posted := queued(h.app)
		h.click(startPress)
		waitActionEntered(t, h.f, h.app)
		h.wait()
		if !h.sees("Starting…") {
			t.Fatalf("the button does not say that the start runs: %q", brief(h.tt))
		}
		h.click("Starting…")
		h.wait()
		h.press(ui.KeyEnter)
		h.press(ui.KeySpace)
		h.wait()
		h.starts("two presses", 1)
		close(h.f.actionBlock)
		settle(t, posted)
		h.wait()
		h.starts("after the answer", 1)
	})
}

func TestASupervisorThatIsStartingEndsTheForm(t *testing.T) {
	inBothThemes(t, "1100", func(t *testing.T, dark bool) {
		h := unsupervised(t, 1100, 760, dark, noSupervisor)
		st := h.f.status[fleetID]
		st.Supervisor = &desktop.Supervisor{Ref: "s2", Harness: "claude", Status: "launching", Live: true}
		st.ComposerHint = ""
		h.f.controlStatus = &st
		h.click(startPress)
		h.wait()
		h.starts("the press", 1)
		if _, ok := h.startRowAt(); ok || h.sees(startPress) {
			t.Errorf("the form stays beside a supervisor that starts: %q", brief(h.tt))
		}
		if got := desktop.ComposerAsks(h.app); got != "Message the supervisor" {
			t.Errorf("the message field asks %q", got)
		}
	})
}

func TestWithoutASupervisorTheDraftStaysAndNothingIsSent(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(st *desktop.Status)
		asks   string
	}{
		"start":  {noSupervisor, "Start a supervisor to send a message"},
		"ended":  {endedSupervisor, "Start a supervisor to send a message"},
		"resume": {func(st *desktop.Status) { *st = resumableFixture(t).status[fleetID] }, "Resume the supervisor to send a message"},
		"cut":    {func(st *desktop.Status) { *st = resumeCut(t, "interrupted", "") }, "Resume the supervisor to send a message"},
	} {
		t.Run(name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := unsupervised(t, width, height, dark, tc.change)
				if got := desktop.ComposerAsks(h.app); got != tc.asks {
					t.Fatalf("the field asks %q, want %q", got, tc.asks)
				}
				mustText(t, h.tt, "your draft stays.")
				mustNotText(t, h.tt, "your message waits")
				h.click("Message the supervisor")
				h.tt.Type("go on")
				h.wait()
				h.tt.Key(ui.Ctrl, ui.KeyEnter)
				h.wait()
				h.click("Send")
				h.wait()
				h.app.Send()
				if h.f.count("send:"+fleetID) != 0 || h.app.Draft != "go on" {
					t.Fatalf("%d messages sent, the draft is %q", h.f.count("send:"+fleetID), h.app.Draft)
				}
				for _, read := range []struct {
					name string
					now  func()
				}{
					{"a failed read", func() {
						h.f.fail = errStopped
						h.app.Reload()
						h.f.fail = nil
					}},
					{"a failed poll", func() {
						h.app.Reload()
						h.f.statusErr = errStopped
						h.poll()
					}},
				} {
					read.now()
					h.wait()
					h.click("Send")
					h.wait()
					h.app.Send()
					if h.f.count("send:"+fleetID) != 0 || h.app.Draft != "go on" {
						t.Fatalf("after %s %d messages are sent, the draft is %q", read.name, h.f.count("send:"+fleetID), h.app.Draft)
					}
					if got := desktop.ComposerAsks(h.app); got != tc.asks {
						t.Errorf("after %s the field asks %q, want %q", read.name, got, tc.asks)
					}
					mustText(t, h.tt, "The board could not be read; your draft stays.")
					mustNotText(t, h.tt, "your message waits")
				}
				h.f.statusErr = nil
				st := h.f.status[fleetID]
				st.Supervisor = &desktop.Supervisor{Ref: "s2", Harness: "claude", Status: "running", Live: true}
				st.ComposerHint = ""
				h.f.status[fleetID] = st
				h.app.Reload()
				h.wait()
				if h.app.Draft != "go on" {
					t.Fatalf("the draft is %q after the start", h.app.Draft)
				}
				h.click("Send")
				h.wait()
				if h.f.count("send:"+fleetID) != 1 {
					t.Errorf("%d messages sent with a supervisor", h.f.count("send:"+fleetID))
				}
			})
		})
	}
}

func TestTheKeysOfTheStartFormDoNotReachTheList(t *testing.T) {
	eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
		f := menuFixture(t, func(f *fixture) {
			setStatus(f, noSupervisor)
			opencodeOnly(nil, true)(f)
		})
		h := opened(t, f, width, height, dark)
		open := desktop.RailOpen(h.app)
		if open != "nosup:" {
			t.Fatalf("%q is open", open)
		}
		h.click("opencode other model")
		h.tt.Type("openai/jk1")
		h.press(ui.KeyJ)
		h.press(ui.KeyK)
		h.press(ui.Key1)
		h.wait()
		h.open(open)
		h.tabTo("opencode")
		h.press(ui.KeyEnter)
		h.wait()
		h.open(open)
		h.press(ui.KeyEscape)
		h.wait()
		h.open(open)
		if n := h.f.count("start:opencode"); n != 0 {
			t.Fatalf("a key in the form started %d supervisors", n)
		}
		h.tabTo(startPress)
		h.press(ui.KeyEnter)
		h.wait()
		if n := h.f.count("start:opencode"); n != 1 {
			t.Errorf("Enter on the button started %d supervisors", n)
		}
		if _, model, _ := lastStart(h.f); model != "openai/jk1" {
			t.Errorf("the start took model %q, want what was typed", model)
		}
	})
}

func TestAFormThatLeavesUnderTypingKeepsTheKeysFromTheList(t *testing.T) {
	eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := opened(t, menuFixture(t, func(f *fixture) {
			setStatus(f, noSupervisor)
			opencodeOnly(nil, true)(f)
		}), width, height, dark)
		h.click("opencode other model")
		h.tt.Type("openai/x")
		h.f.statusErr = errStopped
		h.poll()
		h.tt.Frame()
		for _, key := range []ui.Key{ui.KeyA, ui.KeyJ, ui.KeyK, ui.KeyJ} {
			h.clock.Advance(700 * time.Millisecond)
			h.press(key)
			h.open("")
		}
		h.f.statusErr = nil
		h.clock.Advance(4 * desktop.FocusedRefresh)
		h.wait()
		h.open("nosup:")
		h.click(startPress)
		h.wait()
		if _, model, _ := lastStart(h.f); model != "openai/x" {
			t.Errorf("the start took model %q, want what was typed", model)
		}
	})
}

func TestAStartButtonThatJustMovedStartsNothing(t *testing.T) {
	eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := unsupervised(t, width, height, dark, noSupervisor)
		was, _ := h.tt.Find(startPress)
		h.app.SendErr = "the message was not sent"
		h.tt.Frame()
		h.tt.Frame()
		if now, _ := h.tt.Find(startPress); samePx(now.Y, was.Y) {
			t.Fatalf("the button stays at %v, so the click proves nothing", now)
		}
		h.click(startPress)
		h.wait()
		h.starts("a click right after the move", 0)
		h.click(startPress)
		h.wait()
		h.starts("a click after a second", 1)
	})
}

func TestScenesNoSupervisor(t *testing.T) {
	for _, sc := range []struct {
		name          string
		width, height int
		play          func(h *heldWindow)
	}{
		{"226-no-supervisor-1440x900", 1440, 900, func(h *heldWindow) {
			h.click("Message the supervisor")
			h.tt.Type("Look at the flaky test first")
		}},
		{"226-no-supervisor-failed-1100x760", 1100, 760, func(h *heldWindow) {
			h.chooseHigh()
			h.f.action = &desktop.APIError{Status: 409, Code: "conflict", Message: startRefusal}
			h.click(startPress)
		}},
		{"226-no-supervisor-narrow-860x760", 860, 760, func(*heldWindow) {}},
	} {
		inBothThemes(t, sc.name, func(t *testing.T, dark bool) {
			h := unsupervised(t, sc.width, sc.height, dark, noSupervisor)
			sc.play(h)
			h.wait()
			mustText(t, h.tt, startRow, startPress)
			shotSized(t, h.tt, fmt.Sprintf("%s-%s", sc.name, theme(dark)), sc.width, sc.height)
		})
	}
}
