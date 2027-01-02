package cli

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/gitcfg"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/memory"
	"github.com/atqamz/hand/internal/orient"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/retention"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
	"github.com/atqamz/hand/internal/update"
)

func init() {
	commands["doctor"] = cmdDoctor
}

type checks struct {
	rows   [][]string
	failed int
	help   []string
}

func (c *checks) add(check, level, fix string) {
	c.rows = append(c.rows, []string{check, level, fix})
	if level == "fail" {
		c.failed++
	}
}

func cmdDoctor(r *runner, args []string) error {
	if _, err := parse(flags("doctor"), args, 0); err != nil {
		return err
	}
	var d toon.Doc
	var c checks
	ctx, path := r.ctx(), r.env.Getenv("PATH")
	doctorHand(&d, &c, path)
	r.doctorGit(ctx, &d, &c, path)
	installed := 0
	var tools []tool
	for _, name := range state.Harnesses {
		if name == "commandcode" && runtime.GOOS == "windows" {
			c.add("harness commandcode", "info", harness.CommandCodeWindows)
			continue
		}
		bin, err := harness.Find(name, harness.EnvOf(r.env.Getenv))
		var batch *harness.BatchFileError
		if errors.As(err, &batch) {
			c.add("harness "+name, "warn", err.Error())
		}
		if err != nil {
			continue
		}
		installed++
		tools = append(tools, tool{name, bin})
		c.add("harness "+name, "ok", "")
		c.add("models "+name, "info", r.modelSummary(name))
	}
	if bin, err := harness.Find("gh", harness.EnvOf(r.env.Getenv)); err == nil {
		tools = append(tools, tool{"gh", bin})
	}
	r.doctorSignedIn(ctx, &c, tools)
	if installed == 0 {
		names := state.Harnesses
		if runtime.GOOS == "windows" {
			names = slices.DeleteFunc(slices.Clone(names), func(name string) bool { return name == "commandcode" })
		}
		c.add("harness", "warn", "install one of "+strings.Join(names[:len(names)-1], ", ")+" or "+names[len(names)-1]+", or add its folder to PATH")
		c.help = append(c.help, "The board searches the PATH it started with: restart it after you install a harness or change PATH")
	}
	if runtime.GOOS == "linux" {
		if _, ok := luvus.UserManager(r.env.Environ()); ok {
			c.add("systemd", "ok", "")
		} else {
			c.add("systemd", "info", "no systemd user session: Hand starts the board, the watchers and Luvus as detached processes")
		}
		if r.headless() {
			r.doctorHeadless(ctx, &c)
		}
	}
	level, note := r.memoryLimit(ctx)
	c.add("memory limit", level, note)
	if runtime.GOOS == "windows" {
		r.doctorVCRuntime(&c)
	}
	r.doctorDesktop(ctx, &d, &c, path)
	root, err := r.rootDir()
	if err != nil {
		c.add("luvus pin", "fail", err.Error())
		c.add("fleet", "info", "the fleet checks were skipped: they need the secondhand folder")
	} else {
		pin, pinned := r.doctorPin(ctx, &d, &c, root, path)
		r.doctorIroh(ctx, &d, &c, root, path)
		running := r.doctorFleet(ctx, &d, &c, root, pin, pinned)
		if pinned {
			r.doctorCodexWake(ctx, &c, tools, cmp.Or(running, pin.Version))
		}
		r.doctorWatchUnits(ctx, &c, root)
		r.doctorUpdate(&c, root)
	}
	r.doctorSkills(&c)
	r.doctorJoined(ctx, &c)
	d.Rows("checks", []string{"check", "state", "fix"}, c.rows)
	d.Help(c.help...)
	if err := r.print(&d); err != nil {
		return err
	}
	if c.failed > 0 {
		return fmt.Errorf("doctor: %d check(s) failed; follow their fix lines", c.failed)
	}
	return nil
}

var (
	doctorOS      = runtime.GOOS
	versionNumber = regexp.MustCompile(`\d+\.\d+\.\d+`)
)

