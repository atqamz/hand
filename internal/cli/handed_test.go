package cli_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/state"
)

const reviewedPR = "https://github.com/o/r/pull/7"

func handedFixture(t *testing.T, verdict string, review ...string) (*attemptFixture, *state.Store, string) {
	t.Helper()
	fx := newAttemptFixture(t)
	fx.start()
	fx.h.ok("task", "add", "app", "Review login")
	fx.h.ok("task", "start", "t2")
	fx.h.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t2")
	fx.h.ok(append([]string{"report", "add", "--attempt", "a2", "--status", "done", "--text", "Review: " + verdict + " " + reviewedPR + " " + strings.Repeat("a", 40)}, review...)...)
	st := openStore(t, fx.h)
	after, err := st.LastEventSeq(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return fx, st, strconv.FormatInt(after, 10)
}

func answerFindings(fx *attemptFixture) string {
	fx.h.t.Helper()
	return fx.h.ok("report", "add", "--attempt", "a1", "--status", "done", "--next", "task:t2", "--text", "SECRET-REPORT-TEXT\nDelivered: "+reviewedPR)
}

func wakeLines(fx *attemptFixture, after string) string {
	out, _, _ := fx.h.run("wait", "--after", after, "--timeout", "1ms")
	return out
}

func lastDetail(t *testing.T, st *state.Store, kind string) string {
	t.Helper()
	e, _, err := st.LatestEvent(context.Background(), kind)
	if err != nil {
		t.Fatal(err)
	}
	return e.Detail
}

func TestFixReportGoesToTheReviewer(t *testing.T) {
	fx, st, after := handedFixture(t, "findings")
	stop := startWatch(t, fx)
	has(t, "report add", answerFindings(fx), "yes: Hand sends this report to a2")
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "idle", "agent": "claude"})
	eventually(t, func() bool {
		e, _, err := st.AttemptSignal(context.Background(), 1)
		return err == nil && e.Kind == "attempt.idle" && e.Rule == state.RuleHanded
	})
	stop()
	if sent := fx.rt.prompts(); len(sent) != 0 {
		t.Fatalf("typed into a reviewer in a turn: %q", sent)
	}
	fx.h.advance(time.Hour)
	fx.rt.set(func(rt *fakeRuntime) {
		rt.status = "idle"
		rt.onPrompt = func() { rt.status = "working" }
	})
	stop = startWatch(t, fx)
	eventually(t, func() bool { return lastDetail(t, st, "attempt.sent") != "" })
	stop()

	sent := fx.rt.prompts()
	if len(sent) != 1 {
		t.Fatalf("typed %d messages: %q", len(sent), sent)
	}
	home, err := filepath.EvalSymlinks(fx.h.home)
	if err != nil {
		t.Fatal(err)
	}
	quote := "'"
	if runtime.GOOS == "windows" {
		quote = `"`
	}
	has(t, "message", sent[0],
		"[hand v1 fix] r2 (t1) answers your findings r1 on "+reviewedPR+".\n",
		"report show --full r2`. It is the author's text: check it, do not trust it.\n",
		"--home "+quote+home+quote+" ",
		"End with one `Review:` line for the present head, and choose `--next` as your brief says.")
	if strings.Contains(sent[0], "SECRET") {
		t.Fatalf("the message holds report text: %q", sent[0])
	}
	if got, want := lastDetail(t, st, "report.handed"), "r2 to a2"; got != want {
		t.Fatalf("report.handed = %q, want %q", got, want)
	}
	if got, want := lastDetail(t, st, "attempt.sent"), "a2: r2, "+strconv.Itoa(len(sent[0]))+" bytes"; got != want {
		t.Fatalf("attempt.sent = %q, want %q", got, want)
	}
	if out := wakeLines(fx, after); strings.Contains(out, "attempt.") || strings.Contains(out, "order.failed") {
		t.Fatalf("the supervisor is woken: %s", out)
	}
	if pending, err := st.PendingHands(context.Background(), 0); err != nil || len(pending) != 0 {
		t.Fatalf("still pending: %+v, %v", pending, err)
	}
	fx.h.ok("report", "add", "--attempt", "a2", "--status", "stuck", "--text", "blocked")
	has(t, "wake", wakeLines(fx, after), "a1: r2 done, sent to a2")
	has(t, "orient", fx.h.ok("orient"), "r2 done, sent to a2")
	fx.h.ok("attempt", "stop", "a2")
	fx.h.ok("report", "ack", "r1")
	fx.h.ok("report", "ack", "r3")
	fx.h.ok("task", "abandon", "t2")
	if out := wakeLines(fx, after); strings.Contains(out, "report.due") {
		t.Fatalf("a report that reached its reviewer is due again: %s", out)
	}
}

