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

func opened(t *testing.T, f *fixture, width, height int, dark bool) *heldWindow {
	t.Helper()
	f.keepNeeds = true
	app := newApp(t, f)
	clock := newFakeClock()
	app.Now = clock.Now
	h := &heldWindow{t: t, f: f, app: app, tt: sized(t, app, width, height, dark), clock: clock}
	h.wait()
	return h
}

func (h *heldWindow) tabTo(label string) {
	h.t.Helper()
	for range 200 {
		h.press(ui.KeyTab)
		if h.tt.Focused(label) && !h.tt.Focused("Open ticket") && !h.tt.Focused("The page") && !h.tt.Focused("Your answer") && !h.tt.Focused("Needs and workers") {
			return
		}
	}
	h.t.Fatalf("Tab does not reach %q", label)
}

func (h *heldWindow) scrollArea(area string, dy float32) {
	h.t.Helper()
	r, ok := h.tt.Find(area)
	if !ok || r.H <= 0 {
		h.t.Fatalf("no %q in view: %q", area, brief(h.tt))
	}
	h.tt.Scroll(r.X+r.W/2, r.Y+min(r.H, 20)/2, 0, dy)
	h.wait()
}

func screenOf(kind, title string, labels ...string) desktop.Need {
	need := meetNeed(kind)
	need.DenyAt, need.Title, need.Options = "", title, nil
	need.Excerpt = strings.Repeat("one more line of the screen\n", 40)
	for i, label := range labels {
		keys := []string{fmt.Sprint(i + 1)}
		if kind == "blocked" {
			keys = append(slices.Repeat([]string{"down"}, i), "enter")
		}
		need.Options = append(need.Options, desktop.AskOption{Label: label, Keys: keys})
	}
	need.Keys.Options = need.Options
	return need
}

