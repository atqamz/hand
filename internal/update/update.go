package update

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/desktopasset"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/fsx"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/launcher"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/sidecar"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

type Options struct {
	Target                              string
	From                                Build
	Channel                             string
	Check, KeepLuvus, Auto              bool
	Root, HandBase, LuvusBase, OS, Arch string
	Env                                 []string
	Getenv                              func(string) string
	Now                                 func() time.Time
	Client                              func(e fleet.Entry) luvus.Client
	Hold                                func()
	Watch, Board                        func(ctx context.Context, e fleet.Entry) error
	Stop, Kill                          func(pid int, marker string) error
	Start                               func(ctx context.Context, e fleet.Entry) error
	Version                             func(ctx context.Context, e fleet.Entry) (string, error)
	Sleep                               func(ctx context.Context, d time.Duration) error
}

type fleetPin struct {
	pin    luvus.Pin
	pinned bool
}

type UnitResult struct{ Name, Action, Result string }

type FleetResult struct{ Name, Init, Luvus string }

type Report struct {
	Status         string
	From, To       Build
	PinFrom, PinTo string
	Iroh           string
	Desktop        string
	Backups        []string
	Migrated       []string
	Units          []UnitResult
	Fleets         []FleetResult
	Help           []string
	Failed         bool
	Failures       []string
	Steps          []string
	NothingNew     bool
	journal        journal
	pinned         map[string]string
	broken         map[string]string
}

func Target(exe string) (string, error) {
	return filepath.EvalSymlinks(exe)
}

func sidecarPath(target, goos string) string {
	_, exe := packaging(goos)
	return filepath.Join(filepath.Dir(target), sidecar.Name+exe)
}

var ErrRunning = fmt.Errorf("%w: update: another hand update is running; wait for it to finish", state.ErrConflict)

