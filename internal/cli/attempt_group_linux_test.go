//go:build linux

package cli_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

func groupUnit(fleetID string, attempt int64, pid int, marker string) string {
	return fmt.Sprintf(`app-%s_%d_%s-hand\x2dworker-%d.scope`, fleetID, pid, marker, attempt)
}

func userManagerTools(t *testing.T, scripts map[string]string) (bin, runtimeDir string) {
	t.Helper()
	bin, runtimeDir = t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(runtimeDir, "systemd"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeDir, "systemd", "private"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	scripts["systemd-run"] = "exit 1"
	for name, body := range scripts {
		if err := fakebin.WriteExecutable(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n")); err != nil {
			t.Fatal(err)
		}
	}
	return bin, runtimeDir
}

func groupFile(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func TestAWorkerAsksTheUserManagerForAScopeOfItsOwn(t *testing.T) {
	marker, err := luvus.ProcStartMarker(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	unit := groupUnit(sweepFleet, 12, os.Getpid(), marker)
	head := "--user --quiet call org.freedesktop.systemd1 /org/freedesktop/systemd1 org.freedesktop.systemd1.Manager StartTransientUnit ssa(sv)a(sa(sv)) " + unit + " fail "
	props := " PIDs au 1 " + strconv.Itoa(os.Getpid()) + " Slice s hand-workers.slice CollectMode s inactive-or-failed"
	policy := head + "4" + props + " OOMPolicy s continue 0\n"
	plain := head + "3" + props + " 0\n"
	oldWait, oldOwn := *cli.GroupWait, *cli.OwnCgroup
	t.Cleanup(func() { *cli.GroupWait, *cli.OwnCgroup = oldWait, oldOwn })
	for _, tc := range []struct {
		name, busctl, calls, fails string
		wait                       time.Duration
		noSession                  bool
	}{
		{name: "accepted", busctl: "MOVE", calls: policy, wait: time.Minute},
		{name: "no OOMPolicy for a scope", busctl: `case "$*" in *OOMPolicy*) exit 1;; esac; MOVE`, calls: policy + plain, wait: time.Minute},
		{name: "refused", busctl: "echo 'Access denied' >&2; exit 1", calls: policy + plain, fails: "Access denied", wait: time.Minute},
		{name: "no answer", busctl: "exec SLEEP 60", calls: policy, fails: "did not answer", wait: 200 * time.Millisecond},
		{name: "never moved", busctl: ":", calls: policy, fails: "did not move", wait: 200 * time.Millisecond},
		{name: "no busctl", fails: "busctl", wait: time.Minute},
		{name: "no user session", busctl: "MOVE", noSession: true, wait: time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			log, own := filepath.Join(dir, "calls"), filepath.Join(dir, "cgroup")
			sleep, err := exec.LookPath("sleep")
			if err != nil {
				t.Fatal(err)
			}
			scripts := map[string]string{}
			if tc.busctl != "" {
				move := "printf '0::/a/hand-workers.slice/%s\\n' '" + unit + "' > " + own
				body := strings.NewReplacer("MOVE", move, "SLEEP", sleep).Replace(tc.busctl)
				scripts["busctl"] = `printf '%s\n' "$*" >> ` + log + "\n" + body
			}
			bin, runtimeDir := userManagerTools(t, scripts)
			env := []string{"PATH=" + bin, "XDG_RUNTIME_DIR=" + runtimeDir}
			if tc.noSession {
				env = []string{"PATH=" + bin}
			}
			*cli.GroupWait, *cli.OwnCgroup = tc.wait, own
			if err := os.WriteFile(own, []byte("0::/a/app.slice/run-p1-i2.scope\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			err = cli.EnterGroup(context.Background(), env, sweepFleet, 12)
			if tc.fails == "" && err != nil || tc.fails != "" && (err == nil || !strings.Contains(err.Error(), tc.fails)) {
				t.Fatalf("err = %v, want %q", err, tc.fails)
			}
			if got := groupFile(log); got != tc.calls {
				t.Fatalf("busctl calls:\n%s\nwant:\n%s", got, tc.calls)
			}
		})
	}
}

func TestAWorkerStartsUnchangedWithoutAGroup(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	scratch := scratchOf(fx.h, fx.h.worktree("t1-a1"))
	eventually(t, func() bool { return exists(scratch) })
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	const brief = "$HOME ${USER} `id` is the brief"
	var first string
	for _, tc := range []struct {
		name, busctl, warns string
		noSession           bool
	}{
		{name: "no user session", noSession: true},
		{name: "no busctl", warns: "busctl"},
		{name: "refused", busctl: "echo 'Access denied' >&2; exit 1", warns: "Access denied"},
		{name: "no answer", busctl: "exec " + sleep + " 60", warns: "did not answer"},
		{name: "accepted and never moved", busctl: ":", warns: "did not move"},
	} {
		scripts := map[string]string{}
		if tc.busctl != "" {
			scripts["busctl"] = tc.busctl
		}
		bin, runtimeDir := userManagerTools(t, scripts)
		if tc.noSession {
			runtimeDir = t.TempDir()
		}
		cmd := exec.Command(os.Args[0], "attempt", "_exec", "--root", fx.h.vars["SECONDHAND_HOME"], "--dir", scratch, "--",
			"/bin/sh", "-c", `echo "$$"; printf '%s\n' "$0"; printf '%s\n' "$TMPDIR" "$HOME" "$KEPT"; cat; exit 7`, brief)
		cmd.Env = []string{"HAND_TEST_AS_HAND=1", "HAND_TEST_GROUP_WAIT=200ms", "SECONDHAND_HOME=" + fx.h.vars["SECONDHAND_HOME"],
			"PATH=" + bin + ":/usr/bin:/bin", "XDG_RUNTIME_DIR=" + runtimeDir, "HOME=/h", "KEPT=yes"}
		cmd.Stdin = strings.NewReader("stdin\n")
		var out, warned strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &warned
		var exited *exec.ExitError
		if err := cmd.Run(); !errors.As(err, &exited) || exited.ExitCode() != 7 {
			t.Fatalf("%s: exit = %v, want 7; %s", tc.name, err, warned.String())
		}
		pid, rest, _ := strings.Cut(out.String(), "\n")
		if pid != strconv.Itoa(cmd.Process.Pid) {
			t.Fatalf("%s: the harness has pid %s, the wrapper had %d", tc.name, pid, cmd.Process.Pid)
		}
		if first == "" {
			first = rest
			if want := brief + "\n" + scratch + "\n/h\nyes\nstdin\n"; rest != want {
				t.Fatalf("%s: harness saw %q, want %q", tc.name, rest, want)
			}
		} else if rest != first {
			t.Fatalf("%s: harness saw %q, want %q", tc.name, rest, first)
		}
		if strings.Contains(warned.String(), "no systemd group") != (tc.warns != "") || !strings.Contains(warned.String(), tc.warns) {
			t.Fatalf("%s: stderr = %q, want %q", tc.name, warned.String(), tc.warns)
		}
	}
}

type fakeGroups struct {
	bin, runtimeDir, base, asked string
}

func newFakeGroups(t *testing.T, answer string) fakeGroups {
	t.Helper()
	g := fakeGroups{base: t.TempDir()}
	g.asked = filepath.Join(g.base, "asked")
	mkdir, err := exec.LookPath("mkdir")
	if err != nil {
		t.Fatal(err)
	}
	if answer == "" {
		answer = `d="` + g.base + `/hand-workers.slice/$u"; ` + mkdir + ` -p "$d"; : >> "$d/cgroup.procs"; printf '%s\n' "$d"`
	}
	g.bin, g.runtimeDir = userManagerTools(t, map[string]string{
		"systemctl": `for u; do :; done; printf '%s\n' "$*" >> ` + g.asked + "\n" + answer,
	})
	return g
}

func (g fakeGroups) env() []string {
	return []string{"PATH=" + g.bin, "XDG_RUNTIME_DIR=" + g.runtimeDir}
}

func (g fakeGroups) group(t *testing.T, rel string, pids ...int) string {
	t.Helper()
	dir := filepath.Join(g.base, rel)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, pid := range pids {
		fmt.Fprintln(&b, pid)
	}
	if err := os.WriteFile(filepath.Join(dir, "cgroup.procs"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestEndingAGroupEndsOnlyTheOneOfThisAttempt(t *testing.T) {
	const other = "fffffffffffff"
	a := state.Attempt{ID: 12, Terminal: state.Terminal{PID: 4242, StartMarker: "998877"}}
	unit := groupUnit(sweepFleet, 12, 4242, "998877")
	own := filepath.Join(t.TempDir(), "cgroup")
	oldOwn := *cli.OwnCgroup
	t.Cleanup(func() { *cli.OwnCgroup = oldOwn })
	for _, tc := range []struct {
		name, group, inside, answer string
		ends, warns, gone           bool
	}{
		{name: "the group of the attempt", group: "hand-workers.slice/" + unit, ends: true},
		{name: "a group that already has no folder", group: "hand-workers.slice/" + unit, gone: true},
		{name: "no such unit", group: ""},
		{name: "another attempt", group: "hand-workers.slice/" + groupUnit(sweepFleet, 13, 4242, "998877")},
		{name: "an earlier process of the attempt", group: "hand-workers.slice/" + groupUnit(sweepFleet, 12, 4242, "1")},
		{name: "another fleet", group: "hand-workers.slice/" + groupUnit(other, 12, 4242, "998877")},
		{name: "the Luvus server", group: "run-p11426-i65944.scope"},
		{name: "the whole session", group: "user@1000.service"},
		{name: "outside the workers slice", group: "app.slice/" + unit},
		{name: "a path that climbs out", group: "hand-workers.slice/../hand-workers.slice/" + unit},
		{name: "the group this command runs in", group: "hand-workers.slice/" + unit, inside: "/tool.scope", warns: true},
		{name: "systemd does not answer", group: "hand-workers.slice/" + unit, answer: "exec SLEEP 60", warns: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer, wait := `cat "$0.answer"`, time.Minute
			if tc.answer != "" {
				answer, wait = shellTools(t).Replace(tc.answer), 200*time.Millisecond
			}
			setWait(t, cli.GroupWait, wait)
			g := newFakeGroups(t, answer)
			dir := ""
			if tc.group != "" {
				dir = g.base + "/" + tc.group
				if !tc.gone {
					g.group(t, tc.group)
				}
			}
			if err := os.WriteFile(filepath.Join(g.bin, "systemctl.answer"), []byte(dir+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			line := "0::/elsewhere\n"
			if tc.inside != "" {
				line = "0::" + dir + tc.inside + "\n"
			}
			if err := os.WriteFile(own, []byte(line), 0o600); err != nil {
				t.Fatal(err)
			}
			*cli.OwnCgroup = own
			env := append(g.env(), "PATH="+g.bin+":/usr/bin:/bin")
			began := time.Now()
			if got, err := cli.EndGroup(env, sweepFleet, a); got != tc.ends || (err != nil) != tc.warns {
				t.Fatalf("ended = %v, %v, want %v and a warning: %v", got, err, tc.ends, tc.warns)
			}
			if took := time.Since(began); took > 30*time.Second {
				t.Fatalf("took %s", took)
			}
			if want := "--user show -p ControlGroup --value " + unit + "\n"; groupFile(g.asked) != want {
				t.Fatalf("systemctl calls = %q, want %q", groupFile(g.asked), want)
			}
			killed := dir != "" && exists(filepath.Join(dir, "cgroup.kill"))
			if killed != tc.ends {
				t.Fatalf("cgroup.kill written = %v, want %v", killed, tc.ends)
			}
		})
	}
	for name, bad := range map[string]state.Attempt{
		"no process was recorded": {ID: 12},
		"a marker that is a glob": {ID: 12, Terminal: state.Terminal{PID: 4242, StartMarker: "*"}},
	} {
		g := newFakeGroups(t, "")
		if ended, err := cli.EndGroup(g.env(), sweepFleet, bad); ended || err != nil || groupFile(g.asked) != "" {
			t.Fatalf("%s: systemd was asked %q", name, groupFile(g.asked))
		}
	}
}

func TestEndingAGroupAsksItsProcessesToStopBeforeTheKill(t *testing.T) {
	a := state.Attempt{ID: 1, Terminal: state.Terminal{PID: 4242, StartMarker: "998877"}}
	rm, err := exec.LookPath("rm")
	if err != nil {
		t.Fatal(err)
	}
	for _, goes := range []bool{false, true} {
		g := newFakeGroups(t, "")
		work := t.TempDir()
		rel := "hand-workers.slice/" + groupUnit(sweepFleet, 1, 4242, "998877")
		kill := filepath.Join(g.base, rel, "cgroup.kill")
		last := ":"
		if goes {
			last = rm + ` -r "` + filepath.Join(g.base, rel) + `"`
		}
		script := `trap 'if [ -e '"'$1'"' ]; then echo after; else echo before; fi > said; '"$2"'; exit 0' TERM; : > ready; while :; do sleep 0.05; done`
		member := detached(t, work, "/bin/sh", "-c", script, "sh", kill, last)
		eventually(t, func() bool { return exists(filepath.Join(work, "ready")) })
		g.group(t, rel, member)
		if ended, err := cli.EndGroup(g.env(), sweepFleet, a); !ended || err != nil {
			t.Fatalf("the group that goes away %t was not ended: %v", goes, err)
		}
		eventually(t, func() bool { return groupFile(filepath.Join(work, "said")) != "" })
		if said := groupFile(filepath.Join(work, "said")); said != "before\n" {
			t.Fatalf("the process got SIGTERM %s the kill of the group", strings.TrimSpace(said))
		}
		if !goes && groupFile(kill) != "1" {
			t.Fatalf("cgroup.kill = %q", groupFile(kill))
		}
	}
}

func TestEveryEndOfAnAttemptEndsItsGroup(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		end  func(t *testing.T, fx *attemptFixture, reset func())
	}{
		{"attempt stop", func(t *testing.T, fx *attemptFixture, reset func()) {
			fx.h.ok("attempt", "stop", "a1")
		}},
		{"an attempt that ends by itself", func(t *testing.T, fx *attemptFixture, reset func()) {
			fx.rt.exitAll()
			has(t, "list", fx.h.ok("attempt", "list"), "exited")
		}},
		{"attempt clean", func(t *testing.T, fx *attemptFixture, reset func()) {
			fx.h.ok("attempt", "stop", "a1")
			reset()
			fx.h.ok("attempt", "clean", "a1")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := newFakeGroups(t, "")
			fx := newAttemptFixture(t)
			fx.h.vars["PATH"] += ":" + g.bin
			fx.h.vars["XDG_RUNTIME_DIR"] = g.runtimeDir
			fx.start()
			pid := fx.rt.lastPID()
			marker, err := luvus.ProcStartMarker(pid)
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(g.base, "hand-workers.slice", groupUnit(filepath.Base(filepath.Dir(fx.h.worktree("t1-a1"))), 1, pid, marker))
			kill := filepath.Join(dir, "cgroup.kill")
			tc.end(t, fx, func() {
				if err := os.Remove(kill); err != nil {
					t.Fatal(err)
				}
			})
			if groupFile(kill) != "1" {
				t.Fatalf("cgroup.kill = %q; systemd was asked %q", groupFile(kill), groupFile(g.asked))
			}
		})
	}
}

func TestAttemptSwitchEndsTheGroupOfThePaneItCloses(t *testing.T) {
	t.Parallel()
	g := newFakeGroups(t, "")
	fx, _, _ := runningWorker(t, nil)
	fx.h.vars["PATH"] += ":" + g.bin
	fx.h.vars["XDG_RUNTIME_DIR"] = g.runtimeDir
	pid := fx.rt.lastPID()
	marker, err := luvus.ProcStartMarker(pid)
	if err != nil {
		t.Fatal(err)
	}
	unit := groupUnit(filepath.Base(filepath.Dir(fx.h.worktree("t1-a1"))), 1, pid, marker)
	out := fx.h.ok("attempt", "switch", "a1", "--model", "local/m2")
	has(t, "switch", out, "also one that had left its pane's process tree")
	if strings.Contains(out, "keeps running") {
		t.Fatalf("switch = %q", out)
	}
	if asked := strings.Split(strings.TrimSpace(groupFile(g.asked)), "\n"); !slices.Equal(asked, []string{"--user show -p ControlGroup --value " + unit}) {
		t.Fatalf("systemd was asked %q", asked)
	}
	if groupFile(filepath.Join(g.base, "hand-workers.slice", unit, "cgroup.kill")) != "1" {
		t.Fatal("the group of the closed pane was not ended")
	}
}
