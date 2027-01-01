package board

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
)

type typedTerminal struct {
	quietTerminal
	mu   sync.Mutex
	got  []string
	fail error
}

func (f *typedTerminal) input(kind, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, kind+" "+text)
	return f.fail
}

func (f *typedTerminal) Type(_ context.Context, text string) error  { return f.input("type", text) }
func (f *typedTerminal) Paste(_ context.Context, text string) error { return f.input("paste", text) }
func (f *typedTerminal) Key(_ context.Context, key string) error    { return f.input("key", key) }

func (f *typedTerminal) inputs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

func (f *typedTerminal) over() bool {
	select {
	case <-f.closed:
		return true
	default:
		return false
	}
}

type machineRig struct {
	*runnerRig
	rn      state.Runner
	cookie  *http.Cookie
	channel *MachineSignIns
	stream  syncWriter
	hangUp  context.CancelFunc
	signed  atomic.Bool
	cut     atomic.Bool
	lose    atomic.Int64
	here    atomic.Int64
	far     atomic.Int64
	held    atomic.Int64
	logged  syncWriter

	mu    sync.Mutex
	terms []*typedTerminal
}

func (rig *machineRig) post(ctx context.Context, path string, body []byte) ([]byte, error) {
	if rig.cut.Load() {
		return nil, errors.New("no connection")
	}
	req := httptest.NewRequest("POST", "/api/v1/runner/"+path, bytes.NewReader(body))
	req = req.WithContext(context.WithValue(ctx, peerKey{}, &peerConn{id: rig.peer}))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(runnerVersionHead, runnerBuild)
	req.AddCookie(rig.cookie)
	rec := httptest.NewRecorder()
	rig.b.ServeHTTP(rec, req)
	if path == "sign-in/input" && rig.lose.Add(-1) >= 0 || rig.cut.Load() {
		return nil, errors.New("the answer was lost")
	}
	if got := rec.Header().Get("X-Hand-Cursor"); got != "" {
		return nil, errors.New("the answer carries a hash of itself")
	}
	switch rec.Code {
	case http.StatusOK:
		var env struct{ Data machineSignInStep }
		if path == "sign-in/input" && json.Unmarshal(rec.Body.Bytes(), &env) == nil && env.Data.Step > 0 {
			rig.held.Store(env.Data.HeldMS)
		}
		return rec.Body.Bytes(), nil
	case http.StatusNotFound:
		return nil, runner.ErrNotKnown
	case http.StatusForbidden:
		return nil, &runner.RemovedError{Message: "removed"}
	}
	return nil, errors.New(rec.Body.String())
}

func (rig *machineRig) term(n int) *typedTerminal {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	if n >= len(rig.terms) {
		return nil
	}
	return rig.terms[n]
}

func (rig *machineRig) listen(t *testing.T) {
	ctx, hangUp := context.WithCancel(context.WithValue(t.Context(), peerKey{}, &peerConn{id: rig.peer}))
	rig.hangUp = hangUp
	req := httptest.NewRequest("GET", "/api/v1/runner/orders", nil).WithContext(ctx)
	req.AddCookie(rig.cookie)
	req.Header.Set(runnerVersionHead, runnerBuild)
	rig.stream.head = http.Header{}
	go rig.b.ServeHTTP(&rig.stream, req)
	synctest.Wait()
}

func (rig *machineRig) notices() (ids []string) {
	for _, part := range strings.Split(rig.stream.text(), "event: sign-in\ndata: ")[1:] {
		var in machineSignInID
		line, _, _ := strings.Cut(part, "\n")
		if json.Unmarshal([]byte(line), &in) == nil {
			ids = append(ids, in.ID)
		}
	}
	return ids
}

