package desktop_test

import (
	"fmt"
	"image"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/desktop/kit"
)

func rowName(need desktop.Need) string {
	word := map[string]string{"decision": "Decision", "report": "Report", "failure": "Failure", "worker": "Worker", "limited": "Limited", "kept": "Kept", "resume": "Resume", "nosup": "No supervisor", "blocked": "Blocked", "stalled": "Stalled", "artifacts": "Artifacts"}[need.Kind]
	return word + " " + need.Ref + ": "
}

func (h *heldWindow) row(need desktop.Need) ui.Rect {
	h.t.Helper()
	for _, text := range h.tt.Texts() {
		if strings.HasPrefix(text, rowName(need)) {
			if r, ok := h.tt.Find(text); ok && r.H > 0 {
				return r
			}
		}
	}
	h.t.Fatalf("no row %q in %q", rowName(need), h.tt.Texts())
	return ui.Rect{}
}

func (h *heldWindow) rowLook(img *image.RGBA, need desktop.Need, dark bool) string {
	h.t.Helper()
	r := h.row(need)
	mid := int(r.Y + r.H/2)
	plain := img.RGBAAt(int(r.X)-3, int(r.Y)+4)
	switch {
	case img.RGBAAt(int(r.X)-3, mid) != plain:
		return "pointing"
	case sameInk(img.RGBAAt(int(r.X)+1, mid), colorsFor(dark).Accent):
		return "ringed"
	case img.RGBAAt(int(r.X)+6, mid) != plain:
		return "shaped"
	}
	return "plain"
}

func TestOnlyTheRowOfTheItemOnScreenTakesItsShape(t *testing.T) {
	for kind, need := range openKinds() {
		t.Run(kind, func(t *testing.T) {
			for _, width := range []int{860, 1100, 1440} {
				inBothThemes(t, fmt.Sprint(width), func(t *testing.T, dark bool) {
					other := reportNeed("r9")
					h := answering(t, width, 900, dark, need, nil)
					h.put(need, other)
					h.wait()
					look := func(when, want, rest string) {
						t.Helper()
						img := h.tt.Image()
						if got := h.rowLook(img, need, dark); got != want {
							t.Errorf("%s: the row is %s, want %s", when, got, want)
						}
						if got := h.rowLook(img, other, dark); got != rest {
							t.Errorf("%s: the other row is %s, want %s", when, got, rest)
						}
					}
					list := func() {
						if width < kit.BoardWidth {
							h.click("Needs")
						}
					}
					open := "pointing"
					if width < kit.BoardWidth {
						open = "shaped"
					}
					list()
					look("open", open, "plain")
					chatTab(t, h.tt, width)
					h.click("Close")
					h.wait()
					list()
					look("closed", "ringed", "plain")
					if kind != "decision" {
						return
					}
					row := h.row(need)
					h.tt.ClickAt(row.X+row.W/2, row.Y+row.H/2)
					h.wait()
					list()
					look("open again", open, "plain")
					h.put()
					chatTab(t, h.tt, width)
					h.click("Message the supervisor")
					h.tt.Type("wait")
					h.tt.Frame()
					h.put(need, other)
					h.wait()
					if !h.sees("Open") {
						t.Fatalf("the item did not arrive folded: %q", brief(h.tt))
					}
					list()
					look("folded", "ringed", "plain")
					if width < kit.BoardWidth {
						return
					}
					h.press(ui.KeyEscape)
					h.wait()
					look("unfolded", "pointing", "plain")
					h.click("Tasks")
					h.wait()
					look("behind a page", "plain", "plain")
				})
			}
		})
	}
}

func ackWindow(t *testing.T, width, height int, dark bool) *heldWindow {
	t.Helper()
	return ackWindowUnder(t, width, height, dark, decisionNeed("d1"))
}

func ackWindowUnder(t *testing.T, width, height int, dark bool, first desktop.Need) *heldWindow {
	t.Helper()
	h := answering(t, width, height, dark, first, nil)
	h.put(first, reportNeed("r1"), reportNeed("r2"))
	h.wait()
	if width < kit.BoardWidth {
		h.click("Needs")
	}
	h.wait()
	return h
}

func (h *heldWindow) acks(want ...string) {
	h.t.Helper()
	h.wait()
	for _, ref := range []string{"r1", "r2"} {
		n := 0
		if slices.Contains(want, ref) {
			n = 1
		}
		if got := h.f.count("ack:" + ref); got != n {
			h.t.Errorf("%s was marked read %d times, want %d", ref, got, n)
		}
	}
}