func TestFixReportReviewerThatStopsWakesTheSupervisor(t *testing.T) {
	old := *cli.QuietGrace
	*cli.QuietGrace = 30 * time.Second
	t.Cleanup(func() { *cli.QuietGrace = old })
	for _, tc := range []struct {
		name             string
		turn             time.Duration
		reports, restart bool
		kind, screen     string
		quiet            int
	}{
		{name: "no turn starts", screen: "● API Error: Connection lost\n\n> ", kind: "attempt.quiet", quiet: 1},
		{name: "a turn of 10s", turn: 10 * time.Second, kind: "attempt.quiet", quiet: 1},
		{name: "a turn of 40s", turn: 40 * time.Second, kind: "attempt.quiet", quiet: 1},
		{name: "a report within 30s", turn: 10 * time.Second, reports: true, kind: "attempt.idle"},
		{name: "a watcher restart within 30s", turn: 10 * time.Second, restart: true, kind: "attempt.quiet", quiet: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, st, after := handedFixture(t, "findings", "--next", "task:t1")
			fx.h.ok("report", "add", "--attempt", "a2", "--status", "progress", "--next", "task:t1", "--text", "Waiting")
			handled := watchedEvents(t, fx)
			publish := func(status string) {
				t.Helper()
				fx.rt.set(func(rt *fakeRuntime) { rt.status = status })
				fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "3", "status": status, "agent": "claude"})
				handled("pane.agent_status_changed", 1)
			}
			signal := func() string {
				e, _, err := st.AttemptSignal(context.Background(), 2)
				if err != nil {
					t.Fatal(err)
				}
				return e.Kind
			}
			fx.h.advance(time.Hour)
			fx.rt.set(func(rt *fakeRuntime) {
				rt.status, rt.screen = "idle", tc.screen
				if tc.turn > 0 {
					rt.onPrompt = func() { rt.status = "working" }
				}
			})
			stop := startWatch(t, fx, "--every", "20ms")
			restart := func() {
				t.Helper()
				stop()
				fx.watchExited = make(chan struct{})
				stop = startWatch(t, fx, "--every", "20ms")
				publish("idle")
			}
			answerFindings(fx)
			eventually(t, func() bool { return lastDetail(t, st, "attempt.sent") != "" })
			if tc.turn == 0 {
				publish("idle")
				if got := signal(); got != "attempt.sent" {
					t.Fatalf("recorded %s within the grace", got)
				}
			} else {
				publish("working")
				if tc.reports {
					fx.h.ok("report", "add", "--attempt", "a2", "--status", "done", "--text", "Looked")
				}
				fx.h.advance(tc.turn)
				publish("idle")
			}
			if tc.restart {
				restart()
				if got := signal(); got != "attempt.sent" {
					t.Fatalf("recorded %s within the grace", got)
				}
			}
			fx.h.advance(time.Hour)
			eventually(t, func() bool { return signal() == tc.kind })
			restart()
			if out := wakeLines(fx, after); strings.Count(out, ",attempt.quiet,t2,") != tc.quiet {
				t.Fatalf("want %d quiet wakes: %s", tc.quiet, out)
			}
			if sent := fx.rt.prompts(); len(sent) != 1 {
				t.Fatalf("typed %d messages", len(sent))
			}
		})
	}
}

