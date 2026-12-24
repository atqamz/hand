package state

import (
	"context"
	"testing"
)

func TestLuvusAwayIsAlertedOncePerOutage(t *testing.T) {
	s, _ := alertStore(t)
	ctx := context.Background()
	raise := func(want bool) {
		t.Helper()
		if got, err := s.AlertLuvusAway(ctx, "away", ""); err != nil || got != want {
			t.Fatalf("raised = %v, %v, want %v", got, err, want)
		}
	}
	raise(true)
	raise(false)
	if err := s.LuvusBack(ctx); err != nil {
		t.Fatal(err)
	}
	raise(true)
}
