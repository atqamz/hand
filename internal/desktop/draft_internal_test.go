package desktop

import (
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestAFlushWritesTheDraftQueuedJustBeforeIt(t *testing.T) {
	const fleet = "f0123456789ab"
	w := newDraftWriter(Drafts{Dir: t.TempDir()}, func(draftKey, string, error) {}, false)
	for i := range 200 {
		w.Flush()
		text := strconv.Itoa(i)
		w.mu.Lock()
		w.next[draftKey{fleet: fleet}] = text
		w.mu.Unlock()
		w.Flush()
		if got := w.drafts.Load(fleet); got != text {
			t.Fatalf("flush %d was answered with %q written, want %q", i, got, text)
		}
	}
}

func TestAChangeNotYetDrawnIsSavedWhenAnotherDecisionTakesTheForm(t *testing.T) {
	a := &App{DraftDir: t.TempDir()}
	a.Fleet.ID = "f0123456789ab"
	a.useAnswer("d1")
	a.AnswerNote = "arrived between two frames"
	a.useAnswer("d2")
	if got, _ := a.drafts().loadAnswer(a.Fleet.ID, "d1"); got.Note != "arrived between two frames" {
		t.Errorf("d1 saved the note %q", got.Note)
	}
}

func TestAKeptNoteIsDrawnOnlyUnderItsOwnDecision(t *testing.T) {
	a := &App{DraftDir: t.TempDir()}
	a.Fleet.ID = "f0123456789ab"
	a.useAnswer("d1")
	a.AnswerNote = "keep it until May"
	d := DecisionDetail{Decision: Decision{Ref: "d2", Status: "answered", Answer: "No"}}
	tt := ui.NewTester(func(c *ui.Context) { a.keptNote(c, palette{}, d, &a.viewerPage) }, 400, 300)
	if tt.HasText("Your unsent note") {
		t.Errorf("the note of d1 is drawn under d2: %q", tt.Texts())
	}
}
