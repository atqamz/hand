package desktop_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

func decisionNeed(ref string) desktop.Need {
	return desktop.Need{Kind: "decision", Ref: ref, Title: "Keep the name " + ref + "?", Word: "DECISION", Tone: "wait", Task: "t1", Decision: ref, CreatedAt: "2026-11-01T04:40:00Z"}
}

func reportNeed(ref string) desktop.Need {
	return desktop.Need{Kind: "report", Ref: ref, Title: "Cookie fixed " + ref, Word: "REPORT", Tone: "neutral", Task: "t1", Report: ref, CreatedAt: "2026-11-01T04:40:00Z"}
}

const keepIt = "1. Yes, keep it"

type heldWindow struct {
	t     *testing.T
	f     *fixture
	app   *desktop.App
	tt    *ui.Tester
	clock *fakeClock
}

func holding(t *testing.T, width, height int, items ...desktop.Need) *heldWindow {
	t.Helper()
	f := goldenFixture(t)
	st := f.status[fleetID]
	st.Needs.Items, st.Needs.Waiting = items, len(items)
	f.status[fleetID] = st
	d := f.decision[fleetID]
	f.extra = map[string]desktop.DecisionDetail{}
	for _, ref := range []string{"d1", "d2"} {
		d.Decision.Ref, d.Decision.Headline, d.Decision.Question = ref, "Keep the name "+ref+"?", "Keep the name "+ref+"?"
		f.extra[ref] = d
	}
	app := newApp(t, f)
	clock := newFakeClock()
	app.Now = clock.Now
	h := &heldWindow{t: t, f: f, app: app, tt: sized(t, app, width, height, false), clock: clock}
	if width < 900 {
		click(t, h.tt, "Needs")
	}
	h.wait()
	return h
}

func slowReads(h *heldWindow, read time.Duration) {
	reads := make(chan chan error)
	h.f.decisionIn = reads
	h.t.Cleanup(func() { close(reads) })
	go func() {
		for answer := range reads {
			h.clock.Advance(read)
			answer <- nil
		}
	}()
}

func (h *heldWindow) restart(before func(app *desktop.App)) {
	h.t.Helper()
	h.app.FlushDrafts()
	h.app.Close()
	app := newDesktop(func() (desktop.ReadModel, error) { return h.f, nil })
	app.DraftDir, app.Now = h.app.DraftDir, h.clock.Now
	app.Boot()
	if before != nil {
		before(app)
	}
	desktop.NewWindow(app)
	h.app, h.tt = app, ui.NewTester(app.View, 1100, 760)
	h.tt.Frame()
}

func (h *heldWindow) wait() {
	h.tt.Frame()
	h.clock.Advance(time.Second)
	h.tt.Frame()
	h.tt.Frame()
}

func (h *heldWindow) put(items ...desktop.Need) {
	st := h.f.status[fleetID]
	st.Needs.Items, st.Needs.Waiting = items, len(items)
	h.f.status[fleetID] = st
	h.app.Reload()
	h.tt.Frame()
	h.tt.Frame()
}

func (h *heldWindow) press(key ui.Key) {
	h.tt.Key(0, key)
	h.tt.Frame()
}

func (h *heldWindow) click(label string) {
	h.t.Helper()
	click(h.t, h.tt, label)
	h.tt.Frame()
}

func (h *heldWindow) open(want string) {
	h.t.Helper()
	if got := desktop.RailOpen(h.app); got != want {
		h.t.Fatalf("open ticket = %q, want %q", got, want)
	}
}

func (h *heldWindow) answer(note, choice string) {
	h.t.Helper()
	if h.app.AnswerNote != note || h.app.AnswerChoice != choice {
		h.t.Fatalf("note, choice = %q, %q, want %q, %q", h.app.AnswerNote, h.app.AnswerChoice, note, choice)
	}
}

func (h *heldWindow) pick(value, note string) {
	h.t.Helper()
	h.app.AnswerChoice = value
	h.click("Note")
	h.tt.Type(note)
	h.tt.Frame()
}

func otherWorker(ref string) desktop.Need {
	n := meetNeed("worker")
	n.Ref, n.Attempt = ref, ref
	n.Title = "Bash: git push --force origin main · Do you want to proceed?"
	return n
}