func TestAFocusedButtonActsByKeyOnlyWhileItIsInView(t *testing.T) {
	nine := make([]string, 9)
	for i := range nine {
		nine[i] = fmt.Sprintf("%d %s", i+1, strings.Repeat("a long answer ", 5))
	}
	screen := func(kind string) func(t *testing.T, width, height int, dark bool) *heldWindow {
		return func(t *testing.T, width, height int, dark bool) *heldWindow {
			return answering(t, width, height, dark, screenOf(kind, "Bash: rm -f build · Do you want to proceed?", nine...), nil)
		}
	}
	secret := func(t *testing.T, width, height int, dark bool) *heldWindow {
		h := answering(t, width, height, dark, decisionNeed("d1"), func(d *desktop.DecisionDetail) {
			d.Secret = &desktop.SecretAsk{Name: "deploy-key"}
		})
		h.tabTo("Value of deploy-key")
		h.tt.Type(madeUpSecret)
		h.wait()
		return h
	}
	saved := func(h *heldWindow) int { return len(cardValues(h.f)) }
	calls := func(call string) func(h *heldWindow) int { return func(h *heldWindow) int { return h.f.count(call) } }
	for name, tc := range map[string]struct {
		open   func(t *testing.T, width, height int, dark bool) *heldWindow
		label  string
		area   string
		away   float32
		sent   func(h *heldWindow) int
		inkeys []ui.Key
	}{
		"blocked":    {open: screen("blocked"), label: nine[0], area: "Your answer", away: 9000, sent: calls("keys:enter")},
		"worker":     {open: screen("worker"), label: nine[0], area: "Your answer", away: 9000, sent: calls("akeys:a1:1")},
		"Not now":    {open: secret, label: "Not now", area: "Open ticket", away: -9000, sent: calls("answer:d1")},
		"Save value": {open: secret, label: "Save value", area: "Open ticket", away: -9000, sent: saved},
		"value field": {open: secret, label: "Value of deploy-key", area: "Open ticket", away: -9000, sent: saved,
			inkeys: []ui.Key{ui.KeyEnter}},
		"discard": {open: func(t *testing.T, width, height int, dark bool) *heldWindow {
			f := keptFixture(t, dirtyThree())
			d := f.attemptRefs["a2"]
			d.Attempt.Kept = strings.Repeat("it has uncommitted changes, ", 120)
			f.attemptRefs["a2"] = d
			h := opened(t, f, width, height, dark)
			h.tabTo("Discard changes and clean")
			h.press(ui.KeyEnter)
			h.wait()
			return h
		}, label: "Discard 3 files", area: "Open ticket", away: -9000, sent: calls("clean:a2")},
		"clean": {open: func(t *testing.T, width, height int, dark bool) *heldWindow {
			f := keptFixture(t, nil)
			d := f.attemptRefs["a2"]
			d.Attempt.Kept = strings.Repeat("it has uncommitted changes, ", 120)
			f.attemptRefs["a2"] = d
			return opened(t, f, width, height, dark)
		}, label: "Clean worktree", area: "Open ticket", away: -9000, sent: calls("clean:a2")},
		"discard note": {open: func(t *testing.T, width, height int, dark bool) *heldWindow {
			h := answering(t, width, height, dark, reportNeed("r1"), func(d *desktop.DecisionDetail) {
				d.Decision.Status, d.Decision.Answer = "answered", "No"
			})
			h.app.OpenRef("d1")
			h.wait()
			h.app.AnswerNote = "keep it until May"
			h.wait()
			h.tabTo("Discard note")
			h.press(ui.KeyEnter)
			h.wait()
			return h
		}, label: "Discard it", area: "The page", away: -9000, sent: func(h *heldWindow) int {
			if h.app.AnswerNote == "" {
				return 1
			}
			return 0
		}},
		"force": {open: func(t *testing.T, width, height int, dark bool) *heldWindow {
			h := answering(t, width, height, dark, screenOf("blocked", "Bash: rm -f build · Do you want to proceed?", "1 Yes", "2 No"), nil)
			h.tabTo("Screen misread?")
			h.press(ui.KeyEnter)
			h.tt.Advance(300 * time.Millisecond)
			h.wait()
			return h
		}, label: "Type queued messages anyway", sent: calls("control:force")},
		"mark read": {open: func(t *testing.T, width, height int, dark bool) *heldWindow {
			need := reportNeed("r1")
			need.Excerpt = strings.Repeat("One more line of the report.\n\n", 60)
			return answering(t, width, height, dark, need, nil)
		}, label: "Mark read", sent: calls("ack:r1")},
		"old files": {open: func(t *testing.T, width, height int, dark bool) *heldWindow {
			f := gcFixture(t)
			for i := range 30 {
				f.gc.Groups = append(f.gc.Groups, desktop.GCGroup{Path: fmt.Sprintf("reports/x%d", i), Files: 1, Bytes: 1 << 20, Oldest: "2026-08-02T09:00:00Z"})
			}
			h := opened(t, f, width, height, dark)
			h.tabTo("Delete 41 files (1330.0 MiB)")
			h.press(ui.KeyEnter)
			h.wait()
			return h
		}, label: "Delete now", area: "Open ticket", away: -9000, sent: func(h *heldWindow) int { return len(h.f.gcLog) }},
	} {
		keys := map[string]ui.Key{"Enter": ui.KeyEnter, "Space": ui.KeySpace}
		if tc.inkeys != nil {
			delete(keys, "Space")
		}
		for keyName, key := range keys {
			t.Run(name+"/"+keyName, func(t *testing.T) {
				eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
					h := tc.open(t, width, height, dark)
					h.tabTo(tc.label)
					if tc.area == "" {
						scrollUpTheChat(t, h.tt)
						h.wait()
					} else {
						h.scrollArea(tc.area, tc.away)
					}
					if h.sees(tc.label) {
						t.Fatal("the button did not scroll out of view")
					}
					h.press(key)
					if n := tc.sent(h); n != 0 {
						t.Fatalf("acted %d times while the button was out of view", n)
					}
					h.wait()
					if !h.sees(tc.label) {
						t.Fatal("the key did not bring the button into view")
					}
					h.press(key)
					if n := tc.sent(h); n != 1 {
						t.Fatalf("acted %d times with the button in view, want 1", n)
					}
				})
			})
		}
	}
}

func (h *heldWindow) zoom(percent int) {
	h.t.Helper()
	if percent == 100 {
		return
	}
	h.app.Zoom = float32(percent) / 100
	h.wait()
}

