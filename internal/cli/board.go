package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/atqamz/hand/internal/androidrel"
	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/fsx"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/sidecar"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
	"github.com/atqamz/hand/internal/transcript"
)

func init() {
	commands["board"] = cmdBoard
}

var servePeer = func(p *board.Peer, ln net.Listener) error { return p.Serve(ln) }

const drainLimit = 8 * time.Second

func cmdBoard(r *runner, args []string) error {
	if len(args) > 0 && args[0] == "stop" {
		return cmdBoardStop(r, args[1:])
	}
	if len(args) > 0 && args[0] == "start" {
		return cmdBoardStart(r, args[1:])
	}
	args = helpWord(args)
	fs := flags("board")
	addr := fs.String("addr", "127.0.0.1:7777", "listen address; 0.0.0.0:7777 makes it reachable from a Companion on the LAN")
	peerAddr := fs.String("peer-addr", "", "a second loopback address for a local tunnel or sidecar; every request on it counts as remote; off by default")
	iroh := fs.Bool("iroh", false, "start hand-iroh so a Companion can reach the board over iroh; opens the peer listener on a free loopback port unless --peer-addr names one; off by default")
	every := fs.Duration("update-every", 0, "run `hand update` this often, which also switches a quiet fleet's Luvus server; 0 is off, the least is "+updateMin.String())
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if *every != 0 && *every < updateMin {
		return usageError{"board: --update-every must be 0 or at least " + updateMin.String()}
	}
	if err := r.accountsRefusal(); err != nil {
		return err
	}
	root, err := fleet.Root(r.env.Getenv)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("%w: %v", state.ErrInvalid, err)
	}
	signalled, stop := signal.NotifyContext(r.ctx(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	asked, release := untilStopAsked(signalled)
	defer release()
	ctx, end := context.WithCancel(asked)
	defer end()
	loopback := false
	local := ln.Addr().String()
	if host, port, err := net.SplitHostPort(local); err == nil {
		ip := net.ParseIP(host)
		loopback = ip != nil && ip.IsLoopback()
		if ip != nil && ip.IsUnspecified() {
			local = net.JoinHostPort("127.0.0.1", port)
		}
	}
	if *iroh && !loopback {
		_ = ln.Close()
		return usageError{"board: --iroh needs --addr on a loopback address"}
	}
	if *iroh && *peerAddr == "" {
		*peerAddr = "127.0.0.1:0"
	}
	pln, secret, err := listenPeer(root, *peerAddr, loopback)
	if err != nil {
		_ = ln.Close()
		return err
	}
	var side *sidecar.Sidecar
	var irohStatus func() sidecar.Status
	if pln != nil {
		defer pln.Close()
		if *iroh {
			side = r.newSidecar(root, pln.Addr().String())
			irohStatus = side.Status
		}
	}
	transcripts := &transcript.Reader{Paths: r.transcriptPaths()}
	var peer *board.Peer
	host := board.NewHost(board.HostOptions{
		Loopback: loopback,
		Resolve:  func(id string) (string, error) { return boardHome(root, id) },
		Open: func(id, home string) (http.Handler, io.Closer, error) {
			return r.openBoard(ctx, id, home, local, loopback, transcripts, irohStatus, func(endpoint string) {
				if peer != nil {
					peer.CloseEndpoint(endpoint)
				}
			})
		},
		List:    func() ([]board.FleetLink, error) { return boardFleets(root) },
		Valid:   func(id, token string) bool { return boardTokenIs(root, id, token) },
		Version: Version,
		Name:    hostName(),
		Iroh:    irohStatus,
		Android: (&androidrel.Latest{URL: androidrel.API, Client: &http.Client{}, Now: r.env.Now}).Version,
	})
	defer host.Close()
	srv := &http.Server{Handler: host, ReadHeaderTimeout: 10 * time.Second}
	board.CloseUnusedOnShutdown(srv)
	peer = board.NewPeer(host, secret)
	generation, forgetGeneration, err := recordGeneration(r.env, root)
	if err != nil {
		_ = ln.Close()
		return err
	}
	r.generation = generation
	defer forgetGeneration()
	forget, err := recordAddr(root, local)
	if err != nil {
		_ = ln.Close()
		return err
	}
	forget = sync.OnceFunc(forget)
	defer forget()
	defer r.writePID(filepath.Join(root, "board.pid"))()
	if *every > 0 && Channel == "source" {
		fmt.Fprintln(r.env.Stderr, "board: --update-every is off: this hand was built from source and has no update channel")
		*every = 0
	}
	if err := recordEvery(root, *every); err != nil {
		return err
	}
	if err := recordIroh(root, *iroh); err != nil {
		return err
	}
	var d toon.Doc
	d.Field("board", "http://"+local+"/")
	if pln != nil {
		d.Field("peer", pln.Addr().String())
	}
	if side != nil {
		d.Field("iroh", sidecar.Starting)
	}
	control := "Chat with the supervisor and control it from the Hand window; reach it from a Companion with the Hand app, or through ssh -L"
	if !loopback {
		d.Field("warning", "plain HTTP on a network address: anyone who can see this traffic can take a fleet's token; prefer a loopback board behind ssh -L")
		control = "Supervisor controls are off on a network address; answering decisions and acknowledging reports still work"
	}
	help := []string{"Open a fleet in the Hand window with `hand open` from inside the fleet; the token in `board.token` is the only thing guarding that fleet, so keep it private", control}
	if side != nil {
		help = append(help, "`hand doctor` shows the iroh row and, once it is ready, the endpoint ID a Companion dials")
	}
	d.Help(help...)
	if err := r.print(&d); err != nil {
		return err
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		forget()
		dctx, cancel := context.WithTimeout(context.Background(), drainLimit)
		defer cancel()
		var peers sync.WaitGroup
		peers.Go(func() { _ = peer.Shutdown(dctx) })
		_ = srv.Shutdown(dctx)
		peers.Wait()
	}()
	keep, ran, warmed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	sctx, stopSide := context.WithCancel(context.WithoutCancel(ctx))
	go func() {
		defer close(keep)
		r.keepWatchers(ctx, root, *every)
	}()
	go func() {
		defer close(warmed)
		r.warmFleets(ctx, root, transcripts)
	}()
	go func() {
		defer close(ran)
		if side != nil {
			side.Run(sctx)
		}
	}()
	var peerDone chan struct{}
	if pln != nil {
		peerDone = make(chan struct{})
		go func() {
			defer close(peerDone)
			if err := servePeer(peer, pln); !errors.Is(err, http.ErrServerClosed) {
				fmt.Fprintln(r.env.Stderr, "board: the peer listener stopped:", err)
				stopSide()
			}
		}()
	}
	err = srv.Serve(ln)
	end()
	<-drained
	stopSide()
	<-keep
	<-warmed
	<-ran
	if peerDone != nil {
		_ = pln.Close()
		<-peerDone
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func listenPeer(root, addr string, loopback bool) (net.Listener, string, error) {
	if addr == "" {
		return nil, "", nil
	}
	if !loopback {
		return nil, "", usageError{"board: --peer-addr needs --addr on a loopback address"}
	}
	a, err := net.ResolveTCPAddr("tcp", addr)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", state.ErrInvalid, err)
	}
	if !a.IP.IsLoopback() {
		return nil, "", usageError{"board: --peer-addr must be a loopback address"}
	}
	ln, err := net.ListenTCP("tcp", a)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", state.ErrInvalid, err)
	}
	secret, err := fileSecret(filepath.Join(root, "board.peer"), "peer secret")
	if err != nil {
		_ = ln.Close()
		return nil, "", err
	}
	return ln, secret, nil
}

func boardHome(root, id string) (string, error) {
	home, err := fleet.Home(root, id)
	if errors.Is(err, state.ErrInvalid) {
		return "", fmt.Errorf("%w: %v", state.ErrNotFound, err)
	}
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(filepath.Join(home, "hand.db")); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: fleet %s has no hand.db at its registered home", state.ErrNotFound, id)
	}
	return home, nil
}

