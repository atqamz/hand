package board

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

const (
	SignInMost   = 15 * time.Minute
	signInIdle   = 2 * time.Minute
	signInEvery  = 3 * time.Second
	signInPoll   = 20 * time.Second
	signInNoText = "the program did not take that; look at its screen"

	signInStopped = "the sign-in was stopped"
	signInOld     = "the sign-in was open for 15 minutes, so Hand closed it"
	signInUnseen  = "no window showed the sign-in for 2 minutes, so Hand closed it"
)

var signInKeys = []string{"enter", "escape", "tab", "backtab", "up", "down", "left", "right", "home", "end", "backspace", "delete", "pageup", "pagedown"}

type SignInTerminal interface {
	Next() (luvus.Frame, error)
	Type(ctx context.Context, text string) error
	Paste(ctx context.Context, text string) error
	Key(ctx context.Context, key string) error
	Close() error
}

type APISignIns struct {
	SignIn *APISignIn `json:"sign_in"`
}

type APISignIn struct {
	ID       string        `json:"id"`
	Machine  string        `json:"machine,omitempty"`
	Harness  string        `json:"harness"`
	Account  string        `json:"account"`
	Running  bool          `json:"running"`
	SignedIn bool          `json:"signed_in"`
	Why      string        `json:"why,omitempty"`
	Screen   hiddenText    `json:"screen"`
	Cursor   *SignInCursor `json:"cursor,omitempty"`
	Revision int64         `json:"revision"`
}

type SignInCursor struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

type hiddenText string

func (hiddenText) String() string { return "[hidden]" }

func (hiddenText) GoString() string { return "[hidden]" }

type apiSignInBody struct {
	ID    string     `json:"id"`
	Text  hiddenText `json:"text"`
	Paste hiddenText `json:"paste"`
	Key   string     `json:"key"`
}

type signIns struct {
	starting sync.Mutex
	mu       sync.Mutex
	live     *signIn
	far      *machineSignIn
	streams  sync.Map
}

type signIn struct {
	id       string
	account  harness.Account
	terminal SignInTerminal
	cancel   context.CancelFunc
	release  func()
	seen     chan struct{}
	done     chan struct{}
	left     error
	typing   sync.Mutex

	mu      sync.Mutex
	now     APISignIn
	changed chan struct{}
}

func (s *signIns) get() *signIn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.live
}

func (s *signIns) swap(from, to *signIn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.live == from {
		s.live = to
	}
}

func (s *signIn) read() (APISignIn, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now, s.changed
}

func (s *signIn) update(change func(*APISignIn)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.now)
	s.now.Revision++
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *signIn) present() {
	select {
	case s.seen <- struct{}{}:
	default:
	}
}

func (b *Board) startSignIn(a harness.Account, id string, t SignInTerminal, release func()) *signIn {
	forget := b.logins.states.forget
	return openSignIn(b.o.Lifetime, APISignIn{ID: id, Harness: a.Harness, Account: a.Name}, a, t, func() { forget(); release() }, func(ctx context.Context, s *signIn) string {
		return watchSignIn(ctx, s, b.o.Logins, forget)
	})
}

func openSignIn(parent context.Context, now APISignIn, a harness.Account, t SignInTerminal, release func(), watch func(context.Context, *signIn) string) *signIn {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	s := &signIn{id: now.ID, account: a, terminal: t, cancel: cancel, release: release, seen: make(chan struct{}, 1), done: make(chan struct{}), changed: make(chan struct{}), now: now}
	s.now.Running, s.now.Revision = true, 1
	go func() {
		defer close(s.done)
		defer cancel()
		why := watch(ctx, s)
		s.left = t.Close()
		release()
		s.update(func(v *APISignIn) { v.Running, v.Why, v.Screen, v.Cursor = false, why, "", nil })
	}()
	return s
}

