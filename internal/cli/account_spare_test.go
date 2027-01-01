package cli_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/state"
)

const (
	onSpare  = "account: side (default is at its share)\n"
	plainEnd = heldLine + ". Pass --anyway to go on now\n"
)

func spareFolders(t *testing.T, h *harness) (side string) {
	t.Helper()
	side = t.TempDir()
	writeAccounts(t, h, map[string]map[string]string{"claude": {"side": side, "other": t.TempDir()}})
	return side
}

func refusedStart(t *testing.T, h *harness, what string, args []string, wants ...string) string {
	t.Helper()
	out, errOut, code := h.run(args...)
	if code != 2 || out != "" {
		t.Fatalf("%s: exit %d: %s%s", what, code, out, errOut)
	}
	has(t, what, errOut, wants...)
	return errOut
}

func TestTheSpareTakesOnlyANewStartThatNamesNoAccountAtTheShare(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	h := fx.h
	side := spareFolders(t, h)
	codexCache(t, h)
	has(t, "set", h.ok("account", "spare", "claude", "side"), "status: set\nharness: claude\nspare: side\n")
	has(t, "a start below the share", h.ok(accountStart(fx, "t1")...), "account: default\n")
	h.ok("attempt", "stop", "a1")
	h.ok("attempt", "start", "--harness", "codex", "--model", "gpt-6-luna", "--effort", "low", "--prompt-file", fx.brief, "t1")
	h.ok("attempt", "stop", "a2")
	for id := 2; id <= 7; id++ {
		activeTask(h, id)
	}
	atShare(t, h)

	h.ok("account", "spare", "claude", "--clear")
	refusedStart(t, h, "the spare is off", accountStart(fx, "t2"), plainEnd)
	h.ok("account", "spare", "claude", "side")

	has(t, "start", h.ok(accountStart(fx, "t2")...), "attempt: a3\n", onSpare)
	onSide := strings.Join(fx.rt.lastSent().Command, " ")
	has(t, "command", onSide, "--account-folder "+side+" ")
	has(t, "show", h.ok("attempt", "show", "a3"), "account: side\n")
	has(t, "orient", h.ok("orient"), "a3 running on claude (side)")

	fresh := func(extra ...string) []string { return accountStart(fx, "t3", extra...) }
	continued := func(ref string) []string {
		return []string{"attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--prompt-file", fx.brief, "--continue", ref, "t1"}
	}
	refusedStart(t, h, "the own account by name", fresh("--account", "default"), plainEnd)
	refusedStart(t, h, "continue", continued("a1"), plainEnd)
	refusedStart(t, h, "continue from another harness", continued("a2"), plainEnd)
	has(t, "another account by name", h.ok(fresh("--account", "other")...), "account: other (--account)\n")
	has(t, "--anyway", h.ok(accountStart(fx, "t4", "--anyway")...), "account: default\n")

	h.ok("account", "default", "--project", "app", "claude", "default")
	refusedStart(t, h, "the choice of a project", accountStart(fx, "t5"), plainEnd)
	h.ok("account", "default", "--project", "app", "claude", "--clear")

	writeBudget(t, h, `{"claude":{"other":20}}`)
	usageReading(t, h, "other", 61, h.clock().Add(110*time.Hour))
	h.ok("account", "default", "claude", "other")
	h.ok("account", "spare", "claude", "default")
	has(t, "default as the spare", h.ok(accountStart(fx, "t6")...), "account: default (other is at its share)\n")
	lacks(t, "command", strings.Join(fx.rt.lastSent().Command, " "), "--account-folder")
	has(t, "orient", h.ok("orient"), "a6 running on claude (default)")
}

func TestTheSpareNeverServesAtTheLimitOfTheProvider(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		used  float64
		limit time.Duration
		want  string
	}{
		{"the week is used up", 100, 0, "does not serve at the usage limit of claude (default), resets 2026-09-30T14:00:00Z (in "},
		{"a limit that ends before the used-up week", 100, 3 * time.Hour, "does not serve at the usage limit of claude (default), resets 2026-09-30T14:00:00Z (in "},
		{"a limit that ends before the share opens", 61, 3 * time.Hour, "does not serve at the usage limit of claude (default), resets 2026-09-26T03:00:00Z (in 3h"},
		{"a limit that ends after the share opens", 61, 80 * time.Hour, "claude is at its usage limit"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			h := fx.h
			spareFolders(t, h)
			h.ok("account", "spare", "claude", "side")
			fx.start()
			activeTask(h, 2)
			reset := atShare(t, h)
			usageReading(t, h, "default", c.used, reset)
			if c.limit > 0 {
				if err := openStore(t, h).NoteAttemptLimited(context.Background(), 1, "You've hit your limit", "anthropic", h.clock().Add(c.limit)); err != nil {
					t.Fatal(err)
				}
			}
			refusedStart(t, h, c.name, accountStart(fx, "t2"), c.want)
		})
	}
}