func TestTheOpenTicketStaysWhileItExists(t *testing.T) {
	for name, size := range map[string][2]int{"full": {1100, 760}, "narrow": {860, 760}, "strip": {860, 520}, "wide strip": {1100, 520}} {
		t.Run(name, func(t *testing.T) {
			h := holding(t, size[0], size[1], decisionNeed("d1"), reportNeed("r1"))
			h.pick("", "keep it until May")
			before, ok := h.tt.Find("Send answer")
			if !ok {
				t.Fatalf("no send button in %q", h.tt.Texts())
			}
			h.put(meetNeed("worker"), decisionNeed("d1"), reportNeed("r1"))
			h.open("decision:d1")
			h.answer("keep it until May", "")
			if after, _ := h.tt.Find("Send answer"); after != before {
				t.Errorf("the send button moved from %v to %v", before, after)
			}
			h.press(ui.Key1)
			if n := h.f.count("akeys:a1:1"); n != 0 {
				t.Fatalf("a key reached the new worker %d times", n)
			}
			if !slices.ContainsFunc(h.tt.Announcements(), func(s string) bool { return strings.Contains(s, "a1 is waiting") }) {
				t.Errorf("announcements = %q, want the new ticket", h.tt.Announcements())
			}
			h.wait()
			h.click("Open a1")
			h.open("worker:a1")
			if h.tt.HasText("a1 is waiting") {
				t.Error("the row stays after its ticket opened")
			}
			h.press(ui.Key1)
			if n := h.f.count("akeys:a1:1"); n != 1 {
				t.Errorf("presses after the person opened it = %d, want 1", n)
			}
		})
	}
}

