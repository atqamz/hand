package desktop_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

func answerPicFixture(t *testing.T) *fixture {
	t.Helper()
	f := choiceFixture(t)
	f.features = []string{"answer_attachments"}
	return f
}

func TestScenesAnswerPicture(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(mode, func(t *testing.T) {
			f := answerPicFixture(t)
			app := newApp(t, f)
			pic := fileOf(t, t.TempDir(), "login-error.png", 212<<10)
			app.Pick = func() []string { return []string{pic} }
			tt := darkTester(app, dark)
			click(t, tt, "Keep the old cookie name?")
			click(t, tt, "Yes, keep it")
			click(t, tt, "Add picture")
			tt.Frame()
			choiceShot(t, tt, "choice-picture-"+mode)
			mustText(t, tt, "Add picture", "login-error.png", "Send answer")
		})
	}
}

func TestAnAnswerCarriesItsPictureAndClearsItAfterwards(t *testing.T) {
	f := answerPicFixture(t)
	app := newApp(t, f)
	pic := fileOf(t, t.TempDir(), "login-error.png", 1024)
	app.Pick = func() []string { return []string{pic} }
	tt := newTester(app)
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Yes, keep it")
	click(t, tt, "Add picture")
	click(t, tt, "Send answer")
	if f.choice != "1. Yes, keep it" || !slices.Equal(f.answerFiles, []string{"20261101-050000-1-login-error.png"}) {
		t.Fatalf("sent choice %q files %q", f.choice, f.answerFiles)
	}
	if app.AnswerPictures() != 0 {
		t.Fatalf("%d pictures stayed after the answer", app.AnswerPictures())
	}
}

func TestABoardThatDoesNotListAnswerAttachmentsGetsNoPicker(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(*fixture)
		say  string
	}{
		{"too old", func(f *fixture) { f.features = []string{"alerts"} }, "This board is too old to take a picture in an answer. Update hand on its host."},
		{"cannot be read", func(f *fixture) { f.features = []string{"answer_attachments"}; f.featuresErr = errors.New("refused") }, "Could not check this board for pictures in an answer. Try again."},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := answerPicFixture(t)
			c.set(f)
			app := newApp(t, f)
			calls := 0
			app.Pick = func() []string { calls++; return nil }
			tt := newTester(app)
			click(t, tt, "Keep the old cookie name?")
			click(t, tt, "Add picture")
			tt.Frame()
			if calls != 0 || app.AnswerPictures() != 0 {
				t.Fatalf("picker opened %d times, %d pictures", calls, app.AnswerPictures())
			}
			mustText(t, tt, c.say)
		})
	}
}

func TestAFailedAnswerPictureBlocksTheAnswerUntilRetriedOrRemoved(t *testing.T) {
	f := answerPicFixture(t)
	app, now := newApp(t, f), time.Now()
	app.Now = func() time.Time { return now }
	pic := fileOf(t, t.TempDir(), "login-error.png", 1024)
	f.uploadErr = errors.New("the connection dropped")
	app.Pick = func() []string { return []string{pic} }
	tt := newTester(app)
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Yes, keep it")
	click(t, tt, "Add picture")
	click(t, tt, "Send answer")
	if n := f.count("answer:d1"); n != 0 {
		t.Fatalf("an answer with a failed picture was posted %d times", n)
	}
	f.uploadErr = nil
	app.RetryAnswerPicture(app.AnswerPictureID(0))
	tt.Frame()
	now = now.Add(time.Second)
	tt.Frame()
	click(t, tt, "Send answer")
	if len(f.answerFiles) != 1 {
		t.Fatalf("sent files %q after the retry", f.answerFiles)
	}
}

func TestOnlyAPictureGoesInAnAnswer(t *testing.T) {
	for _, name := range []string{"notes.txt", "shot.heic", "shot.bmp"} {
		t.Run(name, func(t *testing.T) {
			f := answerPicFixture(t)
			app := newApp(t, f)
			file := fileOf(t, t.TempDir(), name, 10)
			app.Pick = func() []string { return []string{file} }
			tt := newTester(app)
			click(t, tt, "Keep the old cookie name?")
			click(t, tt, "Add picture")
			tt.Frame()
			mustText(t, tt, "Only a picture can be attached to an answer.")
			if f.count("upload:"+name) != 0 {
				t.Fatal("a file the board does not take as a picture was uploaded")
			}
		})
	}
}

