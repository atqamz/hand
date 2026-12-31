package desktop

import (
	"testing"
	"time"
)

func TestATicketThatChangesByItselfDropsThePendingFocusAndTheArmedClean(t *testing.T) {
	a := &App{}
	ticket := func(ref string) []Need { return []Need{{Kind: "decision", Ref: ref, Decision: ref}} }
	a.aim(ticket("d1"), "decision:d1")
	a.focusSend, a.focusNote, a.cleanArm = true, true, "a1"
	a.aim(ticket("d2"), "decision:d2")
	if a.focusSend || a.focusNote || a.cleanArm != "" {
		t.Errorf("after d1 left, focus = %v, %v and the armed clean = %q", a.focusSend, a.focusNote, a.cleanArm)
	}
}

func TestAChosenTicketIsNotHeldByTheTypingIntoTheOneThatLeft(t *testing.T) {
	now := time.Date(2026, time.November, 1, 5, 0, 0, 0, time.UTC)
	a := &App{Now: func() time.Time { return now }}
	a.hold.typing, a.hold.keyed = true, now
	if !a.settling() {
		t.Fatal("typing did not hold the keys")
	}
	a.chooseNeed("report:r1")
	if a.settling() {
		t.Error("the chosen ticket is still held")
	}
}

func TestAPictureForAnotherDecisionEndsNoPauseOfTheOpenOne(t *testing.T) {
	a := &App{answerFor: "f\x00d2"}
	a.onAnswer("f\x00d1", func() { a.addAnswerPic(chip{title: "login-error.png"}, &refusal{msg: "too large"}) })
	if a.hold.acted != 0 {
		t.Error("a picture for d1 counts as an act in d2")
	}
}
