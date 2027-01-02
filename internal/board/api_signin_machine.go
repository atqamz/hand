package board

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
)

const (
	signInTake  = 15 * time.Second
	signInGive  = 15 * time.Second
	signInEnds  = 45 * time.Second
	signInBytes = 256 << 10
)

type machineSignInID struct {
	ID string `json:"id"`
}

type machineSignInOpen struct {
	Harness string `json:"harness"`
	Account string `json:"account"`
}

type machineSignInScreen struct {
	APISignIn
	Closed bool   `json:"closed,omitempty"`
	Left   string `json:"left,omitempty"`
}

type machineSignInTook struct {
	ID      string `json:"id"`
	Took    int64  `json:"took"`
	Refused bool   `json:"refused,omitempty"`
}

type machineSignInStep struct {
	Step   int64 `json:"step,omitempty"`
	HeldMS int64 `json:"held_ms,omitempty"`
	apiSignInBody
	Stop bool `json:"stop,omitempty"`

	given runner.Moment
}

type machineSignIn struct {
	id     string
	runner state.Runner
	shown  *signIn
	heard  chan struct{}
	clock  func() runner.Moment

	mu      sync.Mutex
	changed chan struct{}
	claimed bool
	opened  bool
	closed  bool
	stop    bool
	lost    bool
	why     string
	left    string
	screen  int64
	steps   int64
	took    int64
	refused bool
	waiting *machineSignInStep
	polls   int64
}

func (m *machineSignIn) change(f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f()
	close(m.changed)
	m.changed = make(chan struct{})
}

