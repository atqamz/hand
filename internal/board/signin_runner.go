package board

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
)

const (
	signInAgain = time.Second
	signInPause = 100 * time.Millisecond
)

type MachineSignIns struct {
	Getenv func(string) string
	Logins func(context.Context, []harness.Account) []LoginState
	Start  func(context.Context, harness.Account) (SignInTerminal, error)
	Post   func(ctx context.Context, path string, body []byte) ([]byte, error)
	Log    func(string)

	notices chan string
	clock   func() runner.Moment
}

func NewMachineSignIns() *MachineSignIns {
	return &MachineSignIns{notices: make(chan string, 1), clock: runner.Now}
}

func (m *MachineSignIns) Notice(id string) {
	select {
	case m.notices <- id:
	default:
	}
}

func (m *MachineSignIns) Run(ctx context.Context) {
	live := &signIn{cancel: func() {}, done: make(chan struct{})}
	close(live.done)
	var talking sync.WaitGroup
	defer talking.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-m.notices:
			var open machineSignInOpen
			asked := m.clock()
			if m.post(ctx, "open", machineSignInID{id}, &open) != nil {
				continue
			}
			live.cancel()
			<-live.done
			if m.clock().Longest(asked) > machineWait {
				_ = m.tell(ctx, machineSignInScreen{APISignIn: APISignIn{ID: id, Why: "the request came too late, so nothing was started; try again"}, Closed: true})
				continue
			}
			if s := m.open(ctx, id, open); s != nil {
				live = s
				talking.Go(func() { m.talk(ctx, s) })
			}
		}
	}
}

func (m *MachineSignIns) open(ctx context.Context, id string, in machineSignInOpen) *signIn {
	a, release, err := harness.HoldSignIn(m.Getenv, in.Harness, in.Account)
	if err != nil {
		_ = m.tell(ctx, machineSignInScreen{APISignIn: APISignIn{ID: id, Why: accountFault(err)}, Closed: true})
		return nil
	}
	t, err := m.Start(ctx, a)
	if err != nil {
		release()
		_ = m.tell(ctx, machineSignInScreen{APISignIn: APISignIn{ID: id, Why: accountFault(err)}, Closed: true})
		return nil
	}
	m.Log("the host opened the sign-in of " + state.AccountLabel(a.Harness, a.Name))
	return openSignIn(ctx, APISignIn{ID: id, Harness: a.Harness, Account: a.Name}, a, t, release, func(ctx context.Context, s *signIn) string {
		return watchSignIn(ctx, s, m.Logins, func() {})
	})
}

func (m *MachineSignIns) talk(ctx context.Context, s *signIn) {
	both, stop := context.WithCancel(ctx)
	defer stop()
	var talking sync.WaitGroup
	talking.Go(func() { m.show(both, s) })
	talking.Go(func() { m.listen(both, s) })
	talking.Go(func() { m.slept(both, s) })
	<-s.done
	stop()
	talking.Wait()
	last, _ := s.read()
	m.Log("the sign-in of " + state.AccountLabel(last.Harness, last.Account) + " ended")
	end := machineSignInScreen{APISignIn: last, Closed: true}
	if s.left != nil {
		end.Left = accountFault(s.left)
		m.Log("the sign-in could not be closed: " + end.Left)
	}
	_ = m.tell(ctx, end)
}

func (m *MachineSignIns) show(ctx context.Context, s *signIn) {
	sent := int64(0)
	for {
		now, changed := s.read()
		if now.Revision != sent {
			switch err := m.post(ctx, "screen", machineSignInScreen{APISignIn: now}, nil); {
			case over(err):
				s.cancel()
				return
			case err != nil:
				if !rest(ctx, signInAgain) {
					return
				}
				continue
			}
			if sent = now.Revision; !now.Running {
				s.cancel()
				return
			}
			if !rest(ctx, signInPause) {
				return
			}
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

func (m *MachineSignIns) listen(ctx context.Context, s *signIn) {
	told := machineSignInTook{ID: s.id}
	for {
		var step machineSignInStep
		asked := m.clock()
		switch err := m.post(ctx, "input", told, &step); {
		case over(err):
			s.cancel()
			return
		case err != nil:
			if !rest(ctx, signInAgain) {
				return
			}
			continue
		}
		s.present()
		if step.Stop {
			s.cancel()
			return
		}
		if step.Step > told.Took {
			late := m.clock().Longest(asked)-time.Duration(step.HeldMS)*time.Millisecond > signInGive
			told.Took, told.Refused = step.Step, late || !step.one() || s.give(ctx, step.apiSignInBody) != nil
		}
	}
}

func (m *MachineSignIns) slept(ctx context.Context, s *signIn) {
	for last := m.clock(); rest(ctx, time.Second); {
		now := m.clock()
		if now.Longest(last) > signInIdle {
			s.cancel()
			return
		}
		last = now
	}
}

func (m *MachineSignIns) tell(ctx context.Context, end machineSignInScreen) error {
	ctx, cancel := context.WithTimeout(ctx, signInEnds)
	defer cancel()
	for {
		err := m.post(ctx, "screen", end, nil)
		if err == nil || over(err) || !rest(ctx, signInAgain) {
			return err
		}
	}
}

func (m *MachineSignIns) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return errors.New("the sign-in could not be written")
	}
	raw, err := m.Post(ctx, "sign-in/"+path, body)
	if err != nil || out == nil {
		return err
	}
	if json.Unmarshal(raw, &struct{ Data any }{out}) != nil {
		return errors.New("the host's answer cannot be read")
	}
	return nil
}

func over(err error) bool {
	var removed *runner.RemovedError
	return errors.Is(err, runner.ErrNotKnown) || errors.As(err, &removed)
}

func rest(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
