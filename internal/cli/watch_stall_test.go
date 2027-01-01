package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
)

func stallFleet(t *testing.T, stall string) (*attemptFixture, string) {
	t.Helper()
	fx := newAttemptFixture(t)
	log := filepath.Join(t.TempDir(), "notify.log")
	fakebin.Install(t, fx.h.vars["PATH"], "hand-notify", "notifyenv", map[string]string{"log": log})
	policy := `{"notify":["hand-notify"]` + stall + `}`
	if err := os.WriteFile(filepath.Join(fx.h.home, "routing.json"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	pane := supervisorPane(t, startClaudeSupervisor(fx.h))
	fx.rt.set(func(rt *fakeRuntime) {
		rt.status = "idle"
		rt.onPrompt = func() {
			for _, status := range []string{"working", "idle"} {
				rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": pane, "status": status, "agent": "claude"})
			}
		}
	})
	return fx, log
}

func stalls(fx *attemptFixture) int {
	out, _, _ := fx.h.run("wait", "--after", "0", "--timeout", "1ms")
	return strings.Count(out, ",supervisor.stalled,")
}

func stallWake(fx *attemptFixture, n int) string {
	var wakes []string
	for _, p := range fx.rt.prompts() {
		if strings.Contains(p, "\nsupervisor.stalled ") {
			wakes = append(wakes, p)
		}
	}
	if len(wakes) < n {
		return ""
	}
	return wakes[n-1]
}

func stallAlerts(log string) []string {
	b, _ := os.ReadFile(log)
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "supervisor.stalled|") {
			out = append(out, line)
		}
	}
	return out
}

func stallTick(t *testing.T, fx *attemptFixture) {
	t.Helper()
	want := explains(fx.rt) + 15
	eventually(t, func() bool { return explains(fx.rt) >= want })
}

func noStall(t *testing.T, fx *attemptFixture) {
	t.Helper()
	root := fx.h.vars["SECONDHAND_HOME"]
	ids, err := os.ReadDir(filepath.Join(root, "index"))
	if err != nil || len(ids) != 1 {
		t.Fatalf("fleets = %v, %v", ids, err)
	}
	fx.h.advance(24 * time.Hour)
	snapshot := filepath.Join(fx.h.home, "backups", "hand-"+fx.h.clock().UTC().Format("20060102")+".db")
	eventually(t, func() bool { _, err := os.Stat(snapshot); return err == nil })
	if n := stalls(fx); n != 0 {
		t.Fatalf("supervisor.stalled recorded %d times", n)
	}
}

func wantStall(t *testing.T, fx *attemptFixture, n int, text string) {
	t.Helper()
	eventually(t, func() bool { return stallWake(fx, n) != "" })
	want := "[hand v1 wake]\nsupervisor.stalled s1: " + text + ". Start a worker, arm a timer with `hand wake`, or finish the task."
	if got := stallWake(fx, n); got != want {
		t.Fatalf("stall wake %d =\n%q\nwant\n%q", n, got, want)
	}
	wantTurn(t, fx, "supervisor.stalled")
	stallTick(t, fx)
}

func wantTurn(t *testing.T, fx *attemptFixture, after string) {
	t.Helper()
	st := openStore(t, fx.h)
	eventually(t, func() bool {
		woke, _, err := st.LatestEvent(context.Background(), after)
		if err != nil {
			t.Fatal(err)
		}
		turned, _, err := st.LatestEvent(context.Background(), "supervisor.turned")
		if err != nil {
			t.Fatal(err)
		}
		return turned.Seq > woke.Seq
	})
}

