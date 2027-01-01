package board_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
)

const signInPath = loginsPath + "sign-in"

type fakeTerminal struct {
	frames chan luvus.Frame
	gone   chan struct{}
	once   sync.Once
	mu     sync.Mutex
	got    []string
	fail   error
	stuck  error
}

func (f *fakeTerminal) Next() (luvus.Frame, error) {
	select {
	case frame := <-f.frames:
		return frame, nil
	case <-f.gone:
		return luvus.Frame{}, errors.New("gone")
	}
}

func (f *fakeTerminal) input(kind, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return fmt.Errorf("%w: %s", f.fail, text)
	}
	f.got = append(f.got, kind+" "+text)
	return nil
}

func (f *fakeTerminal) Type(_ context.Context, text string) error  { return f.input("type", text) }
func (f *fakeTerminal) Paste(_ context.Context, text string) error { return f.input("paste", text) }
func (f *fakeTerminal) Key(_ context.Context, key string) error    { return f.input("key", key) }
func (f *fakeTerminal) Close() error                               { f.once.Do(func() { close(f.gone) }); return f.stuck }

type signInRig struct {
	accountsRig
	h     http.Handler
	terms []*fakeTerminal
}

func newSignInRig(t *testing.T) *signInRig {
	t.Helper()
	r, _ := accountsFixture(t, "side", "work")
	s := &signInRig{accountsRig: r}
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	r.fx.options.Lifetime = life
	r.fx.options.SignOut = func(context.Context, harness.Account) error { return nil }
	r.fx.options.SignIn = func(_ context.Context, a harness.Account) (board.SignInTerminal, error) {
		if a.Name == "side" {
			return nil, errors.New("claude is not installed")
		}
		f := &fakeTerminal{frames: make(chan luvus.Frame), gone: make(chan struct{})}
		s.terms = append(s.terms, f)
		return f, nil
	}
	s.h = r.fx.handler()
	return s
}

func (s *signInRig) post(t *testing.T, path string, body map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return apiPostRaw(t, s.h, signInPath+path, string(raw), token, true)
}

func (s *signInRig) start(t *testing.T) board.APISignIn {
	t.Helper()
	_, got := apiBody[board.APISignIns](t, s.post(t, "", map[string]string{"harness": "claude", "account": "work"}))
	if got.SignIn == nil || got.SignIn.ID == "" || !got.SignIn.Running || got.SignIn.Account != "work" {
		t.Fatalf("the start = %+v", got.SignIn)
	}
	return *got.SignIn
}

func (s *signInRig) after(t *testing.T, revision int64) board.APISignIn {
	t.Helper()
	_, got := apiInto[board.APISignIns](t, s.h, fmt.Sprintf("%s?after=%d", signInPath, revision))
	if got.SignIn == nil {
		t.Fatal("no sign-in is open")
	}
	return *got.SignIn
}

func TestAPISignInShowsTheScreenAndPassesTheKeys(t *testing.T) {
	s := newSignInRig(t)
	_, before := apiInto[map[string]any](t, s.h, signInPath)
	if open, given := before["sign_in"]; !given || open != nil {
		t.Fatalf("before the start = %v, want a sign_in that is null", before)
	}
	first := s.start(t)
	term := s.terms[0]
	term.frames <- luvus.Frame{Text: "\x1b[32mCodé\x1b[0m?\n\x1b[2Jé", Cursor: &luvus.Cursor{Offset: 7, Padding: 1}}
	shown := s.after(t, first.Revision)
	if string(shown.Screen) != "\x1b[32mCodé\x1b[0m?\né" || shown.Cursor == nil || *shown.Cursor != (board.SignInCursor{Line: 1, Column: 2}) {
		t.Fatalf("the screen = %q, cursor %+v", string(shown.Screen), shown.Cursor)
	}
	if again := s.start(t); again.ID != first.ID || len(s.terms) != 1 {
		t.Fatalf("a second start of the same account opened %q beside %q", again.ID, first.ID)
	}
	for _, in := range []map[string]string{{"text": "a\x03"}, {"paste": "one\r\ntwo\x1b[201~\x03"}, {"key": "up"}, {"paste": "\x1b"}} {
		in["id"] = first.ID
		if rec := s.post(t, "/input", in); rec.Code != http.StatusOK {
			t.Fatalf("%q = %d: %s", in, rec.Code, rec.Body)
		}
	}
	if want := []string{"type a\x03", "paste one\ntwo[201~", "key up"}; !slices.Equal(term.got, want) {
		t.Fatalf("the program got %q, want %q", term.got, want)
	}
	if e := testAPIError(t, apiPostRaw(t, s.h, loginsPath+"remove", `{"harness":"claude","account":"work"}`, token, true), http.StatusConflict, "conflict"); !strings.Contains(e.Message, "is being signed in") {
		t.Errorf("a removal during the sign-in: %q", e.Message)
	}
	if rec := s.post(t, "/stop", map[string]string{"id": first.ID}); rec.Code != http.StatusOK {
		t.Fatalf("stop = %d: %s", rec.Code, rec.Body)
	}
	<-term.gone
	if _, got := apiInto[board.APISignIns](t, s.h, signInPath); got.SignIn != nil {
		t.Fatalf("after the stop = %+v", got.SignIn)
	}
	if next := s.start(t); next.ID == first.ID || len(s.terms) != 2 {
		t.Fatal("a new start did not open a new sign-in")
	}
}