func newMachineRig(t *testing.T, names ...string) *machineRig {
	t.Helper()
	rig := &machineRig{runnerRig: newRunnerRig(t)}
	rig.b.o.Tick, rig.b.o.Beat = time.Second, 15*time.Second
	rig.b.o.SignIn = func(context.Context, harness.Account) (SignInTerminal, error) {
		return nil, errors.New("the host started its own program")
	}
	rig.rn, rig.cookie = rig.connected(t, "attic")
	root := t.TempDir()
	listed := map[string]map[string]string{"claude": {}}
	for _, name := range names {
		listed["claude"][name] = filepath.Join(root, "accounts", "claude-"+name)
		if err := os.MkdirAll(listed["claude"][name], 0o700); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(listed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "accounts.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewMachineSignIns()
	began := time.Now()
	moved := func(wall *atomic.Int64) func() runner.Moment {
		return func() runner.Moment {
			return runner.Moment{Steady: time.Since(began), Wall: time.Since(began) + time.Duration(wall.Load())}
		}
	}
	m.clock, rig.b.clock = moved(&rig.far), moved(&rig.here)
	rig.far.Store(int64(-7 * time.Minute))
	m.Getenv = func(key string) string { return map[string]string{"SECONDHAND_HOME": root, "HOME": root}[key] }
	m.Logins = func(context.Context, []harness.Account) []LoginState {
		if rig.signed.Load() {
			return []LoginState{{State: loginSignedIn}}
		}
		return []LoginState{{State: loginSignedOut}}
	}
	m.Start = func(context.Context, harness.Account) (SignInTerminal, error) {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		f := &typedTerminal{quietTerminal: quietTerminal{frames: make(chan luvus.Frame), ended: make(chan error, 1), closed: make(chan struct{})}}
		rig.terms = append(rig.terms, f)
		return f, nil
	}
	m.Post, m.Log = rig.post, func(line string) { _, _ = rig.logged.Write([]byte(line + "\n")) }
	rig.channel = m
	return rig
}

func (rig *machineRig) run(t *testing.T) {
	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan struct{})
	go func() { defer close(done); rig.channel.Run(ctx) }()
	tell := make(chan struct{})
	go func() {
		defer close(tell)
		told := 0
		for rest(ctx, 50*time.Millisecond) {
			for _, id := range rig.notices()[told:] {
				rig.channel.Notice(id)
				told++
			}
		}
	}()
	t.Cleanup(func() {
		stop()
		<-done
		<-tell
		if s := rig.b.signIns.get(); s != nil {
			s.cancel()
			<-s.done
		}
	})
}

func (rig *machineRig) start(t *testing.T) APISignIn {
	t.Helper()
	rec := rig.host("sign-in", `{"machine":"attic","harness":"claude","account":"work"}`)
	var env struct{ Data APISignIns }
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || rec.Code != http.StatusOK || env.Data.SignIn == nil {
		t.Fatalf("the start = %d: %s", rec.Code, rec.Body)
	}
	if now := env.Data.SignIn; !now.Running || now.Machine != "attic" || now.Account != "work" {
		t.Fatalf("the start = %+v", now)
	}
	return *env.Data.SignIn
}

func (rig *machineRig) shown() APISignIn {
	now, _ := rig.b.signIns.get().read()
	return now
}

func TestASignInOnAMachineEndsOnBothSides(t *testing.T) {
	for _, c := range []struct {
		name         string
		window, link bool
		then         func(*testing.T, *machineRig)
		host, there  time.Duration
		why          string
	}{
		{name: "the window is gone", link: true, host: 2 * time.Minute, there: 2 * time.Minute, why: "no window"},
		{name: "the connection is gone", window: true, host: 2 * time.Minute, there: 2 * time.Minute, why: "attic was not connected for 2 minutes"},
		{name: "both stay", window: true, link: true, host: 15 * time.Minute, there: 15 * time.Minute, why: "15 minutes"},
		{name: "the pairing is removed", window: true, link: true, then: func(t *testing.T, rig *machineRig) {
			if _, _, _, err := rig.st.RemoveRunner(t.Context(), rig.rn.ID); err != nil {
				t.Fatal(err)
			}
		}, why: "no longer paired"},
		{name: "the pairing is removed while the connection is gone", window: true, then: func(t *testing.T, rig *machineRig) {
			if _, _, _, err := rig.st.RemoveRunner(t.Context(), rig.rn.ID); err != nil {
				t.Fatal(err)
			}
		}, there: 2 * time.Minute, why: "no longer paired"},
		{name: "the host no longer knows it", window: true, link: true, then: func(_ *testing.T, rig *machineRig) {
			rig.b.signIns.hold(nil)
		}, host: 2 * time.Minute, there: signInPoll, why: "attic was not connected for 2 minutes"},
		{name: "the machine slept", window: true, link: true, then: func(_ *testing.T, rig *machineRig) {
			rig.far.Add(int64(time.Hour))
		}, why: signInStopped},
		{name: "the window cancels", window: true, link: true, then: func(t *testing.T, rig *machineRig) {
			if rec := rig.host("sign-in/stop", `{"id":"`+rig.shown().ID+`"}`); rec.Code != http.StatusOK {
				t.Errorf("stop = %d: %s", rec.Code, rec.Body)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newMachineRig(t, "work")
				rig.listen(t)
				rig.run(t)
				rig.start(t)
				s, term := rig.b.signIns.get(), rig.term(0)
				term.frames <- luvus.Frame{Text: "secret"}
				time.Sleep(time.Second)
				if now := rig.shown(); now.Screen != "secret" {
					t.Fatalf("the screen = %q", string(now.Screen))
				}
				began := time.Now()
				rig.cut.Store(!c.link)
				if c.then != nil {
					c.then(t, rig)
				}
				host, there := time.Duration(-1), time.Duration(-1)
				for at := time.Duration(0); at < 16*time.Minute && (host < 0 || there < 0); at = time.Since(began) {
					if c.window {
						s.present()
					}
					time.Sleep(time.Second)
					synctest.Wait()
					if now, _ := s.read(); host < 0 && !now.Running {
						host = time.Since(began)
						if now.Screen != "" || now.Cursor != nil || !strings.Contains(now.Why, c.why) {
							t.Errorf("at the end: screen %q, why %q", string(now.Screen), now.Why)
						}
					}
					if there < 0 && term.over() {
						there = time.Since(began)
					}
				}
				const late = 50 * time.Second
				if host < 0 || host < c.host-10*time.Second || host > c.host+late || c.host == 0 && host > 5*time.Second {
					t.Errorf("the host ended it after %v, want %v", host, c.host)
				}
				if there < 0 || there < c.there-10*time.Second || there > c.there+5*time.Second {
					t.Errorf("the machine ended it after %v, want %v", there, c.there)
				}
			})
		})
	}
}

