package desktop_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
		end      func(t *testing.T, h *heldWindow)
		kept     int
		noteOnly bool
	}{
		"sent": {func(t *testing.T, h *heldWindow) {
			h.f.decision[fleetID] = h.f.extra["d1"]
			h.click("Send answer")
		}, 0, false},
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
			applyUntil(t, posted, "the sent answer leaving the disk", func() bool {
				h.app.FlushDrafts()
				return savedAnswers(t, h.app.DraftDir) == 0
			})
		}, 0, false},
		"answered elsewhere while the window is open": {func(t *testing.T, h *heldWindow) {
			closed("answered")(h)
			leaves(h)
			h.app.Reload()
			h.tt.Frame()
		}, 1, true},
		"answered elsewhere with the same note": {func(t *testing.T, h *heldWindow) {
			d := h.f.extra["d1"]
			d.Decision.Status, d.Decision.Answer = "answered", "Yes\n\nkeep it until May"
			h.f.extra["d1"] = d
			leaves(h)
			h.app.Reload()
			h.tt.Frame()
		}, 0, false},
		"answered elsewhere with the note inside a longer line": {func(t *testing.T, h *heldWindow) {
			d := h.f.extra["d1"]
			d.Decision.Status, d.Decision.Answer = "answered", "No, keep it until May please"
			h.f.extra["d1"] = d
			leaves(h)
			h.app.Reload()
			h.tt.Frame()
		}, 1, true},
		"answered elsewhere, and the first look at it failed": {func(t *testing.T, h *heldWindow) {
			closed("answered")(h)
			leaves(h)
			reads := make(chan chan error)
			h.f.decisionIn = reads
			var failing atomic.Bool
			failing.Store(true)
			t.Cleanup(func() { close(reads) })
			go func() {
				for answer := range reads {
					if failing.Load() {
						answer <- errors.New("the board did not answer")
					} else {
						answer <- nil
					}
				}
			}()
			h.app.Reload()
			h.tt.Frame()
			failing.Store(false)
			h.app.Reload()
			h.tt.Frame()
		}, 1, true},
		"withdrawn while the window is closed": {func(t *testing.T, h *heldWindow) {
			h.app.Close()
			closed("withdrawn")(h)
			leaves(h)
			reopened(t, h)
		}, 1, true},
		"still open, but past the end of the needs list": {func(t *testing.T, h *heldWindow) {
			leaves(h)
			reopened(t, h)
		}, 1, false},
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
			if !c.noteOnly {
				return
			}
			raw, err := os.ReadFile(filepath.Join(h.app.DraftDir, fleetID+".d1.answer"))
			if err != nil {
				t.Fatal(err)
			}
			if want := `{"note":"keep it until May"}`; string(raw) != want {
				t.Errorf("saved %s, want %s", raw, want)
			}
		})
	}
}

func noteKeptElsewhere(t *testing.T) *heldWindow {
	t.Helper()
	h := holding(t, 1440, 760, decisionNeed("d1"), reportNeed("r1"))
	h.pick("yes", "keep it until May")
	h.app.Draft = "half a message"
	d := h.f.extra["d1"]
	d.Decision.Status, d.Decision.Answer = "answered", "No"
	h.f.extra["d1"], h.f.decision[fleetID] = d, d
	h.put(reportNeed("r1"))
	mustText(t, h.tt, "d1 is no longer open", "Your unsent note is kept on its page.")

	h.click("Show note")
	h.wait()
	mustText(t, h.tt, "Your unsent note", "keep it until May")
	return h
}

func TestANoteOfADecisionAnsweredElsewhereCanBeTakenBack(t *testing.T) {
	for name, c := range map[string]struct {
		clicks []string
		draft  string
	}{
		"added to the message":   {[]string{"Add to message"}, "half a message\nNote on d1: keep it until May"},
		"discarded after asking": {[]string{"Discard note", "Keep note", "Discard note", "Discard it"}, "half a message"},
	} {
		t.Run(name, func(t *testing.T) {
			h := noteKeptElsewhere(t)
			for _, label := range c.clicks {
				mustText(t, h.tt, "Your unsent note")
				h.app.FlushDrafts()
				if n := savedAnswers(t, h.app.DraftDir); n != 1 {
					t.Fatalf("%d saved answers before %q, want 1", n, label)
				}
				h.click(label)
				h.wait()
			}
			if h.app.Draft != c.draft {
				t.Errorf("the message box holds %q, want %q", h.app.Draft, c.draft)
			}
			mustNotText(t, h.tt, "Your unsent note")
			h.app.FlushDrafts()
			if n := savedAnswers(t, h.app.DraftDir); n != 0 {
				t.Errorf("%d saved answers, want 0", n)
			}
		})
	}
}

