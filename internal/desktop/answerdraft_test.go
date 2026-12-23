package desktop_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

func savedAnswers(t *testing.T, dir string) int {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(dir, "*.answer"))
	if err != nil {
		t.Fatal(err)
	}
	return len(found)
}

func reopened(t *testing.T, h *heldWindow) *heldWindow {
	t.Helper()
	h.app.FlushDrafts()
	h.app.Close()
	app := newDesktop(func() (desktop.ReadModel, error) { return h.f, nil })
	app.DraftDir, app.Now = h.app.DraftDir, h.clock.Now
	app.Boot()
	again := &heldWindow{t: t, f: h.f, app: app, tt: sized(t, app, 1100, 760, false), clock: h.clock}
	again.wait()
	return again
}

func TestAnUnsentAnswerSurvivesARestart(t *testing.T) {
	h := holding(t, 1100, 760, decisionNeed("d1"))
	h.f.features = []string{"answer_attachments"}
	second := h.f.status[secondID]
	second.Needs.Items, second.Needs.Waiting = []desktop.Need{decisionNeed("d1")}, 1
	h.f.status[secondID] = second
	h.tt = pasteTester(h.app, []byte("png"))
	h.wait()
	h.pick("yes", "keep it until May")
	h.tt.Key(ui.Cmd, ui.KeyV)
	h.wait()
	h.app.SelectFleet(secondID)
	h.wait()
	h.pick("no", "not in this fleet")

	h = reopened(t, h)
	h.answer("keep it until May", "yes")
	if n := h.app.AnswerPictures(); n != 1 {
		t.Fatalf("%d pictures after a restart, want 1", n)
	}
	mustText(t, h.tt, "image.png")
	if n := h.f.count("answer:d1"); n != 0 {
		t.Fatalf("the saved answer was sent %d times by itself", n)
	}
	h.app.SelectFleet(secondID)
	h.wait()
	h.answer("not in this fleet", "no")
	h.app.SelectFleet(fleetID)
	h.wait()
	h.click("Send answer")
	if h.f.choice != "yes" || h.f.answerNote != "keep it until May" || len(h.f.answerFiles) != 1 {
		t.Errorf("d1 was answered with %q, %q, %q", h.f.choice, h.f.answerNote, h.f.answerFiles)
	}
}

func TestASavedAnswerGoesWithItsDecision(t *testing.T) {
	closed := func(status string) func(h *heldWindow) {
		return func(h *heldWindow) {
			d := h.f.extra["d1"]
			d.Decision.Status = status
			h.f.extra["d1"] = d
		}
	}
	leaves := func(h *heldWindow) {
		st := h.f.status[fleetID]
		st.Needs.Items, st.Needs.Waiting = []desktop.Need{reportNeed("r1")}, 1
		h.f.status[fleetID] = st
	}
	for name, c := range map[string]struct {
		end  func(t *testing.T, h *heldWindow)
		kept int
	}{
		"sent": {func(t *testing.T, h *heldWindow) {
			h.f.decision[fleetID] = h.f.extra["d1"]
			h.click("Send answer")
		}, 0},
		"sent, with the answer back after a fleet switch": {func(t *testing.T, h *heldWindow) {
			h.f.decision[fleetID] = h.f.extra["d1"]
			h.f.actionBlock, h.f.actionEntered = make(chan struct{}), make(chan struct{}, 1)
			posted := make(chan func(), 64)
			h.app.Post = func(fn func()) { posted <- fn }
			h.click("Send answer")
			waitActionEntered(t, h.f, h.app)
			h.app.SelectFleet(secondID)
			drainPosts(t, posted)
			close(h.f.actionBlock)
			drainPosts(t, posted)
			h.app.FlushDrafts()
		}, 0},
		"answered elsewhere while the window is open": {func(t *testing.T, h *heldWindow) {
			closed("answered")(h)
			leaves(h)
			h.app.Reload()
			h.tt.Frame()
		}, 0},
		"withdrawn while the window is closed": {func(t *testing.T, h *heldWindow) {
			h.app.Close()
			closed("withdrawn")(h)
			leaves(h)
			reopened(t, h)
		}, 0},
		"still open, but past the end of the needs list": {func(t *testing.T, h *heldWindow) {
			leaves(h)
			reopened(t, h)
		}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			h := holding(t, 1100, 760, decisionNeed("d1"), reportNeed("r1"))
			h.pick("yes", "keep it until May")
			h.app.FlushDrafts()
			if n := savedAnswers(t, h.app.DraftDir); n != 1 {
				t.Fatalf("%d saved answers before, want 1", n)
			}
			c.end(t, h)
			if n := savedAnswers(t, h.app.DraftDir); n != c.kept {
				t.Errorf("%d saved answers, want %d", n, c.kept)
			}
		})
	}
}

func TestARestoredAnswerThatNoLongerFits(t *testing.T) {
	for name, c := range map[string]struct {
		change func(h *heldWindow)
		choice string
		pics   int
		says   string
	}{
		"other options": {func(h *heldWindow) {
			d := h.f.extra["d1"]
			d.Options = append([]desktop.Option(nil), d.Options...)
			d.Options[0].Label = "Yes, and delete the old one"
			h.f.extra["d1"] = d
		}, "", 1, "image.png"},
		"another question": {func(h *heldWindow) {
			d := h.f.extra["d1"]
			d.Decision.Question = "Delete the old name?"
			h.f.extra["d1"] = d
		}, "", 1, "image.png"},
		"the picture is gone": {func(h *heldWindow) {
			clear(h.f.inbox)
		}, "yes", 0, "image.png is no longer in inbox/"},
	} {
		t.Run(name, func(t *testing.T) {
			h := holding(t, 1100, 760, decisionNeed("d1"))
			h.f.features = []string{"answer_attachments"}
			h.tt = pasteTester(h.app, []byte("png"))
			h.wait()
			h.pick("yes", "keep it until May")
			h.tt.Key(ui.Cmd, ui.KeyV)
			h.wait()
			c.change(h)
			h = reopened(t, h)
			h.answer("keep it until May", c.choice)
			if n := h.app.AnswerPictures(); n != c.pics {
				t.Errorf("%d pictures, want %d", n, c.pics)
			}
			mustText(t, h.tt, c.says)
		})
	}
}

func TestAnAnswerThatCannotBeSavedSaysSo(t *testing.T) {
	h := holding(t, 1100, 760, decisionNeed("d1"))
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.app.DraftDir = blocked
	h.pick("yes", "keep it until May")
	h.tt.Frame()
	mustText(t, h.tt, "the draft was not saved; the folder for drafts could not be written")
	h.answer("keep it until May", "yes")
}
