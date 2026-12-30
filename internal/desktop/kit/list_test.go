package kit

import "testing"

func TestListRowSignsAndFocusKeepContrast(t *testing.T) {
	for _, dark := range []bool{false, true} {
		k := ColorsFor(dark)
		for _, name := range []string{SignBlocked, SignFailed, SignDecision, SignReport, SignWorking, SignWait, SignNosup, SignDone, SignIdle} {
			if r := wcagRatio(SignColor(k, name), k.BG); r < 3 {
				t.Errorf("dark=%v: the %s sign on the list is %.2f, want 3", dark, name, r)
			}
			for _, ground := range []struct {
				name string
				got  float64
			}{{"sidebar", wcagRatio(SignColor(k, name), k.BG)}, {"selected row", wcagRatio(SignColor(k, name), k.Here)}} {
				if ground.got < 3 {
					t.Errorf("dark=%v: the %s sign on the %s is %.2f, want 3", dark, name, ground.name, ground.got)
				}
			}
		}
		if r := wcagRatio(k.Accent, k.BG); r < 3 {
			t.Errorf("dark=%v: the focus ring on the list is %.2f, want 3", dark, r)
		}
	}
}