func TestStallWakesTheIdleSupervisorThenBacksOff(t *testing.T) {
	fx, log := stallFleet(t, "")
	stop := startWatch(t, fx, "--every", "30ms")
	stallTick(t, fx)
	fx.h.advance(19 * time.Minute)
	stallTick(t, fx)
	if n := stalls(fx); n != 0 {
		t.Fatalf("stalled before the delay: %d", n)
	}
	fx.h.advance(time.Minute)
	wantStall(t, fx, 1, "t1 is active, no attempt is working, idle 20m")
	for _, step := range []struct {
		wait time.Duration
		idle string
	}{{40 * time.Minute, "1h"}, {time.Hour, "2h"}, {time.Hour, "3h"}} {
		n := stalls(fx)
		fx.h.advance(step.wait - time.Minute)
		stallTick(t, fx)
		if got := stalls(fx); got != n {
			t.Fatalf("woke %v early: %d stalls, want %d", time.Minute, got, n)
		}
		fx.h.advance(time.Minute)
		wantStall(t, fx, n+1, "t1 is active, no attempt is working, idle "+step.idle)
	}
	out, _ := stop()
	if n := stalls(fx); n != 4 {
		t.Fatalf("stalls = %d, want 4", n)
	}
	alerts := stallAlerts(log)
	if len(alerts) != 1 || !regexp.MustCompile(`^supervisor\.stalled\|supervisor\|s1 stalled: t1 is active, no attempt is working, idle 1h\|\|handboard://open/f[0-9a-f]{12}/$`).MatchString(alerts[0]) {
		t.Fatalf("alerts = %q", alerts)
	}
	if !strings.Contains(out, `observed: "s1 stalled: t1 is active, no attempt is working, idle 20m"`) {
		t.Fatalf("watch out = %q", out)
	}
	rows := alertRows(t, fx)
	if len(rows) != 1 {
		t.Fatalf("alerts = %+v", rows)
	}
	wantAlert(t, rows[0], "supervisor.stalled", "supervisor", "s1 stalled: t1 is active, no attempt is working, idle 1h", "handboard://open/"+fleetID(t, fx.h)+"/", 0)
}

func TestAnyOtherEventStartsANewStallEpisode(t *testing.T) {
	fx, log := stallFleet(t, "")
	fx.h.ok("task", "add", "app", "Write docs")
	fx.h.ok("task", "start", "t2")
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	stallTick(t, fx)
	fx.h.advance(20 * time.Minute)
	wantStall(t, fx, 1, "t1 and t2 are active, no attempt is working, idle 20m")
	fx.h.ok("task", "add", "app", "Later")
	fx.h.advance(19 * time.Minute)
	stallTick(t, fx)
	if n := stalls(fx); n != 1 {
		t.Fatalf("stalls = %d before the new episode's delay", n)
	}
	fx.h.advance(time.Minute)
	wantStall(t, fx, 2, "t1 and t2 are active, no attempt is working, idle 20m")
	if alerts := stallAlerts(log); len(alerts) != 0 {
		t.Fatalf("alerts before 60m idle = %q", alerts)
	}
}

func TestStallWaitsAfterTheSupervisorWorks(t *testing.T) {
	fx, _ := stallFleet(t, "")
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	stallTick(t, fx)
	fx.h.advance(15 * time.Minute)
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
	stallTick(t, fx)
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.revision = "idle", rt.revision+1 })
	fx.h.advance(19 * time.Minute)
	stallTick(t, fx)
	if n := stalls(fx); n != 0 {
		t.Fatalf("stalled %d times within 20m of the supervisor's last turn", n)
	}
	fx.h.advance(time.Minute)
	wantStall(t, fx, 1, "t1 is active, no attempt is working, idle 35m")
}

func TestNoStallWhileAWorkerIsBusy(t *testing.T) {
	const background = "❯ \n  ⏵⏵ bypass permissions on · 1 shell · ↓ to manage"
	for _, c := range []struct{ name, status, screen string }{
		{"in a long turn", "working", ""},
		{"waiting for its background job", "idle", background},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx, _ := stallFleet(t, "")
			fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
			pane := supervisorPane(t, fx.start())
			fx.rt.set(func(rt *fakeRuntime) {
				rt.status, rt.screen, rt.paneStatus = "idle", c.screen, map[string]string{pane: c.status}
			})
			fx.h.ok("report", "add", "--attempt", "a1", "--status", "progress", "--text", "Still on it")
			openStore(t, fx.h).NoteAttempt(context.Background(), 1, "quiet", "turn ended; reported r1 progress")
			stop := startWatch(t, fx, "--every", "30ms")
			defer stop()
			stallTick(t, fx)
			fx.h.advance(2 * time.Hour)
			stallTick(t, fx)
			if n := stalls(fx); n != 0 {
				t.Fatalf("supervisor.stalled recorded %d times", n)
			}
			fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.paneStatus = "", nil })
			stallTick(t, fx)
			fx.h.advance(19 * time.Minute)
			stallTick(t, fx)
			if n := stalls(fx); n != 0 {
				t.Fatalf("stalled %d times within 20m of the worker's last work", n)
			}
			fx.h.advance(time.Minute)
			eventually(t, func() bool { return stalls(fx) == 1 })
		})
	}
}