func watchSignIn(ctx context.Context, s *signIn, logins func(context.Context, []harness.Account) []LoginState, forget func()) string {
	most, idle := time.NewTimer(SignInMost), time.NewTimer(signInIdle)
	defer most.Stop()
	defer idle.Stop()
	ended := make(chan error, 1)
	go func() {
		for {
			f, err := s.terminal.Next()
			if err != nil {
				ended <- err
				return
			}
			s.update(func(v *APISignIn) { v.Screen, v.Cursor = signInScreen(f) })
		}
	}()
	status := func() string {
		if logins == nil {
			return ""
		}
		states := logins(ctx, []harness.Account{s.account})
		if len(states) != 1 {
			return ""
		}
		return states[0].State
	}
	answered := func() bool { return harness.FirstQuestionsAnswered(s.account) }
	first := status()
	check := time.NewTicker(signInEvery)
	defer check.Stop()
	if first != loginSignedOut && answered() {
		check.Stop()
	}
	arrived := func() {
		check.Stop()
		forget()
		s.update(func(v *APISignIn) { v.SignedIn = true })
	}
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
		case <-check.C:
			if !answered() {
				continue
			}
			switch status() {
			case loginSignedOut:
			case loginSignedIn:
				arrived()
			default:
				check.Stop()
			}
		case err := <-ended:
			check.Stop()
			var exit luvus.Exit
			done := errors.As(err, &exit) && exit.Code != nil && *exit.Code == 0
			unanswered := false
			if v, _ := s.read(); !v.SignedIn && (first == loginSignedIn && done || first != loginSignedIn && (done || first == loginSignedOut) && status() == loginSignedIn) {
				if unanswered = !answered(); !unanswered {
					arrived()
				}
			}
			s.release()
			s.update(func(v *APISignIn) {
				v.Running, v.Cursor = false, nil
				switch {
				case unanswered:
					v.Why = "Claude Code ended before its first questions were answered; sign in again to answer them"
				case exit.Code != nil:
					v.Why = exit.Error()
				default:
					v.Why = "the program was ended"
				}
			})
		}
	}
}

var signInColour = regexp.MustCompile(`^\x1b\[[0-9;:]*m`)

func signInScreen(f luvus.Frame) (hiddenText, *SignInCursor) {
	var out strings.Builder
	var at *SignInCursor
	line, column, read := 0, 0, 0
	mark := func() {
		if at == nil && f.Cursor != nil && read >= f.Cursor.Offset {
			at = &SignInCursor{line, column + max(f.Cursor.Padding, 0)}
		}
	}
	for i := 0; i < len(f.Text); {
		rest := f.Text[i:]
		if sgr := signInColour.FindString(rest); sgr != "" {
			out.WriteString(sgr)
			i += len(sgr)
			continue
		}
		if esc := signInEscape.FindString(rest); esc != "" {
			i += len(esc)
			continue
		}
		mark()
		r, size := utf8.DecodeRuneInString(rest)
		i += size
		read++
		switch {
		case r == '\n':
			out.WriteByte('\n')
			line, column = line+1, 0
		case r == utf8.RuneError && size == 1, unicode.In(r, unicode.Cc, unicode.Cf), r == '\u2028', r == '\u2029':
		default:
			out.WriteRune(r)
			column++
		}
	}
	mark()
	return hiddenText(out.String()), at
}

var signInEscape = regexp.MustCompile(`^\x1b(?:\[[0-?]*[ -/]*[@-~]|[\]PX^_][^\x07\x1b]*(?:\x07|\x1b\\)?|[ -/]*[0-~])?`)

func signInPaste(text hiddenText) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(text)))
}

const signInWhat = "see or use a sign-in"

func (b *Board) apiSignInControl(w http.ResponseWriter, r *http.Request) bool {
	if !b.apiAccountsControl(w, r, signInWhat) {
		return false
	}
	if b.o.SignIn == nil {
		b.apiFail(w, http.StatusConflict, "conflict", "this board cannot sign an account in")
		return false
	}
	return true
}

func (b *Board) apiSignInReply(w http.ResponseWriter, ctx context.Context, s *signIn) {
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	var out APISignIns
	if s != nil {
		now, _ := s.read()
		out.SignIn = &now
	}
	raw, err := json.Marshal(out)
	if err != nil {
		b.apiFailErr(w, errors.New("the sign-in could not be written"))
		return
	}
	b.apiSend(w, f, "", "", raw)
}

func (b *Board) apiSignIn(w http.ResponseWriter, r *http.Request) {
	if !b.apiHostOnly(w, r, signInWhat) {
		return
	}
	after, err := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	if err != nil && r.URL.Query().Has("after") {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "after is the revision that you have, a number")
		return
	}
	s := b.signIns.get()
	if s != nil {
		s.present()
		defer s.present()
		wait := time.NewTimer(signInPoll)
		defer wait.Stop()
		for waiting := after > 0; waiting; {
			now, changed := s.read()
			if now.Revision != after {
				break
			}
			select {
			case <-changed:
			case <-wait.C:
				waiting = false
			case <-r.Context().Done():
				return
			case <-b.stopping():
				waiting = false
			}
		}
	}
	b.apiSignInReply(w, r.Context(), b.signIns.get())
}

