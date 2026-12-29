package state

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestAWakeIsDroppedOnlyWhenNothingIsLeftToDo(t *testing.T) {
	ctx := context.Background()
	must := func(t *testing.T, errs ...error) {
		t.Helper()
		for _, err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	note := func(t *testing.T, s *Store, a Attempt, kinds ...string) {
		t.Helper()
		for _, kind := range kinds {
			must(t, s.NoteAttempt(ctx, a.ID, kind, ""))
		}
	}
	report := func(t *testing.T, s *Store, a Attempt, by string) {
		t.Helper()
		r, err := s.AddReport(ctx, a.ID, ReportDone, "Fixed login")
		must(t, err)
		if by != "" {
			_, err = s.AckReport(ctx, r.ID, by)
			must(t, err)
		}
	}
	finish := func(t *testing.T, s *Store, a Attempt) {
		t.Helper()
		_, err := s.EndAttempt(ctx, a.ID, AttemptStopped, "stopped")
		must(t, err)
		_, err = s.CleanAttempt(ctx, a.ID)
		must(t, err)
		_, err = s.Transition(ctx, a.TaskID, StatusAbandoned)
		must(t, err)
	}
	later := func(s *Store) { s.now = func() time.Time { return fixed.Add(2 * time.Hour) } }
	timer := func(t *testing.T, s *Store, a Attempt) {
		t.Helper()
		_, err := s.AddTimer(ctx, TimerSpec{TaskID: a.TaskID, At: fixed.Add(time.Hour), Note: "check the deploy"})
		must(t, err)
		later(s)
		_, err = s.FireTimers(ctx)
		must(t, err)
	}
	answer := func(t *testing.T, s *Store, a Attempt) {
		t.Helper()
		d, err := s.Ask(ctx, a.TaskID, "Keep the old cookie name?")
		must(t, err)
		_, err = s.Answer(ctx, d.ID, "yes", "operator")
		must(t, err)
	}
	due := func(t *testing.T, s *Store, a Attempt) {
		t.Helper()
		other, err := s.AddTask(ctx, "hand", "Add the route", "")
		must(t, err)
		_, err = s.Transition(ctx, other.ID, StatusActive)
		must(t, err)
		_, err = s.AddReportNext(ctx, a.ID, ReportProgress, "Waits for the route", "task:"+TaskRef(other.ID), time.Time{})
		must(t, err)
		_, err = s.Transition(ctx, other.ID, StatusAbandoned)
		must(t, err)
	}
	limit := func(t *testing.T, s *Store, a Attempt) {
		t.Helper()
		must(t, s.NoteAttemptLimited(ctx, a.ID, "You've hit your limit", "anthropic", fixed.Add(time.Hour)))
		later(s)
		_, err := s.FireLimitResets(ctx, nil)
		must(t, err)
	}
	share := func(t *testing.T, s *Store, a Attempt) {
		t.Helper()
		must(t, s.NoteHeldSend(ctx, a.ID))
		_, err := s.FireOpenShares(ctx, func(string, string) (bool, error) { return false, nil })
		must(t, err)
	}
	for _, c := range []struct {
		name, kind string
		sent       bool
		do         func(t *testing.T, s *Store, a Attempt)
	}{
		{"an unread report", "attempt.reported", true, func(t *testing.T, s *Store, a Attempt) { report(t, s, a, "") }},
		{"a report the supervisor acknowledged", "attempt.reported", false, func(t *testing.T, s *Store, a Attempt) { report(t, s, a, "supervisor") }},
		{"a report the operator marked read", "attempt.reported", true, func(t *testing.T, s *Store, a Attempt) { report(t, s, a, "operator (desktop)") }},
		{"a blocked worker", "attempt.blocked", true, func(t *testing.T, s *Store, a Attempt) { note(t, s, a, "blocked") }},
		{"a blocked worker that works again", "attempt.blocked", false, func(t *testing.T, s *Store, a Attempt) { note(t, s, a, "blocked", "working") }},
		{"a limited worker that works again", "attempt.limited", true, func(t *testing.T, s *Store, a Attempt) { note(t, s, a, "limited", "working") }},
		{"a quiet worker that works again", "attempt.quiet", true, func(t *testing.T, s *Store, a Attempt) {
			_, _, err := s.RecordQuiet(ctx, a.ID, "")
			must(t, err)
			note(t, s, a, "working")
		}},
		{"a timer of an open task", "timer.fired", true, timer},
		{"a timer of a task that finished", "timer.fired", false, func(t *testing.T, s *Store, a Attempt) { timer(t, s, a); finish(t, s, a) }},
		{"an answer for an open task", "decision.answered", true, answer},
		{"an answer for a task that finished", "decision.answered", true, func(t *testing.T, s *Store, a Attempt) { answer(t, s, a); finish(t, s, a) }},
		{"a waiter that runs", "report.due", true, due},
		{"a waiter that was stopped", "report.due", false, func(t *testing.T, s *Store, a Attempt) {
			due(t, s, a)
			_, err := s.EndAttempt(ctx, a.ID, AttemptStopped, "stopped")
			must(t, err)
		}},
		{"a reset with a worker that waits", "limit.reset", true, limit},
		{"an open share after every worker works again", "limit.reset", true, func(t *testing.T, s *Store, a Attempt) { share(t, s, a); note(t, s, a, "working") }},
		{"a worker that waits at the share", "attempt.limited", false, func(t *testing.T, s *Store, a Attempt) { _, err := s.NoteHeldTurnEnd(ctx, a.ID); must(t, err) }},
		{"a reset after every worker works again", "limit.reset", false, func(t *testing.T, s *Store, a Attempt) { limit(t, s, a); note(t, s, a, "working") }},
		{"a reset that names the supervisor, after every worker works again", "limit.reset", true, func(t *testing.T, s *Store, a Attempt) {
			sup, err := s.AddSupervisor(ctx, supervisorSpec)
			must(t, err)
			_, err = s.NoteSupervisorLimited(ctx, sup.ID, "claude", "anthropic", "You've hit your limit", fixed.Add(time.Hour))
			must(t, err)
			limit(t, s, a)
			note(t, s, a, "working")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, _ := openTest(t)
			c.do(t, s, runningAttempt(t, s))
			recorded, err := s.EventsAfter(ctx, 0, []string{c.kind}, 10)
			must(t, err)
			if len(recorded) != 1 {
				t.Fatalf("recorded %s = %+v", c.kind, recorded)
			}
			events, err := s.WakeEventsAfter(ctx, 0, WakeKinds, 50)
			must(t, err)
			if got := slices.ContainsFunc(events, func(e Event) bool { return e.Kind == c.kind }); got != c.sent {
				t.Fatalf("%s sent = %v, want %v", c.kind, got, c.sent)
			}
		})
	}
}