func TestAnAccountIsNotRemovedWhileItsSignInStarts(t *testing.T) {
	s := newSignInRig(t)
	starting, fail := make(chan struct{}), make(chan error)
	s.fx.options.SignIn = func(context.Context, harness.Account) (board.SignInTerminal, error) {
		close(starting)
		return nil, <-fail
	}
	s.h = s.fx.handler()
	remove := func(name string) *httptest.ResponseRecorder {
		return apiPostRaw(t, s.h, loginsPath+"remove", `{"harness":"claude","account":"`+name+`","sign_out":true}`, token, true)
	}
	answer := make(chan *httptest.ResponseRecorder)
	go func() { answer <- s.post(t, "", map[string]string{"harness": "claude", "account": "work"}) }()
	<-starting
	refused, other := remove("work"), remove("side")
	fail <- errors.New("made up")
	testAPIError(t, <-answer, http.StatusConflict, "conflict")
	if e := testAPIError(t, refused, http.StatusConflict, "conflict"); !strings.Contains(e.Message, "is being signed in") {
		t.Errorf("a removal while the sign-in starts: %q", e.Message)
	}
	for name, got := range map[string]*httptest.ResponseRecorder{"another account": other, "after a start that failed": remove("work")} {
		if got.Code != http.StatusOK {
			t.Errorf("a removal, %s: %d %s", name, got.Code, got.Body)
		}
	}
}

func TestAnotherFleetDoesNotRemoveAnAccountThatSignsIn(t *testing.T) {
	s, other := newSignInRig(t), newSignInRig(t)
	other.fx.options.Harness.Getenv = s.fx.options.Harness.Getenv
	other.h = other.fx.handler()
	remove := func(from *signInRig) *httptest.ResponseRecorder {
		return apiPostRaw(t, from.h, loginsPath+"remove", `{"harness":"claude","account":"work"}`, token, true)
	}
	refused := func(from *signInRig, when string) {
		t.Helper()
		if e := testAPIError(t, remove(from), http.StatusConflict, "conflict"); !strings.Contains(e.Message, "is being signed in") {
			t.Errorf("a removal %s: %q", when, e.Message)
		}
	}
	first := s.start(t)
	refused(other, "while the first fleet signs in")
	second := other.start(t)
	if rec := s.post(t, "/stop", map[string]string{"id": first.ID}); rec.Code != http.StatusOK {
		t.Fatalf("stop = %d: %s", rec.Code, rec.Body)
	}
	refused(s, "while the second fleet still signs in")
	_ = other.terms[0].Close()
	if now := other.after(t, second.Revision); now.Running {
		t.Fatal("the program of the second fleet still runs")
	}
	if rec := remove(s); rec.Code != http.StatusOK {
		t.Errorf("a removal after both sign-ins: %d %s", rec.Code, rec.Body)
	}
}

