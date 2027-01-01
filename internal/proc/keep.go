package proc

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	keepArg     = "__keep"
	KeptStopped = 124
	keptNoStart = 126
	noStart     = "hand could not start it: "
)

var (
	Linger = time.Minute
	Grace  = 30 * time.Second
)

func init() {
	if len(os.Args) > 4 && os.Args[1] == keepArg {
		syscall.Exit(keep(os.Args[2], os.Args[3], os.Args[4:]))
	}
}

type Left struct {
	error
	Gone <-chan struct{}
}

func (l Left) Unwrap() error { return l.error }

func Patient(ctx context.Context, cmd *exec.Cmd) error {
	if cmd.Err != nil {
		return cmd.Err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := exec.LookPath(cmd.Path); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	hold := Linger
	if at, ok := ctx.Deadline(); ok {
		hold += time.Until(at)
	}
	keeper := exec.Command(self, append([]string{keepArg, hold.String(), Grace.String(), cmd.Path}, cmd.Args[1:]...)...)
	keeper.Env, keeper.Dir, keeper.Stdin, keeper.WaitDelay = cmd.Env, cmd.Dir, cmd.Stdin, cmd.WaitDelay
	out, errOut := &cut{to: cmd.Stdout}, &cut{to: cmp.Or[io.Writer](cmd.Stderr, io.Discard)}
	if cmd.Stdout != nil {
		keeper.Stdout = out
	}
	keeper.Stderr = errOut
	apart(keeper)
	if err := keeper.Start(); err != nil {
		return err
	}
	done, gone := make(chan error, 1), make(chan struct{})
	go func() {
		done <- keeper.Wait()
		close(gone)
	}()
	select {
	case err := <-done:
		why, ok := strings.CutPrefix(string(errOut.head), noStart)
		if ok && keeper.ProcessState.ExitCode() == keptNoStart {
			return errors.New(strings.TrimSpace(why))
		}
		return err
	case <-ctx.Done():
		out.shut()
		errOut.shut()
		return Left{ctx.Err(), gone}
	}
}

type cut struct {
	mu   sync.Mutex
	to   io.Writer
	gone bool
	head []byte
}

func (c *cut) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gone {
		return len(p), nil
	}
	c.head = append(c.head, p[:min(len(p), 4<<10-len(c.head))]...)
	return c.to.Write(p)
}

func (c *cut) shut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gone = true
}

type drain struct{ to io.Writer }

func (d drain) Write(p []byte) (int, error) {
	_, _ = d.to.Write(p)
	return len(p), nil
}

func keep(hold, grace string, argv []string) int {
	wait, err := time.ParseDuration(hold)
	if err != nil {
		return keptNoStart
	}
	rest, err := time.ParseDuration(grace)
	if err != nil {
		return keptNoStart
	}
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = os.Stdin, drain{os.Stdout}, drain{os.Stderr}, time.Second
	program, err := startTree(cmd)
	if err != nil {
		_, _ = os.Stderr.WriteString(noStart + err.Error() + "\n")
		return keptNoStart
	}
	done := make(chan struct{}, 1)
	go func() {
		_ = cmd.Wait()
		done <- struct{}{}
	}()
	select {
	case <-done:
		return cmd.ProcessState.ExitCode()
	case <-time.After(wait):
	}
	program.ask()
	for end := time.Now().Add(rest); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if len(done) > 0 && !program.left() {
			return KeptStopped
		}
	}
	program.kill()
	<-done
	return KeptStopped
}