type stuckTerminal struct{ *typedTerminal }

func (s stuckTerminal) Close() error {
	_ = s.typedTerminal.Close()
	return errors.New("process 4711 did not end\x1b[2J")
}

func TestACancelSaysWhenTheProgramOnTheMachineCouldNotBeEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newMachineRig(t, "work")
		start := rig.channel.Start
		rig.channel.Start = func(ctx context.Context, a harness.Account) (SignInTerminal, error) {
			f, err := start(ctx, a)
			return stuckTerminal{f.(*typedTerminal)}, err
		}
		rig.listen(t)
		rig.run(t)
		rec := rig.host("sign-in/stop", `{"id":"`+rig.start(t).ID+`"}`)
		if code := errCode(t, rec, http.StatusConflict); code != "conflict" || !strings.Contains(rec.Body.String(), "the sign-in could not be closed: attic: process 4711 did not end [2J") {
			t.Errorf("the stop = %s", rec.Body)
		}
		if !strings.Contains(rig.logged.text(), "the sign-in could not be closed: process 4711 did not end") {
			t.Errorf("the runner log = %q", rig.logged.text())
		}
	})
}

func TestASignInOnAMachineStartsOnceOrNotAtAll(t *testing.T) {
	const work = `{"machine":"attic","harness":"claude","account":"work"}`
	refused := func(t *testing.T, rig *machineRig, body, want string) {
		t.Helper()
		rec := rig.host("sign-in", body)
		if code := errCode(t, rec, http.StatusConflict); code != "conflict" || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("the start = %s, want %q", rec.Body, want)
		}
		if rig.b.signIns.get() != nil || rig.b.signIns.far != nil {
			t.Error("a sign-in that did not start is still open")
		}
	}
	for _, c := range []struct {
		name string
		do   func(*testing.T, *machineRig)
	}{
		{"no open stream", func(t *testing.T, rig *machineRig) {
			began := time.Now()
			refused(t, rig, work, "attic is not connected")
			if time.Since(began) != 0 {
				t.Errorf("told after %v", time.Since(began))
			}
			rig.listen(t)
			rig.run(t)
			time.Sleep(time.Minute)
			if rig.term(0) != nil || len(rig.notices()) != 0 {
				t.Error("the notice was kept for the next connection")
			}
		}},
		{"a notice that is not claimed in time", func(t *testing.T, rig *machineRig) {
			rig.listen(t)
			began := time.Now()
			time.AfterFunc(time.Second, func() {
				if rec := rig.call("POST", "/api/v1/runner/sign-in/screen", `{"id":"`+rig.notices()[0]+`","running":true,"revision":1}`, rig.cookie); rec.Code != http.StatusNotFound {
					t.Errorf("a screen before the claim = %d: %s", rec.Code, rec.Body)
				}
			})
			refused(t, rig, work, "attic did not answer")
			if since := time.Since(began); since != signInTake {
				t.Errorf("told after %v", since)
			}
			rig.run(t)
			time.Sleep(time.Second)
			if rig.term(0) != nil || len(rig.notices()) != 1 {
				t.Error("a late claim started the program")
			}
		}},
		{"a machine that claims it and is gone", func(t *testing.T, rig *machineRig) {
			rig.listen(t)
			began := time.Now()
			time.AfterFunc(time.Second, func() {
				rig.call("POST", "/api/v1/runner/sign-in/open", `{"id":"`+rig.notices()[0]+`"}`, rig.cookie)
			})
			refused(t, rig, work, "attic did not open it")
			if since := time.Since(began); since != time.Second+machineWait {
				t.Errorf("told after %v", since)
			}
			rig.listen(t)
			rig.run(t)
			rig.start(t)
		}},
		{"a machine that gives a reason with control characters", func(t *testing.T, rig *machineRig) {
			rig.listen(t)
			time.AfterFunc(time.Second, func() {
				id := `{"id":"` + rig.notices()[0] + `"`
				rig.call("POST", "/api/v1/runner/sign-in/open", id+`}`, rig.cookie)
				rig.call("POST", "/api/v1/runner/sign-in/screen", id+`,"closed":true,"why":"bad\u001b[2J"}`, rig.cookie)
			})
			refused(t, rig, work, "attic: bad [2J")
		}},
		{"an older stream that ends after the new one", func(t *testing.T, rig *machineRig) {
			rig.listen(t)
			hangUp := rig.hangUp
			rig.listen(t)
			hangUp()
			rig.run(t)
			rig.start(t)
		}},
		{"a notice that is repeated", func(t *testing.T, rig *machineRig) {
			rig.listen(t)
			rig.run(t)
			id := rig.start(t).ID
			for range 3 {
				rig.channel.Notice(id)
				time.Sleep(time.Second)
			}
			if rig.term(1) != nil || rig.term(0).over() {
				t.Error("a repeated notice started a second program or ended the first")
			}
		}},
		{"an answer that lay in the connection", func(t *testing.T, rig *machineRig) {
			rig.channel.Post = func(ctx context.Context, path string, body []byte) ([]byte, error) {
				raw, err := rig.post(ctx, path, body)
				if path == "sign-in/open" {
					time.Sleep(machineWait + time.Second)
					rig.far.Add(int64(-time.Hour))
				}
				return raw, err
			}
			rig.listen(t)
			rig.run(t)
			refused(t, rig, work, "attic did not open it")
			time.Sleep(time.Minute)
			if rig.term(0) != nil {
				t.Error("a late answer started the program")
			}
		}},
		{"an answer that lay there while the machine slept", func(t *testing.T, rig *machineRig) {
			rig.channel.Post = func(ctx context.Context, path string, body []byte) ([]byte, error) {
				if path == "sign-in/open" {
					defer rig.far.Add(int64(time.Hour))
				}
				return rig.post(ctx, path, body)
			}
			rig.listen(t)
			rig.run(t)
			refused(t, rig, work, "attic: the request came too late")
			if rig.term(0) != nil {
				t.Error("a late answer started the program")
			}
		}},
		{"an account that the machine does not list", func(t *testing.T, rig *machineRig) {
			rig.listen(t)
			rig.run(t)
			refused(t, rig, `{"machine":"attic","harness":"claude","account":"side"}`, "attic: ")
			if rig.term(0) != nil {
				t.Error("the program started")
			}
		}},
		{"a program that does not start", func(t *testing.T, rig *machineRig) {
			rig.channel.Start = func(context.Context, harness.Account) (SignInTerminal, error) {
				return nil, errors.New("claude is not installed\x1b[2J")
			}
			rig.listen(t)
			rig.run(t)
			refused(t, rig, work, "attic: claude is not installed")
			a, release, err := harness.HoldSignIn(rig.channel.Getenv, "claude", "work")
			if err != nil {
				t.Fatal(err)
			}
			release()
			if held, err := harness.SignInHeld(rig.channel.Getenv, a); err != nil || held {
				t.Errorf("the account is still held: %t, %v", held, err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { c.do(t, newMachineRig(t, "work")) })
		})
	}
}