const pastedPicture = "20261101-050000-1-image.png"

func pasteTester(app *desktop.App, clip []byte) *ui.Tester {
	desktop.NewWindow(app)
	first := true
	return readFirstTicket(app, ui.NewTester(func(c *ui.Context) {
		if first {
			first = false
			c.Services().WriteClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, clip))))
		}
		app.View(c)
	}, windowWidth, windowHeight))
}

func dropOn(t *testing.T, tt *ui.Tester, text string, paths ...string) bool {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("no %q to drop on", text)
	}
	taken := tt.DropFiles(r.X+2, r.Y+2, paths...)
	tt.Frame()
	return taken
}

func openDecisionCard(t *testing.T, tt *ui.Tester) { click(t, tt, "Keep the old cookie name?") }

func openDecisionPage(app *desktop.App, tt *ui.Tester) {
	app.OpenRef("d1")
	tt.Frame()
}

func TestAPictureReachesTheOpenAnswer(t *testing.T) {
	paste := func(t *testing.T, tt *ui.Tester, _ string) {
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()
	}
	drop := func(t *testing.T, tt *ui.Tester, file string) {
		if !dropOn(t, tt, "Send answer", file) {
			t.Fatal("the decision did not take the dropped file")
		}
	}
	for _, c := range []struct {
		name  string
		page  bool
		focus string
		give  func(*testing.T, *ui.Tester, string)
		sent  string
		chat  bool
	}{
		{"paste in the card's note", false, "Note", paste, pastedPicture, false},
		{"paste on an option of the card", false, "Yes, keep it", paste, pastedPicture, false},
		{"paste in the page's note", true, "Note", paste, pastedPicture, false},
		{"paste on an option of the page", true, "Yes, keep it", paste, pastedPicture, false},
		{"drop on the card", false, "", drop, "20261101-050000-1-login-error.png", false},
		{"drop on the page", true, "", drop, "20261101-050000-1-login-error.png", false},
		{"paste after opening the ticket", false, "ticket", paste, pastedPicture, false},
		{"paste on a button of the chat pane", false, "Attach files", paste, "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := answerPicFixture(t)
			app := newApp(t, f)
			tt := pasteTester(app, []byte("png"))
			if c.page {
				openDecisionPage(app, tt)
			} else {
				openDecisionCard(t, tt)
			}
			app.Pick = func() []string { return nil }
			if c.focus != "ticket" {
				click(t, tt, "Yes, keep it")
				if c.focus != "" {
					click(t, tt, c.focus)
				}
			}
			c.give(t, tt, fileOf(t, t.TempDir(), "login-error.png", 1024))
			if c.chat {
				if app.AnswerPictures() != 0 || len(app.Chips) != 1 {
					t.Fatalf("answer %d, chat %d", app.AnswerPictures(), len(app.Chips))
				}
				return
			}
			if c.focus == "ticket" {
				click(t, tt, "Yes, keep it")
			}
			if app.AnswerPictures() != 1 || len(app.Chips) != 0 || app.Draft != "" || app.AnswerNote != "" {
				t.Fatalf("answer %d, chat %d, draft %q, note %q", app.AnswerPictures(), len(app.Chips), app.Draft, app.AnswerNote)
			}
			click(t, tt, "Send answer")
			if !slices.Equal(f.answerFiles, []string{c.sent}) {
				t.Fatalf("sent files %q", f.answerFiles)
			}
		})
	}
}

