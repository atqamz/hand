package desktop_test

import (
	"testing"

	"github.com/atqamz/hand/internal/desktop"
)

func TestScenesNeedsUnreachableRunner(t *testing.T) {
	const title = "Runner laptop unreachable since 14:02; a1 is not ended; 1 order held"
	for _, dark := range []bool{false, true} {
		mode := map[bool]string{false: "light", true: "dark"}[dark]
		t.Run(mode, func(t *testing.T) {
			f := goldenFixture(t)
			st := f.status[fleetID]
			st.Needs.Items = []desktop.Need{{
				Kind: "unreachable", Ref: "laptop", Title: title, Word: "UNREACHABLE", Tone: "fail",
				Task: "t1", Attempt: "a1",
			}}
			st.Needs.Waiting = 1
			f.status[fleetID] = st
			tt := darkTester(newApp(t, f), dark)
			mustText(t, tt, "UNREACHABLE", title, "View a1")
			shot(t, tt, "needs-unreachable-"+mode)
		})
	}
}