func TestActionsWaitAfterTheTicketChangesByItself(t *testing.T) {
	changed := func() desktop.Need {
		n := meetNeed("worker")
		n.Keys.Digest, n.Keys.Revision = "other", 10
		return n
	}
	linkedAfter := func(read time.Duration) func(h *heldWindow) {
		return func(h *heldWindow) {
			st := h.f.status[secondID]
			st.Needs.Items, st.Needs.Waiting = []desktop.Need{decisionNeed("d1")}, 1
			h.f.status[secondID] = st
			h.app.SelectFleet(secondID)
			h.wait()
			h.pick(keepIt, "")
			h.app.SelectFleet(fleetID)
			h.wait()
			if read > 0 {
				slowReads(h, read)
			}
			if err := h.app.OpenLink("handboard://open/" + secondID + "/decision/d1"); err != nil {
				h.t.Fatal(err)
			}
			h.tt.Frame()
		}
	}
	linked := linkedAfter(0)
	enter := func(h *heldWindow) { h.press(ui.KeyEnter) }
	restored := func(before func(h *heldWindow) func(app *desktop.App)) func(h *heldWindow) {
		return func(h *heldWindow) {
			h.pick(keepIt, "")
			h.restart(before(h))
		}
	}
	for _, c := range []struct {
		name   string
		start  []desktop.Need
		change func(h *heldWindow)
		act    func(h *heldWindow)
		sent   string
	}{
		{"the open ticket was answered elsewhere, key", []desktop.Need{decisionNeed("d1"), meetNeed("worker")},
			func(h *heldWindow) { h.put(meetNeed("worker")) }, func(h *heldWindow) { h.press(ui.Key1) }, "akeys:a1:1"},
		{"the open ticket was answered elsewhere, click", []desktop.Need{decisionNeed("d1"), meetNeed("worker")},
			func(h *heldWindow) { h.put(meetNeed("worker")) }, func(h *heldWindow) { _ = h.tt.Click("1 Yes"); h.tt.Frame() }, "akeys:a1:1"},
		{"the question changed, key", []desktop.Need{meetNeed("worker")},
			func(h *heldWindow) { h.put(changed()) }, func(h *heldWindow) { h.press(ui.Key1) }, "akeys:a1:1"},
		{"the question changed, click", []desktop.Need{meetNeed("worker")},
			func(h *heldWindow) { h.put(changed()) }, func(h *heldWindow) { _ = h.tt.Click("1 Yes"); h.tt.Frame() }, "akeys:a1:1"},
		{"the fleet was switched", []desktop.Need{meetNeed("worker")},
			func(h *heldWindow) {
				h.app.SelectFleet(secondID)
				h.tt.Frame()
				h.app.SelectFleet(fleetID)
				h.tt.Frame()
				h.tt.Frame()
			}, func(h *heldWindow) { h.press(ui.Key1) }, "akeys:a1:1"},
		{"the report under Mark read came by itself", []desktop.Need{decisionNeed("d1"), reportNeed("r1")},
			func(h *heldWindow) { h.put(reportNeed("r1")) }, func(h *heldWindow) { h.press(ui.KeyA) }, "ack:r1"},
		{"a typed k moves to no other worker", []desktop.Need{decisionNeed("d1"), otherWorker("a7"), otherWorker("a8")},
			func(h *heldWindow) { h.put(otherWorker("a7"), otherWorker("a8")) },
			func(h *heldWindow) { h.press(ui.KeyK); h.press(ui.Key1) }, "akeys:a8:1"},
		{"a typed k and a mark no report read", []desktop.Need{decisionNeed("d1"), reportNeed("r1"), reportNeed("r2")},
			func(h *heldWindow) { h.put(reportNeed("r1"), reportNeed("r2")) },
			func(h *heldWindow) { h.press(ui.KeyK); h.press(ui.KeyA) }, "ack:r2"},
		{"Enter reopens no ticket for a number", []desktop.Need{decisionNeed("d1"), otherWorker("a7")},
			func(h *heldWindow) { h.put(otherWorker("a7")) },
			func(h *heldWindow) { h.press(ui.KeyEnter); h.press(ui.KeyEnter); h.press(ui.Key1) }, "akeys:a7:1"},
		{"a number and Enter answer no decision that came by itself", []desktop.Need{decisionNeed("d1"), decisionNeed("d2")},
			func(h *heldWindow) { h.put(decisionNeed("d2")) },
			func(h *heldWindow) { h.press(ui.Key1); h.press(ui.KeyEnter) }, "answer:d2"},
		{"a click on Mark read", []desktop.Need{decisionNeed("d1"), reportNeed("r1")},
			func(h *heldWindow) { h.put(reportNeed("r1")) },
			func(h *heldWindow) { _ = h.tt.Click("Mark read"); h.tt.Frame() }, "ack:r1"},
		{"the supervisor's question changed", []desktop.Need{meetNeed("blocked")},
			func(h *heldWindow) {
				ask := func(digest string) {
					st := h.f.status[fleetID]
					sup := *st.Supervisor
					sup.Status, sup.Live, sup.Resumable, sup.Blocked = "running", true, false, true
					sup.Keys = &desktop.Keys{Revision: 6, Digest: digest, Pressed: 2}
					sup.Ask = &desktop.Ask{Question: "Do you want to proceed?", Options: meetNeed("blocked").Options}
					st.Supervisor = &sup
					h.f.status[fleetID] = st
					h.put(meetNeed("blocked"))
				}
				ask(screenDigest)
				h.wait()
				ask("other")
			}, func(h *heldWindow) { h.press(ui.Key1) }, "keys:1"},
		{"a pasted picture goes to no decision that came by itself", []desktop.Need{decisionNeed("d1"), decisionNeed("d2")},
			func(h *heldWindow) {
				h.f.features = []string{"answer_attachments"}
				h.tt = pasteTester(h.app, []byte("png"))
				h.wait()
				h.put(decisionNeed("d2"))
			}, func(h *heldWindow) { h.tt.Key(ui.Cmd, ui.KeyV); h.tt.Frame() }, "upload:image.png"},
		{"a dropped picture goes to no decision that came by itself", []desktop.Need{decisionNeed("d1"), decisionNeed("d2")},
			func(h *heldWindow) {
				h.f.features = []string{"answer_attachments"}
				h.put(decisionNeed("d2"))
			}, func(h *heldWindow) {
				dropOn(h.t, h.tt, "Send answer", fileOf(h.t, h.t.TempDir(), "login-error.png", 1))
			}, "upload:login-error.png"},
		{"a link switched the fleet, Enter on the decision page", []desktop.Need{decisionNeed("d1")}, linked,
			func(h *heldWindow) { h.press(ui.KeyEnter) }, "answer:d1"},
		{"a link switched the fleet, a click on the decision page", []desktop.Need{decisionNeed("d1")}, linked,
			func(h *heldWindow) { _ = h.tt.Click("Send answer"); h.tt.Frame() }, "answer:d1"},
		{"a slow read after a fleet switch, Enter", []desktop.Need{decisionNeed("d1")}, linkedAfter(1500 * time.Millisecond),
			func(h *heldWindow) { h.press(ui.KeyEnter) }, "answer:d1"},
		{"a slow read after a fleet switch, a click", []desktop.Need{decisionNeed("d1")}, linkedAfter(1500 * time.Millisecond),
			func(h *heldWindow) { _ = h.tt.Click("Send answer"); h.tt.Frame() }, "answer:d1"},
		{"a number at once after the start", []desktop.Need{meetNeed("worker")},
			func(h *heldWindow) { h.restart(nil) }, func(h *heldWindow) { h.press(ui.Key1) }, "akeys:a1:1"},
		{"a restored pick at the start, Enter", []desktop.Need{decisionNeed("d1")},
			restored(func(*heldWindow) func(*desktop.App) { return nil }), enter, "answer:d1"},
		{"a restored pick behind a slow read, Enter", []desktop.Need{decisionNeed("d1")},
			restored(func(h *heldWindow) func(*desktop.App) {
				return func(*desktop.App) { slowReads(h, 1500*time.Millisecond) }
			}), enter, "answer:d1"},
		{"a restored pick on the page a link opened, Enter", []desktop.Need{decisionNeed("d1")},
			restored(func(h *heldWindow) func(*desktop.App) {
				return func(app *desktop.App) {
					if err := app.OpenLink("handboard://open/" + fleetID + "/decision/d1"); err != nil {
						h.t.Fatal(err)
					}
				}
			}), enter, "answer:d1"},
		{"a restored pick on the decision K moved to, Enter", []desktop.Need{decisionNeed("d1"), decisionNeed("d2")},
			func(h *heldWindow) {
				h.click("Next")
				h.pick(keepIt, "")
				h.click("Previous")
				h.restart(nil)
				h.wait()
				h.press(ui.KeyK)
			}, enter, "answer:d2"},
		{"a restored pick behind a slow read after K, Enter", []desktop.Need{decisionNeed("d1"), decisionNeed("d2")},
			func(h *heldWindow) {
				h.click("Next")
				h.pick(keepIt, "")
				h.click("Previous")
				h.restart(nil)
				h.wait()
				slowReads(h, 1500*time.Millisecond)
				h.press(ui.KeyK)
			}, enter, "answer:d2"},
		{"several restored picks at the start, Enter", []desktop.Need{decisionNeed("d1"), decisionNeed("d2")},
			func(h *heldWindow) {
				d := h.f.extra["d2"]
				d.Decision.Multi = true
				h.f.extra["d2"] = d
				h.click("Next")
				h.app.AnswerChoices = []string{keepIt}
				h.tt.Frame()
				h.click("Previous")
				h.restart(nil)
				h.wait()
				h.press(ui.KeyK)
			}, enter, "answer:d2"},
		{"a second key after a press", []desktop.Need{meetNeed("worker"), otherWorker("a7")},
			func(h *heldWindow) { h.press(ui.Key1); h.tt.Frame() }, func(h *heldWindow) { h.press(ui.Key1) }, "akeys:a7:1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := holding(t, 1100, 760, c.start...)
			c.change(h)
			c.act(h)
			if n := h.f.count(c.sent); n != 0 {
				t.Fatalf("%s sent %d times before it could be read", c.sent, n)
			}
			h.wait()
			c.act(h)
			if n := h.f.count(c.sent); n != 1 {
				t.Errorf("%s sent %d times after one second, want 1", c.sent, n)
			}
		})
	}
}

