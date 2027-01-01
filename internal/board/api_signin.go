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
	next     harness.Account
}

type signIn struct {
	id       string
	account  harness.Account
	terminal SignInTerminal
	cancel   context.CancelFunc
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

func (s *signIns) begin(harnessName, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next = harness.Account{Harness: harnessName, Name: name}
}

func (s *signIns) uses(a harness.Account) bool {
	s.mu.Lock()
	live, next := s.live, s.next
	s.mu.Unlock()
	if next.Harness == a.Harness && next.Name == a.Name {
		return true
	}
	if live == nil || live.account != a {
		return false
	}
	now, _ := live.read()
	return now.Running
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

func (b *Board) startSignIn(a harness.Account, id string, t SignInTerminal) *signIn {
	parent := b.o.Lifetime
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	s := &signIn{id: id, account: a, terminal: t, cancel: cancel, seen: make(chan struct{}, 1), done: make(chan struct{}), changed: make(chan struct{})}
	s.now = APISignIn{ID: id, Harness: a.Harness, Account: a.Name, Running: true, Revision: 1}
	go func() {
		defer close(s.done)
		defer cancel()
		why := b.watchSignIn(ctx, s)
		s.left = t.Close()
		b.logins.states.forget()
		s.update(func(v *APISignIn) { v.Running, v.Why, v.Screen, v.Cursor = false, why, "", nil })
	}()
	return s
}

func (b *Board) watchSignIn(ctx context.Context, s *signIn) string {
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
		if b.o.Logins == nil {
			return ""
		}
		states := b.o.Logins(ctx, []harness.Account{s.account})
		if len(states) != 1 {
			return ""
		}
		return states[0].State
	}
	first := status()
	check := time.NewTicker(signInEvery)
	defer check.Stop()
	if first != loginSignedOut {
		check.Stop()
	}
	arrived := func() {
		check.Stop()
		b.logins.states.forget()
		s.update(func(v *APISignIn) { v.SignedIn = true })
	}
	for {
		select {
		case <-ctx.Done():
			return "the sign-in was stopped"
		case <-most.C:
			return "the sign-in was open for 15 minutes, so Hand closed it"
		case <-idle.C:
			return "no window showed the sign-in for 2 minutes, so Hand closed it"
		case <-s.seen:
			idle.Reset(signInIdle)
		case <-check.C:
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
			if v, _ := s.read(); !v.SignedIn && (first == loginSignedIn && done || first != loginSignedIn && (done || first == loginSignedOut) && status() == loginSignedIn) {
				arrived()
			}
			s.update(func(v *APISignIn) {
				v.Running, v.Cursor = false, nil
				switch {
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
	const want = `send one JSON object like {"harness": "claude", "account": "work"}`
	var in apiLoginBody
	if !b.apiSignInControl(w, r) || !b.apiObjectStrict(w, r, &in, want, true) {
		return
	}
	if in.Account == "" || in.SignOut {
		b.apiFail(w, http.StatusBadRequest, "bad_request", want)
		return
	}
	label := state.AccountLabel(in.Harness, in.Account)
	if !b.signIns.starting.TryLock() {
		b.apiFail(w, http.StatusConflict, "conflict", "a sign-in is starting; try again in a moment")
		return
	}
	defer b.signIns.starting.Unlock()
	b.signIns.begin(in.Harness, in.Account)
	defer b.signIns.begin("", "")
	accounts, err := harness.LoadAccounts(b.o.Harness.Getenv)
	if err != nil {
		b.apiFail(w, http.StatusConflict, "conflict", accountFault(err))
		return
	}
	i := slices.IndexFunc(accounts, func(a harness.Account) bool { return a.Harness == in.Harness && a.Name == in.Account })
	if i < 0 {
		b.apiFail(w, http.StatusNotFound, "not_found", "accounts.json has no account "+label)
		return
	}
	live := b.signIns.get()
	if live != nil {
		now, _ := live.read()
		switch {
		case !now.Running:
			live.cancel()
			<-live.done
		case live.account == accounts[i]:
			live.present()
			b.apiSignInReply(w, r.Context(), live)
			return
		default:
			b.apiFail(w, http.StatusConflict, "conflict", state.AccountLabel(now.Harness, now.Account)+" is being signed in; finish or cancel that first")
			return
		}
	}
	t, err := b.o.SignIn(context.WithoutCancel(r.Context()), accounts[i])
	if err != nil {
		b.apiFail(w, http.StatusConflict, "conflict", "the sign-in of "+label+" did not start: "+accountFault(err))
		return
	}
	s := b.startSignIn(accounts[i], rand.Text(), t)
	b.signIns.swap(live, s)
	b.apiSignInReply(w, r.Context(), s)
}

func (b *Board) signInNamed(w http.ResponseWriter, id string) *signIn {
	s := b.signIns.get()
	if s == nil || s.id != id {
		b.apiFail(w, http.StatusNotFound, "not_found", "that sign-in is not open")
		return nil
	}
	return s
}

func (b *Board) apiSignInInput(w http.ResponseWriter, r *http.Request) {
	const want = `send one JSON object like {"id": ID, "text": "a"}, with "paste" or "key" in place of "text"`
	var in apiSignInBody
	if !b.apiSignInControl(w, r) || !b.apiObjectStrict(w, r, &in, want, true) {
		return
	}
	given := 0
	for _, one := range []string{string(in.Text), string(in.Paste), in.Key} {
		if one != "" {
			given++
		}
	}
	if given != 1 || in.Key != "" && !slices.Contains(signInKeys, in.Key) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", want)
		return
	}
	s := b.signInNamed(w, in.ID)
	if s == nil {
		return
	}
	s.present()
	s.typing.Lock()
	defer s.typing.Unlock()
	var err error
	switch {
	case in.Text != "":
		err = s.terminal.Type(r.Context(), string(in.Text))
	case in.Key != "":
		err = s.terminal.Key(r.Context(), in.Key)
	default:
		if text := signInPaste(in.Paste); text != "" {
			err = s.terminal.Paste(r.Context(), text)
		}
	}
	if err != nil {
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
