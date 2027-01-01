package board

import (
	"net/http"
	"strings"
	"testing"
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
		if !strings.HasPrefix(rt.path, "/accounts/") {
			continue
		}
		walked++
		call := runnerCall{method: rt.method, path: apiPrefix + rt.path, body: "{}", peer: rig.peer, cookie: phone, csrf: rig.b.deviceCSRF(secret)}
		rec := rig.do(call)
		if code := errCode(t, rec, http.StatusForbidden); code != "forbidden" || !strings.Contains(rec.Body.String(), "a paired Companion cannot") {
			t.Errorf("a phone on %s %s = %s", rt.method, rt.path, rec.Body)
		}
		call.cookie, call.version = runner, runnerBuild
		if rec := rig.do(call); rec.Code < 400 || rec.Code >= 500 {
			t.Errorf("a runner on %s %s = %d: %s", rt.method, rt.path, rec.Code, rec.Body)
		}
	}
	if walked < 6 {
		t.Fatalf("%d routes walked", walked)
	}
}