func eachListWindow(t *testing.T, run func(t *testing.T, width, height int, dark bool)) {
	t.Helper()
	for _, size := range [][2]int{{1440, 900}, {1100, 760}, {860, 760}} {
		inBothThemes(t, fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T, dark bool) { run(t, size[0], size[1], dark) })
	}
}

func TestAReportIsMarkedReadInItsRowWithoutOpening(t *testing.T) {
	for how, mark := range map[string]func(h *heldWindow){
		"click": func(h *heldWindow) { h.click("Mark r1 read") },
		"Enter": func(h *heldWindow) { h.tabTo("Mark r1 read"); h.press(ui.KeyEnter) },
		"Space": func(h *heldWindow) { h.tabTo("Mark r1 read"); h.press(ui.KeySpace) },
	} {
		t.Run(how, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := ackWindow(t, width, height, dark)
				if r, _ := h.tt.Find("Mark r1 read"); r.W < kit.Tap-pxRound || r.H < kit.Tap-pxRound {
					t.Errorf("the mark is %v, want at least %d by %d", r, kit.Tap, kit.Tap)
				}
				if h.sees("Mark d1 read") {
					t.Error("a decision offers to be marked read")
				}
				was := desktop.RailOpen(h.app)
				mark(h)
				h.acks("r1")
				h.open(was)
				if h.app.Screen != desktop.BoardScreen {
					t.Errorf("the mark left the page at %v", h.app.Screen)
				}
			})
		})
	}
}

func TestTheMarkInARowHoldsWhenTheListMoves(t *testing.T) {
	for name, move := range map[string]func(h *heldWindow){
		"a row comes above": func(h *heldWindow) {
			h.put(decisionNeed("d1"), decisionNeed("d2"), reportNeed("r1"), reportNeed("r2"))
		},
		"a row leaves": func(h *heldWindow) {
			h.put(reportNeed("r1"), reportNeed("r2"))
			for range 12 {
				h.clock.Advance(50 * time.Millisecond)
				h.tt.Advance(50 * time.Millisecond)
				h.tt.Frame()
			}
		},
		"the rows only shift": func(h *heldWindow) {
			long := decisionNeed("d1")
			long.Title = strings.Repeat("Keep the old name of the cookie in every service? ", 3)
			h.put(long, reportNeed("r1"), reportNeed("r2"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := ackWindow(t, width, height, dark)
				was, _ := h.tt.Find("Mark r1 read")
				move(h)
				now, ok := h.tt.Find("Mark r1 read")
				if !ok || samePx(now.Y, was.Y) {
					t.Fatalf("the mark stays at %v, so the click proves nothing", now)
				}
				h.click("Mark r1 read")
				h.acks()
				h.click("Mark r1 read")
				h.acks("r1")
			})
		})
	}
}

func working(n int) desktop.TaskGroup {
	g := desktop.TaskGroup{Name: "Active", Count: n}
	for i := range n {
		ref := fmt.Sprint(30 + i)
		g.Tasks = append(g.Tasks, desktop.TaskRow{Ref: "t" + ref, Title: "Work number " + ref, Project: "web", Status: "active", State: "working", Agent: "working",
			Attempt: &desktop.Attempt{Ref: "a" + ref, Status: "running", Harness: "claude"}})
	}
	return g
}

func (h *heldWindow) wheel(area string, by float32) {
	h.t.Helper()
	r, ok := h.tt.Find(area)
	if !ok {
		h.t.Fatalf("no %q in %q", area, brief(h.tt))
	}
	h.tt.Scroll(r.X+r.W/2, r.Y+r.H/2, 0, by)
	for range 6 {
		h.tt.Advance(50 * time.Millisecond)
		h.tt.Frame()
	}
}

