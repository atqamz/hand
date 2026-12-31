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

func TestAFailedReadKeepsTheStartFormAndStartsNothing(t *testing.T) {
	reload := func(h *heldWindow) { h.app.Reload() }
	poll := func(h *heldWindow) { h.poll() }
	at := func(_ *heldWindow, look func()) { look() }
	for name, tc := range map[string]struct {
		waits bool
		read  func(h *heldWindow)
		over  func(h *heldWindow, look func())
	}{
		"a failed read":             {false, reload, at},
		"a failed read, work waits": {true, reload, at},
		"a failed poll":             {false, poll, at},
		"a failed poll, work waits": {true, poll, at},
		"a read that brings nothing new": {false, reload, func(h *heldWindow, look func()) {
			h.f.fail, h.f.statusSame = nil, true
			h.poll()
			h.tt.Frame()
			look()
			h.f.statusSame = false
		}},
		"the read after it": {false, reload, func(h *heldWindow, look func()) {
			h.f.fail = nil
			posted := queued(h.app)
			answer := unanswered(h.t, h.f, posted, h.app.Reload)
			h.tt.Frame()
			look()
			answer()
			pumpUntil(h.t, posted, func() bool { return !h.app.Loading })
			h.app.Post = nil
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
				rows := func(when string) {
					t.Helper()
					if width < kit.BoardWidth {
						h.click("Needs")
						defer h.click("Chat")
					}
					if _, ok := h.startRowAt(); !ok {
						t.Errorf("%s: no start row in %q", when, brief(h.tt))
					}
					for _, n := range h.app.Status.Needs.Items {
						if n.Kind != "nosup" {
							h.row(n)
						}
					}
				}
				waiting, worst := desktop.ListWaits(h.app)
				h.chooseHigh()
				h.tabTo(startPress)
				h.f.fail = errStopped
				tc.read(h)
				h.tt.Frame()
				tc.over(h, func() {
					h.open("nosup:")
					says := 1
					if h.app.Err != "" {
						says++
					}
					if n := countNode(t, h.tt, "The board could not be read"); n != says {
						t.Errorf("the reason is there %d times, want %d: once in the form", n, says)
					}
					for _, key := range []ui.Key{ui.KeyEnter, ui.KeySpace} {
						h.wait()
						h.press(key)
						h.open("nosup:")
					}
					h.click(startPress)
					h.wait()
					h.starts("over an old status", 0)
					if h.app.BusyAction != "" {
						t.Errorf("over an old status %q runs", h.app.BusyAction)
					}
					if n, w := desktop.ListWaits(h.app); n != waiting || w != worst {
						t.Errorf("the list counts %d, worst %q, want %d, %q", n, w, waiting, worst)
					}
					rows("over an old status")
				})
				h.f.fail = nil
				h.clock.Advance(4 * desktop.FocusedRefresh)
				h.poll()
				h.wait()
				rows("after a good read")
				h.wait()
				h.click(startPress)
				h.wait()
				h.starts("after a good read", 1)
				if _, _, effort := lastStart(h.f); effort != "high" {
					t.Errorf("the start took effort %q, want the choice kept", effort)
				}
			})
		})
	}
}

func TestAFailedReadMakesNoStartRow(t *testing.T) {
	inBothThemes(t, "1100", func(t *testing.T, dark bool) {
		f := menuFixture(t, func(f *fixture) { setStatus(f, noSupervisor) })
		f.fail = errStopped
		first := opened(t, f, 1100, 760, dark)
		runs := opened(t, menuFixture(t, nil), 1100, 760, dark)
		runs.f.statusErr = errStopped
		for name, h := range map[string]*heldWindow{"the first read": first, "a supervisor ran": runs} {
			h.poll()
			h.wait()
			if _, ok := h.startRowAt(); ok || h.sees(startPress) {
				t.Errorf("%s: a start is there: %q", name, brief(h.tt))
			}
			if n, _ := desktop.ListWaits(h.app); n != h.app.Status.Needs.Waiting {
				t.Errorf("%s: the list counts %d, want %d", name, n, h.app.Status.Needs.Waiting)
			}
		}
	})
}

