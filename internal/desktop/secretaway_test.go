package desktop_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

var madeUpRefusal = &desktop.APIError{Status: 400, Code: "bad_request", Message: "made up refusal"}

func answersNoWorker(h *heldWindow) {
	h.t.Helper()
	for _, key := range []ui.Key{ui.KeyK, ui.Key1} {
		h.press(key)
		h.clock.Advance(150 * time.Millisecond)
		h.tt.Frame()
	}
	for _, sent := range []string{"akeys:a7:1", "akeys:a8:1"} {
		if h.f.count(sent) != 0 {
			h.t.Errorf("k and 1 sent %s", sent)
		}
	}
}

func answeredLate(h *heldWindow, posts int, send func(*heldWindow), before func()) {
	h.t.Helper()
	posted := postLater(h.app)
	send(h)
	late := make([]func(), posts)
	for i := range late {
		late[i] = waitPost(h.t, posted)
	}
	h.app.Post = nil
	h.wait()
	before()
	for _, arrive := range late {
		arrive()
	}
}

func pasteLines(h *heldWindow) { paste(h.tt, "made up one\nmade up two\n") }

func pressClear(key ui.Key) func(*heldWindow) {
	return func(h *heldWindow) {
		pasteLines(h)
		h.tt.Key(ui.Shift, ui.KeyTab)
		h.tt.Frame()
		h.press(key)
	}
}

func retryWhileAway(clicks int) func(*heldWindow) {
	return func(h *heldWindow) {
		h.f.fail = errStopped
		h.clock.Advance(time.Minute)
		h.wait()
		for range clicks {
			h.click("Retry")
		}
		h.f.fail = nil
		h.clock.Advance(time.Minute)
		h.wait()
	}
}

func TestNoWorkerIsAnsweredWhenAValueMayBeTypedOnACard(t *testing.T) {
	leaves := func(h *heldWindow, items ...desktop.Need) {
		st := h.f.status[fleetID]
		st.Needs.Items, st.Needs.Waiting = items, len(items)
		h.f.status[fleetID] = st
	}
	workers := []desktop.Need{otherWorker("a7"), otherWorker("a8")}
	for _, tc := range []struct {
		name  string
		given func(*fixture)
		next  []desktop.Need
		page  bool
		step  func(*heldWindow)
		posts int
		want  string
		field bool
	}{
		{name: "cleared by mouse", field: true, step: func(h *heldWindow) {
			pasteLines(h)
			h.click("Clear")
		}},
		{name: "cleared by Enter", field: true, step: pressClear(ui.KeyEnter)},
		{name: "cleared by Space", field: true, step: pressClear(ui.KeySpace)},
		{name: "cleared on the decision page", page: true, field: true, step: func(h *heldWindow) {
			pasteLines(h)
			h.click("Clear")
		}},
		{name: "several lines pasted", step: pasteLines},
		{name: "refused after Enter", posts: 1, want: "made up refusal", given: func(f *fixture) { f.sec.cardErr = madeUpRefusal }, field: true, step: func(h *heldWindow) {
			h.tt.Type(madeUpSecret)
			h.press(ui.KeyEnter)
		}},
		{name: "refused after Save", posts: 1, want: "made up refusal", given: func(f *fixture) { f.sec.cardErr = madeUpRefusal }, field: true, step: func(h *heldWindow) {
			h.tt.Type(madeUpSecret)
			h.tt.Frame()
			h.click("Save value")
		}},
		{name: "refused after several lines", posts: 1, want: "made up refusal", given: func(f *fixture) { f.sec.cardErr = madeUpRefusal }, field: true, step: func(h *heldWindow) {
			pasteLines(h)
			h.press(ui.KeyEnter)
		}},
		{name: "refused as too long", posts: 1, want: "made up refusal", given: func(f *fixture) { f.sec.cardErr = madeUpRefusal }, field: true, step: func(h *heldWindow) {
			paste(h.tt, strings.Repeat("a", 32769))
			h.press(ui.KeyEnter)
		}},
		{name: "not now refused", posts: 2, want: "The action did not go through", given: func(f *fixture) { f.action = madeUpRefusal }, field: true, step: func(h *heldWindow) {
			h.click("Not now")
		}},
		{name: "saved by Enter", posts: 1, next: workers, step: func(h *heldWindow) {
			h.tt.Type(madeUpSecret)
			h.press(ui.KeyEnter)
		}},
		{name: "saved by click", posts: 1, next: workers, step: func(h *heldWindow) {
			h.tt.Type(madeUpSecret)
			h.tt.Frame()
			h.click("Save value")
		}},
		{name: "saved with its answer unread", posts: 1, given: func(f *fixture) { f.sec.cardErr = &desktop.AppliedUnread{} }, next: workers, step: func(h *heldWindow) {
			h.tt.Type(madeUpSecret)
			h.press(ui.KeyEnter)
		}},
		{name: "saved, the next ticket asks too", posts: 1, next: append([]desktop.Need{decisionNeed("d2")}, workers...), step: func(h *heldWindow) {
			h.tt.Type(madeUpSecret)
			h.press(ui.KeyEnter)
		}},
		{name: "retry of the conversation", field: true, step: retryWhileAway(1)},
		{name: "retry of the board", field: true, step: retryWhileAway(2)},
		{name: "retry of the older messages", field: true, given: func(f *fixture) {
			tl := f.timeline[fleetID]
			tl.Older, f.olderErr = 1, errStopped
			f.timeline[fleetID] = tl
		}, step: func(h *heldWindow) {
			h.app.Older()
			h.wait()
			h.click("Retry")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := secretHolding(t, func(f *fixture) {
				theCardsPage(f)
				if tc.given != nil {
					tc.given(f)
				}
			}, append([]desktop.Need{decisionNeed("d1")}, workers...)...)
			h.app.Clock = h.clock
			h.app.StartRefresh()
			if tc.page {
				h.app.OpenRef("d1")
				h.wait()
			}
			h.click("Value of deploy-key")
			drop := func() {
				if tc.next != nil {
					leaves(h, tc.next...)
				}
			}
			if tc.posts > 0 {
				answeredLate(h, tc.posts, tc.step, drop)
			} else {
				tc.step(h)
			}
			h.tt.Frame()
			h.tt.Frame()
			if tc.next != nil && desktop.RailOpen(h.app) == "decision:d1" {
				t.Fatal("the answered card is still open")
			}
			if tc.want != "" {
				mustText(t, h.tt, tc.want)
			}
			if n := h.f.count("secrets:card:d1"); n != min(tc.posts, 1) && tc.given == nil || n > 1 {
				t.Errorf("the value was sent %d times", n)
			}
			if tc.field && !h.tt.Focused("Value of deploy-key") {
				t.Error("the field did not take the keys back")
			}
			answersNoWorker(h)
		})
	}
}

