package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
)

func TestWatchTellsTheOperatorWhileLuvusIsAway(t *testing.T) {
	old := *cli.Reconnect
	*cli.Reconnect = 10 * time.Millisecond
	t.Cleanup(func() { *cli.Reconnect = old })
	const lost = "luvus events.subscribe: no ack"

	type luvusAway struct {
		fx    *attemptFixture
		away  *atomic.Bool
		tries func(n int)
		leave func()
		mute  func()
		back  func()
		rows  func() []string
	}
	for _, tc := range []struct {
		name string
		idle bool
		hung bool
		run  func(t *testing.T, l luvusAway)
		want []string
		said int
	}{
		{
			name: "a question and then the outage",
			run: func(t *testing.T, l luvusAway) {
				l.leave()
				l.fx.h.ok("decision", "ask", "t1", "Keep the old cookie name?")
				eventually(t, func() bool { return len(l.rows()) == 1 })
				l.fx.h.advance(6 * time.Minute)
				eventually(t, func() bool { return len(l.rows()) == 2 })
				l.fx.h.advance(2 * time.Hour)
				l.tries(2)
				l.back()
				l.fx.h.advance(time.Minute)
				l.leave()
				l.fx.h.advance(6 * time.Minute)
				eventually(t, func() bool { return len(l.rows()) == 3 })
			},
			want: []string{"decision.asked d1", "supervisor.blocked supervisor", "supervisor.blocked supervisor"},
			said: 3,
		},
		{
			name: "back before five minutes",
			run: func(t *testing.T, l luvusAway) {
				l.leave()
				l.fx.h.advance(4 * time.Minute)
				l.tries(2)
				l.back()
				l.fx.h.advance(10 * time.Minute)
				l.leave()
			},
			said: 2,
		},
		{
			name: "a report that was already read",
			run: func(t *testing.T, l luvusAway) {
				l.leave()
				l.fx.h.ok("report", "add", "--attempt", "a1", "--status", "stuck", "--next", "operator", "--text", "No phone")
				l.fx.h.ok("report", "ack", "r1")
				l.fx.h.advance(6 * time.Minute)
				eventually(t, func() bool { return len(l.rows()) == 1 })
				l.tries(2)
			},
			want: []string{"supervisor.blocked supervisor"},
		},
		{
			name: "nothing runs and nothing waits",
			idle: true,
			run: func(t *testing.T, l luvusAway) {
				l.leave()
				l.fx.h.advance(6 * time.Minute)
				l.tries(2)
			},
		},
		{
			name: "a report needs the operator",
			run: func(t *testing.T, l luvusAway) {
				l.leave()
				l.fx.h.ok("report", "add", "--attempt", "a1", "--status", "progress", "--next", "operator", "--text", "Plug the phone in")
				l.fx.h.advance(6 * time.Minute)
				eventually(t, func() bool { return len(l.rows()) == 2 })
				l.tries(2)
			},
			want: []string{"attempt.blocked a1", "supervisor.blocked supervisor"},
		},
		{
			name: "a report while a try gets no answer",
			hung: true,
			run: func(t *testing.T, l luvusAway) {
				l.leave()
				l.mute()
				l.fx.h.ok("report", "add", "--attempt", "a1", "--status", "progress", "--next", "operator", "--text", "Plug the phone in")
				l.fx.h.advance(6 * time.Minute)
				eventually(t, func() bool { return len(l.rows()) == 2 })
			},
			want: []string{"attempt.blocked a1", "supervisor.blocked supervisor"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			if !tc.idle {
				fx.start()
			}
			fakeNotify(t, fx)
			handled := watchedEvents(t, fx)
			away, mute, muted := &atomic.Bool{}, &atomic.Bool{}, &atomic.Bool{}
			answer := make(chan struct{})
			t.Cleanup(func() { close(answer) })
			fx.rt.srv.Handle("events.subscribe", func(json.RawMessage) (any, error) {
				if mute.Load() {
					muted.Store(true)
					<-answer
				}
				if away.Load() {
					return nil, fakeuhp.Drop
				}
				return map[string]any{"type": "subscription_started", "replayed": 0}, nil
			})
			if tc.hung {
				setWait(t, cli.LuvusTimeout, time.Hour)
			}
			stop := startWatch(t, fx)
			tries := func(n int) {
				t.Helper()
				want := len(fx.rt.srv.Calls("events.subscribe")) + n
				eventually(t, func() bool { return len(fx.rt.srv.Calls("events.subscribe")) >= want })
			}
			leave := func() {
				t.Helper()
				began := time.Now()
				away.Store(true)
				fx.rt.srv.DropSubscribers()
				tries(8)
				if waited := time.Since(began); waited < 600*time.Millisecond {
					t.Errorf("8 tries in %v, want a growing wait between them", waited)
				}
			}
			hang := func() {
				t.Helper()
				mute.Store(true)
				eventually(t, muted.Load)
			}
			back := func() {
				t.Helper()
				away.Store(false)
				eventually(t, func() bool { return fx.rt.srv.Subscribers() == 1 })
				fx.rt.srv.Publish("test.back", map[string]any{})
				handled("test.back", 1)
			}
			rows := func() []string {
				var got []string
				for _, a := range alertRows(t, fx) {
					got = append(got, a.Kind+" "+a.Ref)
				}
				return got
			}
			t.Cleanup(func() {
				if t.Failed() {
					out, code := stop()
					t.Logf("alerts %v after %d tries, watch exit %d, output:\n%s\nstderr:\n%s", rows(), len(fx.rt.srv.Calls("events.subscribe")), code, out, fx.watchStderr)
				}
			})
			tc.run(t, luvusAway{fx: fx, away: away, tries: tries, leave: leave, mute: hang, back: back, rows: rows})
			got := rows()
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("alerts = %v, want %v", got, tc.want)
			}
			for _, a := range alertRows(t, fx) {
				if a.Kind == "supervisor.blocked" && !strings.Contains(a.Text, lost) {
					t.Errorf("the alert does not name the error: %s", a.Text)
				}
				if a.Ref == "a1" && !strings.HasPrefix(a.Text, "a1 has a step for you (r1)") {
					t.Errorf("a progress report alerts as %q", a.Text)
				}
			}
			out, _ := stop()
			said := 0
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(line, lost) && !strings.Contains(line, "cannot work with Luvus") {
					said++
				}
			}
			if n := said; n != max(tc.said, 1) {
				t.Errorf("the error was written %d times, want %d:\n%.600s", n, max(tc.said, 1), out)
			}
		})
	}
}

