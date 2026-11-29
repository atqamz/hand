package state

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestCountEventsOfCountsOnlyTheKindsSinceTheCutoff(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	s, err := Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	note := func(at time.Time, kind string) {
		now = at
		if err := s.NoteSkills(ctx, kind, "x"); err != nil {
			t.Fatal(err)
		}
	}
	note(time.Date(2026, 10, 31, 23, 59, 59, 0, time.UTC), "synced")
	note(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), "synced")
	note(time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC), "added")
	note(time.Date(2026, 11, 1, 9, 0, 1, 0, time.UTC), "removed")
	cut := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	got, err := s.CountEventsOf(ctx, []string{"skills.synced", "skills.added"}, cut)
	if err != nil || got != 2 {
		t.Fatalf("count = %d, %v; want 2 (an event stamped at the cutoff counts, the day before does not, other kinds do not)", got, err)
	}
	if _, err := s.CountEventsOf(ctx, nil, cut); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no kinds = %v, want ErrInvalid", err)
	}
}

func TestCountEventsOfReadsAZonedCutoffAsTheSameInstantInUTC(t *testing.T) {
	ctx := context.Background()
	zone := time.FixedZone("UTC+7", 7*60*60)
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, zone)
	s, err := Open(filepath.Join(t.TempDir(), "hand.db"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	note := func(at time.Time) {
		now = at
		if err := s.NoteSkills(ctx, "synced", "x"); err != nil {
			t.Fatal(err)
		}
	}
	note(time.Date(2026, 11, 29, 23, 59, 0, 0, zone))
	note(time.Date(2026, 11, 30, 3, 0, 0, 0, zone))
	note(time.Date(2026, 11, 30, 9, 0, 0, 0, zone))
	midnight := time.Date(2026, 11, 30, 0, 0, 0, 0, zone)
	got, err := s.CountEventsOf(ctx, []string{"skills.synced"}, midnight)
	if err != nil || got != 2 {
		t.Fatalf("count = %d, %v; want 2 (03:00 and 09:00 local are today, 23:59 the day before is not)", got, err)
	}
}