func (b *Board) apiSignInStart(w http.ResponseWriter, r *http.Request) {
	const want = `send one JSON object like {"harness": "claude", "account": "work"}, and "machine" for a paired second machine`
	var in apiMachineLoginBody
	if !b.apiSignInControl(w, r) || !b.apiObjectStrict(w, r, &in, want, true) {
		return
	}
	if in.Account == "" || in.SignOut {
		b.apiFail(w, http.StatusBadRequest, "bad_request", want)
		return
	}
	label := signInLabel(in.Machine, in.Harness, in.Account)
	if !b.signIns.starting.TryLock() {
		b.apiFail(w, http.StatusConflict, "conflict", "a sign-in is starting; try again in a moment")
		return
	}
	defer b.signIns.starting.Unlock()
	account, release := harness.Account{Harness: in.Harness, Name: in.Account}, func() {}
	var rn state.Runner
	var err error
	if in.Machine == "" {
		account, release, err = harness.HoldSignIn(b.o.Harness.Getenv, in.Harness, in.Account)
	} else {
		rn, err = b.machineReady(r.Context(), in.Machine)
	}
	if errors.Is(err, state.ErrNotFound) {
		b.apiFail(w, http.StatusNotFound, "not_found", accountFault(err))
		return
	}
	if err != nil {
		b.apiFail(w, http.StatusConflict, "conflict", accountFault(err))
		return
	}
	started := false
	defer func() {
		if !started {
			release()
		}
	}()
	live := b.signIns.get()
	if live != nil {
		now, _ := live.read()
		switch {
		case !now.Running:
			live.cancel()
			<-live.done
		case live.account == account && now.Machine == in.Machine:
			live.present()
			b.apiSignInReply(w, r.Context(), live)
			return
		default:
			b.apiFail(w, http.StatusConflict, "conflict", signInLabel(now.Machine, now.Harness, now.Account)+" is being signed in; finish or cancel that first")
			return
		}
	}
	var s *signIn
	if in.Machine == "" {
		var t SignInTerminal
		if t, err = b.o.SignIn(context.WithoutCancel(r.Context()), account); err == nil {
			s = b.startSignIn(account, rand.Text(), t, release)
		}
	} else {
		s, err = b.startMachineSignIn(context.WithoutCancel(r.Context()), rn, account)
	}
	if err != nil {
		b.apiFail(w, http.StatusConflict, "conflict", "the sign-in of "+label+" did not start: "+accountFault(err))
		return
	}
	started = true
	b.signIns.swap(live, s)
	b.apiSignInReply(w, r.Context(), s)
}

func signInLabel(machine, harnessName, account string) string {
	label := state.AccountLabel(harnessName, account)
	if machine != "" {
		label += " on " + machine
	}
	return label
}

func (b *Board) signInNamed(w http.ResponseWriter, id string) *signIn {
	s := b.signIns.get()
	if s == nil || s.id != id {
		b.apiFail(w, http.StatusNotFound, "not_found", "that sign-in is not open")
		return nil
	}
	return s
}

func (in apiSignInBody) one() bool {
	given := 0
	for _, one := range []string{string(in.Text), string(in.Paste), in.Key} {
		if one != "" {
			given++
		}
	}
	return given == 1 && (in.Key == "" || slices.Contains(signInKeys, in.Key))
}

func (s *signIn) give(ctx context.Context, in apiSignInBody) error {
	s.typing.Lock()
	defer s.typing.Unlock()
	switch {
	case in.Text != "":
		return s.terminal.Type(ctx, string(in.Text))
	case in.Key != "":
		return s.terminal.Key(ctx, in.Key)
	}
	if text := signInPaste(in.Paste); text != "" {
		return s.terminal.Paste(ctx, text)
	}
	return nil
}

func (b *Board) apiSignInInput(w http.ResponseWriter, r *http.Request) {
	const want = `send one JSON object like {"id": ID, "text": "a"}, with "paste" or "key" in place of "text"`
	var in apiSignInBody
	if !b.apiSignInControl(w, r) || !b.apiObjectStrict(w, r, &in, want, true) {
		return
	}
	if !in.one() {
		b.apiFail(w, http.StatusBadRequest, "bad_request", want)
		return
	}
	s := b.signInNamed(w, in.ID)
	if s == nil {
		return
	}
	s.present()
	if s.give(r.Context(), in) != nil {
		b.apiFail(w, http.StatusConflict, "conflict", signInNoText)
		return
	}
	b.apiSignInReply(w, r.Context(), s)
}

func (b *Board) apiSignInStop(w http.ResponseWriter, r *http.Request) {
	const want = `send one JSON object like {"id": ID}`
	var in struct {
		ID string `json:"id"`
	}
	if !b.apiSignInControl(w, r) || !b.apiObjectStrict(w, r, &in, want, true) {
		return
	}
	s := b.signInNamed(w, in.ID)
	if s == nil {
		return
	}
	s.cancel()
	<-s.done
	b.signIns.swap(s, nil)
	if s.left != nil {
		b.apiFail(w, http.StatusConflict, "conflict", fmt.Sprintf("the sign-in could not be closed: %v", s.left))
		return
	}
	b.apiSignInReply(w, r.Context(), nil)
}