func TestAPictureDroppedWhileTheBoardCannotBeReadKeepsAChipToRetry(t *testing.T) {
	f := answerPicFixture(t)
	f.featuresErr = errors.New("refused")
	app := newApp(t, f)
	tt := newTester(app)
	openDecisionCard(t, tt)
	dropOn(t, tt, "Send answer", fileOf(t, t.TempDir(), "login-error.png", 1024))
	mustText(t, tt, "login-error.png")
	if app.AnswerPictures() != 1 || len(f.uploaded) != 0 {
		t.Fatalf("%d chips, uploaded %q", app.AnswerPictures(), f.uploaded)
	}
	if n := strings.Count(strings.Join(tt.Texts(), "\n"), "Could not check this board"); n != 1 {
		t.Fatalf("the failed check is said %d times in %q", n, tt.Texts())
	}
	f.featuresErr = nil
	app.Busy = true
	app.RetryAnswerPicture(app.AnswerPictureID(0))
	app.Busy = false
	if app.AnswerPictures() != 1 || len(f.uploaded) != 0 {
		t.Fatalf("Retry during another action left %d chips, uploaded %q", app.AnswerPictures(), f.uploaded)
	}
	app.RetryAnswerPicture(app.AnswerPictureID(0))
	tt.Frame()
	if app.AnswerPictures() != 1 || len(f.uploaded) != 1 {
		t.Fatalf("after Retry %d chips, uploaded %q", app.AnswerPictures(), f.uploaded)
	}
}

func TestPicturesDroppedTogetherAreCheckedOnceAndKeepTheirOrder(t *testing.T) {
	f := answerPicFixture(t)
	app := newApp(t, f)
	tt := newTester(app)
	openDecisionCard(t, tt)
	dir := t.TempDir()
	dropOn(t, tt, "Send answer", fileOf(t, dir, "b.png", 1), fileOf(t, dir, "a.png", 1))
	if got := f.count("features"); got != 1 {
		t.Fatalf("the board was asked %d times for one drop", got)
	}
	click(t, tt, "Yes, keep it")
	click(t, tt, "Send answer")
	want := []string{"20261101-050000-1-b.png", "20261101-050000-2-a.png"}
	if !slices.Equal(f.answerFiles, want) {
		t.Fatalf("sent files %q, want %q", f.answerFiles, want)
	}
}

func TestAKeptBoardTakesNoPictureForAnAnswer(t *testing.T) {
	f := answerPicFixture(t)
	app := newApp(t, f)
	app.SelectFleet(secondID)
	posted := queued(app)
	tt := pasteTester(app, []byte("png"))
	answer := selectUnanswered(t, f, app, posted, fleetID)
	later(app, tt)
	openDecisionCard(t, tt)
	applyUntil(t, posted, "the kept decision's form", func() bool {
		tt.Frame()
		return tt.HasText("Send answer")
	})
	give := func() {
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()
		dropOn(t, tt, "Send answer", fileOf(t, t.TempDir(), "login-error.png", 1))
		settle(t, posted)
	}
	mustText(t, tt, "Stale · retrying")
	give()
	if app.AnswerPictures() != 0 || len(app.Chips) != 0 || len(f.uploaded) != 0 {
		t.Fatalf("kept: answer %d, chat %d, uploaded %q", app.AnswerPictures(), len(app.Chips), f.uploaded)
	}
	answer()
	applyUntil(t, posted, "the fresh read", func() bool {
		tt.Frame()
		return tt.HasText("Send answer") && !tt.HasText("Stale · retrying")
	})
	give()
	applyUntil(t, posted, "both pictures", func() bool {
		tt.Frame()
		return app.AnswerPictures() == 2
	})
	if app.AnswerPictures() != 2 || len(app.Chips) != 0 {
		t.Fatalf("read again: answer %d, chat %d", app.AnswerPictures(), len(app.Chips))
	}
}

func TestTextPastedIntoTheNoteStaysText(t *testing.T) {
	f := answerPicFixture(t)
	app := newApp(t, f)
	desktop.NewWindow(app)
	first := true
	tt := ui.NewTester(func(c *ui.Context) {
		if first {
			first = false
			c.Services().WriteClipboard("keep it")
		}
		app.View(c)
	}, windowWidth, windowHeight)
	openDecisionCard(t, tt)
	click(t, tt, "Note")
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if app.AnswerNote != "keep it" || app.AnswerPictures() != 0 {
		t.Fatalf("note %q, %d pictures", app.AnswerNote, app.AnswerPictures())
	}
}