func TestTheWaitForLuvusGrowsToALimit(t *testing.T) {
	base := *cli.Reconnect
	limit := 60 * base
	for _, c := range []struct{ last, connected, want time.Duration }{
		{0, 0, base},
		{base, 0, 2 * base},
		{32 * base, 0, limit},
		{limit, 0, limit},
		{limit, limit - time.Millisecond, limit},
		{limit, limit, base},
	} {
		if got := cli.BackOff(c.last, c.connected); got != c.want {
			t.Errorf("after a wait of %v and %v connected: %v, want %v", c.last, c.connected, got, c.want)
		}
	}
}

func TestARunningWatcherOutlivesAFaultyAccountsFile(t *testing.T) {
	setWait(t, cli.Reconnect, 10*time.Millisecond)
	fx := newAttemptFixture(t)
	startClaudeSupervisor(fx.h)
	fx.h.vars["CLAUDE_CONFIG_DIR"] = t.TempDir()
	out, errOut := &syncBuffer{}, &syncBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	env := fx.h.env(out, errOut)
	env.Context = ctx
	done := make(chan int, 1)
	go func() { done <- cli.Run([]string{"watch"}, env) }()
	stop := sync.OnceValue(func() int {
		cancel()
		return <-done
	})
	t.Cleanup(func() { stop() })
	eventuallyWithin(t, 30*time.Second, func() bool { return fx.rt.srv.Subscribers() == 1 })
	socket := fx.h.vars["HAND_LUVUS_SOCKET"]
	if err := errors.Join(os.WriteFile(filepath.Join(fx.h.vars["SECONDHAND_HOME"], "accounts.json"), []byte("{"), 0o600), os.Rename(socket, socket+".away")); err != nil {
		t.Fatal(err)
	}
	fx.rt.srv.DropSubscribers()
	eventually(t, func() bool { return strings.Contains(out.String(), "accounts.json") })
	eventually(t, func() bool {
		fx.h.advance(6 * time.Minute)
		rows := alertRows(t, fx)
		return len(rows) == 1 && strings.Contains(rows[0].Text, "accounts.json")
	})
	if err := os.Rename(socket+".away", socket); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return fx.rt.srv.Subscribers() == 1 })
	if code := stop(); code != 0 {
		t.Fatalf("watch exit %d: %s", code, errOut)
	}
}