func TestTheAnswerRowStaysWholeInsideItsItem(t *testing.T) {
	labels := []string{"1 Yes", "2 Yes, and don't ask again for go test commands in this folder",
		"3 Yes, and allow all edits during this session (shift+tab)", "4 No, and tell the agent what to do differently (esc)"}
	last := labels[3]
	for _, size := range [][4]int{{1100, 760, 100}, {1100, 560, 100}, {1100, 580, 100}, {1100, 620, 100}, {900, 560, 100}, {900, 600, 100},
		{900, 620, 100}, {860, 480, 100}, {1512, 380, 100}, {1280, 480, 150}, {1366, 480, 175}, {1920, 480, 200}, {1920, 540, 200},
		{1100, 760, 100, 14}, {1100, 480, 100, 14}, {900, 480, 100, 14}, {1100, 640, 100, 15},
		{1366, 700, 150, 16}, {1440, 700, 150, 16}, {1366, 660, 150, 16}, {1600, 800, 175, 16}, {1100, 760, 100, 16}} {
		scale := drawnZoom(float32(size[2])/100, size[0])
		crowd := func(h *heldWindow) {
			h.zoom(size[2])
			if size[3] > 0 {
				h.app.Draft = strings.Repeat("a line of the message\n", size[3])
				h.app.ActionErr = "the answer was not sent"
				switch size[3] {
				case 15:
					h.app.ActionErr, h.app.Err, h.app.TimelineErr = "", "the board did not answer", "the conversation is not there"
				case 16:
					h.app.Err = "the board did not answer"
				}
				h.wait()
			}
		}
		whole := 17 * scale
		for _, length := range []int{46, 108, 200} {
			title := strings.Repeat("Bash: go test ./internal/desktop -count=1 && git push · ", 4)[:length]
			inBothThemes(t, fmt.Sprintf("%dx%d@%d/%d/%d", size[0], size[1], size[2], length, size[3]), func(t *testing.T, dark bool) {
				for _, kind := range []string{"blocked", "worker"} {
					need := screenOf(kind, title, labels...)
					if length == 200 {
						need.DenyAt = "2026-11-09T12:01:30Z"
					}
					h := answering(t, size[0], size[1], dark, need, nil)
					crowd(h)
					if send, _ := h.tt.Find("Send"); (size[3] == 14 || size[3] == 16) && send.H < kit.Control*scale-.5 {
						t.Errorf("%s: %.0f px of Send in view under an open item, the error cards and a long message", kind, send.H)
					}
					sent := func() int { return h.f.count("keys:down down down enter") + h.f.count("akeys:a1:4") }
					r, _ := h.tt.Find(last)
					if size[1] == 760 && size[3] == 0 && r.H < whole {
						t.Fatalf("%s: %.0f px of the last answer in view in a window with room for all four", kind, r.H)
					}
					h.press(ui.Key4)
					if n := sent(); n != 0 && r.H < whole {
						t.Fatalf("%s: 4 sent an answer with %.0f px of it in view", kind, r.H)
					}
					if sent() == 0 {
						h.wait()
						if r, _ = h.tt.Find(last); r.H < whole {
							t.Fatalf("%s: 4 brought %.0f px of its answer into view", kind, r.H)
						}
						h.press(ui.Key4)
					}
					if n := sent(); n != 1 {
						t.Fatalf("%s: %d answers sent, want 1", kind, n)
					}
				}

				f := goldenFixture(t)
				f.features = []string{"answer_attachments"}
				need := decisionNeed("d1")
				need.Title = title
				setStatus(f, func(st *desktop.Status) { st.Needs.Items, st.Needs.Waiting = []desktop.Need{need}, 1 })
				h := opened(t, f, size[0], size[1], dark)
				crowd(h)
				dir := t.TempDir()
				var pictures []string
				for i := range 4 {
					pictures = append(pictures, fileOf(t, dir, fmt.Sprintf("a-long-name-of-a-screenshot-%d.png", i), 1024))
				}
				h.app.Pick = func() []string { return pictures }
				h.click("Add picture")
				h.wait()
				for range 2 {
					h.scrollArea("Your answer", 9000)
				}
				if r, _ := h.tt.Find("Send answer"); r.H < whole {
					t.Fatalf("%.0f px of Send answer in view at the end of the answer row", r.H)
				}
			})
		}
	}
}