func TestATicketThatJustMovedIsNotClicked(t *testing.T) {
	ticket := func(label string) func(*heldWindow) func() {
		return func(h *heldWindow) func() {
			return func() { h.click(label) }
		}
	}
	menuLine := func(label string) func(*heldWindow) func() {
		return func(h *heldWindow) func() {
			for _, text := range h.tt.Texts() {
				if n, ok := strings.CutSuffix(strings.TrimPrefix(text, "+"), " more"); ok && strings.HasPrefix(text, "+") {
					h.click(n + " more tickets")
					break
				}
			}
			h.tt.Frame()
			r, ok := h.tt.Find(label)
			if !ok {
				h.t.Fatalf("no %q in the menu: %q", label, h.tt.Texts())
			}
			return func() {
				h.tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
				h.tt.Frame()
			}
		}
	}
	few := []desktop.Need{decisionNeed("d1"), reportNeed("r1"), reportNeed("r2")}
	var many []desktop.Need
	for i := range 14 {
		many = append(many, reportNeed("r"+strconv.Itoa(i+1)))
	}
	for name, c := range map[string]struct {
		width, height  int
		start          []desktop.Need
		aim            func(*heldWindow) func()
		before, chosen string
	}{
		"wide":   {1100, 760, few, ticket("Report r1: Cookie fixed r1"), "decision:d1", "report:r1"},
		"narrow": {800, 760, few, ticket("Report r1: Cookie fixed r1"), "decision:d1", "report:r1"},
		"menu":   {800, 760, many, menuLine("Report r12: Cookie fixed r12"), "report:r1", "report:r12"},
	} {
		t.Run(name, func(t *testing.T) {
			h := holding(t, c.width, c.height, c.start...)
			click := c.aim(h)
			h.put(append([]desktop.Need{reportNeed("r20")}, c.start...)...)
			click()
			h.open(c.before)
			h.wait()
			c.aim(h)()
			h.open(c.chosen)
		})
	}
}

