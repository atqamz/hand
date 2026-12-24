package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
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
	"github.com/atqamz/hand/internal/fsx"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/retention"
	"github.com/atqamz/hand/internal/secret"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

var (
	mcpBackoff   = time.Second
	mcpIdleTick  = 30 * time.Second
	mcpReadyWait = 30 * time.Second
	mcpAfter     = time.After
	errMCPIdle   = errors.New("idle")
	mcpPortHeld  = func() {}
)

func init() {
	mcpCommands["_serve"] = cmdMCPServe
	mcpCommands["stop"] = cmdMCPStop
	mcpCommands["status"] = cmdMCPStatus
}

func mcpRunFile(home, name, ext string) string { return harness.MCPRunFile(home, name, ext) }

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
	mcpPortHeld()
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

func mcpReadPort(home, name string) int { return harness.MCPReadPort(home, name) }

func mcpStopMark(lockPath string) string {
	b, _ := os.ReadFile(lockPath)
	return cmp.Or(string(b), "0")
}

func mcpStopped(shown string) error {
	return fmt.Errorf("%w: shared server %s was stopped while this start waited; run the start again", state.ErrConflict, shown)
}

func mcpTaken(home string, svc harness.MCPService) error {
	if svc.Port == 0 {
		return nil
	}
	_, err := mcpPickPort(home, svc)
	return err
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

func mcpNextBackoff(last, ran time.Duration) time.Duration {
	if last == 0 || ran >= 30*mcpBackoff {
		return mcpBackoff
	}
	return min(2*last, 30*mcpBackoff)
}

func cmdMCPServe(r *runner, args []string) error {
	fs := flags("mcp _serve")
	file := fs.String("file", "", "the set file that declares the service")
	after := fs.String("after", "", "the stop mark the caller saw")
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	name := pos[0]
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
	var srv *harness.MCPSecretServer
	if j := slices.IndexFunc(f.Secrets, func(s harness.MCPSecretServer) bool { return s.Name == name }); j >= 0 {
		srv = &f.Secrets[j]
	}
	if err := fsx.MkdirBelow(r.home, filepath.Join(r.home, "mcp-run", "gen"), 0o700); err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	var idleUse *os.File
	defer func() {
		if idleUse != nil {
			_ = flock.Release(idleUse)
		}
	}()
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
	held, _ := io.ReadAll(lock)
	if *after != "" && *after != cmp.Or(string(held), "0") {
		return fmt.Errorf("%w: shared server %s was stopped while this start waited", state.ErrConflict, mcpShown(name))
	}
	sig, stop := signal.NotifyContext(r.ctx(), os.Interrupt, syscall.SIGTERM)
	defer stop()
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
	if err := writeFile(mcpRunFile(r.home, name, "path"), svc.Path+"\n"); err != nil {
		return err
	}
	if err := writeFile(mcpRunFile(r.home, name, "port"), strconv.Itoa(port)+"\n"); err != nil {
		return err
	}
	hash := svc.Hash()
	var v *fleetVault
	if srv != nil {
		hash = ""
		if v, err = r.vaultOn(r.ctx(), st); err != nil {
			return err
		}
	}
	if err := writeFile(mcpRunFile(r.home, name, "hash"), hash+"\n"); err != nil {
		return err
	}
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
		counted := make(chan struct{})
		go func() {
			defer close(counted)
			idleUse = r.mcpIdle(ctx, cancel, st, svc)
		}()
		defer func() {
			cancel(nil)
			<-counted
		}()
	}
	if srv != nil {
		go r.mcpWatchSecrets(ctx, cancel, st, srv.Secrets)
	}
	backoff, alerted := time.Duration(0), harness.MCPFlapping(harness.MCPRestarts(r.home, name, r.env.Now()), r.env.Now())
	for ctx.Err() == nil {
		if svc.Port == 0 && !mcpFree(port) {
			if n, uerr := harness.MCPUsers(ctx, st, port); uerr == nil && n == 0 {
				if port, err = mcpProbePort(); err != nil {
					return err
				}
				if err := writeFile(mcpRunFile(r.home, name, "port"), strconv.Itoa(port)+"\n"); err != nil {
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
		var masker *secret.Masker
		if srv != nil {
			u, env, values, err := r.mcpStart(context.WithoutCancel(ctx), v, *srv, state.SecretUse{Who: "shared"})
			if err == nil {
				hash, err = mcpSecretHash(context.WithoutCancel(ctx), st, svc, u)
			}
			if err == nil {
				err = writeFile(mcpRunFile(r.home, name, "hash"), hash+"\n")
			}
			if err != nil {
				logf("%v", err)
				note("service_stopped", shown+" secret")
				return err
			}
			masker = secret.NewStreamMasker(logFile, values)
			cmd.Path, cmd.Err = findProgram(exe, u.Folder, u.SearchPath), nil
			cmd.Env, cmd.Dir, cmd.WaitDelay = env, u.Folder, secretWaitDelay
			cmd.Stdout, cmd.Stderr = masker, masker
		}
		began := time.Now()
		runErr := runOnThread(cmd)
		if masker != nil {
			if err := masker.Flush(); err != nil {
				logf("cannot write the log: %v", err)
			}
		}
		if ctx.Err() != nil {
			break
		}
		backoff = mcpNextBackoff(backoff, time.Since(began))
		logf("the server exited (%v); restarting in %s", runErr, backoff)
		note("service_restarted", fmt.Sprintf("%s exited (%v); restart in %s", shown, runErr, backoff))
		now := r.env.Now()
		flapping := harness.MCPFlapping(harness.MCPNoteRestart(r.home, name, now), now)
		if !flapping {
			alerted = false
		}
		if flapping && !alerted {
			if n, uerr := harness.MCPUsers(ctx, st, port); uerr == nil && n > 0 {
				alerted = true
				text := fmt.Sprintf("Shared MCP server %s keeps failing: %d restarts in 10 minutes, %d worker(s) use it; read its log in mcp-run/", shown, harness.MCPFailRestarts, n)
				note("service_failed", text)
				if err := st.RecordAlert(context.Background(), "mcp.down", "mcp", text, ""); err != nil {
					logf("cannot record the alert: %v", err)
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-mcpAfter(backoff):
		}
	}
	why := "signal"
	switch {
	case errors.Is(context.Cause(ctx), errMCPIdle):
		why = "idle"
	case errors.Is(context.Cause(ctx), errMCPSecret):
		why = "secret"
	}
	if why == "signal" {
		if _, err := lock.WriteAt([]byte(strconv.FormatInt(time.Now().UnixNano(), 10)), 0); err != nil {
			logf("cannot mark the stop: %v", err)
		}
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

func (r *runner) mcpUse(name string) (*os.File, error) {
	return os.OpenFile(mcpRunFile(r.home, name, "use"), os.O_CREATE|os.O_RDWR, 0o600)
}

func (r *runner) mcpIdle(ctx context.Context, cancel context.CancelCauseFunc, st *state.Store, svc harness.MCPService) *os.File {
	zero := time.Now()
	tick := time.NewTicker(mcpIdleTick)
	defer tick.Stop()
	expired := func() bool {
		if n, err := harness.MCPUsers(ctx, st, mcpReadPort(r.home, svc.Name)); err != nil || n > 0 {
			zero = time.Now()
		}
		last := zero
		if info, err := os.Stat(mcpRunFile(r.home, svc.Name, "seen")); err == nil && info.ModTime().After(last) {
			last = info.ModTime()
		}
		return time.Since(last) >= svc.Idle
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		if !expired() {
			continue
		}
		use, err := r.mcpUse(svc.Name)
		if err != nil {
			continue
		}
		if ok, err := flock.Lock(use, false); !ok || err != nil {
			zero = time.Now()
		} else if expired() {
			cancel(errMCPIdle)
			return use
		}
		_ = flock.Release(use)
	}
}

func mcpUnusedGenerated(ctx context.Context, st *state.Store, home string) ([]retention.File, error) {
	entries, err := os.ReadDir(filepath.Join(home, "mcp-run", "gen"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	attempts, err := st.AllAttempts(ctx)
	if err != nil {
		return nil, err
	}
	named := map[string]bool{}
	for _, a := range attempts {
		if path := harness.ArgvMCP(a.Argv).File; path != "" && filepath.Base(filepath.Dir(path)) == "gen" {
			named[filepath.Base(path)] = true
		}
	}
	var out []retention.File
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || named[e.Name()] {
			continue
		}
		out = append(out, retention.File{Path: "mcp-run/gen/" + e.Name(), Size: info.Size(), Mod: info.ModTime()})
	}
	return out, nil
}

func (r *runner) mcpGenerate(ctx context.Context, st *state.Store, set string, task int64) (string, func(), error) {
	var used []*os.File
	done := func() {
		for _, use := range used {
			_ = flock.Release(use)
		}
	}
	f, err := harness.ReadMCPFile(set)
	if err != nil {
		return "", done, err
	}
	if !f.Hand && len(f.Secrets) == 0 {
		return set, done, nil
	}
	if runtime.GOOS == "windows" && len(f.Services) > 0 {
		return "", done, fmt.Errorf("%w: hand.shared is not supported on Windows", state.ErrInvalid)
	}
	if err := fsx.MkdirBelow(r.home, filepath.Join(r.home, "mcp-run", "gen"), 0o700); err != nil {
		return "", done, err
	}
	hashes, err := r.mcpConsent(ctx, st, f.Secrets, task)
	if err != nil {
		return "", done, err
	}
	urls := make(map[string]string, len(f.Services))
	for _, svc := range f.Services {
		use, err := r.mcpUse(svc.Name)
		if err != nil {
			return "", done, err
		}
		used = append(used, use)
		if err := flock.Share(use); err != nil {
			return "", done, err
		}
		port, err := r.ensureService(ctx, st, set, svc, cmp.Or(hashes[svc.Name], svc.Hash()))
		if err != nil {
			return "", done, err
		}
		urls[svc.Name] = r.mcpURL(svc, port)
	}
	for _, svc := range f.Services {
		held, err := lockHeld(mcpRunFile(r.home, svc.Name, "lock"))
		if err != nil {
			return "", done, err
		}
		if !held || r.mcpURL(svc, mcpReadPort(r.home, svc.Name)) != urls[svc.Name] {
			return "", done, mcpStopped(mcpShown(svc.Name))
		}
	}
	commands := map[string][]string{}
	for _, srv := range f.Secrets {
		if srv.Shared != nil {
			continue
		}
		exe, err := os.Executable()
		if err != nil {
			return "", done, err
		}
		commands[srv.Name] = []string{exe, "--home", r.home, "mcp", "_run", "--root", r.root, "--file", set, srv.Name}
	}
	content, err := harness.MCPGenerate(f, urls, commands)
	if err != nil {
		return "", done, err
	}
	rel := harness.MCPGeneratedFile(content)
	dir := filepath.Join(r.home, filepath.Dir(rel))
	if err := fsx.MkdirBelow(r.home, dir, 0o700); err != nil {
		return "", done, err
	}
	if err := writeFile(filepath.Join(r.home, rel), string(content)); err != nil {
		return "", done, err
	}
	path, err := harness.MCPPath(r.home, rel)
	return path, done, err
}

func (r *runner) mcpURL(svc harness.MCPService, port int) string {
	if b, err := os.ReadFile(mcpRunFile(r.home, svc.Name, "path")); err == nil && harness.MCPServedPath(strings.TrimSpace(string(b))) {
		svc.Path = strings.TrimSpace(string(b))
	}
	return svc.URL(port)
}

func (r *runner) ensureService(ctx context.Context, st *state.Store, set string, svc harness.MCPService, want string) (int, error) {
	for try := 0; ; try++ {
		port, gone, err := r.ensureOnce(ctx, st, set, svc, want)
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

func (r *runner) ensureOnce(ctx context.Context, st *state.Store, set string, svc harness.MCPService, want string) (int, bool, error) {
	shown := mcpShown(svc.Name)
	if err := fsx.MkdirBelow(r.home, filepath.Join(r.home, "mcp-run", "gen"), 0o700); err != nil {
		return 0, false, err
	}
	lockPath := mcpRunFile(r.home, svc.Name, "lock")
	held, err := lockHeld(lockPath)
	if err != nil {
		return 0, false, err
	}
	if held {
		if b, _ := os.ReadFile(mcpRunFile(r.home, svc.Name, "hash")); strings.TrimSpace(string(b)) != "" && strings.TrimSpace(string(b)) != want {
			n, err := harness.MCPUsers(ctx, st, mcpReadPort(r.home, svc.Name))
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
	started := false
	mark := mcpStopMark(lockPath)
	if held, err = lockHeld(lockPath); err != nil {
		return 0, false, err
	} else if !held {
		running := func() (bool, error) { return lockHeld(lockPath) }
		started = true
		if _, err := r.startService(ctx, spawnSpec{
			unit:     fleet.MCPUnit(r.fleet.ID, svc.Name),
			log:      log,
			private:  true,
			args:     []string{"mcp", "_serve", "--file", set, "--after", mark, svc.Name},
			optional: []string{"-p", "OOMPolicy=continue"},
			env:      []string{"HAND_HOME=" + r.home},
			running:  running,
			await: func(ctx context.Context, look string) error {
				return awaitLock(ctx, running, "the shared server "+shown+" did not take its lock", look)
			},
		}); err != nil {
			if taken := mcpTaken(r.home, svc); taken != nil {
				err = taken
			} else if mcpStopMark(lockPath) != mark {
				err = mcpStopped(shown)
			}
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
	port, gone, err := r.awaitMCP(ctx, svc, lockPath, grace)
	stopped := gone && mcpStopMark(lockPath) != mark
	if stopped {
		err = mcpStopped(shown)
	}
	if err == nil && mcpBeyondLoopback(port) {
		started = true
		err = fmt.Errorf("%w: shared server %s listens beyond loopback; pass {host} to its host flag in hand.shared args", state.ErrInvalid, shown)
	}
	if err != nil {
		if started {
			up, uerr := lockHeld(lockPath)
			_, _, _ = stopPIDFile("service", mcpRunFile(r.home, svc.Name, "pid"))
			if uerr == nil && !up {
				if taken := mcpTaken(r.home, svc); taken != nil {
					err = taken
				}
			}
		}
		return 0, gone && !started && !stopped, err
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

func (r *runner) awaitMCP(ctx context.Context, svc harness.MCPService, lockPath string, grace time.Duration) (int, bool, error) {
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
			return 0, true, fmt.Errorf("%w: shared server %s exited before it answered; %s", state.ErrConflict, shown, mcpLogHint(svc.Name))
		}
		if time.Now().After(deadline) {
			return 0, false, fmt.Errorf("%w: shared server %s did not answer within %s; %s", state.ErrConflict, shown, mcpReadyWait, mcpLogHint(svc.Name))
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
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	name := pos[0]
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
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	services, err := harness.ReadMCPServices(r.ctx(), st, r.home, r.env.Now())
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(services))
	for _, s := range services {
		port, since := "", ""
		if s.Port > 0 {
			port = strconv.Itoa(s.Port)
		}
		if !s.Since.IsZero() {
			since = s.Since.UTC().Format(time.RFC3339)
		}
		rows = append(rows, []string{s.Shown, s.State, port, since, strconv.Itoa(s.Restarts), strconv.Itoa(s.Attempts)})
	}
	var d toon.Doc
	d.Rows("services", []string{"service", "state", "port", "since", "restarts", "attempts"}, rows)
	d.Help("`hand mcp stop NAME` stops one; a shared server stops itself after its idle time with no live worker using it; `restarts` counts the last hour, `attempts` the live workers using it")
	return r.print(&d)
}