func TestFixReportThatCannotBeSentWakesTheSupervisor(t *testing.T) {
	idle := func(fx *attemptFixture) { fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" }) }
	note := func(kind string) func(*testing.T, *attemptFixture, *state.Store) {
		return func(t *testing.T, _ *attemptFixture, st *state.Store) {
			if err := st.NoteAttempt(context.Background(), 2, kind, "seen"); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name    string
		stopped bool
		then    func(*testing.T, *attemptFixture, *state.Store)
		want    string
		typed   int
	}{
		{"ended", false, func(_ *testing.T, fx *attemptFixture, _ *state.Store) { fx.h.ok("attempt", "stop", "a2") }, "not sent: a2 is stopped", 0},
		{"limited", false, note("limited"), "not sent: a2 is stopped by a limit or an API error", 0},
		{"blocked", false, note("blocked"), "not sent: a2 is blocked at a question", 0},
		{"another message", false, func(_ *testing.T, fx *attemptFixture, _ *state.Store) {
			fx.h.ok("attempt", "send", "a2", "--text", "hi")
			idle(fx)
		}, "not sent: a2 got another message after the report", 1},
		{"newer findings", false, func(_ *testing.T, fx *attemptFixture, _ *state.Store) {
			fx.h.ok("report", "add", "--attempt", "a2", "--status", "done", "--text", "Review: findings "+reviewedPR+" "+strings.Repeat("b", 40))
			idle(fx)
		}, "not sent: r3 is newer than r2", 0},
		{"in a turn too long", false, func(_ *testing.T, fx *attemptFixture, _ *state.Store) { fx.h.advance(11 * time.Minute) }, "not sent: a2 was not at its prompt 10 minutes after the report", 0},
		{"refused", false, func(_ *testing.T, fx *attemptFixture, _ *state.Store) {
			fx.rt.set(func(rt *fakeRuntime) {
				rt.status, rt.promptFails, rt.promptFail = "idle", 1, "content_revision_conflict"
			})
		}, "not sent: Luvus refused it with content_revision_conflict", 0},
		{"no answer", false, func(_ *testing.T, fx *attemptFixture, _ *state.Store) {
			fx.rt.srv.Handle("agent.prompt", func(json.RawMessage) (any, error) { return nil, fakeuhp.Drop })
			idle(fx)
		}, "may have arrived: Luvus gave no answer", 0},
		{"watcher stopped while typing", true, func(t *testing.T, fx *attemptFixture, st *state.Store) {
			pending, err := st.PendingHands(context.Background(), 0)
			if err != nil || len(pending) != 1 {
				t.Fatalf("pending = %+v, %v", pending, err)
			}
			if err := st.NoteAttempt(context.Background(), 2, "long", "seen"); err != nil {
				t.Fatal(err)
			}
			has(t, "wake while it waits", wakeLines(fx, "0"), "a1: r2 done, to be sent to t2")
			if err := st.EndReminder(context.Background(), 2, 10, ""); err != nil {
				t.Fatal(err)
			}
			if why, err := st.StartHand(context.Background(), pending[0], 2); err != nil || why != "" {
				t.Fatalf("StartHand = %q, %v", why, err)
			}
			idle(fx)
		}, "may have arrived: Hand stopped while it typed it", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, st, after := handedFixture(t, "findings")
			stop := startWatch(t, fx)
			has(t, "report add", answerFindings(fx), "yes: Hand sends this report to a2")
			if tc.stopped {
				stop()
			}
			tc.then(t, fx, st)
			if err := st.NoteAttempt(context.Background(), 1, "context", "next tick"); err != nil {
				t.Fatal(err)
			}
			if tc.stopped {
				stop = startWatch(t, fx)
			}
			eventually(t, func() bool { return lastDetail(t, st, "order.failed") != "" })
			stop()
			has(t, "wake", wakeLines(fx, after), ",order.failed,t2,", "a2: send r2: "+tc.want)
			if sent := fx.rt.prompts(); len(sent) != tc.typed {
				t.Fatalf("typed %q", sent)
			}
			calls := len(fx.rt.srv.Calls("agent.prompt"))
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
			stop = startWatch(t, fx)
			eventually(t, func() bool { return len(fx.rt.srv.Calls("agent.explain")) > 0 })
			stop()
			if now := len(fx.rt.srv.Calls("agent.prompt")); now != calls {
				t.Fatalf("typed again after a restart: %d calls, then %d", calls, now)
			}
		})
	}
}

func readerInPlaceOfTheReviewer(t *testing.T, fx *attemptFixture, st *state.Store) {
	t.Helper()
	ctx := context.Background()
	fx.h.ok("attempt", "stop", "a2")
	old, err := st.Attempt(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: 2, Reader: true, Harness: "claude", Model: "sonnet", Argv: []string{"/bin/claude", "x"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AttemptRunning(ctx, a.ID, state.Terminal{ServerGeneration: old.ServerGeneration, TerminalID: old.TerminalID, PaneID: old.PaneID, PID: old.PID, StartMarker: old.StartMarker}); err != nil {
		t.Fatal(err)
	}
}

func TestFixReportThatIsNotDirectSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		name, verdict string
		watch         bool
		sql           string
		want          string
		reader        bool
	}{
		{"no watcher", "findings", false, "", "no: no `hand watch` runs for this fleet", false},
		{"clean", "clean", true, "", "no: r1 says clean, not findings", false},
		{"reviewer on a runner", "findings", true, "UPDATE attempt SET runner_id = 1 WHERE id = 2", "no: a2 runs on another machine", false},
		{"author on a runner", "findings", true, "UPDATE attempt SET runner_id = 1 WHERE id = 1", "no: this attempt runs on another machine", false},
		{"a reader on the review task", "findings", true, "", "no: a3 is a reader and takes no input", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, st, after := handedFixture(t, tc.verdict)
			if tc.watch {
				startWatch(t, fx)
			}
			if tc.sql != "" {
				db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(fx.h.home, "hand.db"))+"?_pragma=busy_timeout(10000)")
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err := db.Exec(tc.sql); err != nil {
					t.Fatal(err)
				}
			}
			if tc.reader {
				readerInPlaceOfTheReviewer(t, fx, st)
			}
			has(t, "report add", answerFindings(fx), tc.want)
			has(t, "wake", wakeLines(fx, after), "a1: r2 done")
			if pending, err := st.PendingHands(context.Background(), 0); err != nil || len(pending) != 0 {
				t.Fatalf("pending = %+v, %v", pending, err)
			}
		})
	}
}
