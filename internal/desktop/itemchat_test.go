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

func openKinds() map[string]desktop.Need {
	long := strings.Repeat("One more line of the item.\n\n", 40)
	report := reportNeed("r1")
	report.Excerpt = long
	return map[string]desktop.Need{
		"decision":  decisionNeed("d1"),
		"blocked":   screenOf("blocked", "Bash: rm -f build · Do you want to proceed?", "1 Yes", "2 No"),
		"worker":    screenOf("worker", "Bash: rm -f build · Do you want to proceed?", "1 Yes", "2 No"),
		"report":    report,
		"failure":   {Kind: "failure", Ref: "a2", Attempt: "a2", Task: "t1", Title: "The check failed", Word: "FAILED", Tone: "fail", Reason: long},
		"kept":      {Kind: "kept", Ref: "a2", Attempt: "a2", Task: "t1", Title: "Worktree kept: it has changes", Word: "KEPT", Tone: "wait"},
		"resume":    {Kind: "resume", Ref: "s1", Title: "The supervisor is held: it " + heldReason, Word: "HELD", Tone: "fail"},
		"nosup":     {Kind: "nosup", Ref: "s1", Title: "No supervisor runs", Word: "NO SUPERVISOR", Tone: "fail"},
		"stalled":   {Kind: "stalled", Ref: "a1", Attempt: "a1", Title: "a1 has not answered", Word: "STALLED", Tone: "wait"},
		"limited":   {Kind: "limited", Ref: "a1", Attempt: "a1", Title: "a1 waits for its limit", Word: "LIMITED", Tone: "wait"},
		"artifacts": {Kind: "artifacts", Ref: "g1", Title: "Old report files", Word: "OLD FILES", Tone: "neutral"},
	}
}

func (h *heldWindow) within(name string, top, end float32) ui.Rect {
	h.t.Helper()
	r, ok := h.tt.Find(name)
	if !ok || r.H <= 0 || r.Y < top-pxRound || r.Y+r.H > end+pxRound {
		h.t.Errorf("%q is at %v, want it whole between %.0f and %.0f", name, r, top, end)
	}
	return r
}

func TestTheOpenItemIsTheLastCardAboveTheMessageField(t *testing.T) {
	first := map[string]string{"decision": "Send answer", "blocked": "1 Yes", "worker": "1 Yes", "report": "Mark read", "failure": "View a2"}
	for kind, need := range openKinds() {
		box := "Message the supervisor"
		if kind == "stalled" {
			box = "Send"
		}
		t.Run(kind, func(t *testing.T) {
			eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := answering(t, width, height, dark, need, nil)
				h.open(need.Kind + ":" + need.Ref)
				field := h.within(box, 0, float32(height))
				h.within("Send", 0, float32(height))
				item := h.within("The board", 0, field.Y)
				if right := float32(width); item.X < chatLeft(t, h.tt) || width >= kit.BoardWidth && item.X+item.W > right-kit.ListWidth {
					t.Errorf("the item is at %v, want it in the chat", item)
				}
				if n := countNode(t, h.tt, "The board"); n != 1 {
					t.Errorf("the item is drawn %d times, want once", n)
				}
				if y, end := desktop.ChatScroll(h.app); y != end {
					t.Errorf("the chat is at %.0f of %.0f, want its end", y, end)
				}
				if name := first[kind]; name != "" {
					h.within(name, item.Y, field.Y)
				}
				h.tt.Scroll(item.X-8, item.Y+item.H/2, 0, -4000)
				h.tt.Frame()
				h.tt.Frame()
				if moved, _ := h.tt.Find("The board"); moved.H > 0 && moved.Y <= item.Y {
					t.Errorf("the item stays at %v while the chat scrolls", moved)
				}
				h.within(box, 0, float32(height))
			})
		})
	}
}