func (r *runner) doctorCodexWake(ctx context.Context, c *checks, tools []tool, server string) {
	i := slices.IndexFunc(tools, func(t tool) bool { return t.name == "codex" })
	if doctorOS != "windows" || i < 0 {
		return
	}
	out, err := r.probe(ctx, tools[i].bin, "--version")
	if err != nil {
		return
	}
	fix := codexWakeFix(out, server)
	for _, row := range c.rows {
		if fix != "" && row[0] == "harness codex" {
			row[1], row[2] = "warn", fix
		}
	}
}

func codexWakeFix(version, server string) string {
	codex := versionNumber.FindString(version)
	if codex == "" || update.Newer("0.174.0", codex) || update.Newer(server, "0.14.3") {
		return ""
	}
	return "Luvus " + server + " cannot see this Codex's prompt on Windows, so wakes and messages wait; set NO_COLOR=1 before the Luvus server starts, or use Codex 0.173.0"
}

func doctorHand(d *toon.Doc, c *checks, path string) {
	d.Field("version", Version)
	d.Field("channel", Channel)
	exe, err := os.Executable()
	if err == nil {
		exe, err = update.Target(exe)
	}
	if err != nil {
		c.add("hand", "fail", err.Error())
		return
	}
	d.Field("path", exe)
	found, err := harness.LookPath(filepath.Base(exe), path)
	var a, b os.FileInfo
	if err == nil {
		if a, err = os.Stat(found); err == nil {
			b, err = os.Stat(exe)
		}
	}
	switch {
	case err != nil || !os.SameFile(a, b):
		c.add("hand", "warn", "PATH does not lead to this binary; put "+filepath.Dir(exe)+" on PATH")
	case Channel == "source":
		c.add("hand", "info", "a source build: `hand update` needs --channel edge or --channel stable")
	default:
		c.add("hand", "ok", "")
	}
}

func (r *runner) doctorGit(ctx context.Context, d *toon.Doc, c *checks, path string) {
	bin, err := harness.LookPath("git", path)
	if err != nil {
		c.add("git", "fail", "install git, or add its folder to PATH")
		return
	}
	out, err := r.probe(ctx, bin, "--version")
	if err != nil {
		c.add("git", "fail", fmt.Sprintf("%s --version failed: %v", bin, err))
		return
	}
	d.Field("git", strings.TrimPrefix(out, "git version "))
	if runtime.GOOS == "windows" {
		if on, _ := r.probe(ctx, bin, "config", "--type=bool", "--get", "core.longpaths"); on != "true" {
			c.add("git", "warn", "core.longpaths is off; run `git config --global core.longpaths true`")
			return
		}
	}
	c.add("git", "ok", "")
}