func TestEveryMessageStaysInReachWhenTheCardsGiveWay(t *testing.T) {
	const next = "Show the rest of the messages"
	for _, size := range [][3]int{{1366, 660, 150}, {1366, 700, 150}, {860, 480, 100}} {
		inBothThemes(t, fmt.Sprint(size), func(t *testing.T, dark bool) {
			h := answering(t, size[0], size[1], dark, screenOf("worker", "Bash: go test", "1 Yes", "2 No"), nil)
			h.zoom(size[2])
			scale := drawnZoom(float32(size[2])/100, size[0])
			whole := func(label string) bool {
				r, ok := h.tt.Find(label)
				return ok && r.H >= 17*scale
			}
			h.app.ActionErr, h.app.Err = "the answer was not sent", "the board did not answer"
			h.wait()
			if !whole("The action did not go through") || whole("Retry") {
				t.Fatal("the cards do not give way, so the window proves nothing")
			}
			for range 4 {
				if _, ok := h.tt.Find(next); ok {
					h.click(next)
					h.tt.Advance(time.Second)
					h.wait()
				}
			}
			if _, ok := h.tt.Find(next); ok || !whole("Retry") {
				t.Fatalf("the button does not lead to the last message: %q", brief(h.tt))
			}
			h.app.ActionErr = "the second answer was not sent"
			h.wait()
			if !whole("The action did not go through") {
				t.Fatal("a new message arrived above the edge")
			}
			h.tabTo("Retry")
			if !whole("Retry") {
				t.Fatal("Tab does not bring the last message into view")
			}
		})
	}
}

func TestTheFirstEnterInTheValueFieldSavesIt(t *testing.T) {
	eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := answering(t, width, height, dark, decisionNeed("d1"), func(d *desktop.DecisionDetail) {
			d.Secret = &desktop.SecretAsk{Name: "deploy-key"}
		})
		h.tabTo("Value of deploy-key")
		h.tt.Type(madeUpSecret)
		h.wait()
		h.press(ui.KeyEnter)
		if n := len(cardValues(h.f)); n != 1 {
			t.Fatalf("the first Enter in the field that Tab brought into view saved %d values, want 1", n)
		}
	})
}

func TestNoKeySendsAnAnswerThatItsItemCutsOff(t *testing.T) {
	for _, kind := range []string{"blocked", "worker"} {
		for width, words := range map[int]int{1100: 50, 860: 110} {
			title := strings.Repeat("a title with no end ", words)
			inBothThemes(t, fmt.Sprintf("%s/%d", kind, width), func(t *testing.T, dark bool) {
				cut := 0
				for height := 480; height <= 900; height += 12 {
					h := answering(t, width, height, dark, screenOf(kind, title, "1 Yes", "2 No"), nil)
					sent := func() int { return h.f.count("keys:enter") + h.f.count("akeys:a1:1") }
					for range 3 {
						r, _ := h.tt.Find("1 Yes")
						if r.H < 17 {
							cut++
						}
						h.press(ui.Key1)
						if sent() != 0 && r.H < 17 {
							t.Fatalf("%d high: sent an answer with %.0f px of it in view", height, r.H)
						}
						if sent() != 0 {
							break
						}
						h.wait()
					}
				}
				if cut == 0 {
					t.Fatal("no height cuts the answer off, so the windows prove nothing")
				}
			})
		}
	}
}