func TestAnItemThatArrivesFoldedActsOnNoKeyUntilItOpens(t *testing.T) {
	for kind, sent := range map[string]string{"decision": "answer:d1", "worker": "akeys:a1:1", "blocked": "keys:enter"} {
		need := openKinds()[kind]
		title := need.Title
		t.Run(kind, func(t *testing.T) {
			eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := answering(t, width, height, dark, need, nil)
				st := h.f.status[fleetID]
				items := st.Needs.Items
				h.put()
				chatTab(t, h.tt, width)
				h.click("Message the supervisor")
				h.tt.Type("wait")
				h.tt.Frame()
				h.put(items...)
				h.wait()
				if !h.tt.Focused("Message the supervisor") || h.app.Draft != "wait" {
					t.Fatalf("the draft is %q, or the field lost the focus", h.app.Draft)
				}
				if !slices.ContainsFunc(h.tt.Announcements(), func(s string) bool { return strings.Contains(s, title) }) {
					t.Errorf("announcements = %q, want the folded item", h.tt.Announcements())
				}
				field := h.within("Message the supervisor", 0, float32(height))
				row := h.within("Open", 0, field.Y)
				if line, _ := h.tt.Find(title); line.H > kit.Control+2*kit.Space8+1 || line.Y > row.Y || line.Y+line.H > field.Y {
					t.Errorf("the folded item is at %v, want one line above %v", line, field)
				}
				if need.DenyAt != "" {
					h.within("denies in 1:30", 0, field.Y)
				}
				h.tt.ClickAt(field.X+field.W/2, row.Y-24)
				h.tt.Frame()
				if h.tt.Focused("Message the supervisor") {
					t.Fatal("the message field keeps the focus")
				}
				for _, key := range []ui.Key{ui.Key1, ui.KeyA} {
					h.press(key)
				}
				h.wait()
				if n := h.f.count(sent); n != 0 {
					t.Fatalf("%s sent %d times while the item is folded", sent, n)
				}
				h.press(ui.KeyEscape)
				h.wait()
				if h.sees("Open") || !h.sees("The board") {
					t.Fatalf("Escape does not open the item: %q", brief(h.tt))
				}
				if h.app.Draft != "wait" {
					t.Errorf("the draft is %q after opening", h.app.Draft)
				}
				for _, key := range map[string][]ui.Key{"decision": {ui.Key1, ui.KeyEnter}, "worker": {ui.Key1}, "blocked": {ui.Key1}}[kind] {
					h.press(key)
					h.wait()
				}
				if n := h.f.count(sent); n != 1 {
					t.Errorf("%s sent %d times after the item opened, want 1", sent, n)
				}
			})
		})
	}
}

func TestFoldingKeepsTheAnswerAndItsUndo(t *testing.T) {
	eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := answering(t, width, height, dark, decisionNeed("d1"), nil)
		h.app.AnswerChoice = keepIt
		h.tt.Frame()
		h.tabTo("Note")
		h.tt.Type("until May")
		h.tt.Command("selectAll")
		h.press(ui.KeyBackspace)
		h.answer("", keepIt)
		fold := func(open bool) {
			t.Helper()
			h.press(ui.KeyEnter)
			h.wait()
			if h.sees("Open") == open {
				t.Fatalf("after Enter on the head the item is open: %v, want %v", !open, open)
			}
		}
		h.scrollArea("The board", -9000)
		h.click("Keep the name d1?")
		h.wait()
		fold(true)
		h.answer("", keepIt)
		fold(false)
		fold(true)
		h.answer("", keepIt)
		h.tabTo("Note")
		h.tt.Command("undo")
		h.tt.Frame()
		h.answer("until May", keepIt)
	})
}

func TestARowOfTheListOpensItsItemOnceInTheChat(t *testing.T) {
	eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := answering(t, width, height, dark, decisionNeed("d1"), nil)
		h.put(decisionNeed("d1"), reportNeed("r1"))
		h.wait()
		item, _ := h.tt.Find("The board")
		h.tt.Scroll(item.X-8, item.Y+item.H/2, 0, -4000)
		h.wait()
		if y, end := desktop.ChatScroll(h.app); y == end {
			t.Fatal("the chat did not scroll up, so the window proves nothing")
		}
		if width < kit.BoardWidth {
			h.click("Needs")
			if h.sees("Send answer") || h.sees("The board") && h.sees("Note") {
				t.Fatal("the list draws the open item a second time")
			}
		}
		h.click("Cookie fixed r1")
		h.wait()
		h.open("report:r1")
		if n := countNode(t, h.tt, "Mark read"); n != 1 {
			t.Errorf("Mark read is drawn %d times, want once", n)
		}
		field := h.within("Message the supervisor", 0, float32(height))
		h.within("Mark read", 0, field.Y)
	})
}

