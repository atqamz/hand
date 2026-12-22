package state

import (
	"strconv"
	"strings"
	"testing"
)

func TestFirstTurnDetailKeepsTheLastLines(t *testing.T) {
	var screen strings.Builder
	for i := range 30 {
		screen.WriteString("line " + strconv.Itoa(i) + "\n\n  ╭───╮\n")
	}
	got, ok := FirstTurnScreen("a1: " + FirstTurnDetail(screen.String()))
	if lines := strings.Split(got, "\n"); !ok || len(lines) != 20 || lines[0] != "line 10" || lines[19] != "line 29" {
		t.Fatalf("screen = %q, %v", got, ok)
	}
	if got, ok := FirstTurnScreen("a1: " + FirstTurnDetail(strings.Repeat("x", 5000))); !ok || len(got) != screenMax {
		t.Fatalf("screen is %d bytes, %v", len(got), ok)
	}
	if got := FirstTurnDetail("\n ── \n"); got != FirstTurnNever {
		t.Fatalf("blank screen = %q", got)
	}
}
