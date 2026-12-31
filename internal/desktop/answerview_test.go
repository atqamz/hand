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

func eachAnswerWindow(t *testing.T, run func(t *testing.T, width, height int, dark bool)) {
	t.Helper()
	for _, size := range [][2]int{{1100, 760}, {860, 760}, {1100, 360}, {desktop.MinWindowWidth, desktop.MinWindowHeight}} {
		inBothThemes(t, fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T, dark bool) { run(t, size[0], size[1], dark) })
	}
}

func answering(t *testing.T, width, height int, dark bool, need desktop.Need, setup func(d *desktop.DecisionDetail)) *heldWindow {
	t.Helper()
	f := goldenFixture(t)
	f.keepNeeds = true
	setStatus(f, func(st *desktop.Status) {
		st.Needs.Items, st.Needs.Waiting = []desktop.Need{need}, 1
		if need.Kind == "blocked" {
			sup := *st.Supervisor
			sup.Status, sup.Live, sup.Resumable, sup.Blocked = "running", true, false, true
			sup.Keys = &desktop.Keys{Revision: 6, Digest: screenDigest, Pressed: 2}
			sup.Ask = &desktop.Ask{Question: "Do you want to proceed?", Options: need.Options}
			st.Supervisor = &sup
		}
	})
	tl := f.timeline[fleetID]
	tl.Entries = append(slices.Repeat(tl.Entries[:1], 14), tl.Entries...)
	f.timeline[fleetID] = tl
	d := f.decision[fleetID]
	d.Body = strings.Repeat("One more line of the question.\n\n", 40) + "1. Yes, keep it\n2. No, rename it"
	d.Decision.Question = d.Decision.Headline + "\n\n" + d.Body
	if setup != nil {
		setup(&d)
	}
	f.decision[fleetID] = d
	app := newApp(t, f)
	clock := newFakeClock()
	app.Now = clock.Now
	h := &heldWindow{t: t, f: f, app: app, tt: sized(t, app, width, height, dark), clock: clock}
	h.wait()
	return h
}

func scrollItem(t *testing.T, tt *ui.Tester, dy float32) {
	t.Helper()
	r, ok := tt.Find("Open ticket")
	if !ok || r.H == 0 {
		t.Fatalf("no open item in %q", brief(tt))
	}
	tt.Scroll(r.X+r.W/2, r.Y+r.H/2, 0, dy)
}

func (h *heldWindow) sees(label string) bool {
	r, ok := h.tt.Find(label)
	return ok && r.H > 0
}

func TestAKeySendsNoAnswerThatIsOutOfView(t *testing.T) {
	letters := func(d *desktop.DecisionDetail) {
		d.Options = slices.Clone(d.Options)
		d.Options[0].Key, d.Options[1].Key = "A", "B"
	}
	for name, tc := range map[string]struct {
		setup func(d *desktop.DecisionDetail)
		page  bool
		keys  []ui.Key
	}{
		"number":  {keys: []ui.Key{ui.Key1}},
		"letter":  {setup: letters, keys: []ui.Key{ui.KeyA}},
		"several": {setup: func(d *desktop.DecisionDetail) { d.Decision.Multi = true }, keys: []ui.Key{ui.Key1, ui.Key2}},
		"page":    {page: true, keys: []ui.Key{ui.Key1}},
	} {
		t.Run(name, func(t *testing.T) {
			eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := answering(t, width, height, dark, decisionNeed("d1"), tc.setup)
				if tc.page {
					h.app.OpenRef("d1")
					h.wait()
				}
				if h.sees("Yes, keep it") {
					t.Fatal("the option is in view before the key, so the window proves nothing")
				}
				for _, key := range tc.keys {
					h.tt.Key(0, key)
				}
				h.press(ui.KeyEnter)
				if n := h.f.count("answer:d1"); n != 0 {
					t.Fatalf("%d answers sent before their option was in view", n)
				}
				seen := map[string]bool{}
				for range len(tc.keys) + 1 {
					h.wait()
					for _, label := range []string{"Yes, keep it", "No, rename it"}[:len(tc.keys)] {
						seen[label] = seen[label] || h.sees(label)
					}
					if h.f.count("answer:d1") > 0 {
						t.Fatal("an answer left without a key")
					}
					h.press(ui.KeyEnter)
					if h.f.count("answer:d1") > 0 {
						break
					}
				}
				if n := h.f.count("answer:d1"); n != 1 || len(seen) != len(tc.keys) || !seen["Yes, keep it"] || len(tc.keys) > 1 && !seen["No, rename it"] {
					t.Fatalf("%d answers sent, options shown before it: %v", n, seen)
				}
			})
		})
	}
}