func TestEachDecisionKeepsItsOwnAnswer(t *testing.T) {
	items := []desktop.Need{decisionNeed("d1"), decisionNeed("d2"), reportNeed("r1")}
	h := holding(t, 1100, 760, items...)
	h.pick(keepIt, "keep it until May")
	h.click("Next")
	h.open("decision:d2")
	h.answer("", "")
	h.pick("no", "not before June")
	h.click("Previous")
	h.answer("keep it until May", keepIt)
	h.click("Open d1")
	h.answer("keep it until May", keepIt)
	h.app.Back()
	h.tt.Frame()
	h.answer("keep it until May", keepIt)
	h.app.Show(desktop.TasksScreen)
	h.tt.Frame()
	h.app.Show(desktop.BoardScreen)
	h.wait()
	h.answer("keep it until May", keepIt)
	second := h.f.status[secondID]
	second.Needs.Items, second.Needs.Waiting = []desktop.Need{decisionNeed("d1")}, 1
	h.f.status[secondID] = second
	h.app.SelectFleet(secondID)
	h.wait()
	h.open("decision:d1")
	h.answer("", "")
	h.app.SelectFleet(fleetID)
	h.wait()
	h.answer("keep it until May", keepIt)
	h.put(items...)
	h.answer("keep it until May", keepIt)
	h.click("Send answer")
	if h.f.choice != keepIt || h.f.answerNote != "keep it until May" {
		t.Fatalf("d1 was answered with %q, %q", h.f.choice, h.f.answerNote)
	}
	h.open("decision:d2")
	h.answer("not before June", "no")
}

func TestTheNextTicketInOrderFollowsAnAnswer(t *testing.T) {
	for _, c := range []struct {
		name  string
		items []desktop.Need
		act   func(h *heldWindow)
		want  string
	}{
		{"answer", []desktop.Need{decisionNeed("d1"), decisionNeed("d2"), reportNeed("r1")},
			func(h *heldWindow) {
				h.f.decision[fleetID] = h.f.extra["d2"]
				h.pick(keepIt, "")
				h.click("Send answer")
			}, "report:r1"},
		{"mark read", []desktop.Need{decisionNeed("d1"), reportNeed("r1"), decisionNeed("d2")},
			func(h *heldWindow) { h.press(ui.KeyA) }, "decision:d2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := holding(t, 1100, 760, c.items...)
			h.click("Next")
			h.wait()
			c.act(h)
			h.wait()
			h.open(c.want)
		})
	}
}