func TestASignInOnAMachineTakesAStepOnceAndOnlyFromItsHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newMachineRig(t, "work")
		rig.listen(t)
		rig.run(t)
		id := rig.start(t).ID
		term := rig.term(0)
		input := func(body string, status int) *httptest.ResponseRecorder {
			t.Helper()
			rec := rig.host("sign-in/input", `{"id":"`+id+`",`+body+`}`)
			if rec.Code != status {
				t.Fatalf("input %s = %d: %s", body, rec.Code, rec.Body)
			}
			return rec
		}
		input(`"text":"a"`, http.StatusOK)
		rig.lose.Store(2)
		input(`"paste":"b\u001b[201~c"`, http.StatusOK)
		rig.lose.Store(0)
		input(`"key":"enter"`, http.StatusOK)
		if want := []string{"type a", "paste " + signInPaste("b\x1b[201~c"), "key enter"}; !slices.Equal(term.inputs(), want) {
			t.Fatalf("the program got %q, want %q", term.inputs(), want)
		}
		term.mu.Lock()
		term.fail = errors.New("M4RK")
		term.mu.Unlock()
		if rec := input(`"text":"M4RK"`, http.StatusConflict); !strings.Contains(rec.Body.String(), signInNoText) || strings.Contains(rec.Body.String(), "M4RK") {
			t.Errorf("a refused input = %s", rec.Body)
		}

		rig.cut.Store(true)
		time.Sleep(signInPoll + time.Second)
		if input(`"text":"gone"`, http.StatusConflict); rig.b.signIns.far.waiting != nil {
			t.Error("a step that nobody took is kept")
		}
		rig.cut.Store(false)
		time.Sleep(signInPoll + time.Second)
		if got := term.inputs(); len(got) != 4 {
			t.Errorf("a withdrawn step reached the program: %q", got)
		}

		term.frames <- luvus.Frame{Text: "\x1b[31mred\x1b[0m\x1b]52;c;AAAA\x07"}
		time.Sleep(time.Second)
		if got := rig.shown(); got.Screen != "\x1b[31mred\x1b[0m" || got.SignedIn {
			t.Errorf("the screen = %q, signed in %t", string(got.Screen), got.SignedIn)
		}
		far := func(path, body string) *httptest.ResponseRecorder {
			return rig.call("POST", "/api/v1/runner/sign-in/"+path, body, rig.cookie)
		}
		if rec := far("screen", `{"id":"`+id+`","running":true,"revision":100,"signed_in":true,"screen":"ok\u001b[2J\u202e","cursor":{"line":-1,"column":0}}`); rec.Code != http.StatusOK {
			t.Fatalf("screen = %d: %s", rec.Code, rec.Body)
		}
		if got := rig.shown(); got.Screen != "ok" || !got.SignedIn || got.Cursor != nil {
			t.Errorf("the host shows %q, %v, signed in %t", string(got.Screen), got.Cursor, got.SignedIn)
		}
		far("screen", `{"id":"`+id+`","running":true,"revision":102,"screen":"ok"}`)
		far("screen", `{"id":"`+id+`","running":true,"revision":101,"screen":"old"}`)
		if got := rig.shown(); !got.SignedIn || got.Screen != "ok" {
			t.Errorf("after a later and an older screen the host shows %q, signed in %t", string(got.Screen), got.SignedIn)
		}

		big := strings.Repeat("x", signInBytes)
		for body, status := range map[string]int{
			`{"id":"` + id + `","running":true,"screen":"` + big + `"}`: http.StatusBadRequest,
			`{"id":"` + id + `","running":true,"more":1}`:               http.StatusBadRequest,
			`{"id":"old","running":true,"screen":"evil"}`:               http.StatusNotFound,
		} {
			if rec := far("screen", body); rec.Code != status {
				t.Errorf("a screen of %d bytes = %d, want %d", len(body), rec.Code, status)
			}
		}
		for _, n := range []int{-1, 99} {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			raw, _ := json.Marshal(machineSignInTook{ID: id, Took: int64(n)})
			_, _ = rig.post(ctx, "sign-in/input", raw)
			cancel()
		}
		if got := rig.b.signIns.far.took; got != 5 && got != 4 {
			t.Errorf("the host believes that step %d was taken", got)
		}

		rig.peer = peerIDOf('d')
		other := rig.paired(t, "cellar")
		for path, body := range map[string]string{"open": `{"id":"` + id + `"}`, "screen": `{"id":"` + id + `","screen":"evil"}`, "input": `{"id":"` + id + `","took":0}`} {
			if rec := rig.call("POST", "/api/v1/runner/sign-in/"+path, body, other); rec.Code != http.StatusNotFound {
				t.Errorf("another runner on %s = %d: %s", path, rec.Code, rec.Body)
			}
		}
		if got := rig.shown(); got.Screen != "ok" {
			t.Errorf("the host shows %q", string(got.Screen))
		}
		rig.peer = peerIDOf('a')

		rig.cut.Store(true)
		time.Sleep(signInPoll + time.Second)
		poll := func() chan *httptest.ResponseRecorder {
			answer := make(chan *httptest.ResponseRecorder, 1)
			go func() { answer <- far("input", `{"id":"`+id+`","took":0}`) }()
			synctest.Wait()
			return answer
		}
		older, newer := poll(), poll()
		if len(older) != 1 || len(newer) != 0 {
			t.Fatal("a newer request did not replace the older one")
		}
		m := rig.b.signIns.far
		m.change(func() {
			m.polls++
			m.waiting = &machineSignInStep{Step: m.steps + 1, apiSignInBody: apiSignInBody{Key: "up"}}
		})
		for _, answer := range []chan *httptest.ResponseRecorder{older, newer} {
			if rec := <-answer; rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "step") {
				t.Errorf("a replaced request = %d: %s", rec.Code, rec.Body)
			}
		}
		m.change(func() { m.waiting = nil })

		for _, body := range []string{`"running":false,"revision":103,"why":"bad\u001b[2J"`, `"running":true,"revision":104,"screen":"again"`} {
			far("screen", `{"id":"`+id+`",`+body+`}`)
			if got := rig.shown(); got.Running || got.Screen != "" || got.Why != "bad [2J" {
				t.Errorf("after the end the host shows %q, running %t, why %q", string(got.Screen), got.Running, got.Why)
			}
		}

		last := poll()
		if _, _, _, err := rig.st.RemoveRunner(t.Context(), rig.rn.ID); err != nil {
			t.Fatal(err)
		}
		m.change(func() { m.waiting = &machineSignInStep{Step: m.steps + 1, apiSignInBody: apiSignInBody{Text: "M4RK"}} })
		if rec := <-last; rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "revoked") || strings.Contains(rec.Body.String(), "M4RK") {
			t.Errorf("a step for a removed machine = %d: %s", rec.Code, rec.Body)
		}
	})
}