func TestAReplyThatMovesTheItemHoldsItsAnswersForASecond(t *testing.T) {
	reply := desktop.Entry{Role: "supervisor", At: "2026-11-01T05:00:01Z", Text: "A reply while away."}
	for name, queued := range map[string]int{"the newest entry": 0, "under a queued message": 1} {
		inBothThemes(t, name, func(t *testing.T, dark bool) {
			h := answering(t, 1100, 760, dark, decisionNeed("d1"), func(d *desktop.DecisionDetail) {
				d.Body = "1. Yes, keep it\n2. No, rename it"
				d.Decision.Question = d.Decision.Headline + "\n\n" + d.Body
			})
			waiting := []desktop.Entry{{Role: "you", Input: 90, Queued: true, At: "2026-11-01T05:00:00Z", Text: "Still queued."}}[:queued]
			before := h.f.timeline[fleetID].Entries
			arrive := func(entries ...desktop.Entry) {
				tl := h.f.timeline[fleetID]
				tl.Entries = slices.Concat(waiting, entries, before)
				h.f.timeline[fleetID] = tl
				h.app.Reload()
				h.tt.Frame()
				h.tt.Frame()
			}
			arrive()
			h.wait()
			item, _ := h.tt.Find("The board")
			h.tt.Scroll(item.X-8, item.Y, 0, -60)
			h.wait()
			pick := func() string {
				h.click("Yes, keep it")
				return h.app.AnswerChoice
			}
			arrive()
			if pick() == "" {
				t.Fatal("a click after a reload with nothing new picked nothing")
			}
			h.app.AnswerChoice = ""
			at, _ := h.tt.Find("The board")
			arrive(reply)
			if now, _ := h.tt.Find("The board"); samePx(now.Y, at.Y) {
				t.Fatal("the reply did not move the item, so the click proves nothing")
			}
			if got := pick(); got != "" {
				t.Fatalf("a click on the item that just moved picked %q", got)
			}
			h.wait()
			if pick() == "" {
				t.Error("a click after a second picked nothing")
			}
		})
	}
}

func TestScenesTheItemInTheChat(t *testing.T) {
	question := strings.Repeat("The release script signs each archive on the build machine, so the key has to stay there after every build. "+
		"Taking it away means that the next release waits until someone brings it back.\n\n", 9)
	for _, size := range [][2]int{{1100, 760}, {860, 760}, {1100, 360}} {
		inBothThemes(t, fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T, dark bool) {
			mode := map[bool]string{false: "light", true: "dark"}[dark]
			name := func(scene string) string { return fmt.Sprintf("item-%s-%dx%d-%s", scene, size[0], size[1], mode) }
			h := answering(t, size[0], size[1], dark, decisionNeed("d1"), func(d *desktop.DecisionDetail) {
				d.Body = question + "1. Yes, keep it\n2. No, rename it"
				d.Decision.Question = d.Decision.Headline + "\n\n" + d.Body
			})
			h.tt.Advance(300 * time.Millisecond)
			shotSized(t, h.tt, name("long-question"), size[0], size[1])

			f := answering(t, size[0], size[1], dark, screenOf("worker", "Bash: go test ./... · Do you want to proceed?", "1 Yes", "2 No"), nil)
			items := f.f.status[fleetID].Needs.Items
			items[0].DenyAt = "2026-11-09T12:01:30Z"
			f.put()
			f.click("Message the supervisor")
			f.tt.Type("Wait with the release until")
			f.put(items...)
			f.wait()
			f.tt.Advance(300 * time.Millisecond)
			shotSized(t, f.tt, name("folded"), size[0], size[1])
		})
	}
}
