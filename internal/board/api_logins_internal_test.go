package board

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/harness"
)

func TestOnlyTheHostReachesTheAccountsOfTheComputer(t *testing.T) {
	rig := newRunnerRig(t)
	secret := strings.Repeat("c", 64)
	d, err := rig.st.AddDevice(t.Context(), "Pixel", "iroh:"+rig.peer, rig.b.secretHash(secret), "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	phone := &http.Cookie{Name: companionCookieName(rig.fleet, false), Value: itoa(d.ID) + "." + secret}
	runner := rig.paired(t, "laptop")
	walked := 0
	for _, rt := range apiRoutes {
		far := strings.HasPrefix(rt.path, "/runner/sign-in/")
		if !far && !strings.HasPrefix(rt.path, "/accounts/") {
			continue
		}
		walked++
		call := runnerCall{method: rt.method, path: apiPrefix + rt.path, body: "{}", peer: rig.peer, cookie: phone, csrf: rig.b.deviceCSRF(secret)}
		rec := rig.do(call)
		if far {
			for who, rec := range map[string]*httptest.ResponseRecorder{"a phone": rec, "the host": rig.do(runnerCall{method: rt.method, path: call.path, body: "{}", host: true}), "nobody": rig.do(runnerCall{method: rt.method, path: call.path, body: "{}"})} {
				if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
					t.Errorf("%s on %s %s = %d: %s", who, rt.method, rt.path, rec.Code, rec.Body)
				}
			}
			continue
		}
		if rec := rig.do(runnerCall{method: rt.method, path: call.path, body: "{}"}); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
			t.Errorf("a caller with no session, as a worker is, on %s %s = %d: %s", rt.method, rt.path, rec.Code, rec.Body)
		}
		if code := errCode(t, rec, http.StatusForbidden); code != "forbidden" || !strings.Contains(rec.Body.String(), "a paired Companion cannot") {
			t.Errorf("a phone on %s %s = %s", rt.method, rt.path, rec.Body)
		}
		call.cookie, call.version = runner, runnerBuild
		if rec := rig.do(call); rec.Code < 400 || rec.Code >= 500 {
			t.Errorf("a runner on %s %s = %d: %s", rt.method, rt.path, rec.Code, rec.Body)
		}
	}
	if walked < 15 {
		t.Fatalf("%d routes walked", walked)
	}
}

func TestAStatusCheckAnswersForTheListOfItsCaller(t *testing.T) {
	b := &Board{o: Options{Logins: func(_ context.Context, listed []harness.Account) []LoginState {
		return make([]LoginState, len(listed))
	}}}
	var wg sync.WaitGroup
	for i := range 8 {
		listed := []harness.Account{{Harness: "claude", Name: "work", Folder: itoa(int64(i % 2))}}
		wg.Go(func() {
			for range 20000 {
				got, err := b.loginStates(t.Context(), listed)
				if _, ok := got[listed[0]]; err != nil || !ok {
					t.Errorf("the check of %v answered %v, %v", listed, got, err)
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestAForgottenValueIsNotCountedAsRead(t *testing.T) {
	read := func(context.Context) (int, error) { return 1, nil }
	for range 20000 {
		s := &shared[int]{}
		var forgotten atomic.Bool
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for !forgotten.Load() {
					_, _ = s.get(t.Context(), time.Minute, read)
				}
			})
		}
		s.forget()
		forgotten.Store(true)
		wg.Wait()
		if got, err := s.get(t.Context(), time.Minute, read); err != nil || got != 1 {
			t.Fatalf("read after forget = %d, %v", got, err)
		}
	}
}
