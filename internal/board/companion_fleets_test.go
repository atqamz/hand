package board_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestAFunnelRequestWithPhoneSessionsGetsOnlyTheRefusal(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "bravo")
	cookies := []*http.Cookie{p.pair(p.fleets[0], op), p.pair(p.fleets[1], op)}
	funnel := map[string]string{"Tailscale-Funnel-Request": "?1", "X-Forwarded-For": "203.0.113.9", "X-Forwarded-Proto": "https"}
	for _, path := range []string{"/", "/" + p.fleets[0].id + "/", "/" + p.fleets[0].id + "/pair"} {
		rec := p.send("GET", path, nil, cookies, funnel)
		body := rec.Body.String()
		if rec.Code != http.StatusForbidden || !strings.Contains(body, "does not answer the public internet") {
			t.Fatalf("GET %s through Funnel = %d:\n%s", path, rec.Code, body)
		}
		lacks(t, path, body, "alpha", "bravo", p.fleets[1].id)
	}
}

func TestTwoFleetsPhoneCookiesCoexist(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "bravo")
	a, b := p.pair(p.fleets[0], op), p.pair(p.fleets[1], op)
	for i, c := range []*http.Cookie{a, b} {
		if c.Name != "__Host-hand_phone_"+p.fleets[i].id || c.Path != "/" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
			t.Fatalf("cookie %d = %+v", i, c)
		}
	}
	if a.Name == b.Name || a.Value == b.Value {
		t.Fatalf("two fleets share a cookie: %+v %+v", a, b)
	}
	for i, f := range p.fleets {
		if got := p.opens(f, op, a, b); got != http.StatusOK {
			t.Fatalf("fleet %d with both cookies = %d", i, got)
		}
	}
	if got := p.opens(p.fleets[1], op, a); got != http.StatusForbidden {
		t.Fatalf("bravo with alpha's cookie = %d", got)
	}
	if got := p.opens(p.fleets[1], op, companionNamed(b.Name, a)); got != http.StatusForbidden {
		t.Fatalf("bravo with alpha's secret = %d", got)
	}
}
