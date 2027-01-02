package desktop_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

func finishedAt(ref, title, at, kind, target string) desktop.TaskRow {
	return desktop.TaskRow{Ref: ref, Title: title, Project: "web", Status: "done", State: "passing", FinishedAt: at,
		Delivered: &desktop.Deliverable{Ref: target, Kind: kind}}
}

func clearDay(t *testing.T) *fixture {
	t.Helper()
	f := withDocs(t, goldenFixture(t))
	f.keepNeeds = true
	setStatus(f, func(st *desktop.Status) {
		st.Needs = desktop.Needs{Cleared: "2026-11-09T11:30:00Z", ClearedToday: 4}
		st.Supervisor.Status, st.Supervisor.Live = "running", true
		st.AgentState, st.Pill, st.Line = "ready", "ready", "waiting"
	})
	tl := f.timeline[fleetID]
	tl.Working = nil
	f.timeline[fleetID] = tl
	doc := finishedAt("t11", "Write the sign-in page", "2026-11-09T01:05:00Z", "file", "reports/t1/design.md")
	doc.Delivered.Href = "/" + fleetID + "/doc/reports/t1/design.md"
	failed := finishedAt("t15", "Try the old parser", "2026-11-09T02:00:00Z", "file", "reports/t15/log.md")
	failed.Status = "failed"
	bare := finishedAt("t16", "Clean the queue", "2026-11-09T03:00:00Z", "", "")
	bare.Delivered = nil
	ts := f.tasks[fleetID]
	ts.Groups = append(slices.Clone(ts.Groups), desktop.TaskGroup{Name: "Done", Count: 7, Tasks: []desktop.TaskRow{
		doc,
		finishedAt("t12", "Fix the login redirect", "2026-11-08T17:00:00Z", "PR", "https://github.com/example/hand/pull/42"),
		finishedAt("t13", "Rename the queue", "2026-11-08T16:59:00Z", "PR", "https://github.com/example/hand/pull/41"),
		finishedAt("t14", "Publish the notes", "2026-11-09T11:00:00Z", "link", "https://example.com/notes/7/"),
		finishedAt("t17", "Move the mirror", "2026-11-09T04:00:00Z", "MR", "https://gitlab.com/example/hand/-/merge_requests/7"),
		failed, bare,
	}})
	f.tasks[fleetID] = ts
	return f
}

func clearWindow(t *testing.T, width, height int, dark bool, f *fixture) *heldWindow {
	t.Helper()
	h := opened(t, f, width, height, dark)
	if width < kit.BoardWidth {
		h.click("Needs")
	}
	h.wait()
	return h
}

func (h *heldWindow) poll() {
	h.app.Clock = h.clock
	h.app.StartRefresh()
	h.clock.Advance(desktop.FocusedRefresh)
}

func (h *heldWindow) delivered() []string {
	var out []string
	for _, text := range h.tt.Texts() {
		if strings.HasPrefix(text, "Delivered t") && strings.Contains(text, " at ") && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	return out
}

const (
	doneNotes = "Delivered t14 at 18:00: Publish the notes, example.com/notes/7"
	doneMove  = "Delivered t17 at 11:00: Move the mirror, MR !7"
	doneDoc   = "Delivered t11 at 08:05: Write the sign-in page, design.md"
	doneFix   = "Delivered t12 at 00:00: Fix the login redirect, PR #42"
)

func TestAllClearListsWhatWasDeliveredOnTheOperatorsDay(t *testing.T) {
	if !inZone(t, "Asia/Bangkok") {
		return
	}
	eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := clearWindow(t, width, height, dark, clearDay(t))
		mustText(t, h.tt, "All clear", "Cleared 4 today", "Delivered today")
		want := []string{doneNotes, doneMove, doneDoc, doneFix}
		if got := h.delivered(); !slices.Equal(got, want) {
			t.Fatalf("delivered = %q, want %q", got, want)
		}
		last := float32(-1)
		for _, label := range want {
			r, _ := h.tt.Find(label)
			if r.Y <= last || r.H < kit.Tap {
				t.Errorf("%q is at %v, under %v", label, r, last)
			}
			last = r.Y
		}
	})
}