func TestAddToMessageWaitsForASendThatIsRunning(t *testing.T) {
	for name, leave := range map[string]bool{"on the same fleet": false, "after leaving the fleet and coming back": true} {
		t.Run(name, func(t *testing.T) {
			h := noteKeptElsewhere(t)
			h.app.Draft = "deploy it now"
			if err := (desktop.Drafts{Dir: h.app.DraftDir}).Save(fleetID, h.app.Draft); err != nil {
				t.Fatal(err)
			}
			h.f.actionBlock, h.f.actionEntered = make(chan struct{}), make(chan struct{}, 1)
			posted := queued(h.app)
			h.app.Send()
			waitActionEntered(t, h.f, h.app)
			if leave {
				h.app.SelectFleet(secondID)
				settle(t, posted)
				h.app.SelectFleet(fleetID)
				settle(t, posted)
				h.app.OpenRef("d1")
				settle(t, posted)
			}
			h.wait()
			h.click("Add to message")
			if h.app.Draft != "deploy it now" {
				t.Errorf("the message box holds %q while it is being sent", h.app.Draft)
			}
			close(h.f.actionBlock)
			applyUntil(t, posted, "the sent message leaving the box", func() bool { return h.app.Draft == "" })
			settle(t, posted)
			h.wait()
			h.click("Add to message")
			if want := "Note on d1: keep it until May"; h.app.Draft != want {
				t.Errorf("the message box holds %q, want %q", h.app.Draft, want)
			}
		})
	}
}

func TestANoteStaysUntilTheMessageDraftIsSaved(t *testing.T) {
	h := noteKeptElsewhere(t)
	blocked := filepath.Join(h.app.DraftDir, fleetID+".txt")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	want := "half a message\nNote on d1: keep it until May"
	for range 2 {
		h.click("Add to message")
		h.wait()
		if h.app.Draft != want {
			t.Errorf("the message box holds %q, want %q", h.app.Draft, want)
		}
		mustText(t, h.tt, "Your unsent note")
		if n := savedAnswers(t, h.app.DraftDir); n != 1 {
			t.Fatalf("%d saved answers while the draft cannot be saved, want 1", n)
		}
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	h.click("Add to message")
	h.wait()
	mustNotText(t, h.tt, "Your unsent note")
	if got := (desktop.Drafts{Dir: h.app.DraftDir}).Load(fleetID); got != want {
		t.Errorf("saved message %q, want %q", got, want)
	}
	if n := savedAnswers(t, h.app.DraftDir); n != 0 {
		t.Errorf("%d saved answers, want 0", n)
	}
}

func TestANoteOfASecretDecisionIsNeverKept(t *testing.T) {
	for name, pageOpen := range map[string]bool{"answered while on the board": false, "answered with its page open": true} {
		t.Run(name, func(t *testing.T) {
			h := holding(t, 1100, 760, decisionNeed("d1"), reportNeed("r1"))
			d := h.f.extra["d1"]
			d.Secret = &desktop.SecretAsk{Name: "deploy-key"}
			h.f.extra["d1"] = d
			h = reopened(t, h)
			h.app.Fleet.Host = rtHostA
			h.wait()
			if pageOpen {
				h.app.OpenRef("d1")
				h.wait()
			}
			mustText(t, h.tt, "Paired host · give the value in the Hand window there")
			h.pick("yes", "hunter2")
			h.app.FlushDrafts()
			path := filepath.Join(h.app.DraftDir, fleetID+".d1.answer")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "hunter2") {
				t.Errorf("the note of a secret decision is on disk: %s", raw)
			}
			d.Secret, d.Decision.Status, d.Decision.Answer = nil, "answered", "deploy-key now has a value."
			h.f.extra["d1"], h.f.decision[fleetID] = d, d
			if pageOpen {
				h.app.Reload()
				h.wait()
				mustNotText(t, h.tt, "Your unsent note")
				mustNotText(t, h.tt, "hunter2")
				return
			}
			h.put(reportNeed("r1"))
			mustNotText(t, h.tt, "d1 is no longer open")
			h.app.FlushDrafts()
			if n := savedAnswers(t, h.app.DraftDir); n != 0 {
				t.Errorf("%d saved answers, want 0", n)
			}
		})
	}
}