func (r *runner) warmFleets(ctx context.Context, root string, transcripts *transcript.Reader) {
	fleets, err := boardFleets(root)
	if err != nil {
		return
	}
	for _, f := range fleets {
		if ctx.Err() != nil {
			return
		}
		r.warmFleet(ctx, root, f.ID, transcripts)
	}
}

func (r *runner) warmFleet(ctx context.Context, root, id string, transcripts *transcript.Reader) {
	home, err := boardHome(root, id)
	if err != nil {
		return
	}
	if err := r.pinRefusal(home); err != nil {
		return
	}
	st, err := state.Open(filepath.Join(home, "hand.db"), r.env.Now)
	if err != nil {
		return
	}
	defer st.Close()
	if want, err := watcherWanted(ctx, st, home); err != nil || !want {
		return
	}
	board.Warm(ctx, st, board.Options{Transcript: transcripts, Home: home, Harness: harness.EnvOf(r.env.Getenv)})
}

func (r *runner) openBoard(ctx context.Context, id, home, local string, loopback bool, transcripts *transcript.Reader, iroh func() sidecar.Status, closePeer func(string)) (http.Handler, io.Closer, error) {
	if err := r.pinRefusal(home); err != nil {
		return nil, nil, err
	}
	st, err := state.Open(filepath.Join(home, "hand.db"), r.env.Now)
	if err != nil {
		return nil, nil, err
	}
	f, err := st.Fleet(r.ctx())
	if err == nil && f.ID != id {
		err = fmt.Errorf("%w: %s holds fleet %s, not %s", state.ErrNotFound, home, f.ID, id)
	}
	if err == nil {
		r.writePin(home)
	}
	henv := harness.EnvOf(r.env.Getenv)
	henv.Dir = home
	henv.Cache = fleet.ModelsCache(home)
	henv.Finds = harness.NewFindCache(5*time.Second, r.env.Now)
	root, rootErr := r.rootDir()
	if rootErr != nil {
		_ = st.Close()
		return nil, nil, rootErr
	}
	signIns := newSignIns(r.env, r.caller, home, id)
	fb := &fleetBoard{home: home, st: st, opts: board.Options{
		Controls:   loopback,
		Control:    control(r.env, home, r.generation),
		Dirty:      worktreeDirty(st),
		Harness:    henv,
		Models:     harness.Options{Environ: r.env.Environ(), Dir: home, Now: r.env.Now},
		Luvus:      r.client(fleet.Session(id)),
		Transcript: transcripts,
		Home:       home,
		Root:       root,
		Base:       "/" + id,
		Iroh:       iroh,
		HostName:   hostName(),
		Version:    buildID(),
		Now:        r.env.Now,
		ClosePeer:  closePeer,
		Lifetime:   ctx,
		Skills:     skillsRead(r.env, home, r.generation, st),
		SkillsRun:  skillsAct(r.env, home, r.generation),
		Logins:     r.logins,
		SignOut:    r.signOut,
		SignIn:     signIns.start,
	}}
	if err == nil {
		_, err = fb.current()
	}
	if err != nil {
		_ = st.Close()
		return nil, nil, err
	}
	signIns.sweep()
	return fb, closers{signIns, st}, nil
}