func TestTheListOfDeliveriesSaysWhenItMayBeCutOff(t *testing.T) {
	if !inZone(t, "Asia/Bangkok") {
		return
	}
	for name, tc := range map[string]struct {
		change func(ts *desktop.Tasks)
		more   bool
	}{
		"all finished tasks are here": {func(ts *desktop.Tasks) { ts.FinishedCount = 8 }, false},
		"older ones are not here":     {func(ts *desktop.Tasks) { ts.FinishedCount = 90 }, false},
		"all here are of today": {func(ts *desktop.Tasks) {
			ts.FinishedCount = 90
			ts.Groups = []desktop.TaskGroup{{Name: "Done", Tasks: []desktop.TaskRow{
				finishedAt("t14", "Publish the notes", "2026-11-09T11:00:00Z", "link", "https://example.com/notes/7/"),
			}}}
		}, true},
		"none is here": {func(ts *desktop.Tasks) {
			ts.FinishedCount = 90
			ts.Groups = []desktop.TaskGroup{{Name: "Active", Tasks: []desktop.TaskRow{{Ref: "t2", Title: "Read the log", Status: "active", State: "working"}}}}
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				f := clearDay(t)
				ts := f.tasks[fleetID]
				tc.change(&ts)
				f.tasks[fleetID] = ts
				h := clearWindow(t, width, height, dark, f)
				if got := h.sees("More in Tasks"); got != tc.more {
					t.Fatalf("More in Tasks: %v, want %v", got, tc.more)
				}
				if tc.more {
					h.click("More in Tasks")
					if h.app.Screen != desktop.TasksScreen {
						t.Errorf("More in Tasks opens %v", h.app.Screen)
					}
				}
			})
		})
	}
}

func TestDeliveriesShowOnlyWhenAllIsClear(t *testing.T) {
	if !inZone(t, "Asia/Bangkok") {
		return
	}
	for name, change := range map[string]func(f *fixture){
		"a need waits": func(f *fixture) {
			setStatus(f, func(st *desktop.Status) { st.Needs.Items, st.Needs.Waiting = []desktop.Need{reportNeed("r1")}, 1 })
		},
		"more wait than are listed": func(f *fixture) {
			setStatus(f, func(st *desktop.Status) { st.Needs.Items, st.Needs.Waiting = nil, 3 })
		},
		"no supervisor":       func(f *fixture) { setStatus(f, noSupervisor) },
		"a supervisor starts": func(f *fixture) { setStatus(f, func(st *desktop.Status) { st.Supervisor.Status = "launching" }) },
	} {
		t.Run(name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				f := clearDay(t)
				change(f)
				h := clearWindow(t, width, height, dark, f)
				if got := h.delivered(); len(got) != 0 || h.tt.HasText("Delivered today") {
					t.Errorf("deliveries show: %q", got)
				}
				mustNotText(t, h.tt, "All clear")
			})
		})
	}
}

func TestAFailedReadIsNeitherAllClearNorADayOfDeliveries(t *testing.T) {
	if !inZone(t, "Asia/Bangkok") {
		return
	}
	for name, tc := range map[string]struct {
		fail  func(f *fixture)
		clear bool
	}{
		"the tasks":                   {func(f *fixture) { f.tasksErr = errStopped }, true},
		"the status":                  {func(f *fixture) { f.statusErr = errStopped }, false},
		"the board":                   {func(f *fixture) { f.fail = errStopped }, false},
		"the board, then nothing new": {func(f *fixture) { f.fail, f.statusSame = errStopped, true }, false},
	} {
		t.Run(name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := clearWindow(t, width, height, dark, clearDay(t))
				if len(h.delivered()) == 0 {
					t.Fatalf("nothing is delivered: %q", brief(h.tt))
				}
				tc.fail(h.f)
				if h.f.statusErr == nil {
					h.app.Reload()
				}
				if h.f.statusErr != nil || h.f.statusSame {
					h.f.fail = nil
					h.poll()
				}
				h.wait()
				if got := h.delivered(); len(got) != 0 || h.tt.HasText("Delivered today") {
					t.Errorf("deliveries show after a failed read: %q", got)
				}
				if got := h.tt.HasText("All clear"); got != tc.clear {
					t.Errorf("All clear: %v, want %v", got, tc.clear)
				}
			})
		})
	}
}