func TestRetryLeavesAValueFieldThatDidNotHaveTheKeys(t *testing.T) {
	for _, tc := range []struct {
		name  string
		given []string
	}{
		{"never used", nil},
		{"a message written since", []string{"Value of deploy-key", "Message the supervisor"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := secretHolding(t, theCardsPage, decisionNeed("d1"), otherWorker("a7"))
			h.app.Clock = h.clock
			h.app.StartRefresh()
			for _, label := range tc.given {
				h.click(label)
			}
			retryWhileAway(1)(h)
			h.tt.Frame()
			if h.tt.Focused("Value of deploy-key") {
				t.Error("Retry moved the keys into the value field")
			}
		})
	}
}

func TestNoWorkerIsAnsweredWhenAValueMayBeTypedOnThePage(t *testing.T) {
	const added, set = "Value of the new secret", "New value of mail-token"
	open := func(field string) func(*heldWindow) {
		return func(h *heldWindow) {
			if field == added {
				h.click("Add secret")
			} else {
				h.click("New value for mail-token")
			}
			h.click(field)
		}
	}
	away := errors.New("made up: no route to the board")
	for _, tc := range []struct {
		name  string
		given func(*fixture)
		field string
		step  func(*heldWindow)
		posts int
		want  string
		keeps bool
	}{
		{name: "new secret cleared", field: added, keeps: true, step: func(h *heldWindow) {
			pasteLines(h)
			h.click("Clear")
		}},
		{name: "new value cleared", field: set, keeps: true, step: func(h *heldWindow) {
			pasteLines(h)
			h.click("Clear")
		}},
		{name: "several lines pasted", field: set, step: pasteLines},
		{name: "new secret refused", posts: 1, want: "made up refusal", given: func(f *fixture) { f.sec.runErr = madeUpRefusal }, field: added, keeps: true, step: func(h *heldWindow) {
			h.tt.Type(madeUpSecret)
			h.press(ui.KeyEnter)
		}},
		{name: "new value refused as too long", posts: 1, want: "made up refusal", given: func(f *fixture) { f.sec.runErr = madeUpRefusal }, field: set, keeps: true, step: func(h *heldWindow) {
			paste(h.tt, strings.Repeat("a", 32769))
			h.press(ui.KeyEnter)
		}},
		{name: "new secret saved", posts: 1, want: " done", field: added, step: func(h *heldWindow) {
			h.tt.Type(madeUpSecret)
			h.press(ui.KeyEnter)
		}},
		{name: "new value saved", posts: 1, want: "mail-token done", field: set, step: func(h *heldWindow) {
			h.tt.Type(madeUpSecret)
			h.press(ui.KeyEnter)
		}},
		{name: "removal cancelled", field: set, step: func(h *heldWindow) {
			h.click("Remove mail-token")
			h.click("Keep mail-token")
		}},
		{name: "removal refused", posts: 1, want: "made up refusal", given: func(f *fixture) { f.sec.runErr = madeUpRefusal }, field: set, step: func(h *heldWindow) {
			h.click("Remove mail-token")
			h.click("Yes, remove mail-token")
		}},
		{name: "retry of a stale list", field: set, step: func(h *heldWindow) {
			h.f.sec.listErr = away
			desktop.LoadSecrets(h.app)
			h.wait()
			h.click("Retry")
		}},
		{name: "retry of an unread list", given: func(f *fixture) { f.sec.listErr = away }, step: func(h *heldWindow) {
			h.f.sec.listErr = nil
			h.click("Retry")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := secretHolding(t, tc.given, decisionNeed("d1"), otherWorker("a7"), otherWorker("a8"))
			h.app.ShowSecrets(true)
			h.wait()
			if tc.field != "" {
				open(tc.field)(h)
			}
			if tc.posts > 0 {
				answeredLate(h, tc.posts, tc.step, func() {})
			} else {
				tc.step(h)
			}
			h.wait()
			if tc.want != "" {
				mustText(t, h.tt, tc.want)
			}
			if tc.keeps && !h.tt.Focused(tc.field) {
				t.Error("the field did not take the keys back")
			}
			answersNoWorker(h)
		})
	}
}
