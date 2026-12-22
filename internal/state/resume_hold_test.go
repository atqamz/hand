package state

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSupervisorResumeHold(t *testing.T) {
	type step struct {
		after   time.Duration
		end     string
		session string
		turn    bool
		held    bool
	}
	min := time.Minute
	cases := []struct {
		name  string
		steps []step
	}{
		{"two crashes within the window hold the second", []step{{0, AttemptExited, "", false, false}, {10 * min, AttemptExited, "", false, true}}},
		{"an interrupt and an exit count alike", []step{{0, AttemptInterrupted, "", false, false}, {29 * min, AttemptExited, "", false, true}}},
		{"a gap over thirty minutes holds nothing", []step{{0, AttemptInterrupted, "", false, false}, {31 * min, AttemptInterrupted, "", false, false}}},
		{"a finished turn between resets the count", []step{{0, AttemptInterrupted, "", false, false}, {5 * min, AttemptInterrupted, "", true, false}, {5 * min, AttemptInterrupted, "", false, true}}},
		{"a normal stop in between is not an interruption", []step{{0, AttemptInterrupted, "", false, false}, {1 * min, AttemptStopped, "", false, false}, {1 * min, AttemptInterrupted, "", false, false}}},
		{"two starts that never found a session are not one session", []step{{0, AttemptInterrupted, "-", false, false}, {1 * min, AttemptInterrupted, "-", false, false}}},
		{"a clock that ran backward holds nothing", []step{{0, AttemptInterrupted, "", false, false}, {-10 * min, AttemptInterrupted, "", false, false}}},
		{"another session is another supervisor", []step{{0, AttemptInterrupted, "", false, false}, {1 * min, AttemptInterrupted, "other", false, false}}},
		{"a clean resume after a reboot holds nothing", []step{{0, AttemptInterrupted, "", false, false}, {2 * time.Hour, AttemptInterrupted, "", true, false}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			at := fixed
			path := t.TempDir() + "/hand.db"
			s, err := Open(path, func() time.Time { return at })
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			ctx := context.Background()
			for i, st := range c.steps {
				at = at.Add(st.after)
				spec := supervisorSpec
				if st.session == "-" {
					spec.Session = ""
				} else if st.session != "" {
					spec.Session = st.session
				}
				sup, err := s.AddSupervisor(ctx, spec)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := s.SupervisorRunning(ctx, sup.ID, supervisorTerm); err != nil {
					t.Fatal(err)
				}
				if st.turn {
					if err := s.NoteSupervisor(ctx, sup.ID, "resumed", "continues s1"); err != nil {
						t.Fatal(err)
					}
					if err := s.NoteSupervisorTurn(ctx, sup); err != nil {
						t.Fatal(err)
					}
				}
				at = at.Add(time.Second)
				ended, err := s.EndSupervisor(ctx, sup.ID, st.end, "died")
				if err != nil {
					t.Fatal(err)
				}
				if got := ended.ResumeHold != ""; got != st.held {
					t.Fatalf("step %d: held = %v, want %v (%q)", i, got, st.held, ended.ResumeHold)
				}
				again, ok, err := s.LatestSupervisor(ctx)
				if err != nil || !ok || again.ResumeHold != ended.ResumeHold {
					t.Fatalf("step %d: stored hold = %q, %v, %v", i, again.ResumeHold, ok, err)
				}
				events, err := s.EventsAfter(ctx, 0, []string{"supervisor.resume_held"}, 10)
				if err != nil {
					t.Fatal(err)
				}
				want := 0
				for _, later := range c.steps[:i+1] {
					if later.held {
						want++
					}
				}
				if len(events) != want {
					t.Fatalf("step %d: %d resume_held events, want %d", i, len(events), want)
				}
			}
		})
	}
}