func TestADeliveryOpensWhatItNamesAndClosesBackToItsRow(t *testing.T) {
	if !inZone(t, "Asia/Bangkok") {
		return
	}
	for label, tc := range map[string]struct {
		url    string
		screen desktop.Screen
		ref    string
	}{
		doneNotes: {url: "https://example.com/notes/7/", screen: desktop.BoardScreen},
		doneMove:  {url: "https://gitlab.com/example/hand/-/merge_requests/7", screen: desktop.BoardScreen},
		doneFix:   {url: "https://github.com/example/hand/pull/42", screen: desktop.BoardScreen},
		doneDoc:   {screen: desktop.DocScreen, ref: "reports/t1/design.md"},
	} {
		t.Run(strings.Fields(label)[1], func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := clearWindow(t, width, height, dark, clearDay(t))
				h.tabTo(label)
				h.press(ui.KeyEnter)
				h.tt.Frame()
				if h.app.Screen != tc.screen || h.app.Ref != tc.ref {
					t.Fatalf("%v %q is open, want %v %q", h.app.Screen, h.app.Ref, tc.screen, tc.ref)
				}
				if tc.url != "" {
					if got := h.tt.OpenedURLs(); !slices.Equal(got, []string{tc.url}) {
						t.Errorf("opened %q, want %q", got, tc.url)
					}
					return
				}
				h.app.CloseViewer()
				h.wait()
				if h.app.Screen != desktop.BoardScreen || !h.tt.Focused(label) || h.tt.Focused("Needs and workers") {
					t.Errorf("closing leaves the focus elsewhere, on %v: %q", h.app.Screen, brief(h.tt))
				}
			})
		})
	}
}

func TestClosingADeliveryWhoseRowIsGoneKeepsTheKeysOnTheBoard(t *testing.T) {
	if !inZone(t, "Asia/Bangkok") {
		return
	}
	eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := clearWindow(t, width, height, dark, clearDay(t))
		h.tabTo(doneDoc)
		h.press(ui.KeyEnter)
		h.wait()
		h.put(reportNeed("r1"))
		h.wait()
		if h.app.Screen != desktop.DocScreen || len(h.delivered()) != 0 {
			t.Fatalf("%v is open with %q", h.app.Screen, h.delivered())
		}
		h.app.CloseViewer()
		h.wait()
		want := "Open ticket"
		if width < kit.BoardWidth {
			want = "Needs and workers"
		}
		if h.app.Screen != desktop.BoardScreen || !h.tt.Focused(want) {
			t.Errorf("closing leaves the focus elsewhere, on %v: %q", h.app.Screen, brief(h.tt))
		}
	})
}

func TestADeliveryWithoutAPageOpensItsTask(t *testing.T) {
	if !inZone(t, "Asia/Bangkok") {
		return
	}
	eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
		f := clearDay(t)
		ts := f.tasks[fleetID]
		done := ts.Groups[len(ts.Groups)-1].Tasks
		done[0].Ref, done[0].Delivered.Href = "t2", ""
		h := clearWindow(t, width, height, dark, f)
		h.click("Delivered t2 at 08:05: Write the sign-in page, design.md")
		h.wait()
		if h.app.Screen != desktop.TaskScreen || h.app.Ref != "t2" {
			t.Errorf("%v %q is open, want task t2", h.app.Screen, h.app.Ref)
		}
	})
}