func TestBothAccountsHeldRefuseAStartUntilTheEarlierTime(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name      string
		own, side float64
		share     string
		limit     time.Duration
		want      string
		noted     []string
	}{
		{"the own share opens first", 61, 70, `,"side":20`, 0,
			"; the spare account claude (side) is at its share too, held until Tue 00:00; a start can go on from Mon 00:00. Pass --anyway to go on now on claude (default)", []string{"default"}},
		{"the share of the spare opens first", 70, 61, `,"side":20`, 0,
			"held until Tue 00:00; the spare account claude (side) is at its share too, held until Mon 00:00; a start can go on from Mon 00:00.", []string{"default", "side"}},
		{"the limit of the spare ends first", 61, 10, `,"side":20`, 30*time.Hour + 30*time.Second,
			"held until Mon 00:00; the spare account claude (side) is at its usage limit, held until 2026-09-27T06:00:30Z; a start can go on from 2026-09-27T06:00:30Z.", []string{"default"}},
		{"the limit of the spare ends after its share", 61, 61, `,"side":20`, 60 * time.Hour,
			"the spare account claude (side) is at its usage limit, held until 2026-09-28T12:00:00Z; a start can go on from Mon 00:00.", []string{"default"}},
		{"the share of the spare opens first but its limit lasts", 70, 61, `,"side":20`, 52 * time.Hour,
			"the spare account claude (side) is at its usage limit, held until 2026-09-28T04:00:00Z; a start can go on from 2026-09-28T04:00:00Z.", []string{"default"}},
		{"the week of a spare without a share is used up", 61, 100, "", 0,
			"the spare account claude (side) has used up its week, held until 2026-09-30T14:00:00Z; a start can go on from Mon 00:00.", []string{"default"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			h := fx.h
			spareFolders(t, h)
			h.ok("account", "spare", "claude", "side")
			h.ok(accountStart(fx, "t1", "--account", "side")...)
			activeTask(h, 2)
			reset := atShare(t, h)
			writeBudget(t, h, `{"claude":{"default":20`+c.share+`}}`)
			usageReading(t, h, "default", c.own, reset)
			usageReading(t, h, "side", c.side, reset)
			st := openStore(t, h)
			if c.limit > 0 {
				if err := st.NoteAttemptLimited(context.Background(), 1, "You've hit your limit", "anthropic", h.clock().Add(c.limit)); err != nil {
					t.Fatal(err)
				}
			}
			refusedStart(t, h, c.name, accountStart(fx, "t2"), "claude (default) is at your own share: ", c.want)
			opened, err := st.FireOpenShares(context.Background(), func(string, string) (bool, error) { return false, nil })
			if err != nil || len(opened) != len(c.noted) {
				t.Fatalf("openings = %q, %v; want %q", opened, err, c.noted)
			}
			for i, account := range c.noted {
				has(t, "opening", opened[i], "claude ("+account+") is open again", "not started t2")
			}
		})
	}
}