func lockFile(root string) (*os.File, bool, error) {
	f, err := os.OpenFile(filepath.Join(root, "update.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	ok, err := flock.Lock(f, false)
	if !ok || err != nil {
		_ = f.Close()
	}
	return f, ok, err
}

func Running(root string) (bool, error) {
	f, ok, err := lockFile(root)
	if ok {
		_ = flock.Release(f)
	}
	return !ok && err == nil, err
}

func Run(ctx context.Context, o Options) (Report, error) {
	rep := Report{From: o.From}
	if o.Channel != "edge" && o.Channel != "stable" {
		return rep, fmt.Errorf("%w: update: --channel must be edge or stable", state.ErrInvalid)
	}
	if !o.Check {
		lock, ok, err := lockFile(o.Root)
		if err != nil {
			return rep, err
		}
		if !ok {
			return rep, ErrRunning
		}
		defer flock.Release(lock)
	}
	held := false
	hold := func() {
		if o.Hold != nil && !held {
			o.Hold()
		}
		held = true
	}
	if err := rep.finishJournal(ctx, o, hold); err != nil {
		return rep, err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(o.Target), ".hand-update-")
	if err != nil {
		return rep, fmt.Errorf("update: cannot replace %s: %w", o.Target, err)
	}
	defer os.RemoveAll(tmp)
	if rep.To, err = FetchHand(ctx, o.HandBase, o.Channel, o.OS, o.Arch, tmp, o.Env); err != nil {
		return rep, err
	}
	if rep.To.Schema < state.SchemaVersion {
		return rep, fmt.Errorf("update: %s reads state schema %d, older than this fleet's %d", rep.To.Version, rep.To.Schema, state.SchemaVersion)
	}
	if rep.To.Channel != o.Channel {
		return rep, fmt.Errorf("update: the download is a %s build, not %s", rep.To.Channel, o.Channel)
	}
	fleets, err := fleet.List(o.Root)
	if err != nil {
		return rep, err
	}
	current := rep.To.Channel == o.From.Channel && rep.To.Commit == o.From.Commit
	if !current {
		if err := refuseOlderTarget(rep.To, fleets); err != nil {
			return rep, err
		}
	}
	pins := map[string]fleetPin{}
	rep.pinned, rep.broken = map[string]string{}, map[string]string{}
	rep.PinFrom = "none"
	repin := false
	for _, e := range fleets {
		if e.State != "ok" {
			continue
		}
		if !o.Check {
			lines, err := fleet.Migrate(ctx, o.Root, e.ID, e.Home, o.Env, o.Now())
			for _, line := range lines {
				rep.Migrated = append(rep.Migrated, e.Name+": "+line)
			}
			if err != nil {
				rep.Help = append(rep.Help, fmt.Sprintf("the layout migration of %s was not complete (%v); the next hand command in it tries again", e.Name, err))
			}
		}
		pin, pinned, err := fleet.LoadPin(o.Root, e.Home)
		if err != nil {
			rep.broken[e.ID] = err.Error()
			rep.failAs("luvus pin "+e.ID, fmt.Sprintf("the Luvus pin of %s is unusable (%v); its Luvus stays as it is, the other fleets went on", e.Name, err))
			continue
		}
		pins[e.ID] = fleetPin{pin, pinned}
		rep.pinned[e.ID] = pin.Version
		if pinned && rep.PinFrom == "none" {
			rep.PinFrom = pin.Version
		}
		repin = repin || Newer(rep.To.Luvus, pin.Version)
	}
	rep.PinTo = rep.PinFrom
	if repin {
		rep.PinTo = rep.To.Luvus
	}
	rep.retireWatchUnits(ctx, o, fleets)
	server := func(e fleet.Entry) (string, error) { return o.serverState(ctx, e, pins[e.ID].pin, pins[e.ID].pinned) }
	irohNext := sidecarPath(o.Target, o.OS)
	irohStale := false
	irohHave := ""
	if rep.To.Iroh != "" {
		got, err := sidecar.BinaryVersion(ctx, irohNext)
		irohHave = got
		irohStale = err != nil || got != rep.To.Iroh
	}
	var irohBin string
	if current && irohStale {
		if o.Check {
			exists, err := probeIroh(ctx, o.HandBase, o.Channel, o.OS, o.Arch)
			if err != nil {
				return rep, err
			}
			if exists {
				rep.Iroh = "would install"
			} else {
				rep.Iroh = irohAbsent(rep.To.Iroh, irohHave)
			}
		} else {
			if irohBin, rep.Iroh, err = o.fetchIroh(ctx, tmp, rep.To, irohHave); err != nil {
				return rep, err
			}
			if irohBin != "" {
				if err := swap(irohBin, irohNext); err != nil {
					return rep, err
				}
			}
		}
	}
	desktopNext := desktopasset.Path(o.Target, o.OS, o.Getenv("HOME"))
	desktopOn := desktopasset.Supported(o.OS, o.Arch, o.Channel)
	skip := ""
	if desktopOn && o.OS == "darwin" {
		if !filepath.IsAbs(o.Getenv("HOME")) {
			desktopOn, skip = false, "HOME is not an absolute path"
		} else if state, where := launcher.Check(o.Getenv, desktopNext); state == launcher.Foreign {
			desktopOn, skip = false, where+" is not Hand's"
			rep.launcherResult(where, nil)
		}
	}
	desktopStale := false
	if desktopOn {
		gotVersion, gotCommit, err := desktopasset.BinaryVersion(ctx, desktopNext)
		desktopStale = err != nil || gotVersion != rep.To.Version || gotCommit != rep.To.Commit
	}
	var desktopBin string
	switch {
	case skip != "":
		rep.Desktop = "skipped: " + skip
	case !desktopOn:
		rep.Desktop = "unsupported on " + o.OS + "/" + o.Arch
	case !desktopStale:
	case o.Check:
		exists, err := probeDesktop(ctx, o.HandBase, o.Channel, o.OS, o.Arch)
		if err != nil {
			return rep, err
		}
		rep.Desktop = "none in this release"
		if exists {
			rep.Desktop = "would install"
		}
	case current:
		bin, status, err := o.fetchDesktop(ctx, tmp, rep.To)
		if err != nil {
			rep.Desktop = "failed: " + err.Error()
			rep.fail(fmt.Sprintf("hand-desktop was not replaced (%v); the rest of the update finished", err))
		} else {
			rep.Desktop = status
			if bin != "" {
				skipped, err := o.swapWindow(bin, desktopNext)
				if err != nil {
					return rep, err
				}
				if skipped != "" {
					rep.Desktop = "skipped: " + skipped + " is not Hand's"
				}
			}
		}
	}
	if current && !repin {
		var stale []fleet.Entry
		if !o.KeepLuvus {
			stale = slices.DeleteFunc(slices.Clone(fleets), func(e fleet.Entry) bool {
				if e.State != "ok" {
					return true
				}
				sv, _ := server(e)
				return sv != "no"
			})
		}
		if len(stale) > 0 && !o.Check {
			hold()
		}
		if len(stale) > 0 {
			rep.cycle(ctx, o, stale, false, false, server)
		}
		if len(stale) > 0 && !o.Check {
			rep.clearJournal(o)
		}
		if !o.Check {
			for _, e := range fleets {
				if e.State == "ok" {
					rep.skills(ctx, o, e.Home)
				}
			}
		}
		o.launcher(&rep, desktopOn, desktopNext)
		switch {
		case o.Check && len(stale) > 0:
			rep.Status = "checked"
		case rep.Status != "repaired":
			rep.Status = "up to date"
		}
		return rep, nil
	}
	if o.Check {
		rep.cycle(ctx, o, fleets, true, !current, server)
		rep.Status = "checked"
		return rep, nil
	}
	if !current && desktopOn && desktopStale {
		if desktopBin, rep.Desktop, err = o.fetchDesktop(ctx, tmp, rep.To); err != nil {
			return rep, err
		}
	}
	if !current && rep.To.Iroh != "" {
		if irohBin, rep.Iroh, err = o.fetchIroh(ctx, tmp, rep.To, irohHave); err != nil {
			return rep, err
		}
	}
	kept := false
	if repin {
		bin, err := FetchLuvus(ctx, o.LuvusBase, rep.To.Luvus, o.OS, o.Arch, tmp)
		if err != nil {
			return rep, err
		}
		hold()
		for _, e := range fleets {
			if e.State != "ok" || rep.broken[e.ID] != "" || !Newer(rep.To.Luvus, pins[e.ID].pin.Version) {
				continue
			}
			pin, err := luvus.Keep(ctx, fleet.LuvusStore(e.Home), bin, o.Env, o.Now())
			if err != nil {
				rep.broken[e.ID] = err.Error()
				rep.failAs("luvus keep "+e.ID, fmt.Sprintf("Luvus %s was not pinned for %s (%v); its Luvus stays as it is, the other fleets went on", rep.To.Luvus, e.Name, err))
				continue
			}
			kept = true
			pins[e.ID] = fleetPin{pin, true}
			rep.pinned[e.ID] = pin.Version
			rep.PinTo = pin.Version
		}
	}
	hold()
	for _, e := range fleets {
		if e.State == "ok" {
			rep.journal.Init = append(rep.journal.Init, e.Home)
		}
	}
	if !current {
		if rep.Backups, err = Backup(ctx, o.Root, o.Target, fleets, o.Now()); err != nil {
			return rep, err
		}
	}
	if err := rep.journal.save(o.Root); err != nil {
		return rep, fmt.Errorf("update: cannot write %s: %w", journalPath(o.Root), err)
	}
	if !current {
		if desktopBin != "" {
			skipped, err := o.swapWindow(desktopBin, desktopNext)
			if err != nil {
				_ = os.Remove(journalPath(o.Root))
				return rep, err
			}
			if skipped != "" {
				rep.Desktop = "skipped: " + skipped + " is not Hand's"
			}
		}
		if irohBin != "" {
			if err := swap(irohBin, irohNext); err != nil {
				_ = os.Remove(journalPath(o.Root))
				return rep, err
			}
		}
		if err := swap(rep.To.Path, o.Target); err != nil {
			_ = os.Remove(journalPath(o.Root))
			return rep, err
		}
		if err := Prune(o.Root, fleets); err != nil {
			rep.Help = append(rep.Help, fmt.Sprintf("could not remove old backups (%v)", err))
		}
	}
	rep.cycle(ctx, o, fleets, true, !current, server)
	var inited []string
	for i, e := range fleets {
		if e.State != "ok" {
			continue
		}
		if p, found, err := fleet.ReadVersion(e.Home); err == nil && found && PinNewer(p, rep.To.Version, rep.To.Schema) {
			rep.Fleets[i].Init = "skipped: pinned to a newer hand"
			rep.Help = append(rep.Help, fmt.Sprintf("`hand init` was not run in %s: its hand.version names hand %s (schema %d), newer than %s %s; %s", e.Home, p.Version, p.Schema, rep.To.Channel, rep.To.Version, newerHint(rep.To)))
			rep.unrecord(o, func(j *journal) { j.Init = without(j.Init, e.Home) })
			continue
		}
		if err := child(ctx, o, e.Home, "init"); err != nil {
			rep.Fleets[i].Init = "failed: " + err.Error()
			rep.failAs("hand init "+e.Home, fmt.Sprintf("`hand init` failed in %s (%v); run it there; if hand.version there names a newer hand, run `hand update --channel edge` first", e.Home, err))
		} else {
			inited = append(inited, e.Home)
		}
		rep.unrecord(o, func(j *journal) { j.Init = without(j.Init, e.Home) })
	}
	rep.clearJournal(o)
	for _, home := range inited {
		rep.skills(ctx, o, home)
	}
	o.launcher(&rep, desktopOn, desktopNext)
	rep.Status, rep.NothingNew = "updated", current && !kept
	return rep, nil
}

func (o Options) swapWindow(src, dst string) (skipped string, err error) {
	if o.OS == "darwin" {
		if skipped, err = launcher.Sync(o.Getenv, dst); err != nil {
			return "", fmt.Errorf("update: cannot prepare %s: %w", dst, err)
		}
		if skipped != "" {
			return skipped, nil
		}
	}
	return "", swap(src, dst)
}

func (o Options) launcher(rep *Report, on bool, bin string) {
	if o.Check {
		return
	}
	fi, serr := os.Stat(bin)
	switch {
	case serr != nil || !fi.Mode().IsRegular():
		rep.launcherResult(launcher.Remove(o.Getenv))
	case on:
		rep.launcherResult(launcher.Sync(o.Getenv, bin))
	}
}

func (rep *Report) launcherResult(skipped string, err error) {
	if err != nil {
		rep.Help = append(rep.Help, fmt.Sprintf("the launcher entry for hand-desktop was not updated (%v)", err))
	}
	if skipped != "" {
		line := fmt.Sprintf("%s is not Hand's launcher entry (%s); it was left alone", skipped, launcher.Marker)
		if !slices.Contains(rep.Help, line) {
			rep.Help = append(rep.Help, line)
		}
	}
}

func (o Options) fetchDesktop(ctx context.Context, dir string, to Build) (string, string, error) {
	bin, err := FetchDesktop(ctx, o.HandBase, o.Channel, o.OS, o.Arch, dir)
	if errors.Is(err, ErrMissing) {
		return "", "none in this release", nil
	}
	if err != nil {
		return "", "", err
	}
	got, err := desktopasset.Verify(ctx, bin, to.Version, to.Commit)
	if err != nil {
		if errors.Is(err, desktopasset.ErrNotDesktop) {
			return "", "", fmt.Errorf("update: the downloaded hand-desktop does not run: %w", err)
		}
		return "", "", fmt.Errorf("update: the downloaded hand-desktop is %s, but the downloaded hand is %s %s", got, to.Version, to.Commit)
	}
	return bin, got + " installed", nil
}

func irohAbsent(want, have string) string {
	if have == want {
		return "none in this release"
	}
	got := "no working hand-iroh is installed"
	if have != "" {
		got = "installed hand-iroh is " + have
	}
	return "mismatch: this release has none, " + got + ", this hand needs " + want + "; install hand-iroh " + want + " next to hand from a release that carries it, or build it from iroh/ at this commit (cargo build --release --locked)"
}

func (o Options) fetchIroh(ctx context.Context, dir string, to Build, have string) (string, string, error) {
	bin, err := FetchIroh(ctx, o.HandBase, o.Channel, o.OS, o.Arch, dir)
	if errors.Is(err, ErrMissing) {
		return "", irohAbsent(to.Iroh, have), nil
	}
	if err != nil {
		return "", "", err
	}
	got, err := sidecar.BinaryVersion(ctx, bin)
	if err != nil {
		return "", "", fmt.Errorf("update: the downloaded hand-iroh does not run: %w", err)
	}
	if got != to.Iroh {
		return "", "", fmt.Errorf("update: the downloaded hand-iroh is %s, but the downloaded hand %s needs %s", got, to.Version, to.Iroh)
	}
	return bin, got + " installed", nil
}

func (r *Report) clearJournal(o Options) {
	if len(r.journal.Supervisor) > 0 {
		return
	}
	if err := os.Remove(journalPath(o.Root)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.Help = append(r.Help, fmt.Sprintf("could not remove %s (%v)", journalPath(o.Root), err))
	}
}

func (r *Report) cycle(ctx context.Context, o Options, fleets []fleet.Entry, full, replaced bool, server func(fleet.Entry) (string, error)) {
	init := "ok"
	switch {
	case o.Check:
		init = "would run"
	case !full:
		init = "skipped: current"
	}
	var homes, later []fleet.Entry
	for _, e := range fleets {
		fr := FleetResult{Name: e.Name, Init: init, Luvus: "kept"}
		if e.State != "ok" {
			fr.Name, fr.Init = e.ID, "skipped: "+e.State
			r.Fleets = append(r.Fleets, fr)
			continue
		}
		homes = append(homes, e)
		if why := r.broken[e.ID]; why != "" {
			fr.Luvus = "failed: " + why
			r.Fleets = append(r.Fleets, fr)
			continue
		}
		sv, asked := server(e)
		switchable := sv == "no" || o.Check && Newer(r.To.Luvus, r.pinned[e.ID]) && sv != "not running" && sv != "unknown"
		why := ""
		if switchable && !o.KeepLuvus {
			why = o.ready(ctx, e, r.PinTo)
		}
		var stopped, did bool
		if full || switchable && why == "" && !o.KeepLuvus {
			stopped, did = r.stopPID(o, "watch "+e.Name, filepath.Join(e.Home, "watch.pid"), func(j *journal) { j.Watcher = append(j.Watcher, e.Home) })
		}
		if full && replaced {
			r.stopMCP(o, e)
		}
		switch {
		case sv == "not running":
			fr.Luvus = sv
		case sv == "unknown":
			fr.Luvus = sv
			reason := "does not report its version"
			if o.Getenv("HAND_LUVUS_SOCKET") != "" {
				reason = "cannot be told apart from the others while HAND_LUVUS_SOCKET is set"
			}
			line := "The Luvus server of " + e.Name + " " + reason + ", so `hand update` leaves it alone"
			if errors.Is(asked, luvus.ErrUnknown) {
				line = "`hand update` leaves the Luvus server of " + e.Name + " alone; run it again once `luvus session list` answers: " + asked.Error()
			}
			r.Help = append(r.Help, line)
		case switchable:
			switch {
			case o.KeepLuvus:
				why = "--keep-luvus"
			case why == "" && !stopped:
				why = "the watcher is still running"
			}
			switch {
			case why != "":
				fr.Luvus = "pending: " + why
			case o.Check:
				r.Units = append(r.Units, UnitResult{Name: "luvus " + e.Name, Action: "stop", Result: "would run"})
				fr.Luvus = "would switch"
			default:
				fr.Luvus = r.switchLuvus(ctx, o, e)
			}
			if strings.HasPrefix(fr.Luvus, "pending") {
				if !slices.Contains(r.Help, pendingLine) {
					r.Help = append(r.Help, pendingLine)
				}
				if o.Check {
					fr.Luvus = "would stay " + fr.Luvus
				}
			}
		}
		switch {
		case did && stopped && full:
			later = append(later, e)
		case did:
			if stopped {
				r.start(ctx, o, "watch "+e.Home, []fleet.Entry{e}, o.Watch)
			}
			r.unrecord(o, func(j *journal) { j.Watcher = without(j.Watcher, e.Home) })
		}
		r.Fleets = append(r.Fleets, fr)
	}
	if len(homes) == 0 || !full {
		return
	}
	trackBoard := func(j *journal) {
		for _, e := range homes {
			j.Board = append(j.Board, e.Home)
		}
	}
	if stopped, did := r.stopPID(o, "board", filepath.Join(o.Root, "board.pid"), trackBoard); did {
		if stopped {
			r.start(ctx, o, "board", homes, o.Board)
		}
		r.unrecord(o, func(j *journal) { j.Board = nil })
	}
	for _, e := range later {
		r.start(ctx, o, "watch "+e.Home, []fleet.Entry{e}, o.Watch)
		r.unrecord(o, func(j *journal) { j.Watcher = without(j.Watcher, e.Home) })
	}
}

func (r *Report) stopMCP(o Options, e fleet.Entry) {
	stopped := false
	for i, name := range harness.MCPRunNames(e.Home, "pid") {
		shown := harness.MCPName(name, fmt.Sprintf("service #%d", i+1))
		if _, did := r.stopPID(o, "mcp "+e.Name+" "+shown, harness.MCPRunFile(e.Home, name, "pid"), nil); did {
			stopped = true
		}
	}
	if stopped && !slices.Contains(r.Help, mcpLine) {
		r.Help = append(r.Help, mcpLine)
	}
}

func (r *Report) fail(help string) {
	r.failAs("", help)
}

func (r *Report) failAs(step, help string) {
	r.Failed = true
	r.Steps = append(r.Steps, step)
	r.Failures = append(r.Failures, help)
	r.Help = append(r.Help, help)
}

func (r *Report) start(ctx context.Context, o Options, name string, entries []fleet.Entry, ensure func(context.Context, fleet.Entry) error) {
	res := UnitResult{Name: name, Action: "start", Result: "ok"}
	if o.Check {
		res.Result = "would run"
	} else {
		var err error
		for _, e := range entries {
			if err = ensure(ctx, e); err == nil {
				break
			}
		}
		if err != nil {
			res.Result = "failed: " + err.Error()
			r.failAs("start "+name, fmt.Sprintf("could not start %s (%v); run `hand %s` for it", name, err, strings.Fields(name)[0]))
		}
	}
	r.Units = append(r.Units, res)
}

func (r *Report) stopPID(o Options, name, path string, mark func(*journal)) (stopped, did bool) {
	e, live := livePID(path)
	if !live {
		return true, false
	}
	res := UnitResult{Name: name, Action: "stop", Result: "ok"}
	if e.exe != "" && e.exe != o.Target {
		res.Result = "skipped: runs " + e.exe
		r.Units = append(r.Units, res)
		r.Help = append(r.Help, fmt.Sprintf("%s runs %s, not %s, so it was left running", name, e.exe, o.Target))
		return false, false
	}
	if o.Check {
		res.Result = "would run"
		r.Units = append(r.Units, res)
		return true, true
	}
	if mark != nil {
		if err := r.record(o, mark); err != nil {
			r.failAs("journal "+name, fmt.Sprintf("could not write %s (%v), so %s keeps running and its Luvus server is left alone", journalPath(o.Root), err, name))
			return false, false
		}
	}
	recorded, _ := os.ReadFile(path)
	err := o.Stop(e.pid, e.marker)
	if err != nil {
		res.Result = "failed: " + err.Error()
		r.failAs("stop "+name, fmt.Sprintf("could not stop %s (%v); stop process %d", name, err, e.pid))
	} else if now, gone := os.ReadFile(path); gone == nil && bytes.Equal(now, recorded) {
		_ = os.Remove(path)
	}
	r.Units = append(r.Units, res)
	return err == nil, true
}

const (
	mcpLine     = "`hand update` stops a running shared MCP server: workers attached to it lose its tools, and the next `hand attempt start` that needs it starts it again"
	pendingLine = "`hand update` switches a pending fleet once it is quiet and settled; the board's timer (`hand board --update-every`) runs it for you"
	settledFor  = 15 * time.Minute
	StillFor    = 30 * time.Second
)

func (o Options) client(e fleet.Entry) luvus.Client {
	if o.Client != nil {
		return o.Client(e)
	}
	return luvus.Client{Socket: luvus.SocketPath(o.Getenv, fleet.Session(e.ID))}
}

func (o Options) running(ctx context.Context, e fleet.Entry) (string, error) {
	if o.Version != nil {
		return o.Version(ctx, e)
	}
	return o.client(e).Version(ctx)
}

func (o Options) serverState(ctx context.Context, e fleet.Entry, pin luvus.Pin, pinned bool) (string, error) {
	if o.Getenv("HAND_LUVUS_SOCKET") != "" {
		return "unknown", nil
	}
	version, err := o.running(ctx, e)
	if !pinned && err == nil && version != "" {
		return "yes", nil
	}
	_, match := luvus.Match(pin, pinned, version, err)
	return match, err
}

func (o Options) inside(e fleet.Entry) bool {
	return o.Getenv("LUVUS_SESSION") == fleet.Session(e.ID)
}

func (o Options) ready(ctx context.Context, e fleet.Entry, to string) string {
	if o.inside(e) {
		return "this update runs inside the Luvus session of " + e.Name
	}
	st, err := state.Open(filepath.Join(e.Home, "hand.db"), o.Now)
	if err != nil {
		return "cannot read hand.db: " + err.Error()
	}
	defer st.Close()
	if why := o.settled(ctx, st); why != "" {
		return why
	}
	if o.Auto {
		failed, err := st.SwitchFailed(ctx, to)
		if err != nil {
			return err.Error()
		}
		if failed {
			return "an earlier switch to " + to + " failed; run `hand update` to try again"
		}
	}
	return quiet(ctx, st, o.client(e), e.Home)
}

func (o Options) settled(ctx context.Context, st *state.Store) string {
	last, err := st.RecentEvents(ctx, 1)
	if err != nil {
		return err.Error()
	}
	if len(last) == 0 {
		return ""
	}
	if at, err := time.Parse(time.RFC3339Nano, last[0].At); err != nil || o.Now().Sub(at) < settledFor {
		return "the fleet recorded an event within the last 15 minutes"
	}
	return ""
}

func (o Options) still(ctx context.Context, st *state.Store, c luvus.Client, home string, sup state.Supervisor, live bool) string {
	if live {
		revision := func() (int64, error) {
			s, err := c.Read(ctx, sup.PaneID, luvus.ScreenLines)
			return s.ContentRevision, err
		}
		before, err := revision()
		if err == nil {
			err = o.pause(ctx)
		}
		var after int64
		if err == nil {
			after, err = revision()
		}
		switch {
		case err != nil:
			return "cannot watch the supervisor's screen: " + err.Error()
		case before != after:
			return "the supervisor's screen changed"
		}
	}
	if why := o.settled(ctx, st); why != "" {
		return why
	}
	return quiet(ctx, st, c, home)
}

func (o Options) pause(ctx context.Context) error {
	if o.Sleep != nil {
		return o.Sleep(ctx, StillFor)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(StillFor):
		return nil
	}
}

func (o Options) stopServer(ctx context.Context, e fleet.Entry) error {
	pin, _, err := fleet.LoadPin(o.Root, e.Home)
	if err == nil {
		err = pin.Verify()
	}
	if err != nil {
		return err
	}
	_, dir, err := luvus.Address(ctx, pin.Path, fleet.Session(e.ID), o.Env)
	if err != nil {
		return err
	}
	return o.client(e).StopServer(ctx, dir, o.Kill)
}

func (o Options) startServer(ctx context.Context, e fleet.Entry, to string) error {
	if err := o.Start(ctx, e); err != nil {
		return err
	}
	got, err := o.client(e).Version(ctx)
	if err == nil && got != to {
		err = fmt.Errorf("the server came back as %q, not the pinned %s", got, to)
	}
	return err
}

func (r *Report) resume(ctx context.Context, o Options, home string) error {
	if live, err := supervisorLive(ctx, home, o.Now); err == nil && live {
		return nil
	}
	err := child(ctx, o, home, "supervisor", "resume")
	if err != nil {
		r.failAs("supervisor resume "+home, fmt.Sprintf("`hand supervisor resume` failed in %s (%v); run it there", home, err))
	}
	return err
}

func (r *Report) restore(ctx context.Context, o Options, home string) bool {
	if r.resume(ctx, o, home) != nil {
		return false
	}
	r.unrecord(o, func(j *journal) { j.Supervisor = without(j.Supervisor, home) })
	return true
}

func (r *Report) failSwitch(ctx context.Context, st *state.Store, e fleet.Entry, reason string) string {
	reason = strings.Join(strings.Fields(reason), " ")
	r.failAs("luvus switch "+e.ID, fmt.Sprintf("the Luvus switch of %s failed (%s); the board's timer will not try again, but `hand update` will", e.Name, reason))
	if err := st.NoteLuvus(ctx, "failed", r.PinTo+": "+reason); err != nil {
		r.Help = append(r.Help, fmt.Sprintf("could not record luvus.failed in %s (%v)", e.Home, err))
	}
	return "failed: " + reason
}

func (r *Report) switchLuvus(ctx context.Context, o Options, e fleet.Entry) string {
	st, err := state.Open(filepath.Join(e.Home, "hand.db"), o.Now)
	if err != nil {
		return "pending: cannot read hand.db: " + err.Error()
	}
	defer st.Close()
	c := o.client(e)
	sup, live, err := st.LiveSupervisor(ctx)
	if err != nil {
		return "pending: " + err.Error()
	}
	if why := o.still(ctx, st, c, e.Home, sup, live); why != "" {
		return "pending: " + why
	}
	from, err := o.running(ctx, e)
	if err != nil || from == "" {
		return "pending: the server no longer reports its version"
	}
	if live {
		if err := r.record(o, func(j *journal) { j.Supervisor = append(j.Supervisor, e.Home) }); err != nil {
			r.Help = append(r.Help, fmt.Sprintf("could not write %s (%v)", journalPath(o.Root), err))
			return "pending: cannot write the update journal"
		}
		if err := child(ctx, o, e.Home, "supervisor", "stop"); err != nil {
			r.restore(ctx, o, e.Home)
			return r.failSwitch(ctx, st, e, "`hand supervisor stop` failed: "+err.Error())
		}
		if why := quiet(ctx, st, c, e.Home); why != "" {
			r.restore(ctx, o, e.Home)
			return "pending: " + why
		}
	}
	res := UnitResult{Name: "luvus " + e.Name, Action: "stop", Result: "ok"}
	err = o.stopServer(ctx, e)
	if err != nil {
		res.Result = "failed: " + err.Error()
	}
	r.Units = append(r.Units, res)
	if err == nil {
		err = o.startServer(ctx, e, r.PinTo)
	}
	resumed := !live || r.restore(ctx, o, e.Home)
	if err != nil {
		return r.failSwitch(ctx, st, e, err.Error())
	}
	if err := st.NoteLuvus(ctx, "switched", from+" -> "+r.PinTo); err != nil {
		r.Help = append(r.Help, fmt.Sprintf("could not record luvus.switched in %s (%v)", e.Home, err))
	}
	if !resumed {
		return "switched; resume failed"
	}
	return "switched"
}

func quiet(ctx context.Context, st *state.Store, c luvus.Client, home string) string {
	attempts, err := st.LiveAttempts(ctx)
	if err != nil {
		return err.Error()
	}
	if len(attempts) > 0 {
		return "a worker attempt is live"
	}
	inputs, err := st.PendingSupervisorInputs(ctx)
	if err != nil {
		return err.Error()
	}
	if len(inputs) > 0 {
		return "a message waits for the supervisor"
	}
	sup, live, err := st.LiveSupervisor(ctx)
	if err != nil {
		return err.Error()
	}
	terms, err := c.Inventory(ctx)
	if err != nil {
		return "cannot list the Luvus panes: " + err.Error()
	}
	listed := false
	for _, t := range terms {
		switch {
		case live && t.ServerGeneration == sup.ServerGeneration && t.TerminalID == sup.TerminalID && t.PaneID == sup.PaneID:
			listed = true
		case initialShell(t, home):
		case rootAlive(t.Root):
			return "pane " + t.PaneID + " (" + t.CWD + ") is not Hand's, and stopping the Luvus server ends it"
		}
	}
	if !live {
		return ""
	}
	if !listed {
		return "the supervisor's pane is not in the Luvus inventory"
	}
	ag, err := c.Explain(ctx, sup.PaneID)
	if err != nil {
		return "cannot read the supervisor's state: " + err.Error()
	}
	if ag.Status != "idle" && ag.Status != "done" {
		return "the supervisor is " + ag.Status
	}
	return ""
}

func initialShell(t luvus.Terminal, home string) bool {
	if t.Label != "" || t.PaneID != "1" {
		return false
	}
	a, err := os.Stat(t.CWD)
	if err != nil {
		return false
	}
	b, err := os.Stat(filepath.Join(home, "luvus"))
	return err == nil && os.SameFile(a, b)
}

func rootAlive(r luvus.Root) bool {
	m, err := luvus.ProcStartMarker(r.PID)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	return m == r.StartMarker
}

func child(ctx context.Context, o Options, home string, args ...string) error {
	_, err := childOutput(ctx, o, home, args...)
	return err
}

func childOutput(ctx context.Context, o Options, home string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out, err := childCmd(ctx, o, home, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, clip(string(out)))
	}
	return string(out), nil
}

func childCmd(ctx context.Context, o Options, home string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, o.Target, args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = home, append(append([]string{}, o.Env...), "HAND_HOME="+home), time.Second
	proc.NewGroup(cmd)
	proc.KillGroupOnCancel(cmd)
	return cmd
}

func clip(out string) string {
	out = strings.TrimSpace(out)
	lines := strings.SplitN(out, "\n", 4)
	if len(lines) > 3 {
		out = strings.Join(lines[:3], "\n") + "\n…"
	}
	if len(out) > 300 {
		out = strings.ToValidUTF8(out[:300], "") + "…"
	}
	return out
}

func (r *Report) skills(ctx context.Context, o Options, home string) {
	if err := child(ctx, o, home, "skills", "sync", "--fleet"); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 3 {
			r.Help = append(r.Help, fmt.Sprintf("`hand skills sync --fleet` left a skill unsynced in %s (%v): a skill edited here and moved at its source is a conflict that needs a reconcile; `hand skills list --fleet` there shows which", home, err))
		} else {
			r.Help = append(r.Help, fmt.Sprintf("`hand skills sync --fleet` failed in %s (%v); run it there to see the rest", home, err))
		}
	}
	out, err := childOutput(ctx, o, home, "skills", "outdated", "--all")
	if err != nil {
		r.Help = append(r.Help, fmt.Sprintf("`hand skills outdated --all` failed in %s (%v); run it there to see the rest", home, err))
		return
	}
	behind := map[string]int{}
	var broken, reasons []string
	for line := range strings.Lines(out) {
		cells := strings.SplitN(strings.TrimSpace(line), ",", 4)
		switch {
		case len(cells) < 4:
		case slices.Contains([]string{"behind", "edited", "conflict"}, cells[1]):
			behind[cells[2]]++
		case cells[1] == "error":
			if !slices.Contains(broken, cells[2]) {
				broken = append(broken, cells[2])
			}
			if why := clip(lastCell(cells[3])); !slices.Contains(reasons, why) {
				reasons = append(reasons, why)
			}
		}
	}
	if len(broken) > 0 {
		slices.Sort(broken)
		line := fmt.Sprintf("skills of %s could not be checked in %s: %s", strings.Join(broken, ", "), home, reasons[0])
		if more := len(reasons) - 1; more > 0 {
			line += fmt.Sprintf(" (%d more reason(s): `hand skills outdated --all` there)", more)
		}
		r.Help = append(r.Help, line)
	}
	for _, scope := range slices.Sorted(maps.Keys(behind)) {
		flag := "--fleet"
		if name, ok := strings.CutPrefix(scope, "project/"); ok {
			flag = "--project " + name
		}
		r.Help = append(r.Help, fmt.Sprintf("%d skill(s) of %s are behind or edited in %s; `hand skills outdated %s` there", behind[scope], scope, home, flag))
	}
}

