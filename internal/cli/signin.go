package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/fsx"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
)

const signInLabel = "hand-sign-in"

var (
	signInRest     = 500 * time.Millisecond
	signInStopWait = 40 * time.Second
)

type signIns struct {
	r       *runner
	session string
	remote  bool
	mu      sync.Mutex
	live    *signInTerminal
}

type signInTerminal struct {
	*luvus.Frames
	c     luvus.Client
	t     luvus.Terminal
	close func() error
}

func (s *signInTerminal) Type(ctx context.Context, text string) error {
	return s.c.Type(ctx, s.t, text)
}

func (s *signInTerminal) Paste(ctx context.Context, text string) error {
	return s.c.Paste(ctx, s.t, text)
}

func (s *signInTerminal) Key(ctx context.Context, key string) error { return s.c.Key(ctx, s.t, key) }

func (s *signInTerminal) Close() error { return s.close() }

func newSignIns(env Env, caller, home, id string) *signIns {
	getenv := env.Getenv
	env.Getenv = func(name string) string {
		if name == "HAND_LUVUS_SOCKET" {
			return ""
		}
		return getenv(name)
	}
	return &signIns{r: &runner{env: env, home: home, caller: caller}, session: fleet.Session(id) + "-sign-in"}
}

func (s *signIns) start(ctx context.Context, a harness.Account) (board.SignInTerminal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.end(); err != nil {
		return nil, err
	}
	bin, err := harness.Find(a.Harness, harness.EnvOf(s.r.env.Getenv))
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(a.Folder, 0o700); err != nil {
		return nil, err
	}
	files, err := os.ReadDir(a.Folder)
	if err != nil {
		return nil, err
	}
	argv := append([]string{exe, "account", "_exec", "--account-harness", a.Harness, "--account-folder", a.Folder, "--", bin}, signInArgs(a.Harness, len(files) == 0, s.remote)...)
	dir := filepath.Join(s.r.home, "luvus", "sign-in")
	if err := fsx.MkdirBelow(s.r.home, dir, 0o700); err != nil {
		return nil, err
	}
	c := s.r.client(s.session)
	watch, leave := context.WithCancel(context.Background())
	t := &signInTerminal{c: c}
	t.close = sync.OnceValue(func() error {
		leave()
		return s.stop(c, t.t)
	})
	if err := s.open(ctx, watch, t, dir, argv); err != nil {
		return nil, errors.Join(runtimeErr(err), t.close())
	}
	s.live = t
	return t, nil
}

func (s *signIns) open(ctx, watch context.Context, t *signInTerminal, dir string, argv []string) error {
	caps, err := luvus.Ensure(ctx, t.c, func() error {
		bin, err := s.r.luvusBin()
		if err != nil {
			return err
		}
		return luvus.StartServer(ctx, bin, s.session, dir, fleetEnv(s.r.env.Environ()))
	})
	if err != nil {
		return err
	}
	for _, method := range luvus.Typed {
		if !slices.Contains(caps.Methods, method) {
			return fmt.Errorf("%w: server lacks method %s", luvus.ErrIncompatible, method)
		}
	}
	if t.t, err = t.c.Create(ctx, dir, signInLabel, argv); err != nil {
		return err
	}
	t.Frames, err = t.c.Observe(watch, t.t)
	return err
}

func (s *signIns) stop(c luvus.Client, t luvus.Terminal) error {
	ctx, cancel := context.WithTimeout(context.Background(), signInStopWait)
	defer cancel()
	dir := luvus.SessionDir(s.r.env.Getenv, s.session)
	if runtime.GOOS == "windows" {
		bin, err := s.r.luvusBin()
		if err != nil {
			return err
		}
		if _, dir, err = luvus.Address(ctx, bin, s.session, s.r.env.Environ()); errors.Is(err, luvus.ErrNoSession) {
			return nil
		} else if err != nil {
			return err
		}
	}
	var stopped error
	if t.Root.PID == 0 && c.Running(ctx) {
		terms, err := c.Inventory(ctx)
		if err != nil {
			stopped = runtimeErr(err)
		}
		for _, left := range terms {
			if left.Label == signInLabel {
				t = left
			}
		}
	}
	if t.Root.PID != 0 {
		stopped = stopGroup(t.Root.PID, t.Root.StartMarker)
	}
	server := c.StopServer(context.Background(), dir, stopRoot)
	if stopped != nil && t.Root.PID != 0 {
		stopped = secondLook(stopped, func() error { return stopGroup(t.Root.PID, t.Root.StartMarker) })
	}
	return errors.Join(stopped, server)
}

func (s *signIns) end() error {
	if s.live != nil {
		err := s.live.Close()
		s.live = nil
		return err
	}
	return s.stop(s.r.client(s.session), luvus.Terminal{})
}

func (s *signIns) sweep() {
	s.mu.Lock()
	go func() {
		defer s.mu.Unlock()
		_ = s.end()
	}()
}

func (s *signIns) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.end()
}

func signInArgs(harnessName string, fresh, remote bool) []string {
	switch {
	case harnessName == "codex" && remote:
		return []string{"login", "--device-auth"}
	case harnessName == "codex":
		return []string{"login"}
	case fresh:
		return nil
	}
	return []string{"auth", "login"}
}

func cmdAccountExec(r *runner, args []string) error {
	fs := flags("account _exec")
	accountHarness := fs.String("account-harness", "", "")
	accountFolder := fs.String("account-folder", "", "")
	if err := fs.Parse(args); err != nil {
		return usageError{fmt.Sprintf("account _exec: %v", err)}
	}
	argv := fs.Args()
	if harness.AccountVar(*accountHarness) == "" || *accountFolder == "" || len(argv) == 0 {
		return usageError{"account _exec: give --account-harness, --account-folder and a command"}
	}
	ctx, cancel := context.WithTimeout(r.ctx(), board.SignInMost+time.Minute)
	defer cancel()
	interrupts, ends := make(chan os.Signal, 1), make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	signal.Notify(ends, syscall.SIGHUP, syscall.SIGTERM)
	defer signal.Stop(ends)
	go func() {
		select {
		case <-ends:
			time.AfterFunc(stopGrace, cancel)
		case <-ctx.Done():
		}
	}()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = harness.AccountEnviron(r.environ(), *accountHarness, *accountFolder)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	time.Sleep(signInRest)
	if code, ok := processExitCode(err); ok {
		return exitStatus{code}
	}
	return err
}
