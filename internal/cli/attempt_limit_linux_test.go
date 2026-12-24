//go:build linux

package cli_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

const (
	limitShow = "--user show -p FragmentPath -p DropInPaths --value hand-workers.slice\n"
	limitSet  = "--user set-property --runtime hand-workers.slice "
	limitMax  = "MemoryMax=13743895344"
	limitSwap = "MemorySwapMax=2147483648"
	limitBoth = limitSet + limitMax + " " + limitSwap + "\n"

	limitRead = "--user show -p MemoryMax -p MemorySwapMax hand-workers.slice\n"
	limitOwn  = "--user set-property --runtime "
)

func ownUnit() string { return groupUnit(sweepFleet, 1, 4242, "998877") }

func fakeCPUs(t *testing.T, n int) {
	t.Helper()
	old := *cli.CPUCount
	t.Cleanup(func() { *cli.CPUCount = old })
	*cli.CPUCount = func() int { return n }
}

func sixteenGiB(info *syscall.Sysinfo_t) error {
	info.Totalram, info.Unit = 1<<22, 1<<12
	return nil
}

func fakeTotal(t *testing.T, read func(*syscall.Sysinfo_t) error) {
	t.Helper()
	old := *cli.Sysinfo
	t.Cleanup(func() { *cli.Sysinfo = old })
	*cli.Sysinfo = read
}

func shellTools(t *testing.T) *strings.Replacer {
	t.Helper()
	var pairs []string
	for _, name := range []string{"sleep", "cat"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		pairs = append(pairs, strings.ToUpper(name), path)
	}
	return strings.NewReplacer(pairs...)
}

