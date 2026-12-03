package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

var (
	mcpBackoff   = time.Second
	mcpIdleTick  = 30 * time.Second
	mcpReadyWait = 30 * time.Second
	errMCPIdle   = errors.New("idle")
)

func init() {
	mcpCommands["_serve"] = cmdMCPServe
	mcpCommands["stop"] = cmdMCPStop
	mcpCommands["status"] = cmdMCPStatus
}

func mcpRunFile(home, name, ext string) string {
	return filepath.Join(home, "mcp-run", name+"."+ext)
}

func mcpShown(name string) string { return harness.MCPName(name, "service") }

func mcpLogHint(name string) string {
	if mcpShown(name) == name {
		return "read mcp-run/" + name + ".log"
	}
	return "read the log in mcp-run/"
}

func mcpFree(port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort(harness.MCPServiceHost, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = l.Close()
	return true
}

func mcpProbePort() (int, error) {
	l, err := net.Listen("tcp", net.JoinHostPort(harness.MCPServiceHost, "0"))
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func mcpReadPort(home, name string) int {
	b, err := os.ReadFile(mcpRunFile(home, name, "port"))
	if err != nil {
		return 0
	}
	port, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return port
}

func mcpPickPort(home string, svc harness.MCPService) (int, error) {
	if svc.Port != 0 {
		if !mcpFree(svc.Port) {
			return 0, fmt.Errorf("%w: port %d of shared server %s is taken", state.ErrConflict, svc.Port, mcpShown(svc.Name))
		}
		return svc.Port, nil
	}
	if p := mcpReadPort(home, svc.Name); p > 0 && mcpFree(p) {
		return p, nil
	}
	return mcpProbePort()
}

func cmdMCPServe(r *runner, args []string) error {
	fs := flags("mcp _serve")
	file := fs.String("file", "", "the set file that declares the service")
	if _, err := parse(fs, args, 1); err != nil {
		return err
	}
	name := fs.Arg(0)
	if err := r.needHome(); err != nil {
		return err
	}
	f, err := harness.ReadMCPFile(*file)
	if err != nil {
		return fmt.Errorf("%w: %v", state.ErrConflict, err)
	}
	i := slices.IndexFunc(f.Services, func(s harness.MCPService) bool { return s.Name == name })
	if i < 0 {
		return fmt.Errorf("%w: the set declares no shared server %s", state.ErrConflict, mcpShown(name))
	}
	svc := f.Services[i]
	if err := os.MkdirAll(filepath.Join(r.home, "mcp-run", "gen"), 0o700); err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	lock, err := os.OpenFile(mcpRunFile(r.home, name, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer flock.Release(lock)
	for try := 1; ; try++ {
		ok, err := flock.Lock(lock, false)
		if err != nil {
			return err
		}
		if ok {
			break
		}
		if try == 5 {
			return fmt.Errorf("%w: shared server %s already has a service for %s", state.ErrConflict, mcpShown(name), r.home)
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer r.writePID(mcpRunFile(r.home, name, "pid"))()
	logFile, err := os.OpenFile(mcpRunFile(r.home, name, "log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	logf := func(format string, a ...any) {
		fmt.Fprintf(logFile, "%s hand: %s\n", r.env.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, a...))
	}
	port, err := mcpPickPort(r.home, svc)
	if err != nil {
		logf("%v", err)
		return err
	}
	if err := writeFile(filepath.Join(r.home, "mcp-run"), mcpRunFile(r.home, name, "path"), svc.Path+"\n"); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(r.home, "mcp-run"), mcpRunFile(r.home, name, "port"), strconv.Itoa(port)+"\n"); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(r.home, "mcp-run"), mcpRunFile(r.home, name, "hash"), svc.Hash()+"\n"); err != nil {
		return err
	}
	sig, stop := signal.NotifyContext(r.ctx(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancelCause(sig)
	defer cancel(nil)
	note := func(kind, detail string) {
		if err := st.NoteMCPService(context.Background(), kind, detail); err != nil {
			logf("cannot record event mcp.%s: %v", kind, err)
		}
	}
	shown := mcpShown(name)
	note("service_started", fmt.Sprintf("%s port %d", shown, port))
	logf("service started on %s:%d", harness.MCPServiceHost, port)
	if svc.Idle > 0 {
		go r.mcpIdle(ctx, cancel, st, svc)
	}
	backoff := mcpBackoff
	for ctx.Err() == nil {
		if svc.Port == 0 && !mcpFree(port) {
			if n, uerr := r.mcpUsers(ctx, st, port); uerr == nil && n == 0 {
				if port, err = mcpProbePort(); err != nil {
					return err
				}
				if err := writeFile(filepath.Join(r.home, "mcp-run"), mcpRunFile(r.home, name, "port"), strconv.Itoa(port)+"\n"); err != nil {
					return err
				}
			}
		}
		exe, argv := svc.Argv(port)
		cmd := exec.CommandContext(ctx, exe, argv...)
		proc.KillGroupOnCancel(cmd)
		proc.DieWithParent(cmd)
		cmd.Env = withEnv(os.Environ(), svc.Env...)
		cmd.Stdout, cmd.Stderr = logFile, logFile
		began := time.Now()
		runErr := runOnThread(cmd)
		if ctx.Err() != nil {
			break
		}
		if time.Since(began) >= 30*mcpBackoff {
			backoff = mcpBackoff
		}
		logf("the server exited (%v); restarting in %s", runErr, backoff)
		note("service_restarted", fmt.Sprintf("%s exited (%v); restart in %s", shown, runErr, backoff))
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*mcpBackoff)
	}
	why := "signal"
	if errors.Is(context.Cause(ctx), errMCPIdle) {
		why = "idle"
	}
	logf("service stopped (%s)", why)
	note("service_stopped", shown+" "+why)
	return nil
}

func runOnThread(cmd *exec.Cmd) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return cmd.Run()
}

func (r *runner) mcpIdle(ctx context.Context, cancel context.CancelCauseFunc, st *state.Store, svc harness.MCPService) {
	zero := time.Now()
	tick := time.NewTicker(mcpIdleTick)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if n, err := r.mcpUsers(ctx, st, mcpReadPort(r.home, svc.Name)); err != nil || n > 0 {
			zero = time.Now()
		}
		last := zero
		if info, err := os.Stat(mcpRunFile(r.home, svc.Name, "seen")); err == nil && info.ModTime().After(last) {
			last = info.ModTime()
		}
		if time.Since(last) >= svc.Idle {
			cancel(errMCPIdle)
			return
		}
	}
}

func (r *runner) mcpUsers(ctx context.Context, st *state.Store, port int) (int, error) {
	live, err := st.LiveAttempts(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, a := range live {
		for _, arg := range a.Argv {
			path, ok := strings.CutPrefix(arg, "--mcp-config=")
			if !ok || filepath.Base(filepath.Dir(path)) != "gen" || filepath.Base(filepath.Dir(filepath.Dir(path))) != "mcp-run" {
				continue
			}
			if b, err := os.ReadFile(path); err == nil && harness.MCPUsesPort(b, port) {
				n++
			}
		}
	}
	return n, nil
}

func (r *runner) mcpGenerate(ctx context.Context, st *state.Store, set string) (string, error) {
	f, err := harness.ReadMCPFile(set)
	if err != nil {
		return "", err
	}
	if !f.Hand {
		return set, nil
	}
	if runtime.GOOS == "windows" && len(f.Services) > 0 {
		return "", fmt.Errorf("%w: hand.shared is not supported on Windows", state.ErrInvalid)
	}
	urls := make(map[string]string, len(f.Services))
	for _, svc := range f.Services {
		port, err := r.ensureService(ctx, st, set, svc)
		if err != nil {
			return "", err
		}
		if b, err := os.ReadFile(mcpRunFile(r.home, svc.Name, "path")); err == nil && strings.TrimSpace(string(b)) != "" {
			svc.Path = strings.TrimSpace(string(b))
		}
		urls[svc.Name] = svc.URL(port)
	}
	content, err := harness.MCPGenerate(f, urls)
	if err != nil {
		return "", err
	}
	rel := harness.MCPGeneratedFile(content)
	dir := filepath.Join(r.home, filepath.Dir(rel))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := writeFile(dir, filepath.Join(r.home, rel), string(content)); err != nil {
		return "", err
	}
	return harness.MCPPath(r.home, rel)
}

func (r *runner) ensureService(ctx context.Context, st *state.Store, set string, svc harness.MCPService) (int, error) {
	for try := 0; ; try++ {
		port, gone, err := r.ensureOnce(ctx, st, set, svc)
		if gone && try == 0 {
			continue
		}
		return port, err
	}
}

type mcpShownError struct {
	error
	text string
}

func (e mcpShownError) Error() string { return e.text }

func (e mcpShownError) Unwrap() error { return e.error }

func (r *runner) mcpScrub(svc harness.MCPService, err error) error {
	shown := mcpShown(svc.Name)
	if err == nil || shown == svc.Name {
		return err
	}
	text := strings.ReplaceAll(err.Error(), "read "+mcpRunFile(r.home, svc.Name, "log"), mcpLogHint(svc.Name))
	text = strings.ReplaceAll(text, "-u "+fleet.MCPUnit(r.fleet.ID, svc.Name)+"`", "-u '"+fleet.MCPUnit(r.fleet.ID, "*")+"'`")
	return mcpShownError{err, strings.ReplaceAll(text, svc.Name, shown)}
}

func (r *runner) ensureOnce(ctx context.Context, st *state.Store, set string, svc harness.MCPService) (int, bool, error) {
	shown := mcpShown(svc.Name)
	if err := os.MkdirAll(filepath.Join(r.home, "mcp-run", "gen"), 0o700); err != nil {
		return 0, false, err
	}
	lockPath := mcpRunFile(r.home, svc.Name, "lock")
	held, err := lockHeld(lockPath)
	if err != nil {
		return 0, false, err
	}
	if held {
		if b, _ := os.ReadFile(mcpRunFile(r.home, svc.Name, "hash")); strings.TrimSpace(string(b)) != "" && strings.TrimSpace(string(b)) != svc.Hash() {
			n, err := r.mcpUsers(ctx, st, mcpReadPort(r.home, svc.Name))
			if err != nil {
				return 0, false, err
			}
			if n > 0 {
				stopName := svc.Name
				if shown != svc.Name {
					stopName = "NAME"
				}
				r.warn(fmt.Sprintf("shared server %s runs an older definition than its set; restart when idle with `%s mcp stop %s`", shown, r.env.command(), stopName))
			} else if _, _, err := stopPIDFile("service", mcpRunFile(r.home, svc.Name, "pid")); err != nil {
				return 0, false, err
			}
		}
	}
	log := mcpRunFile(r.home, svc.Name, "log")
	var from int64
	if info, err := os.Stat(log); err == nil {
		from = info.Size()
	}
	started := false
	if held, err = lockHeld(lockPath); err != nil {
		return 0, false, err
	} else if !held {
		running := func() (bool, error) { return lockHeld(lockPath) }
		started = true
		if _, err := r.startService(ctx, spawnSpec{
			unit:    fleet.MCPUnit(r.fleet.ID, svc.Name),
			log:     log,
			args:    []string{"mcp", "_serve", "--file", set, svc.Name},
			env:     []string{"HAND_HOME=" + r.home},
			running: running,
			await: func(ctx context.Context, look string) error {
				return awaitLock(ctx, running, "the shared server "+shown+" did not take its lock", look)
			},
		}); err != nil {
			return 0, false, r.mcpScrub(svc, err)
		}
	}
	touch := mcpRunFile(r.home, svc.Name, "seen")
	if err := os.WriteFile(touch, nil, 0o600); err != nil {
		return 0, false, err
	}
	_ = os.Chtimes(touch, time.Now(), time.Now())
	grace := time.Duration(0)
	if started {
		grace = watcherStartWait
	}
	port, gone, err := r.awaitMCP(ctx, svc, lockPath, log, from, grace)
	if err == nil && mcpBeyondLoopback(port) {
		started = true
		err = fmt.Errorf("%w: shared server %s listens beyond loopback; pass {host} to its host flag in hand.shared args", state.ErrInvalid, shown)
	}
	if err != nil {
		if started {
			_, _, _ = stopPIDFile("service", mcpRunFile(r.home, svc.Name, "pid"))
		}
		return 0, gone && !started, err
	}
	return port, false, nil
}

func awaitLock(ctx context.Context, held func() (bool, error), what, look string) error {
	deadline := time.Now().Add(watcherStartWait)
	for {
		if ok, err := held(); ok || err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s within %s; %s", what, watcherStartWait, look)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (r *runner) awaitMCP(ctx context.Context, svc harness.MCPService, lockPath, log string, from int64, grace time.Duration) (int, bool, error) {
	shown := mcpShown(svc.Name)
	client := &http.Client{
		Timeout:       2 * time.Second,
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	deadline, gone := time.Now().Add(mcpReadyWait), time.Time{}
	for {
		held, err := lockHeld(lockPath)
		if err != nil {
			return 0, false, err
		}
		if held {
			gone = time.Time{}
			if port := mcpReadPort(r.home, svc.Name); port > 0 && mcpAnswers(ctx, client, svc.URL(port)) {
				return port, false, nil
			}
		} else if gone.IsZero() {
			gone = time.Now()
		} else if time.Since(gone) > grace {
			return 0, true, fmt.Errorf("%w: shared server %s exited before it answered%s; %s", state.ErrConflict, shown, lastLine(log, from), mcpLogHint(svc.Name))
		}
		if time.Now().After(deadline) {
			return 0, false, fmt.Errorf("%w: shared server %s did not answer within %s%s; %s", state.ErrConflict, shown, mcpReadyWait, lastLine(log, from), mcpLogHint(svc.Name))
		}
		select {
		case <-ctx.Done():
			return 0, false, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func mcpAnswers(ctx context.Context, client *http.Client, url string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true
}

func mcpBeyondLoopback(port int) bool {
	addrs, _ := net.InterfaceAddrs()
	return mcpAnyAnswers(mcpOtherAddrs(addrs), port)
}

func mcpOtherAddrs(addrs []net.Addr) []net.IP {
	var out []net.IP
	for _, a := range addrs {
		ip, ok := a.(*net.IPNet)
		if !ok || ip.IP.IsLoopback() || ip.IP.IsLinkLocalUnicast() || ip.IP.IsUnspecified() {
			continue
		}
		out = append(out, ip.IP)
	}
	return out
}

func mcpAnyAnswers(ips []net.IP, port int) bool {
	for _, ip := range ips {
		c, err := net.DialTimeout("tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)), time.Second)
		if err == nil {
			_ = c.Close()
			return true
		}
	}
	return false
}

func cmdMCPStop(r *runner, args []string) error {
	fs := flags("mcp stop")
	if _, err := parse(fs, args, 1); err != nil {
		return err
	}
	name := fs.Arg(0)
	if !state.ValidProjectName(name) {
		return usageError{"mcp stop: give the name of a shared server, 1-64 of a-z, 0-9 and -"}
	}
	if err := r.needHome(); err != nil {
		return err
	}
	return r.stopReportAs("service", mcpRunFile(r.home, name, "pid"), mcpShown(name)+".pid",
		"Workers attached to it lose its tools now; the next `hand attempt start` that needs it starts it again")
}

func cmdMCPStatus(r *runner, args []string) error {
	if _, err := parse(flags("mcp status"), args, 0); err != nil {
		return err
	}
	if err := r.needHome(); err != nil {
		return err
	}
	locks, _ := filepath.Glob(filepath.Join(r.home, "mcp-run", "*.lock"))
	slices.Sort(locks)
	rows := make([][]string, 0, len(locks))
	for i, l := range locks {
		name := strings.TrimSuffix(filepath.Base(l), ".lock")
		held, err := lockHeld(l)
		if err != nil {
			return err
		}
		status, port := "stopped", ""
		if held {
			status = "running"
			if p := mcpReadPort(r.home, name); p > 0 {
				port = strconv.Itoa(p)
			}
		}
		rows = append(rows, []string{harness.MCPName(name, fmt.Sprintf("service #%d", i+1)), status, port})
	}
	var d toon.Doc
	d.Rows("services", []string{"service", "state", "port"}, rows)
	d.Help("`hand mcp stop NAME` stops one; a shared server stops itself after its idle time with no live worker using it")
	return r.print(&d)
}