func TestAStepSaysHowLongTheHostHeldTheRequest(t *testing.T) {
	for _, c := range []struct {
		name        string
		first, wait time.Duration
		clock       time.Duration
		least, most time.Duration
		taken       bool
	}{
		{name: "the request waited for the step", first: 7 * time.Second, least: 6 * time.Second, most: 7 * time.Second, taken: true},
		{name: "the host's wall clock was set back", first: 7 * time.Second, clock: -time.Hour, taken: true},
		{name: "the step waited for the request", wait: 10 * time.Second, least: -11 * time.Second, most: -9 * time.Second, taken: true},
		{name: "the host slept over the step", wait: 5 * time.Second, clock: time.Hour, least: -2 * time.Hour, most: -time.Hour},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newMachineRig(t, "work")
				rig.listen(t)
				rig.run(t)
				id := rig.start(t).ID
				rig.held.Store(1)
				want := http.StatusConflict
				if c.taken {
					want = http.StatusOK
				}
				if c.wait > 0 {
					rig.cut.Store(true)
					time.Sleep(signInPoll + time.Second)
					time.AfterFunc(c.wait, func() { rig.here.Add(int64(c.clock)); rig.cut.Store(false) })
				} else {
					time.Sleep(c.first)
					rig.here.Add(int64(c.clock))
				}
				if rec := rig.host("sign-in/input", `{"id":"`+id+`","key":"enter"}`); rec.Code != want {
					t.Errorf("input = %d: %s", rec.Code, rec.Body)
				}
				if held := time.Duration(rig.held.Load()) * time.Millisecond; held < c.least || held > c.most {
					t.Errorf("held = %v, want %v to %v", held, c.least, c.most)
				}
				if got := len(rig.term(0).inputs()); got != 1 && c.taken || got != 0 && !c.taken {
					t.Errorf("the program got %d steps", got)
				}
			})
		})
	}
}

