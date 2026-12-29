package state

import (
	"context"
	"testing"
	"time"
)

func TestAnAttemptThatWaitsForTheSupervisorIsNotWatched(t *testing.T) {
	for _, c := range []struct {
		name    string
		events  []string
		until   time.Duration
		later   time.Duration
		seen    map[int64]bool
		watched bool
	}{
		{name: "running", watched: true},
		{name: "turn ended, woke", events: []string{"quiet"}},
		{name: "turn ended, no wake", events: []string{"idle"}},
		{name: "blocked", events: []string{"blocked"}},
		{name: "a new turn", events: []string{"quiet", "working"}, watched: true},
		{name: "sent a message", events: []string{"quiet", "sent"}, watched: true},
		{name: "limit that resets later", until: time.Hour, watched: true},
		{name: "limit that reset", until: time.Hour, later: 2 * time.Hour},
		{name: "limit without a reset time", events: []string{"limited"}},
		{name: "seen busy after its turn", events: []string{"quiet"}, seen: map[int64]bool{1: true}, watched: true},
		{name: "seen idle without a turn event", seen: map[int64]bool{1: false}},
		{name: "seen idle before a limit reset", until: time.Hour, seen: map[int64]bool{1: false}, watched: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, advance := movingStore(t)
			ctx := context.Background()
			task := activeTask(t, s)
			spec := claudeSpec
			spec.TaskID = task.ID
			a, err := s.AddAttempt(ctx, spec, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`UPDATE attempt SET status = ? WHERE id = ?`, AttemptRunning, a.ID); err != nil {
				t.Fatal(err)
			}
			for _, kind := range c.events {
				if err := s.NoteAttempt(ctx, a.ID, kind, ""); err != nil {
					t.Fatal(err)
				}
			}
			if c.until != 0 {
				if err := s.NoteAttemptLimited(ctx, a.ID, "Session limit reached.", "anthropic", fixed.Add(c.until)); err != nil {
					t.Fatal(err)
				}
			}
			advance(c.later)
			u, err := s.UnwatchedSeeing(ctx, true, c.seen, false)
			if err != nil || (len(u.Tasks) == 0) != c.watched {
				t.Fatalf("unwatched = %+v, %v; want watched %v", u, err, c.watched)
			}
		})
	}
}

func TestAnUnansweredWakeRewindsToTheOldestOne(t *testing.T) {
	s, advance := movingStore(t)
	ctx := context.Background()
	activeTask(t, s)
	sup, err := s.AddSupervisor(ctx, supervisorSpec)
	if err != nil {
		t.Fatal(err)
	}
	for _, seq := range []int64{2, 3} {
		advance(time.Minute)
		if err := s.AdvanceWakeCursor(ctx, sup.ID, seq); err != nil {
			t.Fatal(err)
		}
	}
	sup.WakeCursor = 3
	w, ok, err := s.UnansweredWake(ctx, sup, 0)
	if err != nil || !ok || w.From != 0 || w.To != 3 || !w.At.Equal(fixed.Add(time.Minute)) {
		t.Fatalf("unanswered = %+v, %v, %v", w, ok, err)
	}
	reply := func(at time.Time) {
		t.Helper()
		if _, err := s.AddSupervisorReplies(ctx, sup.ID, "session", []Reply{{At: at.Format(time.RFC3339Nano), Body: "Read it."}}); err != nil {
			t.Fatal(err)
		}
	}
	reply(fixed)
	if _, ok, err := s.UnansweredWake(ctx, sup, 0); err != nil || !ok {
		t.Fatalf("a reply written before the wakes answered them: %v, %v", ok, err)
	}
	if sent, err := s.ResendWake(ctx, sup.ID, w); err != nil || !sent {
		t.Fatalf("resend = %v, %v", sent, err)
	}
	if got, _, err := s.LiveSupervisor(ctx); err != nil || got.WakeCursor != 0 {
		t.Fatalf("cursor = %d, %v", got.WakeCursor, err)
	}
	if sent, err := s.ResendWake(ctx, sup.ID, w); err != nil || sent {
		t.Fatalf("second resend of the same wake = %v, %v", sent, err)
	}
	reply(fixed.Add(time.Hour))
	if _, ok, err := s.UnansweredWake(ctx, sup, 0); err != nil || ok {
		t.Fatalf("still unanswered after a reply: %v, %v", ok, err)
	}
}
