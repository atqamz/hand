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