func TestTurningTheSpareOffDropsTheTasksThatWaitForIt(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	h := fx.h
	spareFolders(t, h)
	h.ok("account", "spare", "claude", "side")
	for id := 2; id <= 3; id++ {
		activeTask(h, id)
	}
	reset := atShare(t, h)
	writeBudget(t, h, `{"claude":{"default":20,"side":20}}`)
	usageReading(t, h, "default", 70, reset)
	usageReading(t, h, "side", 61, reset)
	st := openStore(t, h)
	openings := func(open ...string) string {
		t.Helper()
		fired, err := st.FireOpenShares(context.Background(), func(_, account string) (bool, error) {
			return !slices.Contains(open, account), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(fired, "\n")
	}
	refusedStart(t, h, "both held", accountStart(fx, "t2"), "claude (side) is at its share too")
	h.ok("account", "spare", "claude", "--clear")
	if got := openings("side"); got != "" {
		t.Fatalf("the share of an account that is no longer the spare opened: %q", got)
	}
	h.ok("account", "spare", "claude", "side")
	refusedStart(t, h, "both held again", accountStart(fx, "t2"), "claude (side) is at its share too")
	refusedStart(t, h, "the spare by name", accountStart(fx, "t3", "--account", "side"), "claude (side) is at your own share")
	h.ok("account", "spare", "claude", "other")
	if got, want := openings("side"), "your own share of claude (side) is open again: no worker waits; not started t3"; got != want {
		t.Fatalf("opening of the old spare = %q, want %q", got, want)
	}
	if got, want := openings("side", ""), "your own share of claude (default) is open again: no worker waits; not started t2"; got != want {
		t.Fatalf("opening of the own account = %q, want %q", got, want)
	}
	h.ok("account", "spare", "claude", "side")
	refusedStart(t, h, "the spare by name after the own account opened", accountStart(fx, "t2", "--account", "side"), "claude (side) is at your own share")
	h.ok("account", "spare", "claude", "--clear")
	if got, want := openings("side", ""), "your own share of claude (side) is open again: no worker waits; not started t3, t2"; got != want {
		t.Fatalf("opening after the only wake left was for the old spare = %q, want %q", got, want)
	}
}

func TestAFaultNeverMovesAStartToTheSpare(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	h := fx.h
	side, folder := spareFolders(t, h), t.TempDir()
	if err := os.WriteFile(filepath.Join(side, "signed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.ok("account", "spare", "claude", "side")
	atShare(t, h)
	fakebin.Install(t, h.vars["PATH"], "claude", "account", map[string]string{"log": filepath.Join(t.TempDir(), "calls"), "var": "CLAUDE_CONFIG_DIR"})
	accounts := filepath.Join(h.vars["SECONDHAND_HOME"], "accounts.json")
	for _, c := range []struct {
		name  string
		fault func()
		wants []string
	}{
		{"budget.json", func() { writeBudget(t, h, `{"claude":{"default":150}}`) }, []string{"budget.json", "at most 100"}},
		{"the entry of the spare in budget.json", func() { writeBudget(t, h, `{"claude":{"default":20,"side":"x"}}`) }, []string{"budget.json", "claude side wants a number"}},
		{"accounts.json", func() {
			if err := os.WriteFile(accounts, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, []string{"accounts.json"}},
		{"the spare is not listed", func() { writeAccounts(t, h, map[string]map[string]string{"claude": {"other": folder}}) },
			[]string{heldLine, `the spare account claude (side) cannot serve: accounts.json has no claude account "side"; known: default, other`}},
		{"the spare is signed out", func() { writeAccounts(t, h, map[string]map[string]string{"claude": {"side": folder}}) },
			[]string{heldLine, "the spare account claude (side) cannot serve: claude (side) is not signed in"}},
		{"the spare has no folder", func() {
			writeAccounts(t, h, map[string]map[string]string{"claude": {"side": filepath.Join(folder, "gone")}})
		},
			[]string{heldLine, "the spare account claude (side) cannot serve: claude (side) has no folder"}},
	} {
		writeBudget(t, h, `{"claude":{"default":20}}`)
		writeAccounts(t, h, map[string]map[string]string{"claude": {"side": side}})
		c.fault()
		refusedStart(t, h, c.name, accountStart(fx, "t1"), c.wants...)
		if _, _, code := h.run("attempt", "show", "a1"); code == 0 {
			t.Fatalf("%s: the refused start left an attempt", c.name)
		}
	}
	writeAccounts(t, h, map[string]map[string]string{"claude": {"other": folder}})
	has(t, "account", h.ok("account"), "spare: claude (side)\n", "claude (side) cannot serve as the spare account: accounts.json has no claude account", "`hand account spare claude --clear` turns it off")
	h.ok("account", "spare", "claude", "--clear")
	has(t, "account", h.ok("account"), "spare: off\n")
}

func TestTheSpareIsAnotherListedClaudeAccount(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	h := fx.h
	spareFolders(t, h)
	lacks(t, "account without a share", h.ok("account"), "spare")
	refuse := func(code int, want string, args ...string) {
		t.Helper()
		if _, errOut, got := h.run(append([]string{"account"}, args...)...); got != code || !strings.Contains(errOut, want) {
			t.Errorf("account %q: exit %d, want %d and %q: %s", args, got, code, want, errOut)
		}
	}
	refuse(3, `accounts.json has no claude account "nope"`, "spare", "claude", "nope")
	refuse(2, "claude (default) is the fleet's own account", "spare", "claude", "default")
	refuse(2, "HARNESS is claude, not codex", "spare", "codex", "side")
	refuse(2, "give claude ACCOUNT", "spare", "claude", "")
	refuse(2, "give claude ACCOUNT", "spare", "claude")
	refuse(2, "give claude ACCOUNT", "spare")
	h.ok("account", "default", "claude", "other")
	refuse(2, "claude (other) is the fleet's own account", "spare", "claude", "other")
	has(t, "set", h.ok("account", "spare", "claude", "side"), "status: set\n")
	has(t, "set again", h.ok("account", "spare", "claude", "side"), "status: unchanged\n")
	refuse(2, "turn the spare off first with `hand account spare claude --clear`", "default", "claude", "side")
	h.ok("account", "spare", "claude", "default")
	refuse(2, "claude (default) is the spare account", "default", "claude", "--clear")
	has(t, "account", h.ok("account"), "spare: claude (default)\n")
	has(t, "clear", h.ok("account", "spare", "claude", "--clear"), "status: cleared\n")
	if got := lastDetail(t, openStore(t, h), "fleet.spare_set"); got != "claude default -" {
		t.Fatalf("event = %q", got)
	}
}

func TestAWaitingWorkerAMessageAndTheSupervisorStayOnTheirAccount(t *testing.T) {
	fx, _ := stallFleet(t, `,"stall":"off"`)
	h := fx.h
	spareFolders(t, h)
	h.ok("account", "spare", "claude", "side")
	fx.start()
	atShare(t, h)
	emptyPanes(fx)
	st := openStore(t, h)
	stop := startWatch(t, fx, "--every", "20ms")
	for _, status := range []string{"working", "done"} {
		publishStatus(fx, "3", status)
		watchTicks(t, fx)
		h.advance(time.Minute)
	}
	eventually(t, func() bool { return lastDetail(t, st, "attempt.limited") == "a1: waits at your own share" })
	if _, errOut, code := h.run("attempt", "send", "--text", "go on", "a1"); code != 3 || !strings.Contains(errOut, heldLine) {
		t.Fatalf("send at the share: exit %d: %s", code, errOut)
	}
	watchTicks(t, fx)
	stop()
	all, err := st.AttemptsByStatus(context.Background(), 0, nil, 10)
	if err != nil || len(all) != 1 || all[0].Account != state.DefaultAccount || all[0].Status != state.AttemptRunning {
		t.Fatalf("attempts = %+v, %v", all, err)
	}

	h.ok("supervisor", "stop")
	startClaudeSupervisor(h)
	h.ok("supervisor", "stop")
	h.ok("supervisor", "resume")
	sup, ok, err := st.LiveSupervisor(context.Background())
	if err != nil || !ok || sup.Account != state.DefaultAccount && sup.Account != "" {
		t.Fatalf("supervisor = %+v, %v, %v", sup, ok, err)
	}
}

func TestTheStallWakeAsksForAWorkerWhileTheSpareIsOpen(t *testing.T) {
	fx, _ := stallFleet(t, "")
	h := fx.h
	spareFolders(t, h)
	h.ok("account", "spare", "claude", "side")
	reset := atShare(t, h)
	writeBudget(t, h, `{"claude":{"default":20,"side":20}}`)
	usageReading(t, h, "side", 61, reset)
	calls, tools := filepath.Join(t.TempDir(), "calls"), t.TempDir()
	fakebin.Install(t, tools, "claude", "account", map[string]string{"log": calls, "var": "CLAUDE_CONFIG_DIR"})
	h.vars["PATH"] = tools + string(os.PathListSeparator) + h.vars["PATH"]
	asked := func() int {
		b, _ := os.ReadFile(calls)
		return strings.Count(string(b), "auth status")
	}
	startWatch(t, fx, "--every", "30ms")
	stallTick(t, fx)
	h.advance(5 * time.Hour)
	stallTick(t, fx)
	stallTick(t, fx)
	if n := stalls(fx); n != 0 {
		t.Fatalf("%d stall wakes while both accounts are held", n)
	}
	writeAccounts(t, h, map[string]map[string]string{"claude": {"side": filepath.Join(t.TempDir(), "gone")}})
	stallTick(t, fx)
	writeBudget(t, h, `{"claude":{"default":20,"side":40}}`)
	stallTick(t, fx)
	stallTick(t, fx)
	if n := stalls(fx); n != 0 {
		t.Fatalf("%d stall wakes while the spare has no folder", n)
	}
	side := spareFolders(t, h)
	eventually(t, func() bool { return asked() > 0 })
	stallTick(t, fx)
	stallTick(t, fx)
	if n, looks := stalls(fx), asked(); n != 0 || looks != 1 {
		t.Fatalf("%d stall wakes and %d looks at the sign-in while the spare is signed out", n, looks)
	}
	if err := os.WriteFile(filepath.Join(side, "signed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.ok("account", "default", "--project", "app", "claude", "default")
	stallTick(t, fx)
	h.advance(5 * time.Hour)
	stallTick(t, fx)
	stallTick(t, fx)
	if n := stalls(fx); n != 0 {
		t.Fatalf("%d stall wakes while the held account is the choice of the project", n)
	}
	h.ok("account", "default", "--project", "app", "claude", "--clear")
	h.advance(30 * time.Minute)
	eventually(t, func() bool { return stalls(fx) == 1 })
}

func TestTheStallCheckAsksAnotherSpareFolderAnewAndTakesAnUnreadableAnswerAsSignedIn(t *testing.T) {
	fx, _ := stallFleet(t, "")
	h := fx.h
	spareFolders(t, h)
	h.ok("account", "spare", "claude", "side")
	atShare(t, h)
	calls, tools := filepath.Join(t.TempDir(), "calls"), t.TempDir()
	fakebin.Install(t, tools, "claude", "account", map[string]string{"log": calls, "var": "CLAUDE_CONFIG_DIR"})
	h.vars["PATH"] = tools + string(os.PathListSeparator) + h.vars["PATH"]
	asked := func() int {
		b, _ := os.ReadFile(calls)
		return strings.Count(string(b), "auth status")
	}
	startWatch(t, fx, "--every", "30ms")
	stallTick(t, fx)
	h.advance(5 * time.Hour)
	eventually(t, func() bool { return asked() == 1 })
	spareFolders(t, h)
	eventually(t, func() bool { return asked() == 2 })
	stallTick(t, fx)
	if n, looks := stalls(fx), asked(); n != 0 || looks != 2 {
		t.Fatalf("%d stall wakes and %d looks at the sign-in of two signed-out folders", n, looks)
	}
	side := t.TempDir()
	if err := os.WriteFile(filepath.Join(side, "unreadable"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writeAccounts(t, h, map[string]map[string]string{"claude": {"side": side, "other": t.TempDir()}})
	eventually(t, func() bool { return stalls(fx) == 1 })
}

func TestAReaderStartsOnTheSpareToo(t *testing.T) {
	t.Parallel()
	fx := newReaderFixture(t, nil)
	spareFolders(t, fx.h)
	fx.h.ok("account", "spare", "claude", "side")
	atShare(t, fx.h)
	refusedStart(t, fx.h, "the own account by name", fx.args("--reader", "--input", fx.input("one.txt", "first"), "--account", "default"), plainEnd)
	has(t, "start", fx.h.ok(fx.args("--reader", "--input", fx.input("one.txt", "first"))...), onSpare)
	fx.cleaned(1)
	if got := fx.attempt(1).Account; got != "side" {
		t.Fatalf("the reader ran on %q", got)
	}
}

func onTheSpare(t *testing.T, extra ...string) *attemptFixture {
	t.Helper()
	fx := newAttemptFixture(t)
	spareFolders(t, fx.h)
	fx.h.ok("account", "spare", "claude", "side")
	atShare(t, fx.h)
	has(t, "start", fx.h.ok(accountStart(fx, "t1", extra...)...), "account: side (")
	writeBudget(t, fx.h, `{}`)
	return fx
}

func TestWorkOfASpareThatIsNoLongerTheSpareIsNotContinuedThere(t *testing.T) {
	t.Parallel()
	off := []string{"--clear"}
	const stays = "account: side (continued a1)\n"
	for _, c := range []struct {
		name          string
		start, extra  []string
		spare, own    []string
		wants, chains string
		unlisted      bool
	}{
		{name: "off", spare: off, wants: "the spare is off now"},
		{name: "another spare", spare: []string{"other"}, wants: "the spare is claude (other) now"},
		{name: "off, to the own account", spare: off, extra: []string{"--account", "default"}, wants: "account: default (--account)\n"},
		{name: "off, to the old spare by name", spare: off, extra: []string{"--account", "side"}, wants: "account: side (--account)\n", chains: "account: side (continued a2)\n"},
		{name: "off, started there by name", start: []string{"--account", "side"}, spare: off, wants: stays},
		{name: "still the spare", spare: []string{"side"}, wants: stays, chains: "the spare is off now"},
		{name: "now the own account", spare: off, own: []string{"side"}, wants: stays},
		{name: "now the project's own account", spare: off, own: []string{"side", "--project", "app"}, wants: stays},
		{name: "still the spare, no longer listed", unlisted: true, wants: "It is the spare account of this fleet: pass `--account default` to start the work fresh there, or turn the spare off with `hand account spare claude --clear`"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fx := onTheSpare(t, c.start...)
			h := fx.h
			st := openStore(t, h)
			first, err := st.Attempt(context.Background(), 1)
			if err != nil {
				t.Fatal(err)
			}
			next := func(prev, want string, extra ...string) {
				t.Helper()
				h.ok("attempt", "stop", prev)
				h.ok("attempt", "clean", prev)
				out, errOut, code := h.run(accountStart(fx, "t1", append([]string{"--continue", prev}, extra...)...)...)
				if strings.HasPrefix(want, "account: ") {
					has(t, "continue "+prev, out, want, "continues: "+prev+"\n", "branch: "+first.Branch+"\n")
					return
				}
				if code != 3 || out != "" {
					t.Fatalf("continue %s: exit %d: %s%s", prev, code, out, errOut)
				}
				has(t, "continue "+prev, errOut, prev+" is on claude (side), which was the spare account of this fleet; "+want+", so Hand does not continue "+prev+" there and that conversation is lost.",
					"Start the work fresh on claude (default)", "after you stop "+prev+", commit its changes and clean it, the same command with `--account default`", "on claude (side) all the same, pass `--account side`")
			}
			if c.unlisted {
				writeAccounts(t, h, map[string]map[string]string{"claude": {"other": t.TempDir()}})
				h.ok("attempt", "stop", "a1")
				h.ok("attempt", "clean", "a1")
				refusedStart(t, h, c.name, accountStart(fx, "t1", "--continue", "a1"), c.wants)
				return
			}
			h.ok(append([]string{"account", "spare", "claude"}, c.spare...)...)
			if c.own != nil {
				h.ok(append([]string{"account", "default", "claude"}, c.own...)...)
			}
			next("a1", c.wants, c.extra...)
			if c.chains != "" {
				h.ok("account", "spare", "claude", "--clear")
				next("a2", c.chains)
			}
		})
	}
}

func spareOffAtFirstSend(fx *attemptFixture, st *state.Store, method, code string) *atomic.Int32 {
	sends := new(atomic.Int32)
	fx.rt.srv.Handle(method, func(json.RawMessage) (any, error) {
		if sends.Add(1) > 1 {
			return map[string]any{}, nil
		}
		if _, err := st.SetAccountSpare(context.Background(), "claude", ""); err != nil {
			return nil, err
		}
		return nil, fakeuhp.Fail{Code: code, Message: "not now"}
	})
	return sends
}

func TestHandTypesNothingToAWorkerOnASpareThatIsOff(t *testing.T) {
	const why = "a1 is on claude (side), which was the spare account of this fleet; the spare is off now"
	t.Run("an answer", func(t *testing.T) {
		fx := onTheSpare(t)
		st := openStore(t, fx.h)
		fx.h.ok("report", "add", "--attempt", "a1", "--status", "stuck", "--text", "Which colour?")
		fx.h.ok("decision", "ask", "--to", "a1", "t1", colours)
		fx.h.ok("decision", "ask", "--to", "a1", "t1", colours)
		fx.rt.set(func(rt *fakeRuntime) { rt.status = "working" })
		stop := startWatchPastFirstPass(t, fx)
		has(t, "the spare is on", fx.h.ok("decision", "answer", "d1", "1"), "yes: Hand sends this answer to a1")
		has(t, "the clear", fx.h.ok("account", "spare", "claude", "--clear"), "status: cleared\n", "still_running[1]{attempt,task,account}:\n  a1,t1,claude (side)\n", "`hand attempt stop aN`")
		has(t, "the spare is off", fx.h.ok("decision", "answer", "d2", "1"), "no: "+why)
		fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
		eventually(t, func() bool { return lastDetail(t, st, "order.failed") == "a1: send d1: not sent: "+why })
		stop()
		if sent := fx.rt.prompts(); len(sent) != 0 {
			t.Fatalf("typed to the old spare: %q", sent)
		}
		if a, err := st.Attempt(context.Background(), 1); err != nil || a.Status != state.AttemptRunning {
			t.Fatalf("a1 is %s, %v", a.Status, err)
		}
	})
	for _, args := range [][]string{{"attempt", "send", "--text", "commit and push", "a1"}, {"attempt", "keys", "--revision", "0", "a1", "enter"}} {
		t.Run("hand "+args[0]+" "+args[1], func(t *testing.T) {
			t.Parallel()
			fx := onTheSpare(t)
			typed := func() int { return len(fx.rt.prompts()) + len(fx.rt.keysSent()) }
			fx.h.ok(args...)
			fx.h.ok("account", "spare", "claude", "--clear")
			writeBudget(t, fx.h, `{"claude":{"side":20}}`)
			usageReading(t, fx.h, "side", 61, fx.h.clock().Add(110*time.Hour))
			before := typed()
			out, errOut, code := fx.h.run(args...)
			if code != 3 || out != "" || typed() != before {
				t.Fatalf("exit %d, %d typed: %s%s", code, typed()-before, out, errOut)
			}
			has(t, "refusal", errOut, why+", so nothing was sent", "`hand attempt stop a1`", "fresh on claude (default)", "--anyway")
			if waits, err := openStore(t, fx.h).ShareWaits(context.Background(), "claude", "side"); err != nil || len(waits) != 0 {
				t.Fatalf("a wake is promised to %q, %v", waits, err)
			}
			fx.h.ok(append(slices.Clone(args[:2]), append([]string{"--anyway"}, args[2:]...)...)...)
			if typed() != before+1 {
				t.Fatalf("--anyway typed %d", typed()-before)
			}
		})
	}
	t.Run("an answer that Luvus asks for again", func(t *testing.T) {
		t.Parallel()
		fx := onTheSpare(t)
		st := openStore(t, fx.h)
		fx.h.ok("report", "add", "--attempt", "a1", "--status", "stuck", "--text", "Which colour?")
		fx.h.ok("decision", "ask", "--to", "a1", "t1", colours)
		sends := spareOffAtFirstSend(fx, st, "agent.prompt", "agent_not_ready")
		fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
		stop := startWatchPastFirstPass(t, fx)
		defer stop()
		fx.h.ok("decision", "answer", "d1", "1")
		eventually(t, func() bool { return lastDetail(t, st, "order.failed") == "a1: send d1: not sent: "+why })
		if sends.Load() != 1 {
			t.Fatalf("%d sends", sends.Load())
		}
	})
	keys := []string{"attempt", "keys", "--revision", "7", "--screen", luvus.ScreenDigest(promptEarly), "a1", "1"}
	for _, c := range []struct {
		name, method, code string
		args               []string
	}{
		{"a second try of the keys", "agent.keys", "content_revision_conflict", keys},
		{"keys that Luvus asks for again", "agent.keys", "agent_not_ready", keys},
		{"a message that Luvus asks for again", "agent.prompt", "agent_not_ready", []string{"attempt", "send", "--text", "commit and push", "a1"}},
	} {
		for _, anyway := range []bool{false, true} {
			t.Run(c.name+", anyway "+strconv.FormatBool(anyway), func(t *testing.T) {
				t.Parallel()
				fx := onTheSpare(t)
				fx.rt.set(func(rt *fakeRuntime) { rt.revision, rt.screen = 9, promptLate })
				sends := spareOffAtFirstSend(fx, openStore(t, fx.h), c.method, c.code)
				args := slices.Clone(c.args)
				if anyway {
					args = append(args, "--anyway")
				}
				out, errOut, exit := fx.h.run(args...)
				if anyway {
					if exit != 0 || sends.Load() != 2 {
						t.Fatalf("exit %d, %d sends: %s%s", exit, sends.Load(), out, errOut)
					}
					return
				}
				if exit != 3 || out != "" || sends.Load() != 1 {
					t.Fatalf("exit %d, %d sends: %s%s", exit, sends.Load(), out, errOut)
				}
				has(t, "refusal", errOut, why+", so nothing was sent")
			})
		}
	}
	t.Run("an answer when the spare cannot be read", func(t *testing.T) {
		fx := onTheSpare(t)
		st := openStore(t, fx.h)
		fx.h.ok("report", "add", "--attempt", "a1", "--status", "stuck", "--text", "Which colour?")
		fx.h.ok("decision", "ask", "--to", "a1", "t1", colours)
		db, err := sql.Open("sqlite", filepath.Join(fx.h.home, "hand.db")+"?_pragma=busy_timeout(10000)")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		fx.rt.srv.Handle("agent.prompt", func(json.RawMessage) (any, error) {
			if _, err := db.Exec(`DROP TABLE account_spare`); err != nil {
				return nil, err
			}
			return nil, fakeuhp.Fail{Code: "agent_not_ready", Message: "not now"}
		})
		fx.rt.set(func(rt *fakeRuntime) { rt.status = "idle" })
		stop := startWatchPastFirstPass(t, fx)
		defer stop()
		fx.h.ok("decision", "answer", "d1", "1")
		eventually(t, func() bool {
			got := lastDetail(t, st, "order.failed")
			return strings.HasPrefix(got, "a1: send d1: not sent: ") && strings.Contains(got, "account_spare")
		})
	})
	for name, budget := range map[string]string{"a reminder": `{}`, "a reminder at the share": `{"claude":{"side":20}}`} {
		t.Run(name, func(t *testing.T) {
			s := silentOn(t, onTheSpare(t))
			s.fx.h.ok("account", "spare", "claude", "--clear")
			writeBudget(t, s.fx.h, budget)
			usageReading(t, s.fx.h, "side", 61, s.fx.h.clock().Add(110*time.Hour))
			startWatch(t, s.fx)
			s.turn()
			eventually(t, func() bool { return s.quietWakes() == 1 })
			if sent := s.fx.rt.prompts(); len(sent) != 0 {
				t.Fatalf("typed to the old spare: %q", sent)
			}
			if got := lastDetail(t, s.st, "attempt.quiet"); got != "a1: turn ended without a new report; Hand sends it no reminder: "+why {
				t.Fatalf("the wake says %q", got)
			}
		})
	}
	t.Run("a share that opens", func(t *testing.T) {
		t.Parallel()
		fx := onTheSpare(t)
		st, ctx := openStore(t, fx.h), context.Background()
		if err := st.NoteHeldSend(ctx, 1); err != nil {
			t.Fatal(err)
		}
		fx.h.ok("account", "spare", "claude", "--clear")
		fired, err := st.FireOpenShares(ctx, func(string, string) (bool, error) { return false, nil })
		if want := "your own share of claude (side) is open again: waiting a1 (it ran on the spare account, and the spare is off now: stop it, send nothing)"; err != nil || !slices.Contains(fired, want) {
			t.Fatalf("opened = %q, %v; want %q", fired, err, want)
		}
	})
}

func TestAStartUnderWayDoesNotLaunchOnASpareThatIsTurnedOff(t *testing.T) {
	t.Parallel()
	for _, reader := range []bool{false, true} {
		t.Run("reader "+strconv.FormatBool(reader), func(t *testing.T) {
			t.Parallel()
			if reader && runtime.GOOS == "windows" {
				t.Skip("a reader does not run on Windows")
			}
			fx := newAttemptFixture(t)
			h, calls := fx.h, filepath.Join(t.TempDir(), "calls")
			fakebin.Install(t, h.vars["PATH"], "claude", "account", map[string]string{"log": calls, "var": "CLAUDE_CONFIG_DIR"})
			side := spareFolders(t, h)
			hold := filepath.Join(side, "hold")
			for _, path := range []string{hold, filepath.Join(side, "signed")} {
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			h.ok("account", "spare", "claude", "side")
			atShare(t, h)
			args := accountStart(fx, "t1")
			if reader {
				input := filepath.Join(t.TempDir(), "one.txt")
				if err := os.WriteFile(input, []byte("first"), 0o600); err != nil {
					t.Fatal(err)
				}
				args = accountStart(fx, "t1", "--reader", "--input", input)
			}
			type result struct {
				out, errOut string
				code        int
			}
			done := make(chan result, 1)
			go func() {
				out, errOut, code := h.run(args...)
				done <- result{out, errOut, code}
			}()
			eventually(t, func() bool {
				b, _ := os.ReadFile(calls)
				return strings.Contains(string(b), "auth status")
			})
			h.ok("account", "spare", "claude", "--clear")
			if err := os.Remove(hold); err != nil {
				t.Fatal(err)
			}
			got := <-done
			if got.code != 3 || !strings.Contains(got.errOut, "claude (side) is no longer the spare account of this fleet") {
				t.Fatalf("exit %d: %s%s", got.code, got.out, got.errOut)
			}
			if all, err := openStore(t, h).AttemptsByStatus(context.Background(), 0, nil, 10); err != nil || len(all) != 0 {
				t.Fatalf("attempts = %+v, %v", all, err)
			}
		})
	}
}
