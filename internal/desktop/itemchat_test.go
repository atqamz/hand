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
				item := h.within("Open ticket", 0, field.Y)
				if right := float32(width); item.X < chatLeft(t, h.tt) || width >= kit.BoardWidth && item.X+item.W > right-kit.ListWidth {
					t.Errorf("the item is at %v, want it in the chat", item)
				}
				if n := countNode(t, h.tt, "Open ticket"); n != 1 {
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
				if moved, _ := h.tt.Find("Open ticket"); moved.H > 0 && moved.Y <= item.Y {
					t.Errorf("the item stays at %v while the chat scrolls", moved)
				}
				h.within(box, 0, float32(height))
			})
		})
	}
}

func TestAnItemThatArrivesFoldedActsOnNoKeyUntilItOpens(t *testing.T) {
	for kind, sent := range map[string]string{"decision": "answer:d1", "worker": "akeys:a1:1", "blocked": "keys:enter", "report": "ack:r1"} {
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
				if kind == "blocked" && width >= kit.BoardWidth && !h.sees("Open the question") {
					t.Error("the head does not say where the folded question is")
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
				if h.sees("Open") || !h.sees("Open ticket") {
					t.Fatalf("Escape does not open the item: %q", brief(h.tt))
				}
				if h.app.Draft != "wait" {
					t.Errorf("the draft is %q after opening", h.app.Draft)
				}
				for _, key := range map[string][]ui.Key{"decision": {ui.Key1, ui.KeyEnter}, "worker": {ui.Key1}, "blocked": {ui.Key1}, "report": {ui.KeyA}}[kind] {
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
		h.scrollArea("Open ticket", -9000)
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

func TestAFoldedItemLeavesItsRoomToTheErrorCard(t *testing.T) {
	inBothThemes(t, "1100x640", func(t *testing.T, dark bool) {
		h := answering(t, 1100, 640, dark, decisionNeed("d1"), nil)
		h.click("Keep the name d1?")
		h.app.ActionErr = strings.Repeat("the answer was not sent\n", 20)
		room := func(folded bool) float32 {
			t.Helper()
			h.wait()
			if h.sees("Open") != folded {
				t.Fatalf("the item is folded: %v, want %v", !folded, folded)
			}
			card, _ := h.tt.Find(h.app.ActionErr)
			return card.H
		}
		folded := room(true)
		h.press(ui.KeyEscape)
		if open := room(false); folded <= open {
			t.Errorf("%.0f px of the error in view over a folded item, %.0f over an open one", folded, open)
		}
	})
}

func TestARowOfTheListOpensItsItemOnceInTheChat(t *testing.T) {
	eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := answering(t, width, height, dark, decisionNeed("d1"), nil)
		h.put(decisionNeed("d1"), reportNeed("r1"))
		h.wait()
		item, _ := h.tt.Find("Open ticket")
		h.tt.Scroll(item.X-8, item.Y+item.H/2, 0, -4000)
		h.wait()
		if y, end := desktop.ChatScroll(h.app); y == end {
			t.Fatal("the chat did not scroll up, so the window proves nothing")
		}
		if width < kit.BoardWidth {
			h.click("Needs")
			if h.sees("Send answer") || h.sees("Open ticket") && h.sees("Note") {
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

func (h *heldWindow) reply(under ...desktop.Entry) {
	tl := h.f.timeline[fleetID]
	tl.Entries = slices.Concat(under, []desktop.Entry{{Role: "supervisor", At: "2026-11-01T05:00:01Z", Text: "A reply while away."}}, tl.Entries[len(under):])
	h.f.timeline[fleetID] = tl
	h.app.Reload()
}

func (h *heldWindow) scrollUp(by float32) {
	h.t.Helper()
	item, _ := h.tt.Find("Open ticket")
	h.tt.Scroll(item.X-8, item.Y, 0, -by)
	h.wait()
}

func TestAnItemThatMovesByItselfTakesNoAnswerForASecond(t *testing.T) {
	gone := func(app *desktop.App) { app.SayWhy("image.png is no longer in inbox/") }
	pr := func(app *desktop.App) {
		app.Decision.Decision.PR = &desktop.PR{URL: "https://github.com/example/golden/pull/7", Checks: "passing"}
	}
	other := func(app *desktop.App) {
		app.Decision.Options = slices.Clone(app.Decision.Options)
		app.Decision.Options[1].Other = true
		app.AnswerChoice = app.Decision.Options[1].Value
	}
	queued := desktop.Entry{Role: "you", Input: 90, Queued: true, At: "2026-11-01T05:00:00Z", Text: "Still queued."}
	for name, tc := range map[string]struct {
		up    float32
		under []desktop.Entry
		move  func(h *heldWindow)
		own   bool
		still bool
		long  bool
		first func(app *desktop.App)
	}{
		"nothing new":                               {up: 60, move: func(h *heldWindow) { h.app.Reload() }, own: true, still: true},
		"a reply":                                   {up: 60, move: func(h *heldWindow) { h.reply() }},
		"a reply over a queued":                     {up: 60, under: []desktop.Entry{queued}, move: func(h *heldWindow) { h.reply(queued) }},
		"a failed Send":                             {move: func(h *heldWindow) { h.app.SendErr = "the message was not sent" }},
		"a failed read":                             {up: 60, move: func(h *heldWindow) { h.app.OlderErr = "the connection was closed" }},
		"a failed read over a long question":        {long: true, move: func(h *heldWindow) { h.app.OlderErr = "the connection was closed" }},
		"an error card over a long question":        {long: true, move: func(h *heldWindow) { h.app.ActionErr = "the answer was not sent" }},
		"a line that goes":                          {up: 60, first: gone, move: func(h *heldWindow) { h.app.SayWhy("") }},
		"a line that goes under a long question":    {long: true, first: gone, move: func(h *heldWindow) { h.app.SayWhy("") }},
		"a line that comes to a long question":      {long: true, move: func(h *heldWindow) { pr(h.app) }},
		"the operator's note under a long question": {long: true, first: other, move: func(h *heldWindow) { h.app.AnswerNote = "until May" }, own: true},
		"the operator's picture under a long question": {long: true, move: func(h *heldWindow) {
			h.f.features = []string{"answer_attachments"}
			h.app.AttachAnswer(fileOf(h.t, h.t.TempDir(), "login-error.png", 1024))
		}, own: true, still: true},
		"the operator's shorter draft":               {long: true, first: func(app *desktop.App) { app.Draft = strings.Repeat("a line of the message\n", 3) }, move: func(h *heldWindow) { h.app.Draft = "" }, own: true},
		"the operator's draft under a long question": {long: true, move: func(h *heldWindow) { h.app.Draft = strings.Repeat("a line of the message\n", 3) }, own: true},
		"the operator's draft":                       {move: func(h *heldWindow) { h.app.Draft = strings.Repeat("a line of the message\n", 3) }, own: true},
		"the operator's wheel": {move: func(h *heldWindow) {
			item, _ := h.tt.Find("Open ticket")
			h.tt.Scroll(item.X-8, item.Y, 0, -60)
		}, own: true},
	} {
		for _, size := range [][2]int{{1100, 760}, {860, 760}} {
			inBothThemes(t, fmt.Sprint(name, size), func(t *testing.T, dark bool) {
				h := answering(t, size[0], size[1], dark, decisionNeed("d1"), map[bool]func(d *desktop.DecisionDetail){false: shortQuestion(nil)}[tc.long])
				if tl := h.f.timeline[fleetID]; tc.under != nil {
					tl.Entries = slices.Concat(tc.under, tl.Entries)
					h.f.timeline[fleetID] = tl
					h.app.Reload()
				}
				if tc.first != nil {
					tc.first(h.app)
				}
				h.wait()
				if tc.up > 0 {
					h.scrollUp(tc.up)
				}
				if tc.long {
					h.scrollArea("Open ticket", 9000)
				}
				was, _ := h.tt.Find("Yes, keep it")
				tc.move(h)
				h.tt.Frame()
				h.tt.Frame()
				if now, _ := h.tt.Find("Yes, keep it"); samePx(now.Y, was.Y) != tc.still {
					t.Fatalf("the item went from %v to %v", was, now)
				}
				acts := func(when string, want bool) {
					t.Helper()
					for by, act := range map[string]func(){"a click": func() { h.click("Yes, keep it") }, "a key": func() { h.press(ui.Key1) }} {
						h.app.AnswerChoice = ""
						act()
						if got := h.app.AnswerChoice != ""; got != want {
							t.Errorf("%s %s picked an answer: %v, want %v", by, when, got, want)
						}
					}
				}
				acts("right after", tc.own)
				h.wait()
				acts("after a second", true)
			})
		}
	}
}

func TestATerminalsTextOverAnOpenQuestionHoldsNoAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		digest string
		err    string
		held   bool
	}{
		"the text alone":               {digest: screenDigest},
		"the text with a new question": {digest: "other", held: true},
		"the text with a failed Send":  {digest: screenDigest, err: "the message was not sent", held: true},
	} {
		for kind, sent := range map[string]string{"worker": "akeys:a1:1", "blocked": "keys:enter"} {
			for by, act := range map[string]func(h *heldWindow){
				"a click": func(h *heldWindow) { h.click("Yes") },
				"a key":   func(h *heldWindow) { h.press(ui.Key1) },
			} {
				t.Run(fmt.Sprint(name, " ", kind, " ", by), func(t *testing.T) {
					eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
						need := screenOf(kind, "Bash: rm -f build · Do you want to proceed?", "Yes", "No")
						h := answering(t, width, height, dark, need, nil)
						h.wait()
						was, _ := h.tt.Find("Yes")
						_, long := desktop.BoardScroll(h.app)
						need.Excerpt = strings.Repeat("one more line of the screen\n", 38)
						keys := *need.Keys
						keys.Digest, need.Keys = tc.digest, &keys
						setStatus(h.f, func(st *desktop.Status) {
							if kind == "blocked" {
								st.Supervisor.Keys = &desktop.Keys{Revision: 6, Digest: tc.digest, Pressed: 2}
							}
						})
						h.app.SendErr = tc.err
						h.put(need)
						now, _ := h.tt.Find("Yes")
						if _, short := desktop.BoardScroll(h.app); samePx(short, long) || samePx(now.Y, was.Y) != (tc.err == "") {
							t.Fatalf("the text went from %v to %v and Yes from %v to %v", long, short, was, now)
						}
						act(h)
						if n := h.f.count(sent); n != map[bool]int{false: 1}[tc.held] {
							t.Errorf("%s right after sent %d answers, held: %v", by, n, tc.held)
						}
						if tc.held {
							h.wait()
							act(h)
							if n := h.f.count(sent); n != 1 {
								t.Errorf("%s after a second sent %d answers, want 1", by, n)
							}
						}
					})
				})
			}
		}
	}
}

func TestAnAnswerButtonThatJustMovedSendsNothing(t *testing.T) {
	for button, tc := range map[string]struct {
		need desktop.Need
		sent string
	}{
		"Send answer": {decisionNeed("d1"), "answer:d1"},
		"Mark read":   {reportNeed("r1"), "ack:r1"},
	} {
		t.Run(button, func(t *testing.T) {
			eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := answering(t, width, height, dark, tc.need, nil)
				h.app.AnswerChoice = keepIt
				h.wait()
				was, _ := h.tt.Find(button)
				h.app.SendErr = "the message was not sent"
				h.tt.Frame()
				h.tt.Frame()
				if now, _ := h.tt.Find(button); samePx(now.Y, was.Y) {
					t.Fatalf("%s stays at %v, so the click proves nothing", button, now)
				}
				h.click(button)
				h.wait()
				if n := h.f.count(tc.sent); n != 0 {
					t.Fatalf("a click right after the move sent %s %d times", tc.sent, n)
				}
				h.click(button)
				h.wait()
				if n := h.f.count(tc.sent); n != 1 {
					t.Errorf("a click after a second sent %s %d times, want once", tc.sent, n)
				}
			})
		})
	}
}

func shortQuestion(secret *desktop.SecretAsk) func(d *desktop.DecisionDetail) {
	return func(d *desktop.DecisionDetail) {
		d.Body = "1. Yes, keep it\n2. No, rename it"
		d.Decision.Question = d.Decision.Headline + "\n\n" + d.Body
		d.Secret = secret
	}
}

func TestWhatTheOperatorTypesInTheItemStaysWholeWhenAReplyMovesIt(t *testing.T) {
	for field, secret := range map[string]*desktop.SecretAsk{"Note": nil, "Value of deploy-key": {Name: "deploy-key"}} {
		for _, size := range [][2]int{{1100, 760}, {860, 760}, {desktop.MinWindowWidth, desktop.MinWindowHeight}} {
			inBothThemes(t, fmt.Sprint(field, size), func(t *testing.T, dark bool) {
				h := answering(t, size[0], size[1], dark, decisionNeed("d1"), shortQuestion(secret))
				h.tabTo(field)
				h.tt.Type("wait ")
				h.scrollUp(60)
				was, _ := h.tt.Find("Open ticket")
				h.reply()
				h.tt.Frame()
				h.tt.Frame()
				if now, _ := h.tt.Find("Open ticket"); samePx(now.Y, was.Y) {
					t.Fatal("the reply did not move the item, so the typing proves nothing")
				}
				h.tt.Type("for 2")
				h.wait()
				if !h.tt.Focused(field) {
					t.Fatalf("%s lost the focus", field)
				}
				if h.app.AnswerChoice != "" || h.f.count("answer:d1") != 0 {
					t.Fatalf("the typing picked %q and sent %d answers", h.app.AnswerChoice, h.f.count("answer:d1"))
				}
				if secret == nil {
					h.answer("wait for 2", "")
					return
				}
				h.press(ui.KeyEnter)
				h.wait()
				h.press(ui.KeyEnter)
				h.wait()
				if got := cardValues(h.f); !slices.Equal(got, []string{"d1 wait for 2"}) {
					t.Fatalf("saved %q, want the whole value once", got)
				}
			})
		}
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