func TestEveryKeptNoteIsAnnounced(t *testing.T) {
	for name, discarded := range map[string]bool{"when its turn comes": false, "unless it was discarded first": true} {
		t.Run(name, func(t *testing.T) {
			h := holding(t, 1100, 760, reportNeed("r1"))
			for _, ref := range []string{"d1", "d2", "d3", "d4"} {
				d := h.f.decision[fleetID]
				d.Decision.Ref, d.Decision.Status, d.Decision.Answer = ref, "answered", "No"
				h.f.extra[ref] = d
				path := filepath.Join(h.app.DraftDir, fleetID+"."+ref+".answer")
				if err := os.WriteFile(path, []byte(`{"note":"keep it until May"}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			h = reopened(t, h)
			mustText(t, h.tt, "d1 is no longer open", "d2 is no longer open", "d3 is no longer open")
			mustNotText(t, h.tt, "d4 is no longer open")
			if discarded {
				h.app.OpenRef("d4")
				h.wait()
				h.click("Discard note")
				h.click("Discard it")
			}
			h.tt.Advance(9 * time.Second)
			if discarded {
				mustNotText(t, h.tt, "d4 is no longer open")
				return
			}
			mustText(t, h.tt, "d4 is no longer open")
		})
	}
}

func TestAKeptNoteIsAnnouncedAfterAFleetSwitch(t *testing.T) {
	h := holding(t, 1100, 760, decisionNeed("d1"), reportNeed("r1"))
	h.pick("yes", "keep it until May")
	d := h.f.extra["d1"]
	d.Decision.Status, d.Decision.Answer = "answered", "No"
	h.f.extra["d1"] = d
	posted := queued(h.app)
	reads := make(chan chan error, 8)
	h.f.decisionIn = reads
	st := h.f.status[fleetID]
	st.Needs.Items, st.Needs.Waiting = []desktop.Need{reportNeed("r1")}, 1
	h.f.status[fleetID] = st
	h.app.Reload()
	var first chan error
	pumpUntil(t, posted, func() bool {
		select {
		case first = <-reads:
		default:
		}
		return first != nil
	})
	h.app.SelectFleet(secondID)
	first <- nil
	settle(t, posted)
	h.tt.Frame()
	mustNotText(t, h.tt, "d1 is no longer open")

	h.f.decisionIn = nil
	h.app.SelectFleet(fleetID)
	settle(t, posted)
	h.tt.Frame()
	mustText(t, h.tt, "d1 is no longer open")

	h.app.SelectFleet(secondID)
	settle(t, posted)
	h.tt.Frame()
	mustNotText(t, h.tt, "d1 is no longer open")
	mustNotText(t, h.tt, "Show note")

	h.app.SelectFleet(fleetID)
	settle(t, posted)
	h.tt.Frame()
	mustText(t, h.tt, "d1 is no longer open")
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
	for name, more := range map[string]string{"tried again at close": "", "a newer note is kept": " and June"} {
		t.Run(name, func(t *testing.T) {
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

			if err := os.Remove(blocked); err != nil {
				t.Fatal(err)
			}
			h.tt.Type(more)
			h.tt.Frame()
			h.app.Close()
			raw, err := os.ReadFile(filepath.Join(blocked, fleetID+".d1.answer"))
			if err != nil {
				t.Fatal(err)
			}
			if want := `"note":"keep it until May` + more + `"`; !strings.Contains(string(raw), want) {
				t.Errorf("saved %s, want %s", raw, want)
			}
		})
	}
}

func TestAnAnswerTooLongToSaveSaysWhy(t *testing.T) {
	h := holding(t, 1100, 760, decisionNeed("d1"))
	h.pick("yes", "")
	h.app.AnswerNote = strings.Repeat("<", 12<<10)
	h.tt.Frame()
	h.tt.Frame()
	mustText(t, h.tt, "the draft was not saved; send or shorten the note")
	mustNotText(t, h.tt, "the draft was not saved; the folder for drafts could not be written")
}

func TestAPictureStillBeingCheckedIsKeptWhenTheWindowCloses(t *testing.T) {
	h := holding(t, 1100, 760, decisionNeed("d1"))
	h.f.features = []string{"answer_attachments"}
	h.tt = pasteTester(h.app, []byte("png"))
	h.wait()
	h.pick("yes", "")
	h.tt.Key(ui.Cmd, ui.KeyV)
	h.wait()
	h.app.FlushDrafts()
	h.app.Close()
	app := newDesktop(func() (desktop.ReadModel, error) { return h.f, nil })
	app.DraftDir = h.app.DraftDir
	app.Boot()
	posted := queued(app)
	release := make(chan struct{})
	h.f.headBlock = map[string]chan struct{}{fleetID: release}
	h.f.headEntered = make(chan string, 1)
	defer func() {
		close(release)
		settle(t, posted)
	}()
	tt := sized(t, app, 1100, 760, false)
	tt.Frame()
	select {
	case <-h.f.headEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("the saved picture was never checked")
	}
	app.AnswerNote = "typed while the picture is checked"
	tt.Frame()
	app.Close()
	raw, err := os.ReadFile(filepath.Join(app.DraftDir, fleetID+".d1.answer"))
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Note  string              `json:"note"`
		Files []desktop.InboxFile `json:"files"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Note != "typed while the picture is checked" || len(saved.Files) != 1 {
		t.Errorf("saved %s, want the new note and the picture", raw)
	}
}
