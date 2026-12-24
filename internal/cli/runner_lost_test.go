package cli_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/state"
)

func TestASilentRunnerIsShownHeldAndRemovedByTheHost(t *testing.T) {
	p := joinRunner(t)
	host, m, proxy := p.host.h, p.machine.h, p.proxy
	m.ok("runner", "project", "add", "app", p.checkout)
	log := startRunner(t, m)
	connected := func() bool { return strings.Contains(host.ok("runner", "list"), "laptop,connected") }
	eventually(t, connected)
	host.ok(p.start...)
	worktree := p.machine.rt.lastCreate().CWD

	notes := filepath.Join(t.TempDir(), "notify.log")
	fakebin.Install(t, host.vars["PATH"], "hand-notify", "notifyenv", map[string]string{"log": notes})
	if err := os.WriteFile(filepath.Join(host.home, "routing.json"), []byte(`{"notify":["hand-notify"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var looks atomic.Int64
	old := *cli.RunnersLooked
	*cli.RunnersLooked = func() { looks.Add(1) }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		host.runCtx(ctx, "watch", "--every", "1h")
	}()
	t.Cleanup(func() { cancel(); <-done; *cli.RunnersLooked = old })
	pass := func(d time.Duration) {
		t.Helper()
		host.advance(d)
		n := looks.Load()
		eventually(t, func() bool { return looks.Load() > n+1 })
	}
	silence := func() {
		t.Helper()
		proxy.cut(true)
		pass(20 * time.Second)
		pass(20 * time.Second)
		pass(6 * time.Second)
	}
	alerts := func() []state.Alert {
		t.Helper()
		st, err := state.Open(filepath.Join(host.home, "hand.db"), host.clock)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		all, err := st.Alerts(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var out []state.Alert
		for _, a := range all {
			if a.Kind == state.RunnerSilentAlert {
				out = append(out, a)
			}
		}
		return out
	}
	shows := func(out string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Fatalf("output misses %q:\n%s\nrunner log:\n%s", w, out, log())
			}
		}
	}
	refused := func(want string, args ...string) {
		t.Helper()
		out, errOut, code := host.run(args...)
		if code == 0 || !strings.Contains(errOut, want) {
			t.Fatalf("%q: code=%d out=%q stderr=%q, want %q", args, code, out, errOut, want)
		}
	}
	orientLine := func() bool {
		return strings.Contains(host.ok("orient"), "\nunreachable: ")
	}
	token, err := os.ReadFile(filepath.Join(host.home, "board.token"))
	if err != nil {
		t.Fatal(err)
	}
	needs := func() int {
		t.Helper()
		status, body := login(t, p.board+"/"+fleetID(t, host), strings.TrimSpace(string(token)))
		if status != http.StatusOK {
			t.Fatalf("status = %d: %s", status, body)
		}
		return strings.Count(body, `"kind":"unreachable","ref":"laptop"`)
	}

	pass(0)
	if orientLine() || len(alerts()) != 0 || needs() != 0 {
		t.Fatalf("a connected runner is reported: %q %+v", host.ok("orient"), alerts())
	}
	silence()
	shows(host.ok("runner", "list"), "laptop,unreachable", "unreachable since", "hand runner remove laptop")
	shows(host.ok("attempt", "show", "a1"), "status: running", "unreachable_since:")
	shows(host.ok("orient"), "unreachable:", "runner laptop since", "1 not ended")
	doctor := func(h *harness) string {
		out, _, _ := h.run("doctor")
		return out
	}
	shows(doctor(host), "runner laptop,warn", "unreachable since")
	eventually(t, func() bool { return len(alerts()) == 1 && needs() == 1 })
	link := "handboard://open/" + fleetID(t, host) + "/"
	eventually(t, func() bool {
		sent, _ := os.ReadFile(notes)
		return strings.Contains(string(sent), "runner.unreachable|runner:laptop|") && strings.Contains(string(sent), "||"+link+"\n")
	})
	pass(20 * time.Second)
	if got := alerts(); len(got) != 1 || got[0].Ref != "runner:laptop" || got[0].Link != link {
		t.Fatalf("one silence raises one alert, got %+v", got)
	}

	refused("held, not delivered", "attempt", "send", "a1", "--text", "carry on")
	refused("not queued", "attempt", "read", "a1")
	shows(host.ok("attempt", "show", "a1"), "orders_held: \"1 waiting, not delivered\"")
	shows(host.ok("orient"), "1 held")
	refused("an order.failed event says if it then fails", "attempt", "send", "a1", "--text", "do not deploy to production")
	if sent := p.machine.rt.prompts(); len(sent) != 0 {
		t.Fatalf("a held send arrived while the runner was cut off: %q", sent)
	}
	p.machine.rt.set(func(rt *fakeRuntime) {
		rt.onPrompt = func() {
			rt.hint, rt.promptFail, rt.promptFails, rt.onPrompt = "SECRET-SCREEN-TEXT", "agent_not_ready", 1000, nil
		}
	})

	proxy.cut(false)
	eventually(t, func() bool { return connected() && len(p.machine.rt.prompts()) == 1 })
	var woke string
	eventually(t, func() bool {
		woke = host.ok("wait", "--after", "0", "--timeout", "1ms")
		return strings.Contains(woke, ",order.failed,")
	})
	shows(woke, ",order.failed,t1,", "a1: send o3 on runner laptop", "is not at a prompt", "nothing was sent")
	shows(host.ok("orient"), "order.failed")
	if strings.Contains(woke, "do not deploy") {
		t.Fatalf("a refused order's event holds the message: %q", woke)
	}
	fleetURL := p.board + "/" + fleetID(t, host)
	req, err := http.NewRequest("GET", fleetURL+"/api/v1/task/t1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(hostCookie(fleetURL, strings.TrimSpace(string(token))))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	task, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != http.StatusOK || !strings.Contains(string(task), "order.failed") || strings.Contains(string(task)+woke, "SECRET-SCREEN-TEXT") {
		t.Fatalf("a refused order's event holds the worker's screen: %d %v\n%s\n%s", res.StatusCode, err, task, woke)
	}
	p.machine.rt.set(func(rt *fakeRuntime) { rt.promptFails = 0 })
	if orientLine() {
		t.Fatalf("orient keeps the line after a reconnect:\n%s", host.ok("orient"))
	}
	eventually(t, func() bool { return needs() == 0 })
	host.ok("attempt", "send", "a1", "--text", "and then")
	if sent := p.machine.rt.prompts(); len(sent) != 2 || sent[0] != "carry on" || sent[1] != "and then" {
		t.Fatalf("a held send is delivered once, got %q", sent)
	}

	silence()
	eventually(t, func() bool { return len(alerts()) == 2 })
	refused("held, not delivered", "attempt", "stop", "a1")
	preview := host.ok("runner", "remove", "laptop")
	shows(preview, "a1,t1,interrupted", "attempt.stop", "removed: no", "not copied here", "--yes")
	shows(host.ok("attempt", "show", "a1"), "status: running", "runner: laptop")
	removed := host.ok("runner", "remove", "laptop", "--yes")
	shows(removed, "removed: yes", "attempts_ended: 1", "a1 interrupted", "orders_dropped: 1")
	shows(host.ok("attempt", "show", "a1"), "status: interrupted", "runner: removed", "runner laptop removed")
	if orientLine() {
		t.Fatalf("orient names a removed runner:\n%s", host.ok("orient"))
	}
	refused("not found", "runner", "remove", "laptop")

	proxy.cut(false)
	var status string
	eventually(t, func() bool {
		status = m.ok("runner", "status")
		return strings.Contains(status, ",removed,") && strings.Contains(status, "false,")
	})
	shows(status, "no longer paired", "was not stopped here", "attempt stop a1")
	shows(doctor(m), "the host removed this runner")

	m.cwd = worktree
	m.ok("report", "add", "--status", "done", "--text", "news from a removed runner")
	m.cwd = ""
	cache := filepath.Join(m.vars["SECONDHAND_HOME"], "runner", fleetID(t, host), "home")
	pin := filepath.Join(cache, fleet.VersionFile)
	kept, keptErr := os.ReadFile(pin)
	if err := os.WriteFile(pin, []byte(`{"version":"v99.0.0","commit":"x","schema":9999}`), 0o600); err != nil {
		t.Fatal(err)
	}
	shows(doctor(m), "newer than this hand")
	restore := func() error { return os.Remove(pin) }
	if keptErr == nil {
		restore = func() error { return os.WriteFile(pin, kept, 0o600) }
	}
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	m.ok("--home", cache, "attempt", "stop", "a1")
	if out := host.ok("report", "list"); strings.Contains(out, "news from a removed runner") || strings.Contains(out, "r1,") {
		t.Fatalf("a removed runner wrote into the fleet: %q", out)
	}
	if show := host.ok("attempt", "show", "a1"); !strings.Contains(show, "status: interrupted") {
		t.Fatalf("a removed runner changed the attempt: %q", show)
	}
	if show := host.ok("attempt", "clean", "a1"); !strings.Contains(show, "stay on that machine") {
		t.Fatalf("clean = %q", show)
	}
	host.ok("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", p.host.brief, "t1")
}

func TestARunnerOfAnotherBuildIsAskedToUpdateBeforeItIsCalledGone(t *testing.T) {
	fx := newAttemptFixture(t)
	h := fx.h
	ctx := context.Background()
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rn, err := st.AddRunner(ctx, "laptop", "iroh:"+strings.Repeat("a", 32), strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	seen := func(build string) {
		t.Helper()
		if _, err := st.SetRunnerState(ctx, rn.ID, state.RunnerConnected, build); err != nil {
			t.Fatal(err)
		}
	}
	start := []string{"attempt", "start", "--runner", "laptop", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "t1"}
	seen("v0.0.0-old")
	h.advance(state.RunnerSilentAfter)
	doctor, _, _ := h.run("doctor")
	_, refusal, code := h.run(start...)
	const restart = "restart `hand runner run`"
	for name, c := range map[string]struct{ out, want, next string }{
		"runner list":   {h.ok("runner", "list"), "needs update", restart},
		"doctor":        {doctor, "needs update: it runs v0.0.0-old", restart},
		"orient":        {h.ok("orient"), "runner laptop needs update, since", ""},
		"attempt start": {refusal, "runner laptop needs update: it runs v0.0.0-old", restart},
	} {
		if !strings.Contains(c.out, c.want) || !strings.Contains(c.out, c.next) || strings.Contains(c.out, "hand runner remove") {
			t.Errorf("%s = %q, want %q and %q and no advice to remove", name, c.out, c.want, c.next)
		}
	}
	if code == 0 {
		t.Fatal("a start on a runner of another build succeeded")
	}

	old := *cli.OrderWait
	*cli.OrderWait = 50 * time.Millisecond
	t.Cleanup(func() { *cli.OrderWait = old })
	seen(cli.BuildID())
	_, errOut, code := h.run(start...)
	if want := "stays queued and runs when the runner takes it; after 24 hours it is refused instead"; code == 0 || !strings.Contains(errOut, want) {
		t.Fatalf("a start nobody takes: code=%d stderr=%q, want %q", code, errOut, want)
	}
}
