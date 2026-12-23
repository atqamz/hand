package cli_test

import (
	"encoding/json"
	"slices"
	"strings"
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

	type luvusAway struct {
		fx    *attemptFixture
		away  *atomic.Bool
		tries func(n int)
		leave func()
		rows  func() []string
	}
	for _, tc := range []struct {
		name string
		idle bool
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
			},
			want: []string{"decision.asked d1", "supervisor.blocked supervisor"},
			said: 2,
		},
		{
			name: "back before five minutes",
			run: func(t *testing.T, l luvusAway) {
				l.leave()
				l.fx.h.advance(4 * time.Minute)
				l.tries(2)
				l.away.Store(false)
				eventually(t, func() bool { return l.fx.rt.srv.Subscribers() == 1 })
				l.fx.h.advance(10 * time.Minute)
			},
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			if !tc.idle {
				fx.start()
			}
			fakeNotify(t, fx)
			away := &atomic.Bool{}
			fx.rt.srv.Handle("events.subscribe", func(json.RawMessage) (any, error) {
				if away.Load() {
					return nil, fakeuhp.Drop
				}
				return map[string]any{"type": "subscription_started", "replayed": 0}, nil
			})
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
			rows := func() []string {
				var got []string
				for _, a := range alertRows(t, fx) {
					got = append(got, a.Kind+" "+a.Ref)
				}
				return got
			}
			tc.run(t, luvusAway{fx: fx, away: away, tries: tries, leave: leave, rows: rows})
			got := rows()
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("alerts = %v, want %v", got, tc.want)
			}
			out, _ := stop()
			if n := strings.Count(out, "luvus events.subscribe: no ack"); n != max(tc.said, 1) {
				t.Errorf("the error was written %d times, want %d:\n%.600s", n, max(tc.said, 1), out)
			}
		})
	}
}
