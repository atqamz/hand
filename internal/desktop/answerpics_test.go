package desktop_test

import (
	"errors"
	"slices"
	"testing"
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
	for name, set := range map[string]func(*fixture){
		"too old":        func(f *fixture) { f.features = []string{"alerts"} },
		"cannot be read": func(f *fixture) { f.features = []string{"answer_attachments"}; f.featuresErr = errors.New("refused") },
	} {
		t.Run(name, func(t *testing.T) {
			f := answerPicFixture(t)
			set(f)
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
		})
	}
}

func TestAFailedAnswerPictureBlocksTheAnswerUntilRetriedOrRemoved(t *testing.T) {
	f := answerPicFixture(t)
	app := newApp(t, f)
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
	click(t, tt, "Send answer")
	if len(f.answerFiles) != 1 {
		t.Fatalf("sent files %q after the retry", f.answerFiles)
	}
}

func TestOnlyAPictureGoesInAnAnswer(t *testing.T) {
	f := answerPicFixture(t)
	app := newApp(t, f)
	notes := fileOf(t, t.TempDir(), "notes.txt", 10)
	app.Pick = func() []string { return []string{notes} }
	tt := newTester(app)
	click(t, tt, "Keep the old cookie name?")
	click(t, tt, "Add picture")
	tt.Frame()
	mustText(t, tt, "Only a picture can be attached to an answer.")
	if f.count("upload:notes.txt") != 0 {
		t.Fatal("a text file was uploaded")
	}
}