func lastCell(row string) string {
	for {
		if quoted, err := strconv.QuotedPrefix(row); err == nil {
			rest, more := strings.CutPrefix(row[len(quoted):], ",")
			if !more {
				cell, _ := strconv.Unquote(quoted)
				return cell
			}
			row = rest
			continue
		}
		cell, rest, more := strings.Cut(row, ",")
		if !more {
			return cell
		}
		row = rest
	}
}

func stage(src, target string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	defer fsx.HoldForks()()
	tmp, err := os.CreateTemp(filepath.Dir(target), ".hand.update-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(tmp, in)
	if err == nil {
		err = tmp.Chmod(0o755)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

func Render(r Report) *toon.Doc {
	var d toon.Doc
	d.Field("status", r.Status)
	d.Field("from", r.From.Version+" "+r.From.Channel+" "+r.From.Commit)
	d.Field("to", r.To.Version+" "+r.To.Channel+" "+r.To.Commit)
	if r.PinFrom == r.PinTo {
		d.Field("luvus", r.PinTo+" kept")
	} else {
		d.Field("luvus", r.PinFrom+" -> "+r.PinTo)
	}
	if r.Iroh != "" {
		d.Field("iroh", r.Iroh)
	}
	if r.Desktop != "" {
		d.Field("desktop", r.Desktop)
	}
	d.List("backups", r.Backups)
	if len(r.Migrated) > 0 {
		d.List("migrated", r.Migrated)
	}
	units := [][]string{}
	for _, u := range r.Units {
		units = append(units, []string{u.Name, u.Action, u.Result})
	}
	d.Rows("units", []string{"name", "action", "result"}, units)
	fleets := [][]string{}
	for _, f := range r.Fleets {
		fleets = append(fleets, []string{f.Name, f.Init, f.Luvus})
	}
	d.Rows("fleets", []string{"name", "init", "luvus"}, fleets)
	d.Help(r.Help...)
	return &d
}
