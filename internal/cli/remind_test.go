package cli_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/state"
)

const emptyBox = "● Done\n────────────\n❯\u00a0\n────────────\n"

type silent struct {
	fx      *attemptFixture
	st      *state.Store
	after   string
	handled func(string, int)
	screen  string
}

func silentFixture(t *testing.T) *silent {
	t.Helper()
	fx := newAttemptFixture(t)
	fx.start()
	return silentOn(t, fx)
}

func silentOn(t *testing.T, fx *attemptFixture) *silent {
	t.Helper()
	st := openStore(t, fx.h)
	seq, err := st.LastEventSeq(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fx.rt.set(func(rt *fakeRuntime) {
		rt.status = "working"
		rt.onPrompt = func() { rt.status = "working" }
	})
	return &silent{fx: fx, st: st, after: strconv.FormatInt(seq, 10), handled: watchedEvents(t, fx), screen: emptyBox}
}

func (s *silent) publish(status string) {
	s.fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.screen = status, s.screen })
	s.fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": status, "agent": "claude"})
	s.handled("pane.agent_status_changed", 1)
}

func (s *silent) turn() {
	s.publish("working")
	s.fx.h.advance(time.Minute)
	s.publish("done")
}

func (s *silent) exec(t *testing.T, query string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(s.fx.h.home, "hand.db"))+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(query); err != nil {
		t.Fatal(err)
	}
}

func (s *silent) quietWakes() int {
	return strings.Count(wakeLines(s.fx, s.after), ",attempt.quiet,t1,")
}

func TestASilentTurnGetsOneReminderBeforeTheSupervisorWakes(t *testing.T) {
	s := silentFixture(t)
	if err := s.st.NoteAttempt(context.Background(), 1, "keys", "enter"+state.LaunchKeys); err != nil {
		t.Fatal(err)
	}
	startWatch(t, s.fx)
	s.turn()
	sent := s.fx.rt.prompts()
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "[hand v1 reminder] ") {
		t.Fatalf("typed %q", sent)
	}
	if got, want := lastDetail(t, s.st, "attempt.sent"), "a1: reminder, "+strconv.Itoa(len(sent[0]))+" bytes"; got != want {
		t.Fatalf("attempt.sent = %q, want %q", got, want)
	}
	if out := wakeLines(s.fx, s.after); strings.Contains(out, "attempt.") {
		t.Fatalf("the reminded turn wakes: %s", out)
	}
	orient := s.fx.h.ok("orient", "--since", s.after)
	has(t, "orient", orient, "reminded")
	if strings.Contains(orient, "rows were cut") {
		t.Fatalf("orient counts the reminder as a cut wake: %s", orient)
	}

	s.turn()
	has(t, "wake", wakeLines(s.fx, s.after), "a1: turn ended without a new report; Hand reminds it", `a1: turn ended without a new report"`)
	if s.quietWakes() != 2 || len(s.fx.rt.prompts()) != 1 {
		t.Fatalf("second silent turn: typed %q, wake %s", s.fx.rt.prompts(), wakeLines(s.fx, s.after))
	}

	s.fx.h.ok("report", "add", "--attempt", "a1", "--status", "progress", "--text", "Half")
	s.turn()
	if got := lastDetail(t, s.st, "attempt.idle") + lastDetail(t, s.st, "attempt.quiet"); !strings.Contains(got, "turn ended; reported r1 progress") {
		t.Fatalf("a report after the reminder: %s", got)
	}
	if n := len(s.fx.rt.prompts()); n != 1 {
		t.Fatalf("a reported turn is reminded: typed %d", n)
	}
	if err := s.st.NoteAttempt(context.Background(), 1, "blocked", "a question"); err != nil {
		t.Fatal(err)
	}
	s.turn()
	if n := len(s.fx.rt.prompts()); n != 2 {
		t.Fatalf("a report allows no new reminder: typed %d", n)
	}
	s.turn()
	s.fx.h.ok("attempt", "send", "a1", "--text", "go on")
	s.turn()
	if n := len(s.fx.rt.prompts()); n != 4 {
		t.Fatalf("a message allows no new reminder: typed %q", s.fx.rt.prompts())
	}
}

