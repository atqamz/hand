package desktop

import "testing"

func TestASkillsResultRowTakesTheToneAndIconOfItsState(t *testing.T) {
	for _, tc := range []struct{ state, tone, icon string }{
		{"added", "pass", "done"},
		{"removed", "pass", "done"},
		{"updated", "pass", "done"},
		{"review", "wait", "wait"},
		{"pending", "wait", "wait"},
		{"refused", "fail", "failed"},
		{"conflict", "fail", "failed"},
		{"unknown", "neutral", "idle"},
	} {
		tone := skillResultTone(tc.state)
		if tone != tc.tone {
			t.Errorf("row state %q has tone %q, want %q", tc.state, tone, tc.tone)
		}
		if got := stateIconName(tone); got != tc.icon {
			t.Errorf("row state %q draws the %q icon, want %q", tc.state, got, tc.icon)
		}
	}
}