type closers []io.Closer

func (c closers) Close() error {
	var errs []error
	for _, one := range c {
		errs = append(errs, one.Close())
	}
	return errors.Join(errs...)
}

type fleetBoard struct {
	home  string
	st    *state.Store
	opts  board.Options
	mu    sync.Mutex
	token os.FileInfo
	h     http.Handler
}

func (f *fleetBoard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h, err := f.current()
	if err != nil {
		http.Error(w, board.Scrub(err.Error()), http.StatusInternalServerError)
		return
	}
	h.ServeHTTP(w, r)
}

func (f *fleetBoard) CompanionSession(r *http.Request) bool {
	h, err := f.current()
	p, ok := h.(board.Prover)
	return err == nil && ok && p.CompanionSession(r)
}

func (f *fleetBoard) CompanionGone(r *http.Request) bool {
	h, err := f.current()
	p, ok := h.(board.Prover)
	return err == nil && ok && p.CompanionGone(r)
}

func (f *fleetBoard) RunnerSession(r *http.Request) bool {
	h, err := f.current()
	p, ok := h.(board.RunnerProver)
	return err == nil && ok && p.RunnerSession(r)
}

func (f *fleetBoard) RunnerGone(r *http.Request) bool {
	h, err := f.current()
	p, ok := h.(board.RunnerProver)
	return err == nil && ok && p.RunnerGone(r)
}

func (f *fleetBoard) FleetSummary(ctx context.Context) (board.APIFleetSummary, error) {
	h, err := f.current()
	if err != nil {
		return board.APIFleetSummary{}, err
	}
	s, ok := h.(board.Summarizer)
	if !ok {
		return board.APIFleetSummary{}, state.ErrNotFound
	}
	return s.FleetSummary(ctx)
}

func (f *fleetBoard) APIRead(r *http.Request) bool {
	h, err := f.current()
	rd, ok := h.(board.Reader)
	return err == nil && ok && rd.APIRead(r)
}

func (f *fleetBoard) PairCompanion(ctx context.Context, rd *board.Redeemed) (board.Paired, error) {
	h, err := f.current()
	if err != nil {
		return board.Paired{}, err
	}
	p, ok := h.(board.Pairer)
	if !ok {
		return board.Paired{}, state.ErrNotFound
	}
	return p.PairCompanion(ctx, rd)
}

func (f *fleetBoard) PhoneRecords(ctx context.Context) ([]board.PhoneRecord, error) {
	h, err := f.current()
	if err != nil {
		return nil, err
	}
	l, ok := h.(board.Lister)
	if !ok {
		return nil, state.ErrNotFound
	}
	return l.PhoneRecords(ctx)
}