func put(t *testing.T, file, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

type fakeSlice struct {
	dir, asked, runtimeDir string
	env                    []string
}

func newFakeSlice(t *testing.T, show, set string, settings map[string]string) fakeSlice {
	t.Helper()
	s := fakeSlice{dir: t.TempDir()}
	s.asked = filepath.Join(s.dir, "asked")
	drop := filepath.Join(s.dir, "drop")
	put(t, filepath.Join(s.dir, "hand-workers.slice", "memory.max"), "max\n")
	for name, body := range settings {
		put(t, filepath.Join(drop, name), "[Slice]\n"+body+"\n")
	}
	if err := os.MkdirAll(drop, 0o755); err != nil {
		t.Fatal(err)
	}
	if show == "" {
		show = `echo; for f in ` + drop + `/*.conf; do [ -e "$f" ] && printf '%s ' "$f"; done; echo`
	}
	if set == "" {
		set = `echo ` + limitMax + ` > ` + drop + `/50-hand.conf; echo ` + limitSwap + ` >> ` + drop + `/50-hand.conf`
	}
	values := filepath.Join(s.dir, "values")
	put(t, values, "MemoryMax=infinity\nMemorySwapMax=infinity\n")
	script := shellTools(t).Replace(`printf '%s\n' "$*" >> ` + s.asked + "\ncase \"$*\" in\n*'-p MemoryMax '*) CAT " + values + " ;;\n*'set-property --runtime app-'*) : ;;\n*' show '*) " + show + " ;;\n*) " + set + " ;;\nesac")
	bin, runtimeDir := userManagerTools(t, map[string]string{"systemctl": script})
	s.runtimeDir, s.env = runtimeDir, []string{"PATH=" + bin, "XDG_RUNTIME_DIR=" + runtimeDir}
	return s
}

func inWorkerGroup(t *testing.T, dir string) string {
	t.Helper()
	own := filepath.Join(dir, "own")
	put(t, own, "0::"+dir+"/hand-workers.slice/"+groupUnit(sweepFleet, 1, 4242, "998877")+"\n")
	old := *cli.OwnCgroup
	t.Cleanup(func() { *cli.OwnCgroup = old })
	*cli.OwnCgroup = own
	return own
}

func TestTheWorkersLimitSetsOnlyWhatNobodySet(t *testing.T) {
	oldWait := *cli.GroupWait
	t.Cleanup(func() { *cli.GroupWait = oldWait })
	for _, tc := range []struct {
		name, show, set, calls, fails            string
		settings                                 map[string]string
		wait                                     time.Duration
		noController, outside, held, no, noTotal bool
	}{
		{name: "nothing is set", calls: limitShow + limitBoth},
		{name: "a higher limit of the user", settings: map[string]string{"override.conf": "MemoryMax=64G"}, calls: limitShow + limitSet + limitSwap + "\n"},
		{name: "a swap limit of the user", settings: map[string]string{"50-MemorySwapMaxScale.conf": "MemorySwapMax=50.00%"}, calls: limitShow + limitSet + limitMax + "\n"},
		{name: "no limit on purpose", settings: map[string]string{"50-MemoryMax.conf": "MemoryMax=infinity", "50-MemorySwapMax.conf": "MemorySwapMax=infinity"}, calls: limitShow},
		{name: "already set", settings: map[string]string{"50-hand.conf": limitMax + "\n" + limitSwap}, calls: limitShow},
		{name: "a setting that cannot be read", show: "echo; echo /nonexistent/x.conf", calls: limitShow, fails: "no such file"},
		{name: "systemd refuses the question", show: "echo 'Access denied' >&2; exit 1", calls: limitShow, fails: "Access denied"},
		{name: "systemd refuses the value", set: "echo 'Access denied' >&2; exit 1", calls: limitShow + limitBoth, fails: "Access denied"},
		{name: "systemd does not answer", show: "exec SLEEP 60", calls: limitShow, fails: "did not answer", wait: 2 * time.Second},
		{name: "another start never lets go", held: true, fails: "still holds", wait: 2 * time.Second},
		{name: "no memory controller or cgroup v1", noController: true},
		{name: "outside a worker's group", outside: true},
		{name: "no user session", no: true},
		{name: "the total memory cannot be read", noTotal: true, fails: "read the total memory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newFakeSlice(t, tc.show, tc.set, tc.settings)
			own := inWorkerGroup(t, s.dir)
			fakeTotal(t, sixteenGiB)
			fakeCPUs(t, 4)
			if tc.noTotal {
				fakeTotal(t, func(*syscall.Sysinfo_t) error { return syscall.EPERM })
			}
			if tc.outside {
				put(t, own, "0::/a/app.slice/run-p1-i2.scope\n")
			}
			if tc.noController {
				if err := os.Remove(filepath.Join(s.dir, "hand-workers.slice", "memory.max")); err != nil {
					t.Fatal(err)
				}
			}
			if tc.held {
				f, err := os.OpenFile(filepath.Join(s.runtimeDir, "hand-workers.lock"), os.O_CREATE|os.O_RDWR, 0o600)
				if err != nil {
					t.Fatal(err)
				}
				defer flock.Release(f)
				if ok, err := flock.Lock(f, false); !ok || err != nil {
					t.Fatal(ok, err)
				}
			}
			env := s.env
			if tc.no {
				env = env[:1]
			}
			*cli.GroupWait = time.Minute
			if tc.wait != 0 {
				*cli.GroupWait = tc.wait
			}
			began := time.Now()
			err := cli.LimitWorkers(context.Background(), env)
			if tc.fails == "" && err != nil || tc.fails != "" && (err == nil || !strings.Contains(err.Error(), tc.fails)) {
				t.Fatalf("err = %v, want %q", err, tc.fails)
			}
			if took := time.Since(began); took > 30*time.Second {
				t.Fatalf("took %s", took)
			}
			own4242 := limitOwn + ownUnit() + " TasksMax=2048\n"
			switch {
			case tc.outside || tc.no:
				own4242 = ""
			case !tc.noController:
				own4242 = limitRead + own4242
			}
			if got, want := groupFile(s.asked), tc.calls+own4242; got != want {
				t.Fatalf("systemctl calls:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestAWorkersOwnScopeFollowsTheSharedLimit(t *testing.T) {
	oldWait := *cli.GroupWait
	t.Cleanup(func() { *cli.GroupWait = oldWait })
	for _, tc := range []struct {
		name, max, swap, answer, limits, fails string
		cpus                                   int
		wait                                   time.Duration
	}{
		{name: "half of the shared limit", max: "26425307952", swap: "4128954368", cpus: 22, limits: "TasksMax=2048 MemoryMax=13212653976 MemorySwapMax=2064477184"},
		{name: "the value of the operator", max: "68719476736", swap: "1073741824", cpus: 4, limits: "TasksMax=2048 MemoryMax=34359738368 MemorySwapMax=536870912"},
		{name: "a small machine", max: "6442450944", swap: "0", cpus: 2, limits: "TasksMax=2048 MemoryMax=8589934592 MemorySwapMax=0"},
		{name: "a large machine", cpus: 128, limits: "TasksMax=8192"},
		{name: "no shared limit", max: "infinity", swap: "infinity", cpus: 8, limits: "TasksMax=2048"},
		{name: "only a swap limit", swap: "2147483648", cpus: 33, limits: "TasksMax=2112 MemorySwapMax=1073741824"},
		{name: "systemd refuses", answer: "echo 'Access denied' >&2; exit 1", cpus: 4, limits: "TasksMax=2048", fails: "the limits of this worker: systemctl"},
		{name: "systemd does not answer", answer: "exec SLEEP 60", cpus: 4, limits: "TasksMax=2048", fails: "did not answer", wait: 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.max == "" {
				tc.max = "infinity"
			}
			if tc.swap == "" {
				tc.swap = "infinity"
			}
			s := newFakeSlice(t, "", "", nil)
			put(t, filepath.Join(s.dir, "values"), "MemoryMax="+tc.max+"\nMemorySwapMax="+tc.swap+"\n")
			if tc.answer != "" {
				bin := strings.TrimPrefix(s.env[0], "PATH=")
				script := groupFile(filepath.Join(bin, "systemctl"))
				if err := fakebin.WriteExecutable(filepath.Join(bin, "systemctl"), []byte(strings.Replace(script, "app-'*) : ", "app-'*) "+shellTools(t).Replace(tc.answer)+" ", 1))); err != nil {
					t.Fatal(err)
				}
			}
			inWorkerGroup(t, s.dir)
			fakeTotal(t, sixteenGiB)
			fakeCPUs(t, tc.cpus)
			*cli.GroupWait = time.Minute
			if tc.wait != 0 {
				*cli.GroupWait = tc.wait
			}
			err := cli.LimitWorkers(context.Background(), s.env)
			if tc.fails == "" && err != nil || tc.fails != "" && (err == nil || !strings.Contains(err.Error(), tc.fails)) {
				t.Fatalf("err = %v, want %q", err, tc.fails)
			}
			want := limitRead + limitOwn + ownUnit() + " " + tc.limits + "\n"
			if got := groupFile(s.asked); !strings.HasSuffix(got, want) {
				t.Fatalf("systemctl calls:\n%s\nwant at the end:\n%s", got, want)
			}
		})
	}
}

func TestStartsAtTheSameMomentSetTheLimitOnce(t *testing.T) {
	s := newFakeSlice(t, "", "", nil)
	bin := strings.TrimPrefix(s.env[0], "PATH=")
	script := groupFile(filepath.Join(bin, "systemctl"))
	put(t, filepath.Join(bin, "systemctl"), strings.Replace(script, "*' show '*) ", "*' show '*) "+shellTools(t).Replace("SLEEP 0.05; "), 1))
	inWorkerGroup(t, s.dir)
	fakeTotal(t, sixteenGiB)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if err := cli.LimitWorkers(context.Background(), s.env); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := strings.Count(groupFile(s.asked), limitBoth); n != 1 {
		t.Fatalf("the limit was set %d times:\n%s", n, groupFile(s.asked))
	}
}

func TestAWorkerThatStartsSetsTheLimitAndStartsWithoutIt(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	fx.start()
	scratch := scratchOf(fx.h, fx.h.worktree("t1-a1"))
	eventually(t, func() bool { return exists(scratch) })
	for _, tc := range []struct{ name, set, own, warns string }{
		{name: "set"},
		{name: "refused", set: "echo 'Access denied' >&2; exit 1", warns: "Access denied"},
		{name: "no answer", set: "exec SLEEP 60", warns: "did not answer"},
		{name: "own limit refused", own: "echo 'No such unit' >&2; exit 1", warns: "the limits of this worker"},
	} {
		s := newFakeSlice(t, "", tc.set, nil)
		own := filepath.Join(s.dir, "own")
		put(t, own, "0::/a/app.slice/run-p1-i2.scope\n")
		bin := strings.TrimPrefix(s.env[0], "PATH=")
		if tc.own != "" {
			script := groupFile(filepath.Join(bin, "systemctl"))
			if err := fakebin.WriteExecutable(filepath.Join(bin, "systemctl"), []byte(strings.Replace(script, "app-'*) : ", "app-'*) "+tc.own+" ", 1))); err != nil {
				t.Fatal(err)
			}
		}
		if err := fakebin.WriteExecutable(filepath.Join(bin, "busctl"), []byte("#!/bin/sh\nfor a; do case $a in *.scope) u=$a;; esac; done\nprintf '0::"+s.dir+"/hand-workers.slice/%s\\n' \"$u\" > "+own+"\n")); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "attempt", "_exec", "--root", fx.h.vars["SECONDHAND_HOME"], "--dir", scratch, "--", "/bin/sh", "-c", "exit 7")
		cmd.Env = []string{"HAND_TEST_AS_HAND=1", "HAND_TEST_GROUP_WAIT=2s", "HAND_TEST_OWN_CGROUP=" + own, "SECONDHAND_HOME=" + fx.h.vars["SECONDHAND_HOME"],
			"PATH=" + bin + ":/usr/bin:/bin", s.env[1]}
		var warned strings.Builder
		cmd.Stderr = &warned
		var exited *exec.ExitError
		if err := cmd.Run(); !errors.As(err, &exited) || exited.ExitCode() != 7 {
			t.Fatalf("%s: exit = %v, want 7; %s", tc.name, err, warned.String())
		}
		set := regexp.QuoteMeta(limitShow+limitSet) + `MemoryMax=\d+ MemorySwapMax=\d+\n` +
			regexp.QuoteMeta(limitRead+limitOwn) + `app-\S+\.scope TasksMax=\d+\n$`
		if got := groupFile(s.asked); !regexp.MustCompile("^" + set).MatchString(got) {
			t.Fatalf("%s: systemctl calls:\n%s", tc.name, got)
		}
		if strings.Contains(warned.String(), "could not set") != (tc.warns != "") || !strings.Contains(warned.String(), tc.warns) {
			t.Fatalf("%s: stderr = %q, want %q", tc.name, warned.String(), tc.warns)
		}
	}
}

func TestAReaderThatStartsSetsTheLimit(t *testing.T) {
	t.Parallel()
	fx := newReaderFixture(t, nil)
	s := newFakeSlice(t, "", "", nil)
	own := filepath.Join(s.dir, "own")
	put(t, own, "0::/a/app.slice/run-p1-i2.scope\n")
	bin := strings.TrimPrefix(s.env[0], "PATH=")
	if err := fakebin.WriteExecutable(filepath.Join(bin, "busctl"), []byte("#!/bin/sh\nfor a; do case $a in *.scope) u=$a;; esac; done\nprintf '0::"+s.dir+"/hand-workers.slice/%s\\n' \"$u\" > "+own+"\n")); err != nil {
		t.Fatal(err)
	}
	fx.rt.env = append(fx.rt.env, "PATH="+bin+":"+fx.h.vars["PATH"]+":/usr/bin:/bin", s.env[1], "HAND_TEST_OWN_CGROUP="+own, "HAND_TEST_GROUP_WAIT=2s")
	fx.read(fx.input("a.txt", "x"))
	eventually(t, func() bool { return strings.Contains(groupFile(s.asked), limitSet+"MemoryMax=") })
}

func TestDoctorSaysTheMemoryLimitOrWhyThereIsNone(t *testing.T) {
	oldWait, oldRoot := *cli.GroupWait, *cli.CgroupRoot
	t.Cleanup(func() { *cli.GroupWait, *cli.CgroupRoot = oldWait, oldRoot })
	for _, tc := range []struct {
		name, controllers, max, swap, setting, fails, row string
		wait                                              time.Duration
		noSession                                         bool
	}{
		{name: "in force", max: "26425307136", swap: "4128952320", row: `ok,"all workers together: memory 24.6 GiB, swap 3.8 GiB; each worker when it starts: memory 12.3 GiB, swap 1.9 GiB, 2048 processes and threads"`},
		{name: "no swap limit", max: "26425307136", row: `ok,"all workers together: memory 24.6 GiB, swap no limit; each worker when it starts: memory 12.3 GiB, 2048 processes and threads"`},
		{name: "the user's no limit", setting: "MemoryMax=infinity", row: `info,"none: the settings of hand-workers.slice say no limit; each worker when it starts: 2048 processes and threads"`},
		{name: "the user's no limit beside a swap limit", setting: "MemoryMax=infinity", swap: "4128952320", row: `info,"none: the settings of hand-workers.slice say no limit, swap is limited to 3.8 GiB; each worker when it starts: swap 1.9 GiB, 2048 processes and threads"`},
		{name: "no worker yet", row: `info,"none yet: Hand sets it when a worker starts, and limits each worker too"`},
		{name: "no controller for tasks either", controllers: "cpu", row: `info,"none: the systemd user session has no memory controller"`},
		{name: "no memory controller", controllers: "cpu pids", row: `info,"none: the systemd user session has no memory controller; each worker when it starts: 2048 processes and threads"`},
		{name: "cgroup v1", controllers: "-", row: `info,"none: no cgroup v2"`},
		{name: "systemd refuses", fails: "echo 'Access denied' >&2; exit 1", row: "Access denied"},
		{name: "systemd does not answer", fails: "exec SLEEP 60", wait: 200 * time.Millisecond, row: "did not answer"},
		{name: "no user session", noSession: true, row: `info,"none: no systemd user session"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.max == "" {
				tc.max = "infinity"
			}
			if tc.swap == "" {
				tc.swap = "infinity"
			}
			if tc.controllers == "" {
				tc.controllers = "cpu memory pids"
			}
			dir := t.TempDir()
			drop := filepath.Join(dir, "set.conf")
			if tc.setting != "" {
				put(t, drop, "[Slice]\n"+tc.setting+"\n")
			}
			if tc.controllers != "-" {
				put(t, filepath.Join(dir, "user", "cgroup.controllers"), tc.controllers+"\n")
			}
			answer := "echo /user"
			if tc.fails != "" {
				answer = shellTools(t).Replace(tc.fails)
			}
			script := "case \"$*\" in\n*'-- -.slice') " + answer + " ;;\n*'-p MemoryMax '*) echo MemoryMax=" + tc.max + "; echo MemorySwapMax=" + tc.swap + " ;;\n*'-p FragmentPath '*) [ -e " + drop + " ] && echo " + drop + "; : ;;\nesac"
			bin, runtimeDir := userManagerTools(t, map[string]string{"systemctl": script})
			h := newHarness(t)
			h.vars["PATH"], h.vars["HOME"] = bin, t.TempDir()
			if !tc.noSession {
				h.vars["XDG_RUNTIME_DIR"] = runtimeDir
			}
			fakeCPUs(t, 4)
			*cli.CgroupRoot, *cli.GroupWait = dir, time.Minute
			if tc.wait != 0 {
				*cli.GroupWait = tc.wait
			}
			out, _, _ := h.run("doctor")
			_, row, found := strings.Cut(out, "memory limit,")
			row, _, _ = strings.Cut(row, "\n")
			if !found || !strings.Contains(row, tc.row) {
				t.Fatalf("memory limit row = %q, want %q", row, tc.row)
			}
		})
	}
}

func TestHandRunGivesItsCommandTheScoreOnlyInAWorkersGroup(t *testing.T) {
	oldProc := *cli.ProcRoot
	t.Cleanup(func() { *cli.ProcRoot = oldProc })
	for _, tc := range []struct {
		name, before, after string
		outside             bool
	}{
		{name: "in a worker's group", before: "200", after: "500"},
		{name: "a higher score stays", before: "800", after: "800"},
		{name: "outside a worker's group", before: "200", after: "200", outside: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			own := inWorkerGroup(t, dir)
			if tc.outside {
				put(t, own, "0::/a/app.slice/run-p1-i2.scope\n")
			}
			score := filepath.Join(dir, "self", "oom_score_adj")
			put(t, score, tc.before)
			*cli.ProcRoot = dir
			h := newHarness(t)
			out, errOut, code := h.run("run", "--", "/bin/sh", "-c", `read -r s < "$0"; echo "$s"; exit 3`, score)
			if code != 3 || strings.TrimSpace(out) != tc.after {
				t.Fatalf("exit %d, the command saw %q, want %q; %s", code, out, tc.after, errOut)
			}
		})
	}
}

type fakeProc struct {
	dir, group string
}

func (p fakeProc) add(t *testing.T, group string, pid, tty int, comm, score string) {
	t.Helper()
	at := filepath.Join(p.dir, strconv.Itoa(pid))
	put(t, filepath.Join(at, "cgroup"), "0::"+group+"\n")
	put(t, filepath.Join(at, "stat"), strconv.Itoa(pid)+" ("+comm+") S 1 1 1 "+strconv.Itoa(tty)+" 0 0\n")
	put(t, filepath.Join(at, "oom_score_adj"), score)
}

func TestTheWatcherMarksOnlyTheCommandsOfAWorker(t *testing.T) {
	base := t.TempDir()
	p := fakeProc{dir: filepath.Join(base, "proc")}
	group := func(fleetID string, attempt int64, pid int) string {
		return filepath.Join(base, "hand-workers.slice", groupUnit(fleetID, attempt, pid, "7"))
	}
	mine := group(sweepFleet, 1, 100)
	other := group("fffffffffffff", 2, 200)
	server := filepath.Join(base, "hand.slice", "run-p1-i2.scope")
	const tty = 34816
	for _, m := range []struct {
		pid, tty           int
		comm, score, after string
	}{
		{100, 0, "claude", "200", "200"},
		{101, tty, "npm exec", "200", "200"},
		{102, 0, "bash", "200", "500"},
		{103, 0, "go) 0 (x", "200", "500"},
		{104, 0, "go", "800", "800"},
		{105, 0, "go", "500", "500"},
	} {
		p.add(t, mine, m.pid, m.tty, m.comm, m.score)
		t.Cleanup(func() {
			if got := groupFile(filepath.Join(p.dir, strconv.Itoa(m.pid), "oom_score_adj")); got != m.after {
				t.Errorf("pid %d (%s) has score %s, want %s", m.pid, m.comm, got, m.after)
			}
		})
	}
	p.add(t, server, 130, 0, "luvus", "200")
	p.add(t, other, 200, tty, "claude", "200")
	p.add(t, other, 201, 0, "bash", "200")
	p.add(t, server, 300, tty, "claude", "200")
	p.add(t, group(sweepFleet, 3, 300), 301, 0, "bash", "200")
	agents := []struct {
		id         int64
		pid        int
		harness    string
		childAfter string
	}{
		{5, 500, "codex", "500"},
		{6, 600, "opencode", "200"},
		{7, 700, "a-harness-of-tomorrow", "200"},
	}
	for _, m := range agents {
		at := group(sweepFleet, m.id, m.pid)
		p.add(t, at, m.pid, tty, "agent", "200")
		p.add(t, at, m.pid+1, 0, "serve", "200")
		put(t, filepath.Join(at, "cgroup.procs"), fmt.Sprintf("%d\n%d\n", m.pid, m.pid+1))
	}
	put(t, filepath.Join(mine, "cgroup.procs"), "100\n101\n102\n103\n104\n105\n130\n999\n")
	put(t, filepath.Join(other, "cgroup.procs"), "200\n201\n")
	put(t, filepath.Join(group(sweepFleet, 3, 300), "cgroup.procs"), "300\n301\n")
	old := *cli.ProcRoot
	t.Cleanup(func() { *cli.ProcRoot = old })
	*cli.ProcRoot = p.dir
	attempt := func(id int64, pid int, harness string) state.Attempt {
		return state.Attempt{ID: id, Harness: harness, Terminal: state.Terminal{PID: pid, StartMarker: "7"}}
	}
	attempts := []state.Attempt{attempt(1, 100, "claude"), attempt(2, 200, "claude"), attempt(3, 300, "claude"), attempt(4, 0, "claude")}
	for _, m := range agents {
		attempts = append(attempts, attempt(m.id, m.pid, m.harness))
	}
	cli.MarkWorkerCommands(sweepFleet, attempts)
	for _, m := range agents {
		if got := groupFile(filepath.Join(p.dir, strconv.Itoa(m.pid+1), "oom_score_adj")); got != m.childAfter {
			t.Errorf("the child without a terminal of a %s worker has score %s, want %s", m.harness, got, m.childAfter)
		}
	}
	for _, pid := range []int{130, 200, 201, 300, 301} {
		if got := groupFile(filepath.Join(p.dir, strconv.Itoa(pid), "oom_score_adj")); got != "200" {
			t.Errorf("pid %d outside the groups of this fleet has score %s", pid, got)
		}
	}
	if exists(filepath.Join(p.dir, "999")) {
		t.Error("a process that ended got a file")
	}
}

func TestTheRunningWatcherMarksWorkerCommands(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	pid := fx.rt.lastPID()
	marker, err := luvus.ProcStartMarker(pid)
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	p := fakeProc{dir: filepath.Join(base, "proc")}
	group := filepath.Join(base, "hand-workers.slice", groupUnit(filepath.Base(filepath.Dir(fx.h.worktree("t1-a1"))), 1, pid, marker))
	p.add(t, group, pid, 34816, "claude", "200")
	p.add(t, group, 2, 0, "bash", "200")
	put(t, filepath.Join(group, "cgroup.procs"), strconv.Itoa(pid)+"\n2\n")
	old := *cli.ProcRoot
	t.Cleanup(func() { *cli.ProcRoot = old })
	*cli.ProcRoot = p.dir
	setWait(t, cli.PreemptEvery, 10*time.Millisecond)
	stop := startWatch(t, fx, "--every", "1h")
	defer stop()
	eventually(t, func() bool { return groupFile(filepath.Join(p.dir, "2", "oom_score_adj")) == "500" })
}

func TestStopAndCleanSayThatAGroupWasNotEndedAndARefusedCleanEndsNothing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, answer string
		warns        bool
	}{
		{name: "systemd refuses", answer: "echo 'Access denied' >&2; exit 1", warns: true},
		{name: "ended"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := newFakeGroups(t, tc.answer)
			fx := newAttemptFixture(t)
			fx.h.vars["PATH"] += ":" + g.bin
			fx.h.vars["XDG_RUNTIME_DIR"] = g.runtimeDir
			fx.start()
			says := func(what, out string) {
				t.Helper()
				if strings.Contains(out, "was not ended") != tc.warns {
					t.Fatalf("%s = %q, want a warning: %v", what, out, tc.warns)
				}
			}
			says("stop", fx.h.ok("attempt", "stop", "a1"))
			asked := groupFile(g.asked)
			work := filepath.Join(fx.h.worktree("t1-a1"), "unsaved")
			put(t, work, "x")
			if out, errOut, code := fx.h.run("attempt", "clean", "a1"); code == 0 {
				t.Fatalf("a clean with unsaved work passed: %s %s", out, errOut)
			}
			if got := groupFile(g.asked); got != asked {
				t.Fatalf("a refused clean asked systemd: %q", strings.TrimPrefix(got, asked))
			}
			if err := os.Remove(work); err != nil {
				t.Fatal(err)
			}
			says("clean", fx.h.ok("attempt", "clean", "a1"))
		})
	}
}
