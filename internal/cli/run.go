package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

var (
	slotPoll   = 100 * time.Millisecond
	slotNotice = 5 * time.Minute
)

var errRunInterrupted = errors.New("interrupted")

type runInterrupted struct{ sig os.Signal }

func (e runInterrupted) Error() string { return errRunInterrupted.Error() }

func (e runInterrupted) Is(target error) bool { return target == errRunInterrupted }

func init() {
	commands["run"] = cmdRun
}

func cmdRun(r *runner, args []string) error {
	fs := flags("run")
	slot := fs.String("slot", "heavy", "slot name from the fleet home's routing.json, read once at start")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return usageError{"run: no command given; usage: hand run [--slot NAME] -- COMMAND..."}
	}
	slots, err := runSlots(r)
	if err != nil {
		return err
	}
	places, ok := slots[*slot]
	if !ok {
		names := make([]string, 0, len(slots))
		for name := range slots {
			names = append(names, name)
		}
		sort.Strings(names)
		list := strings.Join(names, ", ")
		if list == "" {
			list = "none"
		}
		return usageError{fmt.Sprintf("run: unknown slot %q; slots: %s", *slot, list)}
	}
	root, err := fleet.Root(r.env.Getenv)
	if err != nil {
		return err
	}
	dir := filepath.Join(root, "slots")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, runSignals()...)
	defer signal.Stop(sigCh)
	lock, err := acquireSlot(dir, *slot, places, r.env.Stderr, r.ctx(), sigCh)
	if errors.Is(err, errRunInterrupted) {
		var interrupted runInterrupted
		errors.As(err, &interrupted)
		return exitStatus{signalExitCode(interrupted.sig)}
	}
	if err != nil {
		return err
	}
	defer flock.Release(lock)
	scoreCommand()
	code, err := runCommand(r, pos, sigCh)
	if err != nil {
		return err
	}
	if code == 0 {
		return nil
	}
	return exitStatus{code}
}

func runSlots(r *runner) (map[string]int, error) {
	def := map[string]int{"heavy": 1}
	home := r.home
	if home == "" {
		var err error
		if home, err = worktreeHome(r.env.Getenv, r.getwd); err != nil {
			return nil, err
		}
	}
	if home == "" {
		return def, nil
	}
	p, err := harness.LoadPolicy(home)
	if errors.Is(err, os.ErrNotExist) {
		return def, nil
	}
	if err != nil {
		return nil, err
	}
	if p.Slots == nil {
		return def, nil
	}
	return p.Slots, nil
}

func worktreeHome(getenv func(string) string, getwd func() (string, error)) (string, error) {
	root, err := fleet.Root(getenv)
	if err != nil {
		return "", err
	}
	wd, err := getwd()
	if err != nil {
		return "", err
	}
	dir, err := canonical(wd)
	if err != nil {
		return "", err
	}
	worktrees := filepath.Join(root, "worktrees")
	for {
		if dir == root || dir == worktrees {
			return "", nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		if parent == worktrees {
			id := filepath.Base(dir)
			if !state.FleetID.MatchString(id) {
				return "", nil
			}
			home, err := fleet.Home(root, id)
			if err != nil {
				return "", nil
			}
			return home, nil
		}
		dir = parent
	}
}

func acquireSlot(dir, slot string, places int, stderr io.Writer, ctx context.Context, sig <-chan os.Signal) (*os.File, error) {
	waiting := false
	var nextNotice time.Time
	for {
		f, err := trySlot(dir, slot, places)
		if err != nil {
			return nil, err
		}
		if f != nil {
			return f, nil
		}
		now := time.Now()
		if !waiting {
			waiting = true
			nextNotice = now.Add(slotNotice)
			unit := "places"
			if places == 1 {
				unit = "place"
			}
			fmt.Fprintf(stderr, "hand run: waiting for slot %s (all %d %s in use)\n", slot, places, unit)
		}
		delay := slotPoll
		if until := nextNotice.Sub(now); until < delay {
			delay = until
		}
		if delay < 0 {
			delay = 0
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case s := <-sig:
			timer.Stop()
			return nil, runInterrupted{s}
		case <-timer.C:
		}
		if !time.Now().Before(nextNotice) {
			fmt.Fprintf(stderr, "hand run: still waiting for slot %s\n", slot)
			nextNotice = time.Now().Add(slotNotice)
		}
	}
}

func trySlot(dir, slot string, places int) (*os.File, error) {
	for i := range places {
		path := filepath.Join(dir, fmt.Sprintf("%s.%d.lock", slot, i))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		ok, err := flock.Lock(f, false)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		if ok {
			return f, nil
		}
		_ = f.Close()
	}
	return nil, nil
}

func runCommand(r *runner, argv []string, sig <-chan os.Signal) (int, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin = r.env.Stdin
	cmd.Stdout = r.env.Stdout
	cmd.Stderr = r.env.Stderr
	cmd.Env = r.programEnviron()
	if wd, err := r.getwd(); err == nil {
		cmd.Dir = wd
	}
	limits := watchCommandLimits()
	sayLimits := func() {
		for _, limit := range limits() {
			fmt.Fprintln(r.env.Stderr, "hand run: "+limit+" while this command ran; run less at once")
		}
	}
	if err := cmd.Start(); err != nil {
		sayLimits()
		return 0, err
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	for {
		select {
		case s := <-sig:
			forward, exit := runSignalAction(s)
			if forward {
				_ = cmd.Process.Signal(s)
			}
			if exit > 0 {
				return exit, nil
			}
		case err := <-waited:
			if err == nil {
				return 0, nil
			}
			var exited *exec.ExitError
			if errors.As(err, &exited) {
				sayLimits()
				code, ok := waitExitCode(exited.ProcessState)
				if !ok {
					return 1, nil
				}
				return code, nil
			}
			return 0, err
		}
	}
}

func liveWorkerNames(live []state.Attempt) string {
	if len(live) == 0 {
		return "none"
	}
	names := make([]string, 0, len(live))
	for _, a := range live {
		names = append(names, state.AttemptRef(a.ID)+" ("+state.TaskRef(a.TaskID)+")")
	}
	return strings.Join(names, ", ")
}