func TestNoKeySendsAnAnswerBelowTheWindow(t *testing.T) {
	for _, kind := range []string{"blocked", "worker"} {
		inBothThemes(t, kind, func(t *testing.T, dark bool) {
			h := answering(t, 1920, 480, dark, screenOf(kind, "Bash: go test", "1 Yes", "2 No"), nil)
			sent := func() int { return h.f.count("keys:enter") + h.f.count("akeys:a1:1") }
			h.app.ActionErr = "the answer was not sent"
			h.zoom(200)
			for range 3 {
				if r, _ := h.tt.Find("1 Yes"); r.H >= 17 {
					t.Fatalf("%.0f px of the answer in view, so the window proves nothing", r.H)
				}
				h.press(ui.Key1)
				if n := sent(); n != 0 {
					t.Fatalf("%d answers sent from below the window", n)
				}
				h.wait()
			}
			h.app.ActionErr = ""
			h.wait()
			h.press(ui.Key1)
			if n := sent(); n != 1 {
				t.Fatalf("%d answers sent with the answer back in view, want 1", n)
			}
		})
	}
}

func TestEnterAwayFromTheSendButtonSendsNoAnswerThatIsOutOfView(t *testing.T) {
	eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := answering(t, width, height, dark, decisionNeed("d1"), nil)
		h.press(ui.Key1)
		h.wait()
		h.scrollArea("Open ticket", -9000)
		r, _ := h.tt.Find("Open ticket")
		h.tt.ClickAt(r.X+r.W-30, r.Y+r.H/2)
		h.wait()
		if h.sees("Yes, keep it") || h.tt.Focused("Send answer") {
			t.Fatal("the option is in view or Send answer has the focus, so the window proves nothing")
		}
		h.press(ui.KeyEnter)
		if n := h.f.count("answer:d1"); n != 0 {
			t.Fatalf("%d answers sent while the option was out of view", n)
		}
	})
}

func TestAKeySendsNoAnswerThatIsPartlyOutOfView(t *testing.T) {
	eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := answering(t, width, height, dark, decisionNeed("d1"), nil)
		h.press(ui.Key1)
		h.wait()
		whole, _ := h.tt.Find("Yes, keep it")
		board, _ := h.tt.Find("Open ticket")
		h.scrollArea("Open ticket", whole.Y+whole.H/2-board.Y-board.H)
		if part, _ := h.tt.Find("Yes, keep it"); part.H < 3 || part.H > whole.H-3 {
			t.Fatalf("%.0f of %.0f px of the option in view, so the window proves nothing", part.H, whole.H)
		}
		h.press(ui.KeyEnter)
		if n := h.f.count("answer:d1"); n != 0 {
			t.Fatalf("%d answers sent with part of the option in view", n)
		}
	})
}

func TestPicksTooFarApartToShowTogetherAreShownInTurn(t *testing.T) {
	eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := answering(t, width, height, dark, decisionNeed("d1"), func(d *desktop.DecisionDetail) {
			d.Decision.Multi, d.Options = true, nil
			for i := range 9 {
				d.Options = append(d.Options, desktop.Option{Key: fmt.Sprint(i + 1), Value: fmt.Sprint("v", i+1), Label: fmt.Sprint("Pick ", i+1), Note: strings.Repeat("What happens then. ", 40)})
			}
		})
		h.press(ui.Key1)
		h.wait()
		h.press(ui.Key9)
		h.wait()
		if h.sees("Pick 1") || !h.sees("Pick 9") {
			t.Fatal("the picks are in view together, so the window proves nothing")
		}
		h.press(ui.KeyEnter)
		h.wait()
		if n := h.f.count("answer:d1"); n != 0 || !h.sees("Pick 1") {
			t.Fatalf("%d answers sent, first pick in view: %v", n, h.sees("Pick 1"))
		}
		h.press(ui.KeyEnter)
		if n := h.f.count("answer:d1"); n != 1 {
			t.Fatalf("%d answers sent after both picks were shown, want 1", n)
		}
	})
}

func TestQueuedMessagesCanBeTypedRightAfterTheLinkOpensTheButton(t *testing.T) {
	eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := answering(t, width, height, dark, screenOf("blocked", "Bash: rm -f build · Do you want to proceed?", "1 Yes", "2 No"), nil)
		h.click("Screen misread?")
		h.tt.Advance(300 * time.Millisecond)
		h.tt.Frame()
		h.click("Type queued messages anyway")
		h.wait()
		if n := h.f.count("control:force"); n != 1 {
			t.Errorf("the messages were typed %d times, want once", n)
		}
	})
}