func TestPastedAndDroppedPicturesKeepTheRulesOfTheButton(t *testing.T) {
	dir := t.TempDir()
	eleven := make([]string, 11)
	for i := range eleven {
		eleven[i] = fileOf(t, dir, string(rune('a'+i))+".png", 1)
	}
	for _, c := range []struct {
		name     string
		features []string
		paths    []string
		say      string
		uploads  int
	}{
		{"too old", []string{"alerts"}, eleven[:1], "This board is too old to take a picture in an answer. Update hand on its host.", 0},
		{"not a picture", nil, []string{filepath.Join(dir, "notes.txt")}, "Only a picture can be attached to an answer.", 0},
		{"eleven", nil, eleven, "At most 10 pictures go in one answer.", 10},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := answerPicFixture(t)
			if c.features != nil {
				f.features = c.features
			}
			app := newApp(t, f)
			tt := newTester(app)
			openDecisionCard(t, tt)
			dropOn(t, tt, "Send answer", c.paths...)
			mustText(t, tt, c.say)
			if len(f.uploaded) != c.uploads {
				t.Fatalf("uploaded %d, want %d", len(f.uploaded), c.uploads)
			}
		})
	}
	t.Run("over 10 MiB", func(t *testing.T) {
		f := answerPicFixture(t)
		app := newApp(t, f)
		tt := pasteTester(app, make([]byte, 10<<20+1))
		openDecisionCard(t, tt)
		click(t, tt, "Note")
		tt.Key(ui.Cmd, ui.KeyV)
		tt.Frame()
		mustText(t, tt, "10.0 MiB is over the 10 MiB limit. Paste its path instead.")
		if len(f.uploaded) != 0 {
			t.Fatal("a picture over the limit was uploaded")
		}
	})
}

func picturedAnswer(t *testing.T, width, height int, dark bool, pictures int) *heldWindow {
	t.Helper()
	h := answering(t, width, height, dark, decisionNeed("d1"), nil)
	h.f.features = []string{"answer_attachments"}
	dir := t.TempDir()
	for i := range pictures {
		h.app.AttachAnswer(fileOf(t, dir, fmt.Sprintf("login-error-on-the-second-try-%d.png", i), 1024))
	}
	h.wait()
	if n := h.app.AnswerPictures(); n != pictures {
		t.Fatalf("%d pictures, want %d", n, pictures)
	}
	h.scrollArea("Your answer", 9000)
	return h
}

func TestAPictureThatJustMovedIsNotRemoved(t *testing.T) {
	eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := picturedAnswer(t, width, height, dark, 3)
		const remove = "Remove login-error-on-the-second-try-0.png"
		was, _ := h.tt.Find(remove)
		h.app.LoseAnswerPicture()
		h.tt.Frame()
		h.tt.Frame()
		if now, _ := h.tt.Find(remove); samePx(now.Y+now.H, was.Y+was.H) {
			t.Fatalf("%q stays at %v, so the click proves nothing", remove, now)
		}
		h.click(remove)
		h.wait()
		if n := h.app.AnswerPictures(); n != 2 {
			t.Fatalf("a click right after the move left %d pictures, want 2", n)
		}
		h.click(remove)
		h.wait()
		if n := h.app.AnswerPictures(); n != 1 {
			t.Errorf("a click after a second left %d pictures, want 1", n)
		}
	})
}

func TestAnAnswerIsSentRightAfterItsPictureIsRemoved(t *testing.T) {
	eachAnswerWindow(t, func(t *testing.T, width, height int, dark bool) {
		h := picturedAnswer(t, width, height, dark, 1)
		h.app.AnswerChoice = keepIt
		h.wait()
		h.scrollArea("Your answer", -9000)
		h.click("Remove login-error-on-the-second-try-0.png")
		h.tt.Frame()
		if n := h.app.AnswerPictures(); n != 0 {
			t.Fatalf("%d pictures stayed after Remove", n)
		}
		h.click("Send answer")
		h.wait()
		if n := h.f.count("answer:d1"); n != 1 || len(h.f.answerFiles) != 0 {
			t.Errorf("the answer was sent %d times, with the files %q", n, h.f.answerFiles)
		}
	})
}