func TestSupervisorTurnIsNotedOncePerDelivery(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	sup, err := s.AddSupervisor(ctx, supervisorSpec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SupervisorRunning(ctx, sup.ID, supervisorTerm); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.NoteSupervisorTurn(ctx, sup); err != nil {
			t.Fatal(err)
		}
	}
	if turns, _ := s.EventsAfter(ctx, 0, []string{"supervisor.turned"}, 10); len(turns) != 0 {
		t.Fatalf("a turn without a delivery or a resume = %d events", len(turns))
	}
	if err := s.AdvanceWakeCursor(ctx, sup.ID, 3); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.NoteSupervisorTurn(ctx, sup); err != nil {
			t.Fatal(err)
		}
	}
	if turns, _ := s.EventsAfter(ctx, 0, []string{"supervisor.turned"}, 10); len(turns) != 1 {
		t.Fatalf("turn events = %d, want 1", len(turns))
	}
}

func TestSecondInterruptionOfAContinuedAttemptSaysSo(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	ctx := context.Background()
	spec := claudeSpec
	spec.TaskID = task.ID
	term := Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}
	end := func(a Attempt, to string, turn bool) string {
		t.Helper()
		if _, err := s.AttemptRunning(ctx, a.ID, term); err != nil {
			t.Fatal(err)
		}
		if turn {
			if _, _, err := s.RecordQuiet(ctx, a.ID, ""); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.EndAttempt(ctx, a.ID, to, "terminal root process changed"); err != nil {
			t.Fatal(err)
		}
		e, ok, err := s.LatestEvent(ctx, "attempt."+to)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		return e.Detail
	}
	next := func(prev Attempt) Attempt {
		t.Helper()
		if _, err := s.CleanAttempt(ctx, prev.ID); err != nil {
			t.Fatal(err)
		}
		cont := spec
		cont.Continues = prev.ID
		a, err := s.AddAttempt(ctx, cont, "/w")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a1, err := s.AddAttempt(ctx, spec, "/w")
	if err != nil {
		t.Fatal(err)
	}
	if d := end(a1, AttemptInterrupted, false); strings.Contains(d, EndedTwice) {
		t.Fatalf("first interruption = %q", d)
	}
	a2 := next(a1)
	if d := end(a2, AttemptInterrupted, true); strings.Contains(d, EndedTwice) {
		t.Fatalf("second interruption after a finished turn = %q", d)
	}
	a3 := next(a2)
	if d := end(a3, AttemptInterrupted, false); !strings.HasSuffix(d, "; "+EndedTwice) {
		t.Fatalf("second interruption in a row = %q", d)
	}
	a4 := next(a3)
	if d := end(a4, AttemptStopped, false); strings.Contains(d, EndedTwice) {
		t.Fatalf("a stop = %q", d)
	}
}

func TestAnEndedSupervisorFinishesNoTurnAndKeepsOnlyItsOwnLastEvent(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	first, err := s.AddSupervisor(ctx, supervisorSpec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SupervisorRunning(ctx, first.ID, supervisorTerm); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EndSupervisor(ctx, first.ID, AttemptInterrupted, "died"); err != nil {
		t.Fatal(err)
	}
	second, err := s.AddSupervisor(ctx, supervisorSpec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SupervisorRunning(ctx, second.ID, supervisorTerm); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteSupervisor(ctx, second.ID, "resumed", "continues s1"); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteSupervisor(ctx, first.ID, "replied", "late reply"); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteSupervisorTurn(ctx, first); err != nil {
		t.Fatal(err)
	}
	if turns, _ := s.EventsAfter(ctx, 0, []string{"supervisor.turned"}, 10); len(turns) != 0 {
		t.Fatalf("an ended supervisor finished a turn: %+v", turns)
	}
	for _, kind := range []string{"note_held", "note_unknown"} {
		if err := s.NoteSupervisor(ctx, second.ID, kind, "the resume note"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.EndSupervisor(ctx, second.ID, AttemptInterrupted, "died"); err != nil {
		t.Fatal(err)
	}
	last, ok, err := s.SupervisorLastEvent(ctx, second)
	if err != nil || !ok || last.Kind != "supervisor.resumed" {
		t.Fatalf("last event of s2 = %+v, %v, %v", last, ok, err)
	}
}