func TestADeliveryThatJustMovedIsNotOpened(t *testing.T) {
	if !inZone(t, "Asia/Bangkok") {
		return
	}
	const pr = "https://github.com/example/hand/pull/50"
	for name, tc := range map[string]struct {
		change func(h *heldWindow, done []desktop.TaskRow) []desktop.TaskRow
		stays  bool
		long   bool
	}{
		"the link under a list at its end goes": {long: true, change: func(_ *heldWindow, done []desktop.TaskRow) []desktop.TaskRow {
			return append(done, finishedAt("t13", "Rename the queue", "2026-11-08T16:59:00Z", "PR", pr))
		}},
		"a new row above": {change: func(_ *heldWindow, done []desktop.TaskRow) []desktop.TaskRow {
			return append(done, finishedAt("t18", "Ship it", "2026-11-09T11:59:00Z", "PR", pr))
		}},
		"a longer title above": {change: func(_ *heldWindow, done []desktop.TaskRow) []desktop.TaskRow {
			i := slices.IndexFunc(done, func(r desktop.TaskRow) bool { return r.Ref == "t14" })
			done[i].Title = strings.Repeat("Publish the notes ", 12)
			return done
		}},
		"back after a failed read": {stays: true, change: func(h *heldWindow, done []desktop.TaskRow) []desktop.TaskRow {
			h.f.tasksErr = errStopped
			h.app.Reload()
			h.wait()
			if len(h.delivered()) != 0 {
				h.t.Fatalf("deliveries show after a failed read: %q", h.delivered())
			}
			h.f.tasksErr = nil
			return done
		}},
	} {
		t.Run(name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				f := clearDay(t)
				if tc.long {
					ts := f.tasks[fleetID]
					done := &ts.Groups[len(ts.Groups)-1]
					done.Tasks = slices.DeleteFunc(done.Tasks, func(r desktop.TaskRow) bool { return r.Ref == "t13" })
					for i := range 24 {
						done.Tasks = append(done.Tasks, finishedAt(fmt.Sprintf("t%d", 60+i), "Ship it", "2026-11-09T09:00:00Z", "PR", pr))
					}
					ts.Groups, ts.FinishedCount = []desktop.TaskGroup{*done}, 90
					f.tasks[fleetID] = ts
				}
				h := clearWindow(t, width, height, dark, f)
				if tc.long {
					h.wheel("Needs and workers", 9000)
				}
				was, _ := h.tt.Find(doneDoc)
				ts := h.f.tasks[fleetID]
				groups := slices.Clone(ts.Groups)
				last := &groups[len(groups)-1]
				last.Tasks = tc.change(h, slices.Clone(last.Tasks))
				ts.Groups = groups
				h.f.tasks[fleetID] = ts
				h.app.Reload()
				h.tt.Frame()
				h.tt.Frame()
				if now, _ := h.tt.Find(doneDoc); samePx(now.Y, was.Y) != tc.stays {
					t.Fatalf("the row goes from %v to %v, so the click proves nothing", was, now)
				}
				h.click(doneDoc)
				h.wait()
				if h.app.Screen != desktop.BoardScreen {
					t.Fatalf("a click right after the move opened %v %q", h.app.Screen, h.app.Ref)
				}
				h.click(doneDoc)
				h.wait()
				if h.app.Screen != desktop.DocScreen {
					t.Errorf("a click after a second opened %v", h.app.Screen)
				}
			})
		})
	}
}

func TestAllClearWaitsForTheFirstRead(t *testing.T) {
	if !inZone(t, "Asia/Bangkok") {
		return
	}
	eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
		f := clearDay(t)
		app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
		draftDir(t, app)
		clock := newFakeClock()
		app.Clock, app.Now = clock, clock.Now
		posted := queued(app)
		answer := unanswered(t, f, posted, app.Boot)
		tt := sized(t, app, width, height, dark)
		app.Tab = "needs"
		tt.Frame()
		mustNotText(t, tt, "All clear")
		mustNotText(t, tt, "Delivered today")
		mustNotText(t, tt, "Nothing is waiting on you.")
		answer()
		tt.Frame()
		mustText(t, tt, "All clear", "Delivered today")
	})
}

func TestScenesAllClear(t *testing.T) {
	for _, sc := range []struct {
		name          string
		width, height int
	}{
		{"227-all-clear-1440x900", 1440, 900},
		{"227-all-clear-1100x760", 1100, 760},
		{"227-all-clear-narrow-860x760", 860, 760},
	} {
		inBothThemes(t, sc.name, func(t *testing.T, dark bool) {
			h := clearWindow(t, sc.width, sc.height, dark, clearDay(t))
			mustText(t, h.tt, "All clear", "Delivered today")
			shotSized(t, h.tt, fmt.Sprintf("%s-%s", sc.name, theme(dark)), sc.width, sc.height)
		})
	}
}