func TestAFailedPollOffersRetryAboveALoneStartRow(t *testing.T) {
	inBothThemes(t, "860", func(t *testing.T, dark bool) {
		h := unsupervised(t, 860, 760, dark, func(st *desktop.Status) {
			noSupervisor(st)
			st.Needs = desktop.Needs{}
		})
		h.click("Needs")
		h.f.statusErr = errStopped
		h.poll()
		h.wait()
		mustText(t, h.tt, startRow, "The board could not be read", "Retry")
	})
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
					h.open(open)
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
				h.press(ui.KeyEnter)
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

func (h *heldWindow) typeName(name string) {
	h.t.Helper()
	for _, r := range name {
		key := ui.KeyMinus
		if r == '/' {
			key = ui.KeySlash
		} else if r != '-' {
			key = ui.KeyA + ui.Key(r-'a')
		}
		h.tt.TypeKey(0, key, string(r))
		h.clock.Advance(100 * time.Millisecond)
		h.tt.Frame()
	}
}

func TestAModelNameTypedAcrossAFailedPollIsWhole(t *testing.T) {
	const pause = 1200 * time.Millisecond
	for name, tc := range map[string]struct {
		gap  time.Duration
		back bool
	}{
		"no gap":                   {0, false},
		"a gap":                    {pause, false},
		"no gap, after a good one": {0, true},
		"a gap, after a good one":  {pause, true},
	} {
		t.Run(name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				reports := []desktop.Need{reportNeed("r1"), reportNeed("r2")}
				h := opened(t, menuFixture(t, func(f *fixture) {
					setStatus(f, func(st *desktop.Status) {
						noSupervisor(st)
						st.Needs.Items, st.Needs.Waiting = reports, len(reports)
					})
					opencodeOnly(nil, true)(f)
				}), width, height, dark)
				good := func() {
					h.f.statusErr = nil
					for range 60 {
						h.poll()
						h.tt.Frame()
						if h.app.Stale == "" {
							return
						}
					}
					t.Fatal("no good read came")
				}
				h.click("opencode other model")
				h.typeName("openai/")
				h.f.statusErr = errStopped
				h.poll()
				h.tt.Frame()
				if tc.back {
					good()
				}
				for _, rest := range []string{"m", "ini-", "k", "a", "ppa"} {
					h.clock.Advance(tc.gap)
					h.tt.Frame()
					h.typeName(rest)
				}
				h.open("nosup:")
				if h.app.Draft != "" || h.f.count("ack:r1")+h.f.count("ack:r2") != 0 {
					t.Errorf("the draft is %q, read marks %v", h.app.Draft, h.f.calls)
				}
				h.tt.Key(ui.Cmd, ui.KeyA)
				h.tt.Key(ui.Cmd, ui.KeyC)
				if got := h.tt.Clipboard(); got != "openai/mini-kappa" {
					t.Errorf("the field holds %q, want the whole name", got)
				}
				good()
				h.wait()
				h.click(startPress)
				h.wait()
				if _, model, _ := lastStart(h.f); model != "openai/mini-kappa" {
					t.Errorf("the start took model %q, want the whole name", model)
				}
			})
		})
	}
}

func TestAModelNameTypedWhileASupervisorStartsElsewhereReachesNoReport(t *testing.T) {
	for name, items := range map[string][]desktop.Need{
		"one report":  {reportNeed("r1")},
		"two reports": {reportNeed("r1"), reportNeed("r2")},
	} {
		t.Run(name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := opened(t, menuFixture(t, func(f *fixture) {
					setStatus(f, func(st *desktop.Status) {
						noSupervisor(st)
						st.Needs.Items, st.Needs.Waiting = items, len(items)
					})
					opencodeOnly(nil, true)(f)
				}), width, height, dark)
				h.click("opencode other model")
				h.typeName("deep")
				st := h.f.status[fleetID]
				st.Supervisor = &desktop.Supervisor{Ref: "s2", Harness: "opencode", Status: "running", Live: true}
				st.ComposerHint = ""
				h.f.status[fleetID] = st
				h.poll()
				h.tt.Frame()
				if h.sees(startPress) {
					t.Fatalf("the form is still there: %q", brief(h.tt))
				}
				was := desktop.RailOpen(h.app)
				for _, letter := range "seek-chat" {
					h.clock.Advance(250 * time.Millisecond)
					h.tt.Frame()
					h.typeName(string(letter))
				}
				h.open(was)
				if n := h.f.count("ack:r1") + h.f.count("ack:r2"); n != 0 || h.app.Screen != desktop.BoardScreen || h.app.Draft != "" {
					t.Errorf("%d reports marked read, page %v, draft %q", n, h.app.Screen, h.app.Draft)
				}
			})
		})
	}
}