func (m *machineSignIn) await(ctx context.Context, most time.Duration, ready func() bool) bool {
	late := time.NewTimer(most)
	defer late.Stop()
	for {
		m.mu.Lock()
		ok, changed := ready(), m.changed
		m.mu.Unlock()
		if ok {
			return true
		}
		select {
		case <-changed:
		case <-late.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

func (m *machineSignIn) present() {
	select {
	case m.heard <- struct{}{}:
	default:
	}
}

func (m *machineSignIn) Next() (luvus.Frame, error) { return luvus.Frame{}, errors.ErrUnsupported }

func (m *machineSignIn) Type(ctx context.Context, text string) error {
	return m.give(ctx, apiSignInBody{Text: hiddenText(text)})
}

func (m *machineSignIn) Paste(ctx context.Context, text string) error {
	return m.give(ctx, apiSignInBody{Paste: hiddenText(text)})
}

func (m *machineSignIn) Key(ctx context.Context, key string) error {
	return m.give(ctx, apiSignInBody{Key: key})
}

func (m *machineSignIn) give(ctx context.Context, in apiSignInBody) error {
	var n int64
	m.change(func() {
		m.steps++
		n = m.steps
		m.waiting = &machineSignInStep{Step: n, apiSignInBody: in, given: m.clock()}
	})
	m.await(ctx, signInGive, func() bool { return m.took >= n || m.stop || m.closed })
	taken := false
	m.change(func() { taken, m.waiting = m.took >= n && !m.refused, nil })
	if !taken {
		return errors.New(signInNoText)
	}
	return nil
}

func (m *machineSignIn) Close() error {
	m.change(func() { m.stop, m.waiting = true, nil })
	if !m.await(context.Background(), signInEnds, func() bool { return m.closed || m.lost || !m.opened }) {
		return fmt.Errorf("%s did not say that it ended; it ends there by itself after 2 minutes without this computer", m.runner.Name)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.left != "" {
		return errors.New(m.runner.Name + ": " + m.left)
	}
	return nil
}

func (s *signIns) hold(m *machineSignIn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.far = m
}

func (s *signIns) drop(m *machineSignIn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.far == m {
		s.far = nil
	}
}

func (b *Board) startMachineSignIn(ctx context.Context, rn state.Runner, a harness.Account) (*signIn, error) {
	stream, open := b.signIns.streams.Load(rn.ID)
	if !open {
		return nil, errors.New(rn.Name + " is not connected; run `hand runner run` on it")
	}
	m := &machineSignIn{id: rand.Text(), runner: rn, clock: b.clock, heard: make(chan struct{}, 1), changed: make(chan struct{})}
	m.shown = openSignIn(b.o.Lifetime, APISignIn{ID: m.id, Machine: rn.Name, Harness: a.Harness, Account: a.Name}, a, m, func() { b.signIns.drop(m) }, func(ctx context.Context, s *signIn) string {
		return b.watchMachineSignIn(ctx, s, m)
	})
	b.signIns.hold(m)
	fault := ""
	select {
	case stream.(chan string) <- m.id:
		ended := func() bool { return m.closed || m.stop }
		switch {
		case !m.await(ctx, signInTake, func() bool { return m.claimed || ended() }):
			fault = rn.Name + " did not answer; try again"
		case !m.await(ctx, machineWait, func() bool { return m.opened || ended() }):
			fault = rn.Name + " did not open it in " + machineWait.String()
		}
	default:
		fault = rn.Name + " is busy; try again in a moment"
	}
	m.mu.Lock()
	opened, why := m.opened, m.why
	m.mu.Unlock()
	if fault == "" && opened {
		m.shown.present()
		return m.shown, nil
	}
	m.shown.cancel()
	<-m.shown.done
	if fault == "" {
		if fault = rn.Name + ": " + why; why == "" {
			now, _ := m.shown.read()
			fault = now.Why
		}
	}
	return nil, errors.New(fault)
}

func (b *Board) watchMachineSignIn(ctx context.Context, s *signIn, m *machineSignIn) string {
	most, idle, link := time.NewTimer(SignInMost), time.NewTimer(signInIdle), time.NewTimer(signInIdle)
	defer most.Stop()
	defer idle.Stop()
	defer link.Stop()
	tick := time.NewTicker(b.o.Tick)
	defer tick.Stop()
	lost := func() { m.change(func() { m.lost = true }) }
	for {
		select {
		case <-ctx.Done():
			return signInStopped
		case <-most.C:
			return signInOld
		case <-idle.C:
			return signInUnseen
		case <-s.seen:
			idle.Reset(signInIdle)
		case <-m.heard:
			link.Reset(signInIdle)
		case <-link.C:
			if now, _ := s.read(); now.Running {
				lost()
				return m.runner.Name + " was not connected for 2 minutes, so the sign-in ended"
			}
		case <-tick.C:
			if _, err := b.st.Runner(ctx, m.runner.ID); errors.Is(err, state.ErrNotFound) {
				lost()
				return m.runner.Name + " is no longer paired"
			}
		}
	}
}

func (b *Board) machineSignInFor(w http.ResponseWriter, r *http.Request, id string) *machineSignIn {
	b.signIns.mu.Lock()
	m := b.signIns.far
	b.signIns.mu.Unlock()
	if m == nil || m.id != id || m.runner.ID != runnerOf(r.Context()).Runner.ID {
		b.apiFail(w, http.StatusNotFound, "not_found", "that sign-in is not open")
		return nil
	}
	m.present()
	return m
}

func (b *Board) apiMachineSignInReply(w http.ResponseWriter, r *http.Request, data any) {
	f, err := b.st.Fleet(r.Context())
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		b.apiFailErr(w, errors.New("the sign-in could not be written"))
		return
	}
	b.apiSend(w, f, "", "", raw)
}

func (b *Board) apiRunnerSignInOpen(w http.ResponseWriter, r *http.Request) {
	var in machineSignInID
	if !b.apiObjectStrict(w, r, &in, `send one JSON object like {"id": ID}`, true) {
		return
	}
	m := b.machineSignInFor(w, r, in.ID)
	if m == nil {
		return
	}
	first := false
	m.change(func() {
		first = !m.claimed && !m.stop
		m.claimed = m.claimed || first
	})
	if !first {
		b.apiFail(w, http.StatusNotFound, "not_found", "that sign-in is not open")
		return
	}
	b.apiMachineSignInReply(w, r, machineSignInOpen{Harness: m.shown.account.Harness, Account: m.shown.account.Name})
}

func (b *Board) apiRunnerSignInScreen(w http.ResponseWriter, r *http.Request) {
	var in machineSignInScreen
	if !b.apiObjectUnder(w, r, &in, "send one JSON object under 256 KiB with the id and the screen of the sign-in", true, signInBytes) {
		return
	}
	m := b.machineSignInFor(w, r, in.ID)
	if m == nil {
		return
	}
	known := false
	m.change(func() {
		if known = m.claimed && !m.closed; !known {
			return
		}
		if in.Closed {
			m.closed, m.why, m.left = true, plainLine(in.Why), plainLine(in.Left)
			in.Running, in.Screen = false, ""
			if !m.opened {
				return
			}
		} else if in.Revision <= m.screen {
			return
		}
		m.opened, m.screen = true, in.Revision
		m.shown.update(func(v *APISignIn) {
			if !v.Running {
				return
			}
			v.Running, v.SignedIn = in.Running, v.SignedIn || in.SignedIn
			v.Screen, _ = signInScreen(luvus.Frame{Text: string(in.Screen)})
			if v.Cursor = nil; in.Running && in.Cursor != nil && min(in.Cursor.Line, in.Cursor.Column) >= 0 {
				v.Cursor = in.Cursor
			}
			if !in.Running {
				v.Why = plainLine(in.Why)
			}
		})
	})
	if !known {
		b.apiFail(w, http.StatusNotFound, "not_found", "that sign-in is not open")
		return
	}
	b.apiMachineSignInReply(w, r, struct{}{})
}

func (b *Board) apiRunnerSignInInput(w http.ResponseWriter, r *http.Request) {
	var in machineSignInTook
	if !b.apiObjectStrict(w, r, &in, `send one JSON object like {"id": ID, "took": 0}`, true) {
		return
	}
	m := b.machineSignInFor(w, r, in.ID)
	if m == nil {
		return
	}
	arrived := b.clock()
	ctx, cancel := b.untilStop(r.Context())
	defer cancel()
	var mine int64
	known := false
	m.change(func() {
		if known = m.claimed && !m.closed; !known {
			return
		}
		m.polls++
		mine = m.polls
		if in.Took > m.took && in.Took <= m.steps {
			m.took, m.refused = in.Took, in.Refused
		}
	})
	if !known {
		b.apiFail(w, http.StatusNotFound, "not_found", "that sign-in is not open")
		return
	}
	m.await(ctx, signInPoll, func() bool { return m.stop || m.polls != mine || m.waiting != nil && m.waiting.Step > m.took })
	if r.Context().Err() != nil {
		return
	}
	rs := runnerOf(r.Context())
	if _, _, ok, err := b.st.RunnerWithSecret(r.Context(), rs.Runner.Device, rs.hash); err != nil || !ok {
		b.apiFail(w, http.StatusForbidden, "revoked", runnerGoneText())
		return
	}
	var out machineSignInStep
	m.mu.Lock()
	switch {
	case m.stop || ctx.Err() != nil:
		out.Stop = true
	case m.polls == mine && m.waiting != nil && m.waiting.Step > m.took:
		out = *m.waiting
		now := b.clock()
		out.HeldMS = (now.Shortest(arrived) - now.Longest(out.given)).Milliseconds()
	}
	m.mu.Unlock()
	b.apiMachineSignInReply(w, r, out)
}
