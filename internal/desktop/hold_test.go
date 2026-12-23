package desktop_test

import (
	"slices"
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
	for name, c := range map[string]struct {
		height int
		label  string
	}{
		"full":  {760, "Report r1: Cookie fixed r1"},
		"strip": {520, "Report r1"},
	} {
		t.Run(name, func(t *testing.T) {
			h := holding(t, 1100, c.height, decisionNeed("d1"), reportNeed("r1"), reportNeed("r2"))
			h.put(reportNeed("r3"), decisionNeed("d1"), reportNeed("r1"), reportNeed("r2"))
			h.click(c.label)
			h.open("decision:d1")
			h.wait()
			h.click(c.label)
			h.open("report:r1")
		})
	}
}

func TestEachDecisionKeepsItsOwnAnswer(t *testing.T) {
	items := []desktop.Need{decisionNeed("d1"), decisionNeed("d2"), reportNeed("r1")}
	h := holding(t, 1100, 760, items...)
	h.pick("yes", "keep it until May")
	h.click("Next")
	h.open("decision:d2")
	h.answer("", "")
	h.pick("no", "not before June")
	h.click("Previous")
	h.answer("keep it until May", "yes")
	h.click("Open d1")
	h.answer("keep it until May", "yes")
	h.app.Back()
	h.tt.Frame()
	h.answer("keep it until May", "yes")
	h.app.Show(desktop.TasksScreen)
	h.tt.Frame()
	h.app.Show(desktop.BoardScreen)
	h.wait()
	h.answer("keep it until May", "yes")
	h.app.SelectFleet(secondID)
	h.tt.Frame()
	h.answer("", "")
	h.app.SelectFleet(fleetID)
	h.wait()
	h.answer("keep it until May", "yes")
	h.put(items...)
	h.answer("keep it until May", "yes")
	h.click("Send answer")
	if h.f.choice != "yes" || h.f.answerNote != "keep it until May" {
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
				h.pick("yes", "")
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
