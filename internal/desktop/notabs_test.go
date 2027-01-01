package desktop_test

import "testing"

func TestNoSectionTabsWhileNoFleetIsOpen(t *testing.T) {
	sections := []string{"Skills", "Alerts", "Conversation", "Companion", "Accounts"}
	t.Run("zero fleets", func(t *testing.T) {
		_, tt := zeroFleetApp(t, noFleets, &newFleetSpy{})
		mustText(t, tt, "No fleet on this computer yet.")
		for _, s := range sections {
			mustNotText(t, tt, s)
		}
	})
	t.Run("board refused", func(t *testing.T) {
		tt := newTester(newApp(t, errorFixture()))
		tt.Frame()
		for _, s := range sections {
			mustNotText(t, tt, s)
		}
	})
	t.Run("a fleet open keeps them", func(t *testing.T) {
		tt := newTester(newApp(t, goldenFixture(t)))
		tt.Frame()
		mustText(t, tt, sections...)
	})
}