func TestASilentTurnThatGetsNoReminderWakesAtOnce(t *testing.T) {
	const limit = "You've hit your session limit · resets 6:10am (Asia/Jakarta)"
	for _, tc := range []struct{ name, screen, sql, keys, limited string }{
		{name: "an API error", screen: "● API Error: Connection lost\n────────────\n❯\u00a0\n────────────\n"},
		{name: "a question", screen: "Do you want to proceed?\n❯ 1. Yes\n  2. No\n" + emptyBox},
		{name: "an interrupted turn", screen: "  ⎿  Interrupted · What should Claude do instead?\n" + emptyBox},
		{name: "unsent text", screen: "● Done\n────────────\n❯ wait, also\n────────────\n"},
		{name: "no input box seen", screen: "● Done\n"},
		{name: "a background job of its own", screen: emptyBox + "  ⏵⏵ bypass permissions on · 1 shell · ↓ to manage\n"},
		{name: "keys", keys: "esc"},
		{name: "a usage limit seen before", screen: "  ⎿  " + limit + "\n" + emptyBox, limited: limit},
		{name: "another machine", sql: "UPDATE attempt SET runner_id = 7"},
		{name: "a runner's cache", sql: "INSERT INTO cache (only) VALUES (1)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := silentFixture(t)
			if tc.screen != "" {
				s.screen = tc.screen
			}
			if tc.sql != "" {
				s.exec(t, tc.sql)
			}
			if tc.keys != "" {
				if err := s.st.NoteAttempt(context.Background(), 1, "keys", tc.keys); err != nil {
					t.Fatal(err)
				}
			}
			if tc.limited != "" {
				if err := s.st.NoteAttempt(context.Background(), 1, "limited", tc.limited); err != nil {
					t.Fatal(err)
				}
			}
			startWatch(t, s.fx)
			s.turn()
			if sent := s.fx.rt.prompts(); len(sent) != 0 {
				t.Fatalf("typed %q", sent)
			}
			if s.quietWakes() != 1 {
				t.Fatalf("wake: %s", wakeLines(s.fx, s.after))
			}
		})
	}
}

