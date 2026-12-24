package desktop

import "testing"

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