func TestAChoiceKeyKeepsTheShownAnswerFromLeavingForASecond(t *testing.T) {
	eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := answering(t, width, height, dark, decisionNeed("d1"), nil)
		h.press(ui.Key1)
		h.clock.Advance(750 * time.Millisecond)
		h.press(ui.Key1)
		h.clock.Advance(400 * time.Millisecond)
		h.press(ui.KeyEnter)
		if n := h.f.count("answer:d1"); n != 0 {
			t.Fatalf("%d answers sent 400 ms after a choice key", n)
		}
		h.wait()
		h.press(ui.KeyEnter)
		if n := h.f.count("answer:d1"); n != 1 {
			t.Fatalf("%d answers sent after a second without a key, want 1", n)
		}
	})
}

func TestTheSendButtonsKeysSendNoAnswerThatIsOutOfView(t *testing.T) {
	for name, key := range map[string]ui.Key{"Enter": ui.KeyEnter, "Space": ui.KeySpace} {
		t.Run(name, func(t *testing.T) {
			eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
				h := answering(t, width, height, dark, decisionNeed("d1"), nil)
				h.press(ui.Key1)
				h.wait()
				h.click("Yes, keep it")
				if !h.tt.Focused("Send answer") {
					t.Fatal("the picked option left the focus off Send answer")
				}
				if width >= kit.BoardWidth {
					mustText(t, h.tt, "send")
				}
				r, _ := h.tt.Find("Yes, keep it")
				h.tt.Scroll(r.X+r.W/2, r.Y+r.H/2, 0, -9000)
				h.wait()
				if h.sees("Yes, keep it") {
					t.Fatal("the option did not scroll out of view")
				}
				if width >= kit.BoardWidth {
					mustText(t, h.tt, "show answer")
				}
				h.press(key)
				if n := h.f.count("answer:d1"); n != 0 {
					t.Fatalf("%d answers sent while the option was out of view", n)
				}
				h.wait()
				if !h.sees("Yes, keep it") {
					t.Fatal("the key did not bring the option into view")
				}
				h.press(key)
				if n := h.f.count("answer:d1"); n != 1 {
					t.Fatalf("%d answers sent with the option in view, want 1", n)
				}
			})
		})
	}
}

func TestAScreensAnswersStayInViewAndNoKeyPressesOneThatIsNot(t *testing.T) {
	for _, kind := range []string{"blocked", "worker"} {
		t.Run(kind, func(t *testing.T) {
			eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
				need := meetNeed(kind)
				need.DenyAt = ""
				need.Excerpt = strings.Repeat("one more line of the screen\n", 40)
				h := answering(t, width, height, dark, need, nil)
				if !h.sees("1 Yes") || !h.sees("2 No") {
					t.Fatalf("the answers of a tall screen are out of view: %q", brief(h.tt))
				}

				need.Options = nil
				for i := range 9 {
					keys := []string{fmt.Sprint(i + 1)}
					if kind == "blocked" {
						keys = append(slices.Repeat([]string{"down"}, i), "enter")
					}
					need.Options = append(need.Options, desktop.AskOption{Label: fmt.Sprintf("%d %s", i+1, strings.Repeat("a long answer ", 5)), Keys: keys})
				}
				need.Keys.Options = need.Options
				h = answering(t, width, height, dark, need, nil)
				last := need.Options[8].Label
				if h.sees(last) {
					t.Fatal("the last answer is in view before its key, so the window proves nothing")
				}
				h.press(ui.Key9)
				if n := h.f.count("keys:"+strings.Join(need.Options[8].Keys, " ")) + h.f.count("akeys:a1:9"); n != 0 {
					t.Fatalf("%d keys pressed for an answer out of view", n)
				}
				h.wait()
				if !h.sees(last) {
					t.Fatal("the key did not bring its answer into view")
				}
				h.press(ui.Key9)
				if n := h.f.count("keys:"+strings.Join(need.Options[8].Keys, " ")) + h.f.count("akeys:a1:9"); n != 1 {
					t.Fatalf("%d keys pressed with the answer in view, want 1", n)
				}

				h = answering(t, width, height, dark, need, nil)
				reached := map[string]bool{}
				for range 40 {
					h.tt.Key(0, ui.KeyTab)
					h.wait()
					for _, o := range need.Options {
						if !h.tt.Focused(o.Label) {
							continue
						}
						if reached[o.Label] = true; !h.sees(o.Label) {
							t.Fatalf("Tab moved the focus to %q, which is out of view", o.Label)
						}
					}
				}
				if len(reached) < len(need.Options) {
					t.Fatalf("Tab reached %d of %d answers", len(reached), len(need.Options))
				}
			})
		})
	}
}