func TestTypingOnIntoALostNoteReachesNobody(t *testing.T) {
	workers := []desktop.Need{otherWorker("a7"), otherWorker("a8")}
	pressed := func(h *heldWindow) int { return h.f.count("akeys:a7:1") + h.f.count("akeys:a8:1") }
	picked := func(h *heldWindow) int { return len(h.app.AnswerChoice) }
	chords := func(h *heldWindow) {
		for _, k := range []struct {
			mods ui.Modifiers
			key  ui.Key
		}{{ui.Ctrl, ui.KeyBackspace}, {ui.Alt, ui.KeyB}, {ui.Super, ui.KeyZ}, {ui.Ctrl | ui.Alt, ui.KeyE}} {
			h.tt.Key(k.mods, k.key)
			h.clock.Advance(600 * time.Millisecond)
			h.tt.Frame()
		}
	}
	for name, c := range map[string]struct {
		rest    []desktop.Need
		open    string
		reached func(h *heldWindow) int
		end     func(h *heldWindow)
		empty   bool
		then    func(h *heldWindow)
	}{
		"one second without a key": {workers, "worker:a7", pressed, (*heldWindow).wait, false, nil},
		"no need for a while":      {workers, "worker:a7", pressed, (*heldWindow).wait, true, nil},
		"a click": {workers, "worker:a7", pressed, func(h *heldWindow) {
			h.click("Ticket 1 of 2")
			h.open("worker:a7")
		}, false, nil},
		"a decision is next":          {[]desktop.Need{decisionNeed("d2")}, "decision:d2", picked, (*heldWindow).wait, false, nil},
		"only chords for two seconds": {workers, "worker:a7", pressed, (*heldWindow).wait, false, chords},
	} {
		t.Run(name, func(t *testing.T) {
			h := holding(t, 1100, 760, append([]desktop.Need{decisionNeed("d1")}, c.rest...)...)
			h.pick("", "keep it")
			if c.empty {
				h.put()
				for range 4 {
					h.clock.Advance(600 * time.Millisecond)
					h.tt.Frame()
					h.press(ui.KeyK)
				}
			}
			h.put(c.rest...)
			for range 4 {
				h.clock.Advance(600 * time.Millisecond)
				h.tt.Frame()
				h.press(ui.KeyK)
				h.press(ui.Key1)
			}
			if c.then != nil {
				c.then(h)
				h.press(ui.Key1)
			}
			h.open(c.open)
			if n := c.reached(h); n != 0 {
				t.Fatalf("typing on reached the next ticket: %d", n)
			}
			c.end(h)
			h.press(ui.Key1)
			if c.reached(h) == 0 {
				t.Errorf("a number did nothing after %s", name)
			}
		})
	}
}

func TestTheSendChordsReachTheMessageBoxWhileTypingHolds(t *testing.T) {
	for name, mods := range map[string]ui.Modifiers{"Ctrl+Enter": ui.Ctrl, "Super+Enter": ui.Super} {
		t.Run(name, func(t *testing.T) {
			h := holding(t, 1100, 760, decisionNeed("d1"), otherWorker("a7"))
			h.pick("", "keep it")
			h.put(otherWorker("a7"))
			for range 100 {
				if h.tt.Focused("Message the supervisor") {
					break
				}
				h.press(ui.KeyTab)
			}
			h.tt.Type("one")
			h.tt.Key(mods, ui.KeyEnter)
			h.tt.Frame()
			if h.f.count("send:"+fleetID) != 1 || h.f.sentText != "one" {
				t.Errorf("sent %d times, %q", h.f.count("send:"+fleetID), h.f.sentText)
			}
		})
	}
}

func TestMovingIsNotHeldAfterThePersonsOwnAction(t *testing.T) {
	for name, c := range map[string]struct {
		items []desktop.Need
		act   func(h *heldWindow)
		next  string
		moved string
		pick  string
	}{
		"a restored pick that K moved to": {[]desktop.Need{decisionNeed("d1"), decisionNeed("d2"), reportNeed("r1")},
			func(h *heldWindow) {
				h.click("Next")
				h.pick(keepIt, "")
				h.click("Previous")
				h.restart(nil)
				h.wait()
				h.press(ui.KeyK)
			}, "decision:d2", "report:r1", keepIt},
		"mark read": {[]desktop.Need{reportNeed("r1"), reportNeed("r2"), reportNeed("r3")},
			func(h *heldWindow) { h.press(ui.KeyA) }, "report:r2", "report:r3", ""},
		"answer": {[]desktop.Need{decisionNeed("d1"), decisionNeed("d2"), reportNeed("r1")},
			func(h *heldWindow) {
				h.f.decision[fleetID] = h.f.extra["d1"]
				h.pick(keepIt, "")
				h.click("Send answer")
			}, "decision:d2", "report:r1", ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := holding(t, 1100, 760, c.items...)
			c.act(h)
			h.open(c.next)
			h.press(ui.Key1)
			h.press(ui.KeyEnter)
			h.press(ui.KeyA)
			h.open(c.next)
			if n := h.f.count("ack:r2"); n != 0 {
				t.Errorf("a report not yet read was marked %d times", n)
			}
			if h.app.AnswerChoice != c.pick || h.f.count("answer:d2") != 0 {
				t.Errorf("a ticket not yet read took the pick %q and %d answers", h.app.AnswerChoice, h.f.count("answer:d2"))
			}
			h.press(ui.KeyK)
			h.open(c.moved)
		})
	}
}