func TestAMachineAppliesAStepOnceAndRefusesWhatIsNone(t *testing.T) {
	up := apiSignInBody{Key: "up"}
	for _, c := range []struct {
		in      apiSignInBody
		got     []string
		refused bool
		held    time.Duration
		took    runner.Moment
	}{
		{in: up, got: []string{"key up"}},
		{in: up, got: []string{"key up"}, held: 20 * time.Second, took: runner.Moment{Steady: 21 * time.Second, Wall: 21 * time.Second}},
		{in: up, refused: true, held: 20 * time.Second, took: runner.Moment{Steady: 40 * time.Second, Wall: 40 * time.Second}},
		{in: up, refused: true, held: -14 * time.Second, took: runner.Moment{Steady: 2 * time.Second, Wall: 2 * time.Second}},
		{in: up, refused: true, took: runner.Moment{Wall: time.Hour}},
		{in: up, refused: true, took: runner.Moment{Steady: 40 * time.Second, Wall: -time.Hour}},
		{in: apiSignInBody{Key: "f13"}, refused: true},
		{in: apiSignInBody{Key: "up", Text: "a"}, refused: true},
		{refused: true},
	} {
		term := &typedTerminal{}
		s := &signIn{id: "id", terminal: term, cancel: func() {}, seen: make(chan struct{}, 1)}
		m, polls := NewMachineSignIns(), 0
		var now runner.Moment
		m.clock = func() runner.Moment { return now }
		var took machineSignInTook
		m.Post = func(_ context.Context, _ string, body []byte) ([]byte, error) {
			now.Steady, now.Wall = now.Steady+c.took.Steady, now.Wall+c.took.Wall
			step := machineSignInStep{Step: 1, HeldMS: c.held.Milliseconds(), apiSignInBody: c.in}
			if polls++; polls == 3 {
				step = machineSignInStep{Stop: true}
			}
			if err := json.Unmarshal(body, &took); err != nil {
				t.Fatal(err)
			}
			return json.Marshal(map[string]any{"data": step})
		}
		m.listen(t.Context(), s)
		if took.Refused != c.refused || took.Took != 1 || !slices.Equal(term.got, c.got) {
			t.Errorf("%+v: the answer = %+v, the program got %q", c, took, term.got)
		}
	}
}

