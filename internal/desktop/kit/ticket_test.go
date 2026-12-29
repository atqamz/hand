package kit

import "testing"

func TestTicketWordsAndChipsKeepContrast(t *testing.T) {
	for _, dark := range []bool{false, true} {
		k := ColorsFor(dark)
		for _, tone := range []TicketTone{TicketCalm, TicketWait, TicketFail, TicketAsk} {
			fill, ink := toneInk(k, tone)
			if r := wcagRatio(ink, fill); r < 4.5 {
				t.Errorf("dark=%v tone %d: word ink on its fill is %.2f, want 4.5", dark, tone, r)
			}
			chip := StripChip{Tone: tone}.ink(k)
			if r := wcagRatio(chip, k.Ticket); r < 3 {
				t.Errorf("dark=%v tone %d: chip icon on the ticket is %.2f, want 3", dark, tone, r)
			}
		}
		if r := wcagRatio(k.FG, k.Ticket); r < 7 {
			t.Errorf("dark=%v: ink on the ticket is %.2f, want 7", dark, r)
		}
		if r := wcagRatio(k.Muted, k.Ticket); r < 4.5 {
			t.Errorf("dark=%v: muted ink on the ticket is %.2f, want 4.5", dark, r)
		}
		if r := wcagRatio(k.Accent, k.Ticket); r < 3 {
			t.Errorf("dark=%v: the focus ring on the ticket is %.2f, want 3", dark, r)
		}
	}
}