func TestMovingWaitsWhenAWorkerAsksByItselfAfterAnEarlierKey(t *testing.T) {
	asks := func(digest string) desktop.Need { n := meetNeed("worker"); n.Keys.Digest = digest; return n }
	for name, late := range map[string]bool{"the reply came at once": false, "the reply came after the person had moved on": true} {
		t.Run(name, func(t *testing.T) {
			f := holding(t, 1100, 760, asks(screenDigest), reportNeed("r1")).f
			if late {
				f.actionBlock, f.actionEntered = make(chan struct{}), make(chan struct{}, 1)
			}
			app, posted := asyncApp(t, f)
			clock := newFakeClock()
			app.Now = clock.Now
			h := &heldWindow{t: t, f: f, app: app, tt: sized(t, app, 1100, 760, false), clock: clock}
			applyUntil(t, posted, "the worker's ticket", func() bool { h.tt.Frame(); return desktop.RailOpen(app) == "worker:a1" })
			h.wait()
			h.press(ui.Key1)
			if late {
				waitActionEntered(t, f, app)
				h.press(ui.KeyK)
				close(f.actionBlock)
			}
			applyUntil(t, posted, "the key's reply", func() bool { return !app.Busy })
			drainPosts(t, posted)
			h.wait()
			h.open("report:r1")
			ask := func(digest string) {
				h.put(asks(digest), reportNeed("r1"))
				applyUntil(t, posted, "the new question", func() bool {
					i := slices.IndexFunc(app.Status.Needs.Items, func(n desktop.Need) bool { return n.Keys != nil })
					return i >= 0 && app.Status.Needs.Items[i].Keys.Digest == digest
				})
				drainPosts(t, posted)
				h.tt.Frame()
			}
			ask("second")
			h.press(ui.KeyJ)
			h.wait()
			h.open("worker:a1")
			ask("third")
			h.press(ui.KeyK)
			h.open("worker:a1")
			h.wait()
			h.press(ui.KeyK)
			h.open("report:r1")
		})
	}
}

func TestAnAnswerSentBeforeNextLeavesTheNextDecisionReadable(t *testing.T) {
	f := holding(t, 1100, 760, decisionNeed("d1"), decisionNeed("d2")).f
	f.actionBlock, f.actionEntered = make(chan struct{}), make(chan struct{}, 1)
	app, posted := asyncApp(t, f)
	tt := newTester(app)
	shown := func(text string) func() bool {
		return func() bool { tt.Frame(); return tt.HasText(text) }
	}
	applyUntil(t, posted, "the first decision", shown("Send answer"))
	app.AnswerChoice = keepIt
	click(t, tt, "Send answer")
	waitActionEntered(t, f, app)
	click(t, tt, "Next")
	drainPosts(t, posted)
	close(f.actionBlock)
	applyUntil(t, posted, "the end of the answer and the next decision", func() bool {
		tt.Frame()
		return !app.Busy && app.Decision.Decision.Ref == "d2" && tt.HasText("Send answer")
	})
	drainPosts(t, posted)
	tt.Frame()
	mustText(t, tt, "Keep the name d2?", "Send answer")
}