func (r *runner) probe(ctx context.Context, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env, cmd.WaitDelay = r.env.Environ(), time.Second
	proc.NoWindow(cmd)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func (r *runner) doctorPin(ctx context.Context, d *toon.Doc, c *checks, root, path string) (luvus.Pin, bool) {
	pin, had, err := fleet.LoadPin(root, r.home)
	switch {
	case err != nil:
		c.add("luvus pin", "fail", err.Error())
		return pin, false
	case !had && r.home == "":
		c.add("luvus pin", "info", "a Luvus pin belongs to a fleet; run `hand doctor` inside one to check it")
		return pin, false
	case !had:
		if _, err := harness.LookPath("luvus", path); err != nil {
			c.add("luvus pin", "fail", "no Luvus is pinned or on PATH; run `hand luvus pin`, which downloads the tested version")
		} else {
			c.add("luvus pin", "warn", "nothing is pinned, so Hand runs the luvus on PATH; pin it with `hand luvus pin`")
		}
		return pin, false
	}
	d.Field("luvus", pinLabel(pin, had))
	if err := pin.Verify(); err != nil {
		c.add("luvus pin", "fail", err.Error())
	} else if _, err := luvus.BinaryVersion(ctx, pin.Path, r.env.Environ()); err != nil {
		c.add("luvus pin", "fail", err.Error()+"; re-pin with `hand luvus pin`")
	} else if r.home != "" && !within(pin.Path, fleet.LuvusStore(r.home)) {
		c.add("luvus pin", "warn", "the pin is still the machine copy "+pin.Path+"; any hand command in this fleet, or `hand init`, copies it into "+fleet.LuvusStore(r.home))
	} else {
		c.add("luvus pin", "ok", "")
	}
	return pin, true
}

func (r *runner) doctorRestorePoints(c *checks, root, id string) {
	points := fleet.RestorePoints(root, id, r.home)
	if len(points) == 0 {
		c.add("restore points", "info", "no hand.db backup yet; `hand update` and the watcher make them")
	} else {
		c.add("restore points", "info", fmt.Sprintf("%d hand.db backups, newest %s", len(points), points[0]))
	}
}

func (r *runner) doctorLayout(c *checks, root, id string) {
	c.add("machine-local", "info", fmt.Sprintf("this machine keeps worktrees/, index/, board.* and iroh/ (the Board's pid, address, peer secret and Companion key), models/ (keeps the fleets from each refreshing the same lists), backups/hand.* (old hand binaries) and accounts/ (the logins of the accounts that Hand added) in %s; the fleet keeps luvus/%s-%s, backups/ and cache/models", root, runtime.GOOS, runtime.GOARCH))
	var old []string
	_, own, _ := luvus.LoadFleetPin(fleet.LuvusStore(r.home))
	if _, err := os.Stat(filepath.Join(fleet.OldLuvusStore(root), "pin.json")); err == nil && own {
		old = append(old, "luvus/ (a running Luvus server may still run from it)")
	}
	if des, err := os.ReadDir(fleet.OldBackups(root, id)); err == nil && len(des) > 0 {
		old = append(old, "backups/"+id+"/")
	}
	if len(old) > 0 {
		c.add("old machine copies", "info", "the machine still holds "+strings.Join(old, " and ")+" in "+root+"; Hand copies them into the fleet and never deletes them, so delete them yourself once no Luvus server runs from the machine copy and you no longer need the older restore points")
	}
}

func (r *runner) doctorFleet(ctx context.Context, d *toon.Doc, c *checks, root string, pin luvus.Pin, pinned bool) (running string) {
	var id string
	if r.home != "" {
		defer func() { r.doctorRestorePoints(c, root, id) }()
	}
	if err := r.needHome(); err != nil {
		level := "fail"
		if r.home == "" && r.homeErr == nil {
			level = "info"
		}
		c.add("fleet", level, err.Error()+"; the fleet checks were skipped")
		return
	}
	r.doctorVersion(c)
	if err := r.strangerRefusal(r.home); err != nil {
		c.add("build", "fail", err.Error())
		return
	}
	if p, found, _ := fleet.ReadVersion(r.home); found && newerPin(p) {
		return
	}
	readAhead(r.dbPath())
	st, err := state.Open(r.dbPath(), r.env.Now)
	if err != nil {
		c.add("schema", "fail", state.Explain(err).Error())
		r.doctorDatabase(ctx, nil, c)
		return
	}
	defer st.Close()
	c.add("schema", "ok", "")
	r.doctorDatabase(ctx, st, c)
	f, err := st.Fleet(ctx)
	if err != nil {
		if lost, ok := r.lostDatabase(r.home); ok && errors.Is(err, state.ErrNoFleet) {
			err = lost
		}
		c.add("fleet", "fail", state.Explain(err).Error())
		return
	}
	id = f.ID
	if _, err := fleet.Home(root, f.ID); err != nil {
		c.add("fleet", "fail", err.Error()+"; run `hand init` here")
	} else if from, err := fleet.Moved(root, f.ID, r.home); err != nil {
		c.add("fleet", "fail", err.Error())
	} else if from != "" {
		c.add("fleet", "fail", "fleet "+f.ID+" is registered at "+from+"; run `hand init` here to adopt this place")
	} else {
		c.add("fleet", "ok", "")
	}
	if runtime.GOOS != "windows" {
		enforced, err := modesEnforced(r.home)
		shared, serr := modesEnforced(root)
		logins := filepath.Join(root, "accounts")
		info, aerr := os.Stat(logins)
		switch {
		case err != nil:
			c.add("modes", "warn", "could not test whether this filesystem enforces file modes: "+err.Error())
		case !enforced:
			c.add("modes", "warn", "this filesystem does not enforce file modes, so board.token and hand.db are readable by anyone who can mount it; encrypt the volume")
		case serr != nil:
			c.add("modes", "warn", "could not test whether the filesystem of "+root+" enforces file modes: "+serr.Error())
		case !shared:
			c.add("modes", "warn", "the filesystem of "+root+" does not enforce file modes, so the logins of added accounts and board.peer are readable by anyone who can mount it; encrypt the volume")
		case aerr != nil && !errors.Is(aerr, fs.ErrNotExist):
			c.add("modes", "warn", "could not read the mode of "+logins+": "+aerr.Error())
		case aerr == nil && info.Mode().Perm()&0o077 != 0:
			c.add("modes", "warn", fmt.Sprintf("%s has mode %04o, so other users of this computer can reach the logins in it; run `chmod 700` on it", logins, info.Mode().Perm()))
		default:
			c.add("modes", "ok", "")
		}
	}
	r.doctorHost(c)
	r.doctorLayout(c, root, f.ID)
	doctorProjects(ctx, st, c)
	r.doctorRunners(ctx, st, c)
	_, live, lerr := st.LiveSupervisor(ctx)
	if _, err := harness.LoadPolicy(r.home); err != nil {
		c.add(harness.PolicyFile, "fail", err.Error())
	} else {
		c.add(harness.PolicyFile, "ok", "")
	}
	r.doctorNotify(c)
	doctorMCP(ctx, st, c, r.home)
	doctorAccounts(ctx, st, c, r.env.Getenv)
	doctorMCPServices(ctx, st, c, r.home, r.env.Now())
	doctorMemory(c, r.home)
	running, err = r.client(fleet.Session(f.ID)).Version(ctx)
	server, match := luvus.Match(pin, pinned, running, err)
	d.Field("server", server)
	switch match {
	case "yes":
		c.add("luvus server", "ok", "")
	case "not running":
		c.add("luvus server", "info", "not running; the next hand command that needs it starts the pinned copy")
	case "no":
		c.add("luvus server", "warn", serverSwitchHint)
	default:
		c.add("luvus server", "warn", "its version cannot be compared with the pin; see `hand luvus show`")
	}
	addr, proof, err := askBoard(ctx, root, f.ID, rand.Text())
	if _, herr := hex.DecodeString(proof); err == nil && (herr != nil || len(proof) != 64) {
		err = fmt.Errorf("no board for this fleet answers at %s; %s", addr, boardHint)
	}
	if err != nil {
		c.add("board", "warn", err.Error())
	} else {
		c.add("board", "ok", "")
	}
	held, err := r.watchHeld()
	if err == nil {
		err = lerr
	}
	switch {
	case err != nil:
		c.add("watcher", "warn", err.Error())
	case held:
		c.add("watcher", "ok", "")
	case live:
		c.add("watcher", "warn", "a supervisor runs but no watcher does; a running board starts one within 30 seconds, or run `hand watch`")
	default:
		c.add("watcher", "info", "none runs, and none is needed until a supervisor starts")
	}
	return
}

func doctorAccounts(ctx context.Context, st *state.Store, c *checks, getenv func(string) string) {
	defaults, err := st.AccountDefaults(ctx)
	if err != nil {
		c.add("accounts", "warn", err.Error())
		return
	}
	var problems []string
	for _, d := range defaults {
		if d.Name == state.DefaultAccount {
			continue
		}
		if _, err := findAccount(getenv, d.Harness, d.Name); err != nil {
			which, flag := "the fleet default", ""
			if d.Project != "" {
				which, flag = "project "+d.Project, " --project "+d.Project
			}
			problems = append(problems, which+" uses "+state.AccountLabel(d.Harness, d.Name)+": "+err.Error()+"; fix the file, or `hand account default"+flag+" "+d.Harness+" --clear`")
		}
	}
	if len(problems) > 0 {
		c.add("accounts", "warn", strings.Join(problems, "; "))
	}
}

func doctorMCP(ctx context.Context, st *state.Store, c *checks, home string) {
	sets, err := harness.ReadMCPSets(home)
	if err != nil {
		c.add("mcp sets", "warn", err.Error())
		return
	}
	var problems []string
	for _, s := range sets {
		if s.Error != "" {
			where := "mcp/" + s.Name + ".json"
			if s.Name != s.File {
				where = s.Name + " (mcp/*.json)"
			}
			problems = append(problems, where+" is invalid: "+s.Error)
		}
	}
	has := func(name string) bool {
		return slices.ContainsFunc(sets, func(s harness.MCPSetInfo) bool { return s.File == name })
	}
	if defaults, err := st.MCPDefaults(ctx); err != nil {
		problems = append(problems, err.Error())
	} else {
		if d := defaults.Fleet; d != "" && d != harness.MCPNone && !has(d) {
			shown := harness.MCPName(d, "[hidden]")
			problems = append(problems, "the fleet default names set "+shown+", which has no mcp/"+shown+".json; fix: `hand mcp default --clear`")
		}
		for _, p := range defaults.Projects {
			if p.Set != harness.MCPNone && !has(p.Set) {
				shown := harness.MCPName(p.Set, "[hidden]")
				problems = append(problems, "project "+p.Name+" defaults to set "+shown+", which has no mcp/"+shown+".json; fix: `hand mcp default --project "+p.Name+" --clear`")
			}
		}
	}
	switch {
	case len(problems) > 0:
		c.add("mcp sets", "warn", strings.Join(problems, "; "))
	case len(sets) == 0:
		c.add("mcp sets", "info", "create mcp/NAME.json; see docs/vocabulary.md#mcp")
	default:
		c.add("mcp sets", "ok", "")
	}
	if len(sets) == 0 {
		return
	}
	if fix := harness.MCPSecretsFix(sets); fix != "" {
		c.add("mcp secrets", "warn", fix)
	} else {
		c.add("mcp secrets", "ok", "")
	}
}

func doctorMCPServices(ctx context.Context, st *state.Store, c *checks, home string, now time.Time) {
	services, err := harness.ReadMCPServices(ctx, st, home, now)
	if err != nil {
		c.add("mcp service", "warn", err.Error())
		return
	}
	for _, s := range services {
		row := "mcp service " + s.Shown
		restarts := fmt.Sprintf("the server restarted %d time(s) in the last hour; %s", s.Restarts, mcpLogHint(s.Name))
		switch {
		case s.State == "failed":
			c.add(row, "warn", fmt.Sprintf("the server keeps failing (%d restarts in 10 minutes) with %d worker(s) attached; %s", harness.MCPFailRestarts, s.Attempts, mcpLogHint(s.Name)))
		case s.State == "down":
			c.add(row, "warn", fmt.Sprintf("the service does not answer while %d worker(s) use it; they have no tools until it answers again: a service that is gone starts again with the next `hand attempt start` with its set, and one that still runs is restarting its server or is hung; %s", s.Attempts, mcpLogHint(s.Name)))
		case s.State == "stopped":
			c.add(row, "info", "not running; a `hand attempt start` with its set starts it")
		case s.State == "starting":
			c.add(row, "info", "starting")
		case s.Restarts > 0:
			c.add(row, "warn", restarts)
		default:
			c.add(row, "ok", "")
		}
	}
}

const memoryLines = 30

func doctorMemory(c *checks, home string) {
	budget := orient.DefaultBudget.MemoryBytes
	core, err := memory.Read(home, memory.OperatorFile, budget)
	if err != nil {
		c.add("memory", "warn", err.Error())
		return
	}
	var problems []string
	if core.Bytes > budget {
		largest := make([]string, len(core.Largest))
		for i, l := range core.Largest {
			largest[i] = fmt.Sprintf("%d=%d", l.N, l.Bytes)
		}
		problems = append(problems, fmt.Sprintf("memory/%s is %d bytes, budget %d; largest lines: %s; split it, see the secondhand skill", memory.OperatorFile, core.Bytes, budget, strings.Join(largest, ", ")))
	}
	var stray []string
	entries, _ := os.ReadDir(filepath.Join(home, "memory"))
	for _, e := range entries {
		if n := e.Name(); n != memory.OperatorFile && strings.HasPrefix(n, "operator.") && strings.HasSuffix(n, ".md") {
			stray = append(stray, "memory/"+n)
		}
	}
	if len(stray) > 0 {
		problems = append(problems, strings.Join(stray, ", ")+" never shown by `hand orient`; move each into memory/operator/, for example as imported-ID.md")
	}
	faults, err := memory.Check(home, time.Now(), false)
	shown := map[memory.Kind]int{}
	for _, f := range faults {
		if shown[f.Kind]++; shown[f.Kind] <= memoryLines {
			problems = append(problems, f.Text)
		}
	}
	more := 0
	for _, n := range shown {
		more += max(n-memoryLines, 0)
	}
	if more > 0 {
		problems = append(problems, fmt.Sprintf("and %d more, shown once these are repaired", more))
	}
	if len(faults) > 0 {
		problems = append(problems, "repair as references/operator-memory.md of the secondhand skill says")
	}
	if err != nil {
		problems = append(problems, "not checked: "+err.Error())
	}
	level := "warn"
	if len(problems) == 0 {
		level = "info"
	}
	left, err := memory.Leftovers(home)
	if err != nil {
		level, problems = "warn", append(problems, "not checked: "+err.Error())
	}
	if left.Pictures > 0 {
		problems = append(problems, fmt.Sprintf("memory/ holds %d picture(s), %s; pictures belong under reports/ or shots/", left.Pictures, retention.Size(left.PictureBytes)))
	}
	if left.Handoffs > 0 {
		problems = append(problems, fmt.Sprintf("%d old handoff note(s) memory/handoff-*.md; move them into %s/, where `hand gc` offers those older than %d days", left.Handoffs, memory.HandoffArchive, retention.HandoffDays))
	}
	if len(problems) == 0 {
		c.add("memory", "ok", "")
		return
	}
	c.add("memory", level, strings.Join(problems, "; "))
}

func doctorProjects(ctx context.Context, st *state.Store, c *checks) {
	projects, err := st.Projects(ctx)
	if err != nil {
		c.add("projects", "fail", err.Error())
		return
	}
	for _, p := range projects {
		check := "project " + p.Name
		var err error
		if p.Settings != "" {
			err = (gitcfg.Repo{Project: p.Name, Dir: p.Repo, Recorded: p.Settings}).Check(ctx)
		}
		var changed gitcfg.ChangedError
		switch {
		case errors.As(err, &changed):
			c.add(check, "fail", err.Error())
		case err == nil && p.Settings != "":
			c.add(check, "ok", "")
		default:
			found := gitcfg.Repository(ctx, p.Repo)
			var none gitcfg.NoRepoError
			switch {
			case errors.As(found, &none):
				c.add(check, "fail", found.Error()+"; put the repository back there")
			case err != nil:
				c.add(check, "warn", err.Error())
			case found != nil:
				c.add(check, "warn", found.Error())
			default:
				c.add(check, "info", "its git settings are recorded the first time Hand runs git in it")
			}
		}
	}
}

func (r *runner) doctorWatchUnits(ctx context.Context, c *checks, root string) {
	if runtime.GOOS != "linux" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	target, err := update.Target(exe)
	if err != nil {
		return
	}
	problems, err := update.StaleWatchUnits(ctx, r.env.Environ(), target, root)
	if err != nil {
		c.add("watch unit", "info", "could not read the systemd user units: "+err.Error())
		return
	}
	for _, p := range problems {
		why := p.Name + " names " + p.Home
		switch p.Reason {
		case "relative":
			why += " (relative HAND_HOME)"
		case "missing":
			why += " (missing)"
		case "unregistered":
			why += " (no registered fleet)"
		case "replaced":
			why += " (the watcher runs as the transient unit)"
		}
		fix := "run `hand update` to remove it"
		if !p.Fixable {
			fix = "Hand did not write it; run `systemctl --user disable --now " + p.Name + "`"
		}
		c.add("watch unit", "warn", why+"; "+fix)
	}
}

var modesEnforced = probeModes

// probeModes reads the permission bits a new file reports. A share that reports 0600 without enforcing it (CIFS noperm, some exFAT fmask layouts) passes, so this is a hint, not a proof.
func probeModes(dir string) (bool, error) {
	f, err := os.CreateTemp(dir, ".modes-*")
	if err != nil {
		return false, err
	}
	name := f.Name()
	_ = f.Close()
	defer os.Remove(name)
	info, err := os.Stat(name)
	if err != nil {
		return false, err
	}
	return info.Mode().Perm()&0o077 == 0, nil
}