func TestASignInOnAMachineIsKeptNowhere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newMachineRig(t, "work")
		var logged bytes.Buffer
		log.SetOutput(&logged)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })
		rig.listen(t)
		rig.run(t)
		id := rig.start(t).ID
		marks := []string{"SCREEN-M4RK", "TYPED-M4RK", "PASTED-M4RK", "BROKEN-M4RK", "HUGE-M4RK"}
		term := rig.term(0)
		term.frames <- luvus.Frame{Text: "https://example.com/" + marks[0]}
		time.Sleep(time.Second)
		if !strings.Contains(string(rig.shown().Screen), marks[0]) {
			t.Fatal("the screen is not shown, so the rest proves nothing")
		}
		rig.host("sign-in/input", `{"id":"`+id+`","text":"`+marks[1]+`"}`)
		rig.host("sign-in/input", `{"id":"`+id+`","paste":"`+marks[2]+`"}`)
		if len(term.inputs()) != 2 {
			t.Fatalf("the program got %d inputs", len(term.inputs()))
		}
		answers := map[string]string{
			"a broken screen": rig.call("POST", "/api/v1/runner/sign-in/screen", `{"id":"`+id+`","screen":"`+marks[3], rig.cookie).Body.String(),
			"a huge screen":   rig.call("POST", "/api/v1/runner/sign-in/screen", `{"id":"`+id+`","screen":"`+marks[4]+strings.Repeat("x", signInBytes)+`"}`, rig.cookie).Body.String(),
			"a stop":          rig.host("sign-in/stop", `{"id":"`+id+`"}`).Body.String(),
			"the stream":      rig.stream.text(),
			"the runner log":  rig.logged.text(),
			"the host log":    logged.String(),
		}
		for _, path := range []string{"/status", "/timeline", "/accounts/sign-in", "/runners", "/history/search?q=M4RK"} {
			answers["GET "+path] = rig.do(runnerCall{method: "GET", path: "/api/v1" + path, host: true}).Body.String()
		}
		if strings.Contains(answers["the runner log"], id) || !strings.Contains(answers["the runner log"], "claude (work)") {
			t.Errorf("the runner log = %q", answers["the runner log"])
		}
		stores := 0
		if err := filepath.WalkDir(rig.home, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() || strings.HasSuffix(path, ".lock") || strings.HasSuffix(path, "-shm") {
				return err
			}
			stores++
			b, err := os.ReadFile(path)
			answers[path] = string(b)
			if bytes.Contains(b, []byte(id)) {
				t.Errorf("%s holds the id of the sign-in", path)
			}
			return err
		}); err != nil || stores == 0 {
			t.Fatalf("%d files read, %v", stores, err)
		}
		for where, text := range answers {
			for _, mark := range marks {
				if strings.Contains(text, mark) {
					t.Errorf("%s holds %q", where, mark)
				}
			}
		}
		if orders, err := rig.st.OpenOrders(t.Context(), rig.rn.ID); err != nil || len(orders) != 0 {
			t.Errorf("orders = %+v, %v", orders, err)
		}
	})
}