func TestTheMarkInARowHoldsWhenAScrolledListGetsShorter(t *testing.T) {
	const list = "Needs and workers"
	for name, tc := range map[string]struct {
		move func(h *heldWindow)
		own  bool
	}{
		"a worker goes":        {move: func(h *heldWindow) { setTasks(h.f, working(5)); h.app.Reload(); h.tt.Frame(); h.tt.Frame() }},
		"every worker goes":    {move: func(h *heldWindow) { setTasks(h.f, working(0)); h.app.Reload(); h.tt.Frame(); h.tt.Frame() }},
		"the operator scrolls": {move: func(h *heldWindow) { h.wheel(list, -60) }, own: true},
	} {
		t.Run(name, func(t *testing.T) {
			eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := ackWindow(t, width, height, dark)
				setTasks(h.f, working(6))
				items := []desktop.Need{decisionNeed("d1")}
				for i := range 20 {
					items = append(items, reportNeed(fmt.Sprint("r", 10+i)))
				}
				h.put(items...)
				h.wheel(list, 9000)
				h.wait()
				port, _ := h.tt.Find(list)
				marks := map[string]ui.Rect{}
				for _, n := range items[1:] {
					if r, ok := h.tt.Find("Mark " + n.Ref + " read"); ok && r.H > 0 && r.Y > port.Y+60 && r.Y+r.H < port.Y+port.H-60 {
						marks[n.Ref] = r
					}
				}
				if len(marks) < 2 {
					t.Fatalf("only %d marks are in view", len(marks))
				}
				aimed := slices.Max(slices.Collect(maps.Keys(marks)))
				was := marks[aimed]
				tc.move(h)
				if now, _ := h.tt.Find("Mark " + aimed + " read"); samePx(now.Y, was.Y) {
					t.Fatalf("the mark stays at %v, so the click proves nothing", now)
				}
				marked := func(when string, want int) {
					t.Helper()
					h.tt.ClickAt(was.X+was.W/2, was.Y+was.H/2)
					h.wait()
					got := 0
					for _, n := range items[1:] {
						got += h.f.count("ack:" + n.Ref)
					}
					if got != want {
						t.Errorf("a click %s marked %d reports read, want %d", when, got, want)
					}
				}
				if tc.own {
					marked("right after", 1)
					return
				}
				marked("right after", 0)
				if marked("after a second", 1); h.f.count("ack:"+aimed) != 0 {
					t.Errorf("%s was marked, but another row is under the pointer", aimed)
				}
			})
		})
	}
}

func TestTheMarkInARowKeepsTheGuardsOfAnAnswer(t *testing.T) {
	t.Run("the next row under the pointer", func(t *testing.T) {
		eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
			h := ackWindow(t, width, height, dark)
			at, _ := h.tt.Find("Mark r1 read")
			x, y := at.X+at.W/2, at.Y+at.H/2
			h.tt.ClickAt(x, y)
			h.tt.Frame()
			h.f.keepNeeds = false
			h.put(decisionNeed("d1"), reportNeed("r2"))
			for range 3 {
				h.clock.Advance(300 * time.Millisecond)
				h.tt.Frame()
			}
			h.tt.ClickAt(x, y)
			h.tt.Frame()
			h.acks("r1")
		})
	})
	t.Run("a message that Hand still handles", func(t *testing.T) {
		eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
			h := ackWindow(t, width, height, dark)
			h.tabTo("Mark r1 read")
			h.app.Busy = true
			h.click("Mark r1 read")
			h.press(ui.KeyEnter)
			h.press(ui.KeySpace)
			h.acks()
		})
	})
	t.Run("a key on a row that just moved", func(t *testing.T) {
		eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
			h := ackWindow(t, width, height, dark)
			h.tabTo("Mark r1 read")
			h.put(decisionNeed("d1"), decisionNeed("d2"), reportNeed("r1"), reportNeed("r2"))
			h.press(ui.KeyEnter)
			h.press(ui.KeySpace)
			h.acks()
			h.press(ui.KeyEnter)
			h.acks("r1")
		})
	})
	t.Run("a key while the item in focus asks something else", func(t *testing.T) {
		eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
			asks := func(digest string) desktop.Need {
				n := otherWorker("a7")
				n.Keys = &desktop.NeedKeys{Digest: digest}
				return n
			}
			h := ackWindowUnder(t, width, height, dark, asks("one"))
			h.tabTo("Mark r1 read")
			h.put(asks("two"), reportNeed("r1"), reportNeed("r2"))
			h.press(ui.KeyEnter)
			h.press(ui.KeySpace)
			h.acks()
			h.press(ui.KeyEnter)
			h.acks("r1")
		})
	})
	t.Run("a key on a row that is out of view", func(t *testing.T) {
		eachListWindow(t, func(t *testing.T, width, height int, dark bool) {
			h := ackWindow(t, width, height, dark)
			h.tabTo("Mark r1 read")
			items := []desktop.Need{reportNeed("r1"), decisionNeed("d1")}
			for i := range 16 {
				items = append(items, reportNeed(fmt.Sprint("r", 10+i)))
			}
			h.put(items...)
			h.wait()
			r, _ := h.tt.Find("Mark r1 read")
			h.tt.Scroll(r.X, r.Y+r.H/2, 0, 4000)
			h.wait()
			if at, ok := h.tt.Find("Mark r1 read"); ok && at.H > 0 && at.Y > 0 {
				t.Fatalf("the mark is still in view at %v", at)
			}
			h.press(ui.KeyEnter)
			h.tt.Frame()
			h.acks()
			h.press(ui.KeyEnter)
			h.acks("r1")
		})
	})
}