func TestNoStallWhileADecisionIsOpen(t *testing.T) {
	fx, _ := stallFleet(t, "")
	fx.h.ok("decision", "ask", "t1", "Keep the old cookie name?")
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	noStall(t, fx)
	fx.h.ok("decision", "answer", "d1", "yes")
	stallTick(t, fx)
	fx.h.advance(20 * time.Minute)
	wantStall(t, fx, 1, "t1 is active, no attempt is working, idle 20m")
}

func TestNoStallWithoutAnActiveTask(t *testing.T) {
	fx, _ := stallFleet(t, "")
	fx.h.ok("task", "abandon", "t1")
	fx.h.ok("task", "add", "app", "Later")
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	noStall(t, fx)
}

func TestNoStallForAStoppedSupervisor(t *testing.T) {
	fx, _ := stallFleet(t, "")
	fx.h.ok("supervisor", "stop")
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	noStall(t, fx)
}

func TestNoStallForABlockedSupervisor(t *testing.T) {
	fx, _ := stallFleet(t, "")
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	noStall(t, fx)
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	stallTick(t, fx)
	fx.h.advance(time.Minute)
	wantStall(t, fx, 1, "t1 is active, no attempt is working, idle 24h1m")
}

func TestNoStallForALimitedSupervisor(t *testing.T) {
	fx, _ := stallFleet(t, "")
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = claudeLimit })
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	noStall(t, fx)
	fx.rt.set(func(rt *fakeRuntime) { rt.screen = "> " })
	fx.h.advance(time.Minute)
	wantStall(t, fx, 1, "t1 is active, no attempt is working, idle 24h1m")
}

func TestNoStallWhileASwitchIsPending(t *testing.T) {
	fx, _ := stallFleet(t, "")
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
	has(t, "switch", fx.h.ok("supervisor", "switch", "--model", "opus", "--effort", "high"), "switch: pending")
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	fx.h.vars["PATH"] = t.TempDir()
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	noStall(t, fx)
	fx.h.ok("supervisor", "switch", "--cancel")
	stallTick(t, fx)
	fx.h.advance(20 * time.Minute)
	wantStall(t, fx, 1, "t1 is active, no attempt is working, idle 20m")
}

func TestStallOffNeverWakes(t *testing.T) {
	fx, log := stallFleet(t, `,"stall":"off"`)
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	noStall(t, fx)
	if alerts := stallAlerts(log); len(alerts) != 0 {
		t.Fatalf("alerts = %q", alerts)
	}
}

func TestStallFollowsTheConfiguredDelays(t *testing.T) {
	fx, _ := stallFleet(t, `,"stall":{"after":"5m","every":"15m"}`)
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	stallTick(t, fx)
	for i, step := range []struct {
		wait time.Duration
		idle string
	}{{5 * time.Minute, "5m"}, {10 * time.Minute, "15m"}, {15 * time.Minute, "30m"}, {15 * time.Minute, "45m"}} {
		fx.h.advance(step.wait - time.Minute)
		stallTick(t, fx)
		if n := stalls(fx); n != i {
			t.Fatalf("stalls = %d, want %d", n, i)
		}
		fx.h.advance(time.Minute)
		wantStall(t, fx, i+1, "t1 is active, no attempt is working, idle "+step.idle)
	}
}

func TestABadStallSettingIsNamedAndTheDefaultsApply(t *testing.T) {
	fx, _ := stallFleet(t, `,"stall":{"after":"soon"}`)
	stop := startWatch(t, fx, "--every", "30ms")
	stallTick(t, fx)
	fx.h.advance(20 * time.Minute)
	wantStall(t, fx, 1, "t1 is active, no attempt is working, idle 20m")
	out, _ := stop()
	if n := strings.Count(out, "routing.json unreadable, stall wakes use the defaults"); n != 1 || !strings.Contains(out, `stall.after is \"soon\"; give a duration from 1m to 24h`) {
		t.Fatalf("watch out = %q", out)
	}
}

