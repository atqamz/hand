package desktop

import (
	"testing"
	"time"
)

func TestAMachineLineSaysWhatTheBoardKnows(t *testing.T) {
	now := time.Date(2026, 11, 9, 12, 0, 0, 0, time.Local)
	today := time.Date(2026, 11, 9, 11, 2, 0, 0, time.Local).Format(time.RFC3339)
	yesterday := time.Date(2026, 11, 8, 23, 50, 0, 0, time.Local).Format(time.RFC3339)
	for _, c := range []struct {
		machine Machine
		line    string
		away    bool
	}{
		{Machine{State: "connected", Working: 2}, "2 working", false},
		{Machine{State: "connected"}, "no worker", false},
		{Machine{State: "connected", Working: 1, OpenOrders: 1}, "1 working", false},
		{Machine{State: "paired"}, "paired", false},
		{Machine{State: "unreachable", Working: 2, LastSeen: today}, "unreachable since 11:02", true},
		{Machine{State: "unreachable", LastSeen: yesterday, OpenOrders: 2}, "unreachable since Nov 8 23:50 · 2 orders held", true},
		{Machine{State: "unreachable"}, "unreachable", true},
		{Machine{State: "unreachable", LastSeen: today, NeedsUpdate: true}, "needs update, not heard since 11:02", true},
		{Machine{State: "connected", NeedsUpdate: true, OpenOrders: 1}, "needs update · 1 order held", true},
	} {
		if line, away := c.machine.line(now), c.machine.away(); line != c.line || away != c.away {
			t.Errorf("%+v = %q, away %t; want %q, away %t", c.machine, line, away, c.line, c.away)
		}
	}
}