func TestAPISignInRefuses(t *testing.T) {
	s := newSignInRig(t)
	id := s.start(t).ID
	for _, c := range []struct {
		name, path string
		body       map[string]string
		code       int
		want       string
	}{
		{"no account", "", map[string]string{"harness": "claude"}, 400, "send one JSON object"},
		{"a program of the caller's choice", "", map[string]string{"harness": "claude", "account": "work", "command": "sh"}, 400, "send one JSON object"},
		{"an unlisted account", "", map[string]string{"harness": "claude", "account": "gone"}, 404, "claude (gone)"},
		{"another account meanwhile", "", map[string]string{"harness": "claude", "account": "side"}, 409, "claude (work) is being signed in"},
		{"a key that is not in the list", "/input", map[string]string{"id": id, "key": "f13"}, 400, "send one JSON object"},
		{"text and a key at once", "/input", map[string]string{"id": id, "key": "up", "text": "a"}, 400, "send one JSON object"},
		{"no input", "/input", map[string]string{"id": id}, 400, "send one JSON object"},
		{"input for another sign-in", "/input", map[string]string{"id": "old", "text": "a"}, 404, "not open"},
		{"a stop of another sign-in", "/stop", map[string]string{"id": "old"}, 404, "not open"},
		{"a stop without an id", "/stop", map[string]string{}, 404, "not open"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := testAPIError(t, s.post(t, c.path, c.body), c.code, map[int]string{400: "bad_request", 404: "not_found", 409: "conflict"}[c.code])
			if !strings.Contains(e.Message, c.want) {
				t.Errorf("message = %q, want %q", e.Message, c.want)
			}
		})
	}
	if marks, err := filepath.Glob(filepath.Join(s.root, "*gone*")); err != nil || len(marks) != 0 {
		t.Errorf("the unlisted account left %q, %v", marks, err)
	}
	if got := s.terms[0].got; len(got) != 0 {
		t.Errorf("refused input reached the program: %q", got)
	}
	testAPIError(t, request(s.h, "GET", signInPath+"?after=x", nil, true), http.StatusBadRequest, "bad_request")
	s.terms[0].stuck = errors.New("its program still runs")
	if e := testAPIError(t, s.post(t, "/stop", map[string]string{"id": id}), http.StatusConflict, "conflict"); !strings.Contains(e.Message, "its program still runs") {
		t.Errorf("a stop that failed: %q", e.Message)
	}
	if e := testAPIError(t, s.post(t, "", map[string]string{"harness": "claude", "account": "side"}), http.StatusConflict, "conflict"); !strings.Contains(e.Message, "claude is not installed") {
		t.Errorf("a start that failed: %q", e.Message)
	}
}

func TestAPISignInKeepsNothing(t *testing.T) {
	s := newSignInRig(t)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	marks := []string{"SCREEN-M4RK", "TYPED-M4RK", "PASTED-M4RK", "FAILED-M4RK", "BROKEN-M4RK"}
	now := s.start(t)
	term := s.terms[0]
	term.frames <- luvus.Frame{Text: "https://example.com/" + marks[0]}
	now = s.after(t, now.Revision)
	if !strings.Contains(string(now.Screen), marks[0]) {
		t.Fatal("the screen is not shown, so the rest proves nothing")
	}
	s.post(t, "/input", map[string]string{"id": now.ID, "text": marks[1]})
	s.post(t, "/input", map[string]string{"id": now.ID, "paste": marks[2]})
	if len(term.got) != 2 {
		t.Fatalf("the program got %d inputs", len(term.got))
	}
	term.mu.Lock()
	term.fail = errors.New("no such terminal")
	term.mu.Unlock()
	answers := map[string]string{
		"a refused input": s.post(t, "/input", map[string]string{"id": now.ID, "text": marks[3]}).Body.String(),
		"a broken input":  apiPostRaw(t, s.h, signInPath+"/input", `{"id":"`+now.ID+`","text":"`+marks[4], token, true).Body.String(),
		"a stop":          s.post(t, "/stop", map[string]string{"id": now.ID}).Body.String(),
	}
	for _, path := range []string{"/status", "/timeline", "/accounts/logins", "/accounts/sign-in", "/history/search?q=M4RK", "/tasks/search?q=M4RK"} {
		answers["GET "+path] = request(s.h, "GET", "/api/v1"+path, nil, true).Body.String()
	}
	answers["the log"] = logged.String()
	stores := 0
	if err := filepath.WalkDir(filepath.Dir(s.root), func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		if d.Name() == "hand.db" {
			stores++
		}
		b, err := os.ReadFile(path)
		answers[path] = string(b)
		return err
	}); err != nil || stores == 0 {
		t.Fatalf("%d stores read, %v", stores, err)
	}
	for where, text := range answers {
		for _, mark := range marks {
			if strings.Contains(text, mark) {
				t.Errorf("%s holds %q", where, mark)
			}
		}
	}
}