const unlistedModel = "claude-custom-1"

func lastRan(ref, harness, model, effort string, list bool) func(f *fixture) {
	return func(f *fixture) {
		setStatus(f, func(st *desktop.Status) {
			endedSupervisor(st)
			st.Supervisor.Ref, st.Supervisor.Harness, st.Supervisor.Model, st.Supervisor.Effort = ref, harness, model, effort
		})
		ms := firstRunModels()
		ms.Current = harness
		for i := range ms.Harnesses {
			if m := &ms.Harnesses[i]; m.Name == harness {
				m.Model, m.Effort = model, effort
				if !list {
					m.Groups = nil
				}
			}
		}
		f.models[fleetID] = ms
	}
}

func TestTheStartFormOffersTheLastModelTheBoardDoesNotList(t *testing.T) {
	for name, tc := range map[string]struct {
		harness, effort string
		list            bool
		another         string
	}{
		"beside a list":           {"claude", "high", true, "Opus 5.5 · opus"},
		"without a list":          {"claude", "high", false, ""},
		"opencode, beside a list": {"opencode", "high", true, "default"},
	} {
		t.Run(name, func(t *testing.T) {
			inBothThemes(t, "1100", func(t *testing.T, dark bool) {
				h := opened(t, menuFixture(t, lastRan("s1", tc.harness, unlistedModel, tc.effort, tc.list)), 1100, 760, dark)
				if tc.list {
					mustText(t, h.tt, unlistedModel)
					for _, label := range []string{unlistedModel, tc.another, tc.another, unlistedModel} {
						h.click(label)
						h.wait()
					}
				} else {
					h.click(tc.harness + " model")
					h.tt.Key(ui.Cmd, ui.KeyA)
					h.tt.Key(ui.Cmd, ui.KeyC)
					if got := h.tt.Clipboard(); got != unlistedModel {
						t.Errorf("the Model field holds %q, want %q", got, unlistedModel)
					}
				}
				h.click(startPress)
				h.wait()
				if name, model, effort := lastStart(h.f); name != tc.harness || model != unlistedModel || effort != tc.effort {
					t.Errorf("the start took %q %q %q, want %q %q %q", name, model, effort, tc.harness, unlistedModel, tc.effort)
				}
			})
		})
	}
}

func TestTheStartFormShowsTheModelItKeepsWhenAnotherSupervisorRan(t *testing.T) {
	for _, ran := range []string{"sonnet", "claude-other-2"} {
		t.Run(ran, func(t *testing.T) {
			inBothThemes(t, "1100", func(t *testing.T, dark bool) {
				h := opened(t, menuFixture(t, lastRan("s1", "claude", unlistedModel, "high", true)), 1100, 760, dark)
				lastRan("s2", "claude", ran, "high", true)(h.f)
				h.poll()
				h.wait()
				mustText(t, h.tt, "s2", unlistedModel)
				h.click(startPress)
				h.wait()
				if _, model, _ := lastStart(h.f); model != unlistedModel {
					t.Errorf("the start took model %q, want %q as shown", model, unlistedModel)
				}
			})
		})
	}
}

func TestAFailedPollKeepsTheOpenHarnessList(t *testing.T) {
	eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := unsupervised(t, width, height, dark, noSupervisor)
		h.click("claude")
		h.f.statusErr = errStopped
		h.poll()
		h.tt.Frame()
		h.press(ui.KeyDown)
		h.press(ui.KeyEnter)
		h.wait()
		h.open("nosup:")
		if !h.sees("codex") || h.sees("claude") {
			t.Errorf("Enter did not choose the harness: %q", brief(h.tt))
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

func TestScenesNoSupervisorTheLastModelIsNotListed(t *testing.T) {
	const name = "228-no-supervisor-unlisted-model-1100x760"
	inBothThemes(t, name, func(t *testing.T, dark bool) {
		h := opened(t, menuFixture(t, lastRan("s1", "claude", unlistedModel, "high", true)), windowWidth, windowHeight, dark)
		h.wait()
		mustText(t, h.tt, startRow, startPress)
		shot(t, h.tt, name+"-"+theme(dark))
	})
}