func (f *fleetBoard) RevokePhone(ctx context.Context, rv *board.Revocation) (int, error) {
	h, err := f.current()
	if err != nil {
		return 0, err
	}
	r, ok := h.(board.Revoker)
	if !ok {
		return 0, state.ErrNotFound
	}
	return r.RevokePhone(ctx, rv)
}

func (f *fleetBoard) current() (http.Handler, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := filepath.Join(f.home, "board.token")
	if info, err := os.Stat(path); err == nil && f.h != nil && os.SameFile(info, f.token) && info.ModTime().Equal(f.token.ModTime()) {
		return f.h, nil
	}
	for {
		before, _ := os.Stat(path)
		token, err := boardToken(f.home)
		if err != nil {
			return nil, err
		}
		after, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if before != nil && os.SameFile(before, after) && before.ModTime().Equal(after.ModTime()) {
			f.h, f.token = board.New(f.st, token, f.opts), after
			return f.h, nil
		}
	}
}

func boardFleets(root string) ([]board.FleetLink, error) {
	entries, err := fleet.List(root)
	if err != nil {
		return nil, err
	}
	var out []board.FleetLink
	for _, e := range entries {
		if e.State == "ok" {
			out = append(out, board.FleetLink{ID: e.ID, Name: e.Name})
		}
	}
	return out, nil
}

func boardTokenIs(root, id, token string) bool {
	home, err := boardHome(root, id)
	if err != nil {
		return false
	}
	want, err := readBoardToken(filepath.Join(home, "board.token"))
	return err == nil && subtle.ConstantTimeCompare([]byte(want), []byte(token)) == 1
}

func recordAddr(root, addr string) (func(), error) {
	path := filepath.Join(root, "board.addr")
	unlock, err := lockPath(path + ".lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := writeFile(path, addr+"\n"); err != nil {
		return nil, err
	}
	return func() {
		unlock, err := lockPath(path + ".lock")
		if err != nil {
			return
		}
		defer unlock()
		if b, err := os.ReadFile(path); err == nil && string(b) == addr+"\n" {
			_ = os.Remove(path)
		}
	}, nil
}

func lockPath(path string) (func(), error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := flock.Lock(lock, true); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return func() { _ = flock.Release(lock) }, nil
}

func writeFile(path, body string) error {
	return fsx.WriteFile(path, 0o600, func(w io.Writer) error { _, err := io.WriteString(w, body); return err })
}

func (r *runner) transcriptPaths() transcript.Paths {
	getenv := r.env.Getenv
	claude := getenv("CLAUDE_CONFIG_DIR")
	if claude == "" {
		claude = filepath.Join(getenv("HOME"), ".claude")
	}
	data := getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(getenv("HOME"), ".local", "share")
	}
	opencode, _ := harness.Find("opencode", harness.EnvOf(getenv))
	accounts := func(name string) []string {
		var folders []string
		list, _ := harness.LoadAccounts(getenv)
		for _, a := range list {
			if a.Harness == name {
				folders = append(folders, a.Folder)
			}
		}
		return folders
	}
	return transcript.Paths{Accounts: accounts, Claude: claude, Codex: harness.CodexHome(getenv), Opencode: opencode, OpencodeData: filepath.Join(data, "opencode"), Agy: harness.AgyConversations(getenv), Copilot: harness.CopilotHome(getenv), Omp: harness.OmpAgent(getenv, r.home), CommandCode: harness.CommandCodeHome(getenv)}
}

func boardToken(home string) (string, error) {
	return fileSecret(filepath.Join(home, "board.token"), "board token")
}

func fileSecret(path, what string) (string, error) {
	unlock, err := lockPath(path + ".lock")
	if err != nil {
		return "", err
	}
	defer unlock()
	if token, err := readSecret(path, what); !errors.Is(err, fs.ErrNotExist) {
		return token, err
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	if err := writeFile(path, token+"\n"); err != nil {
		return "", err
	}
	return token, nil
}

func readBoardToken(path string) (string, error) { return readSecret(path, "board token") }

var chmod = os.Chmod

func readSecret(path, what string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %s is not a regular file; delete it to make a new %s", state.ErrInvalid, path, what)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if err := chmod(path, 0o600); err != nil {
		if enforced, perr := modesEnforced(filepath.Dir(path)); perr != nil || enforced {
			return "", err
		}
	}
	token := string(bytes.TrimSpace(b))
	if _, err := hex.DecodeString(token); err != nil || len(token) != 48 {
		return "", fmt.Errorf("%w: %s is not a %s; delete it to make a new one", state.ErrInvalid, path, what)
	}
	return token, nil
}