func TestAPictureStaysWithTheDecisionThatWasGivenIt(t *testing.T) {
	button := func(t *testing.T, tt *ui.Tester, _ string) { click(t, tt, "Add picture") }
	paste := func(t *testing.T, tt *ui.Tester, _ string) {
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()
	}
	drop := func(t *testing.T, tt *ui.Tester, pic string) { dropOn(t, tt, "Send answer", pic) }
	for name, c := range map[string]struct {
		give         func(*testing.T, *ui.Tester, string)
		check, holds bool
	}{
		"the button, with the dialog open": {button, true, false},
		"the button, during the upload":    {button, false, false},
		"a paste, during the check":        {paste, true, true},
		"a paste, during the upload":       {paste, false, false},
		"a drop, during the check":         {drop, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := holding(t, 1100, 760, decisionNeed("d1"), decisionNeed("d2")).f
			f.features = []string{"answer_attachments"}
			app, posted := asyncApp(t, f)
			pic := fileOf(t, t.TempDir(), "login-error.png", 1024)
			app.Pick = func() []string { return []string{pic} }
			tt := pasteTester(app, []byte("png"))
			applyUntil(t, posted, "the first decision", func() bool { tt.Frame(); return tt.HasText("Add picture") })
			app.AnswerChoice = keepIt
			checked, post := make(chan func(), 4), app.Post
			if c.check {
				app.Post = func(fn func()) { checked <- fn }
			} else {
				f.uploadBlock, f.uploadEntered = make(chan struct{}), make(chan struct{}, 1)
			}
			c.give(t, tt, pic)
			app.Post = post
			if c.holds {
				click(t, tt, "Send answer")
				if f.count("answer:d1") != 0 {
					t.Fatal("d1 was answered without the picture that was being checked")
				}
			}
			for entered := c.check; !entered; {
				select {
				case fn := <-posted:
					fn()
				case <-f.uploadEntered:
					entered = true
				case <-time.After(10 * time.Second):
					t.Fatal("the upload never started")
				}
			}
			tt.Frame()
			click(t, tt, "Next")
			applyUntil(t, posted, "the second decision", func() bool {
				tt.Frame()
				return app.Decision.Decision.Ref == "d2" && tt.HasText("Send answer")
			})
			drainPosts(t, posted)
			tt.Frame()
			if n := app.AnswerPictures(); n != 0 {
				t.Fatalf("d2 has %d pictures of d1", n)
			}
			app.AnswerChoice = "no"
			f.decision[fleetID] = f.extra["d2"]
			click(t, tt, "Send answer")
			applyUntil(t, posted, "the answer of d2", func() bool { return f.count("answer:d2") == 1 && !app.Busy })
			drainPosts(t, posted)
			if len(f.answerFiles) != 0 {
				t.Fatalf("d2 was answered with the files %q", f.answerFiles)
			}
			f.decision[fleetID] = f.extra["d1"]
			app.SelectFleet(secondID)
			drainPosts(t, posted)
			tt.Frame()
			if c.check {
				select {
				case fn := <-checked:
					fn()
				case <-time.After(10 * time.Second):
					t.Fatal("the check never ended")
				}
			} else {
				close(f.uploadBlock)
			}
			drainPosts(t, posted)
			if n := app.AnswerPictures(); n != 0 {
				t.Fatalf("the other fleet has %d pictures of d1", n)
			}
			app.SelectFleet(fleetID)
			applyUntil(t, posted, "d1 again", func() bool {
				tt.Frame()
				return tt.HasText("Send answer") && !tt.HasText("Stale · retrying") && app.AnswerPictures() == 1
			})
			if !slices.Equal(f.uploadedTo, []string{fleetID}) {
				t.Errorf("the picture was uploaded to %q, want %q", f.uploadedTo, fleetID)
			}
			later(app, tt)
			if app.AnswerPictures() != 1 || len(app.Chips) != 0 {
				t.Fatalf("d1 has %d pictures, the chat %d", app.AnswerPictures(), len(app.Chips))
			}
			click(t, tt, "Send answer")
			applyUntil(t, posted, "the answer of d1", func() bool { return f.count("answer:d1") == 1 && !app.Busy })
			drainPosts(t, posted)
			if len(f.answerFiles) != 1 {
				t.Errorf("d1 was answered with the files %q, want its picture", f.answerFiles)
			}
		})
	}
}

func TestScenesTicketStays(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(mode, func(t *testing.T) {
			f := goldenFixture(t)
			app := newApp(t, f)
			tt := darkTester(app, dark)
			click(t, tt, "Keep the old cookie name?")
			click(t, tt, "Note")
			tt.Type("keep it until the March release")
			st := f.status[fleetID]
			st.Needs.Items = append([]desktop.Need{otherWorker("a7")}, st.Needs.Items...)
			st.Needs.Waiting = len(st.Needs.Items)
			f.status[fleetID] = st
			app.Reload()
			tt.Frame()
			mustText(t, tt, "a7 is waiting", "Open a7", "Send answer")
			shot(t, tt, "needs-ticket-stays-"+mode)
		})
	}
}