func TestAReminderThatFailsOrStartsNoTurnWakesTheSupervisor(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		setup                func(*fakeRuntime)
		drop, stopped, again bool
		kind                 string
		want                 string
	}{
		{name: "refused", setup: func(rt *fakeRuntime) { rt.promptFails, rt.promptFail = 1, "content_revision_conflict" },
			kind: "order.failed", want: "a1: send reminder: not sent: Luvus refused it with content_revision_conflict"},
		{name: "no answer", drop: true, again: true, kind: "order.failed", want: "a1: send reminder: may have arrived: Luvus gave no answer"},
		{name: "stopped while it typed", stopped: true, again: true, kind: "order.failed", want: "a1: send reminder: may have arrived: Hand stopped while it typed it"},
		{name: "no turn starts", setup: func(rt *fakeRuntime) { rt.onPrompt = nil },
			kind: "attempt.quiet", want: `a1: turn ended without a new report"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := silentFixture(t)
			if tc.setup != nil {
				s.fx.rt.set(tc.setup)
			}
			if tc.drop {
				s.fx.rt.srv.Handle("agent.prompt", func(json.RawMessage) (any, error) { return nil, fakeuhp.Drop })
			}
			typed := 1
			if tc.stopped {
				typed = 0
				if _, _, reminded, err := s.st.RecordTurnEnd(context.Background(), 1, "", true); err != nil || !reminded {
					t.Fatalf("RecordTurnEnd = %v, %v", reminded, err)
				}
			}
			startWatch(t, s.fx, "--every", "20ms")
			if !tc.stopped {
				s.turn()
				s.fx.h.advance(time.Hour)
			}
			eventually(t, func() bool { return strings.Contains(wakeLines(s.fx, s.after), tc.want) })
			has(t, "wake", wakeLines(s.fx, s.after), ","+tc.kind+",t1,")
			if n := len(s.fx.rt.srv.Calls("agent.prompt")); n != typed {
				t.Fatalf("typed %d times", n)
			}
			if tc.again {
				s.turn()
				has(t, "wake after a silent turn", wakeLines(s.fx, s.after), `,attempt.quiet,t1,"a1: turn ended without a new report"`)
			}
		})
	}
}

func TestAWatcherRestartDoesNotTypeTheReminderAgain(t *testing.T) {
	t.Run("before the typing", func(t *testing.T) {
		s := silentFixture(t)
		if _, _, reminded, err := s.st.RecordTurnEnd(context.Background(), 1, "", true); err != nil || !reminded {
			t.Fatalf("RecordTurnEnd = %v, %v", reminded, err)
		}
		startWatch(t, s.fx)
		eventually(t, func() bool { return lastDetail(t, s.st, "order.failed") != "" })
		has(t, "wake", wakeLines(s.fx, s.after), "a1: send reminder: may have arrived: Hand stopped while it typed it")
		if sent := s.fx.rt.prompts(); len(sent) != 0 {
			t.Fatalf("typed %q", sent)
		}
	})
	t.Run("after the typing", func(t *testing.T) {
		s := silentFixture(t)
		stop := startWatch(t, s.fx)
		s.turn()
		stop()
		s.fx.watchExited = make(chan struct{})
		startWatch(t, s.fx)
		s.turn()
		if sent := s.fx.rt.prompts(); len(sent) != 1 || lastDetail(t, s.st, "order.failed") != "" || s.quietWakes() != 2 {
			t.Fatalf("typed %q, wake %s", sent, wakeLines(s.fx, s.after))
		}
	})
}

func TestAQuickTurnAfterAMessageIsLookedAtAgain(t *testing.T) {
	old := *cli.QuietGrace
	*cli.QuietGrace = 30 * time.Second
	t.Cleanup(func() { *cli.QuietGrace = old })
	const noBox = "● Done\n"
	for _, tc := range []struct {
		name, screen, report, turnEnd string
		handed, later                 bool
		typed, listed                 int
	}{
		{name: "no report", screen: noBox, turnEnd: "a1: turn ended without a new report", typed: 1, listed: 1},
		{name: "no report, reminded first", screen: emptyBox, turnEnd: "a1: turn ended without a new report; Hand reminds it", typed: 2, listed: 2},
		{name: "no report while its own job runs", screen: emptyBox + "  ⏵⏵ bypass permissions on · 1 shell · ↓ to manage\n", turnEnd: "a1: turn ended without a new report", later: true, typed: 2, listed: 3},
		{name: "a report", screen: emptyBox, report: "Fixed", turnEnd: "a1: turn ended; reported r1 done", typed: 1},
		{name: "a report Hand sends on", screen: emptyBox, handed: true, turnEnd: "a1: turn ended; reported r2 done", typed: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s *silent
			if tc.handed {
				fx, st, after := handedFixture(t, "findings")
				s = &silent{fx: fx, st: st, after: after, handled: watchedEvents(t, fx)}
			} else {
				s = silentFixture(t)
			}
			s.screen = tc.screen
			tasks := 1
			if tc.handed {
				tasks = 2
			}
			passes := 0
			ledgerPass := func() {
				t.Helper()
				s.fx.h.ok("task", "add", "app", "Other")
				passes++
				tasks++
				s.fx.h.ok("decision", "ask", "t"+strconv.Itoa(tasks), "Go on?")
				eventually(t, func() bool {
					alerts, err := s.st.Alerts(context.Background())
					n := 0
					for _, a := range alerts {
						if a.Kind == "decision.asked" {
							n++
						}
					}
					return err == nil && n == passes
				})
			}
			quickTurn := func() {
				t.Helper()
				s.publish("working")
				switch {
				case tc.handed:
					answerFindings(s.fx)
				case tc.report != "":
					s.fx.h.ok("report", "add", "--attempt", "a1", "--status", "done", "--text", tc.report)
				}
				s.publish("done")
				ledgerPass()
				s.fx.h.advance(*cli.QuietGrace)
			}
			ended := func(detail string) func() bool {
				return func() bool {
					return slices.ContainsFunc(turnEvents(t, s.fx), func(e state.Event) bool { return e.Detail == detail })
				}
			}
			startWatch(t, s.fx, "--every", "1h")
			s.fx.h.ok("attempt", "send", "a1", "--text", "status?")
			quickTurn()
			eventually(t, ended(tc.turnEnd))
			if tc.later {
				s.turn()
				s.screen = emptyBox
				s.turn()
				eventually(t, ended("a1: turn ended without a new report; Hand reminds it"))
				s.turn()
			} else if tc.typed == 2 {
				eventually(t, func() bool { return strings.HasPrefix(lastDetail(t, s.st, "attempt.sent"), "a1: reminder, ") })
				if s.quietWakes() != 0 {
					t.Fatalf("the reminded turn wakes: %s", wakeLines(s.fx, s.after))
				}
				quickTurn()
				eventually(t, ended("a1: turn ended without a new report"))
			}
			ledgerPass()
			if sent := s.fx.rt.prompts(); len(sent) < tc.typed || !tc.handed && len(sent) != tc.typed || s.quietWakes() != tc.listed {
				t.Fatalf("typed %q, wake %s", sent, wakeLines(s.fx, s.after))
			}
		})
	}
}