func reportedIdleWorker(t *testing.T) (*attemptFixture, string) {
	t.Helper()
	fx, log := stallFleet(t, "")
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
	fx.start()
	fx.h.ok("report", "add", "--attempt", "a1", "--status", "done", "--text", "Fixed login")
	fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
	return fx, log
}

func TestAWorkerThatEndedItsTurnDoesNotHideAStall(t *testing.T) {
	fx, _ := reportedIdleWorker(t)
	stop := startWatch(t, fx, "--every", "30ms")
	defer stop()
	stallTick(t, fx)
	fx.h.advance(20 * time.Minute)
	wantStall(t, fx, 1, "t1 is active, no attempt is working, idle 20m")
}

func TestAWakeThatStartsNoTurnIsTypedOnceMore(t *testing.T) {
	const empty, drafted = "❯ \n  ⏵⏵ bypass permissions on", "❯ half a sentence\n  ⏵⏵ bypass permissions on"
	for _, c := range []struct {
		name, screen, turn string
		asked, restarted   bool
		slept, late        bool
		typed, alerts      int
	}{
		{name: "no turn", screen: empty, asked: true, typed: 2, alerts: 1},
		{name: "a turn started", screen: empty, turn: "working", asked: true, typed: 1},
		{name: "the operator's text is in the prompt", screen: drafted, asked: true, typed: 1, alerts: 1},
		{name: "no turn and no open question", screen: empty, typed: 2, alerts: 1},
		{name: "the operator's text and no open question", screen: drafted, typed: 1, alerts: 1},
		{name: "the watcher restarted after the wake", screen: empty, asked: true, restarted: true, typed: 1},
		{name: "the clock jumped before the watcher saw the turn", screen: empty, turn: "working", asked: true, slept: true, typed: 1},
		{name: "every look comes two minutes after the one before", screen: empty, asked: true, late: true, typed: 2, alerts: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx, log := reportedIdleWorker(t)
			fx.rt.set(func(rt *fakeRuntime) { rt.screen, rt.onPrompt = c.screen, nil })
			if c.asked {
				fx.h.ok("decision", "ask", "t1", "Keep the old cookie name?")
			}
			stop := startWatch(t, fx, "--every", "30ms")
			defer func() { stop() }()
			typed := func() int {
				n := 0
				for _, p := range fx.rt.prompts() {
					if strings.Contains(p, "\nattempt.reported ") {
						n++
					}
				}
				return n
			}
			eventually(t, func() bool { return typed() == 1 })
			if c.restarted {
				stop()
				stop = startWatch(t, fx, "--every", "30ms")
			}
			if c.slept {
				stallTick(t, fx)
				fx.h.advance(3 * time.Hour)
				stallTick(t, fx)
			}
			if c.late {
				fx.rt.set(func(rt *fakeRuntime) {
					var look func()
					look = func() {
						rt.onRead = look
						fx.h.advance(2 * time.Minute)
					}
					rt.onRead = look
				})
			}
			if c.turn != "" {
				fx.rt.set(func(rt *fakeRuntime) { rt.status = c.turn })
				stallTick(t, fx)
				fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
			}
			pass := func(d time.Duration) {
				stallTick(t, fx)
				fx.h.advance(d)
				stallTick(t, fx)
				fx.h.advance(30 * time.Second)
			}
			pass(5 * time.Minute)
			if c.typed == 2 {
				eventually(t, func() bool { return typed() == 2 })
			}
			stallTick(t, fx)
			if n := typed(); n != c.typed {
				t.Fatalf("typed %d times, want %d", n, c.typed)
			}
			if a := stallAlerts(log); len(a) != 0 && !c.late {
				t.Fatalf("alerted at 5m: %q", a)
			}
			pass(5 * time.Minute)
			eventually(t, func() bool { return len(stallAlerts(log)) >= c.alerts })
			pass(time.Hour)
			stallTick(t, fx)
			if !c.asked {
				eventually(t, func() bool { return stalls(fx) > 0 })
				stallTick(t, fx)
			}
			if n, a := typed(), stallAlerts(log); n != c.typed || len(a) != c.alerts {
				t.Fatalf("typed %d times with alerts %q after an hour", n, a)
			}
		})
	}
}
