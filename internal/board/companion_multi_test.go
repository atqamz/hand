package board_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

var (
	labelRe = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

func (p *companionHost) setDown(f railFleet) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down[f.id] = true
}

func (p *companionHost) setGone(f railFleet) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.gone[f.id] = true
}

func (p *companionHost) hosts(fleets ...railFleet) []*http.Cookie {
	var out []*http.Cookie
	for _, f := range fleets {
		out = append(out, p.host(f))
	}
	return out
}

func (p *companionHost) mint(f railFleet, cookies []*http.Cookie, ticked ...railFleet) *httptest.ResponseRecorder {
	p.t.Helper()
	ids := []string{}
	for _, t := range ticked {
		ids = append(ids, t.id)
	}
	return p.sendJSON("POST", "/"+f.id+"/api/v1/phone/code", map[string]any{"base": "https://host.example", "fleets": ids}, f.token, cookies, nil)
}

func (p *companionHost) codeOf(rec *httptest.ResponseRecorder) string {
	p.t.Helper()
	var got struct {
		Data struct {
			Code *struct{ Code string } `json:"code"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusOK || err != nil || got.Data.Code == nil {
		p.t.Fatalf("no code = %d:\n%s", rec.Code, rec.Body.String())
	}
	return got.Data.Code.Code
}

func (p *companionHost) redeem(f railFleet, code string, extra url.Values, headers map[string]string) *httptest.ResponseRecorder {
	p.t.Helper()
	form := url.Values{"code": {code}, "name": {"Pixel"}}
	for k, v := range extra {
		form[k] = v
	}
	return p.send("POST", "/"+f.id+"/pair", form, nil, headers)
}

func companionCookiesOf(rec *httptest.ResponseRecorder) map[string]*http.Cookie {
	out := map[string]*http.Cookie{}
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge <= 0 {
			continue
		}
		name := strings.TrimPrefix(c.Name, "__Host-")
		if id, ok := strings.CutPrefix(name, "hand_phone_"); ok {
			out[id] = c
		}
	}
	return out
}

func (p *companionHost) devicesOf(f railFleet) []state.Device {
	p.t.Helper()
	list, err := f.st.Devices(context.Background())
	if err != nil {
		p.t.Fatal(err)
	}
	return list
}

func (p *companionHost) opens(f railFleet, headers map[string]string, cookies ...*http.Cookie) int {
	return p.send("GET", "/"+f.id+"/", nil, cookies, headers).Code
}

func (p *companionHost) agree(rec *httptest.ResponseRecorder, op map[string]string) {
	p.t.Helper()
	cookies := companionCookiesOf(rec)
	for _, f := range p.fleets {
		devices := p.devicesOf(f)
		c := cookies[f.id]
		if (len(devices) > 0) != (c != nil) {
			p.t.Fatalf("fleet %s holds %d records and the response sent cookie %v", f.name, len(devices), c != nil)
		}
		if c == nil {
			continue
		}
		if len(devices) != 1 || !strings.HasPrefix(c.Value, fmt.Sprint(devices[0].ID)+".") {
			p.t.Fatalf("fleet %s: cookie %q does not name its record %+v", f.name, c.Value, devices)
		}
		if got := p.opens(f, op, c); got != http.StatusOK {
			p.t.Fatalf("fleet %s: the cookie it was sent opens %d", f.name, got)
		}
	}
}

func fleetsAt(p *companionHost, idx ...int) []railFleet {
	var out []railFleet
	for _, i := range idx {
		out = append(out, p.fleets[i])
	}
	return out
}

func TestOneCodePairsAPhoneWithTheFleetsTheHostChose(t *testing.T) {
	op := serving()
	cases := []struct {
		what   string
		hosts  []int
		ticked []int
		down   []int
		gone   []int
		status int
		paired []int
		missed string
		said   string
	}{
		{"one fleet", []int{0}, nil, nil, nil, http.StatusSeeOther, []int{0}, "", ""},
		{"the host is proven for more but ticked none", []int{0, 1, 2}, nil, nil, nil, http.StatusSeeOther, []int{0}, "", ""},
		{"two fleets", []int{0, 1}, []int{1}, nil, nil, http.StatusOK, []int{0, 1}, "", "Paired with alpha and beta."},
		{"three fleets", []int{0, 1, 2}, []int{1, 2}, nil, nil, http.StatusOK, []int{0, 1, 2}, "", "Paired with alpha, beta and gamma."},
		{"one of three unticked", []int{0, 1, 2}, []int{2}, nil, nil, http.StatusOK, []int{0, 2}, "", "Paired with alpha and gamma."},
		{"one fleet down at redeem", []int{0, 1, 2}, []int{1, 2}, []int{1}, nil, http.StatusOK, []int{0, 2}, "1 fleet was not reachable. Pair it from the Hand window on the host, on its Companion page.", "Paired with alpha and gamma."},
		{"one fleet removed after the code was shown", []int{0, 1, 2}, []int{1, 2}, nil, []int{2}, http.StatusOK, []int{0, 1}, "1 fleet was not reachable. Pair it from the Hand window on the host, on its Companion page.", "Paired with alpha and beta."},
		{"every other fleet unreachable", []int{0, 1, 2}, []int{1, 2}, []int{1}, []int{2}, http.StatusOK, []int{0}, "2 fleets were not reachable. Pair them from the Hand window on the host, on its Companion page.", "Paired with alpha."},
	}
	for _, c := range cases {
		t.Run(c.what, func(t *testing.T) {
			p := newCompanionHost(t, true, "alpha", "beta", "gamma", "delta")
			a := p.fleets[0]
			code := p.codeOf(p.mint(a, p.hosts(fleetsAt(p, c.hosts...)...), fleetsAt(p, c.ticked...)...))
			for _, i := range c.down {
				p.setDown(p.fleets[i])
			}
			for _, i := range c.gone {
				p.setGone(p.fleets[i])
			}
			rec := p.redeem(a, code, nil, op)
			if rec.Code != c.status {
				t.Fatalf("redeem = %d:\n%s", rec.Code, rec.Body.String())
			}
			cookies := companionCookiesOf(rec)
			if len(cookies) != len(c.paired) {
				t.Fatalf("cookies for %d fleets, want %d", len(cookies), len(c.paired))
			}
			var label string
			for _, i := range c.paired {
				f := p.fleets[i]
				devices := p.devicesOf(f)
				if len(devices) != 1 || devices[0].Name != "Pixel" || devices[0].Login != "" || !labelRe.MatchString(devices[0].Phone) {
					t.Fatalf("fleet %s holds %+v", f.name, devices)
				}
				if label != "" && devices[0].Phone != label {
					t.Fatalf("the records of one pairing carry two labels: %q and %q", label, devices[0].Phone)
				}
				label = devices[0].Phone
				if got := p.opens(f, op, cookies[f.id]); got != http.StatusOK {
					t.Fatalf("fleet %s opens %d with its own cookie", f.name, got)
				}
				events, err := f.st.EventsAfter(context.Background(), 0, []string{"board.paired"}, 10)
				if err != nil || len(events) != 1 || events[0].Detail != fmt.Sprint(devices[0].ID)+" Pixel" {
					t.Fatalf("fleet %s events = %+v, %v", f.name, events, err)
				}
			}
			p.agree(rec, op)
			if c.status == http.StatusSeeOther {
				if loc := rec.Header().Get("Location"); loc != "/"+a.id+"/" {
					t.Fatalf("redirect to %q", loc)
				}
				return
			}
			body := rec.Body.String()
			contains(t, "result page", body, c.said, `<h2 class="thread-title">Companion paired</h2>`)
			if c.missed != "" {
				contains(t, "result page", body, c.missed)
			} else {
				lacks(t, "result page", body, "not reachable")
			}
			for i, f := range p.fleets {
				if !slices.Contains(c.paired, i) && strings.Contains(body, f.name) {
					t.Fatalf("the result page names %s, which the phone is not paired with:\n%s", f.name, body)
				}
				if slices.Contains(c.paired, i) {
					contains(t, "result page", body, `action="/`+f.id+`/"`, `aria-label="Open `+f.name+`"`)
				}
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestTheRecordsOfTwoPairingsCarryTwoLabels(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta")
	a, b := p.fleets[0], p.fleets[1]
	op := serving()
	for range 2 {
		code := p.codeOf(p.mint(a, p.hosts(a, b), b))
		if rec := p.redeem(a, code, nil, op); rec.Code != http.StatusOK {
			t.Fatalf("redeem = %d %s", rec.Code, rec.Body.String())
		}
	}
	for _, f := range p.fleets {
		if list := p.devicesOf(f); len(list) != 2 || list[0].Phone == list[1].Phone {
			t.Fatalf("fleet %s labels = %+v", f.name, list)
		}
	}
	first, second := p.devicesOf(a), p.devicesOf(b)
	if first[0].Phone != second[0].Phone || first[1].Phone != second[1].Phone {
		t.Fatalf("labels do not match across fleets: %+v and %+v", first, second)
	}
}

func TestAChosenFleetTheHostIsNotProvenForGetsNoCode(t *testing.T) {
	op := serving()
	wrong := func(f railFleet) *http.Cookie {
		return &http.Cookie{Name: "hand_board_" + f.id, Value: strings.Repeat("0", 32)}
	}
	cases := []struct {
		what   string
		cookie func(p *companionHost) []*http.Cookie
		ticked func(p *companionHost) []string
	}{
		{"a fleet with no cookie", func(p *companionHost) []*http.Cookie { return p.hosts(p.fleets[0]) }, func(p *companionHost) []string { return []string{p.fleets[1].id} }},
		{"a fleet whose cookie holds another token", func(p *companionHost) []*http.Cookie {
			return []*http.Cookie{p.host(p.fleets[0]), wrong(p.fleets[1])}
		}, func(p *companionHost) []string { return []string{p.fleets[1].id} }},
		{"one proven and one not", func(p *companionHost) []*http.Cookie { return p.hosts(p.fleets[0], p.fleets[1]) }, func(p *companionHost) []string { return []string{p.fleets[1].id, p.fleets[2].id} }},
		{"an id nobody registered", func(p *companionHost) []*http.Cookie {
			return []*http.Cookie{p.host(p.fleets[0]), {Name: "hand_board_f00000000dead", Value: p.fleets[0].token}}
		}, func(p *companionHost) []string { return []string{"f00000000dead"} }},
		{"an id that is not a fleet id", func(p *companionHost) []*http.Cookie { return p.hosts(p.fleets[0]) }, func(p *companionHost) []string { return []string{"../" + p.fleets[1].id, "", " ", "%00"} }},
		{"a fleet the Companion is paired with, not the host", func(p *companionHost) []*http.Cookie {
			return []*http.Cookie{p.host(p.fleets[0]), p.pair(p.fleets[1], op)}
		}, func(p *companionHost) []string { return []string{p.fleets[1].id} }},
	}
	for _, c := range cases {
		t.Run(c.what, func(t *testing.T) {
			p := newCompanionHost(t, true, "alpha", "beta", "gamma")
			a := p.fleets[0]
			cookies := c.cookie(p)
			before := len(p.devicesOf(p.fleets[1]))
			rec := p.sendJSON("POST", "/"+a.id+"/api/v1/phone/code", map[string]any{"base": "https://host.example", "fleets": c.ticked(p)}, a.token, cookies, nil)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("mint = %d:\n%s", rec.Code, rec.Body.String())
			}
			contains(t, "refusal", rec.Body.String(), "not signed in to every fleet you chose")
			for _, f := range p.fleets[1:] {
				lacks(t, "refusal", rec.Body.String(), f.name, f.id)
			}
			if got := p.redeem(a, "AAAAA-AAAAA", nil, op); got.Code != http.StatusForbidden || len(companionCookiesOf(got)) != 0 {
				t.Fatalf("a redeem after the refused mint = %d", got.Code)
			}
			for _, f := range p.fleets {
				want := 0
				if f.id == p.fleets[1].id {
					want = before
				}
				if got := len(p.devicesOf(f)); got != want {
					t.Fatalf("fleet %s holds %d records after a refused mint", f.name, got)
				}
			}
		})
	}
}

func TestOnlyTheFleetsTheHostHoldsATokenForAreOffered(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta", "gamma", "delta")
	a, b, c, d := p.fleets[0], p.fleets[1], p.fleets[2], p.fleets[3]
	offered := func(cookies ...*http.Cookie) []string {
		rec := p.papi(a, "GET", "/phone", nil, cookies)
		if rec.Code != http.StatusOK {
			t.Fatalf("phone = %d", rec.Code)
		}
		_, got := apiBody[board.APIPhone](t, rec)
		var ids []string
		for _, f := range got.Fleets {
			ids = append(ids, f.ID)
		}
		return ids
	}
	if got := offered(p.host(a)); len(got) != 0 {
		t.Fatalf("a host signed in to one fleet is offered %v", got)
	}
	if got := offered(p.host(b), p.host(a)); !slices.Equal(got, []string{a.id, b.id}) {
		t.Fatalf("two proven fleets are offered %v", got)
	}
	companionC := p.pair(c, op)
	if got := offered(p.host(a), p.host(b), companionC); !slices.Equal(got, []string{a.id, b.id}) {
		t.Fatalf("a phone's cookie for gamma changed the choices to %v", got)
	}
	if got := offered(p.host(a), p.host(b), &http.Cookie{Name: "hand_board_" + c.id, Value: strings.Repeat("1", 32)}); slices.Contains(got, c.id) {
		t.Fatalf("a stale token offers %v", got)
	}
	p.setGone(b)
	if got := offered(p.host(a), p.host(b)); slices.Contains(got, b.id) || slices.Contains(got, d.id) {
		t.Fatalf("a removed fleet is offered: %v", got)
	}
	_, got := p.apiCode(a, "https://host.example", c)
	if got.Code == nil || len(got.Code.Fleets) != 2 || got.Code.Fleets[0].ID != a.id || got.Code.Fleets[1].ID != c.id {
		t.Fatalf("code = %+v", got.Code)
	}
}

func TestAFleetChosenForACodeIsStillRefusedWhenTheAddressIsWrong(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta")
	a, b := p.fleets[0], p.fleets[1]
	rec := p.sendJSON("POST", "/"+a.id+"/api/v1/phone/code", map[string]any{"base": "host", "fleets": []string{b.id}}, a.token, p.hosts(a, b), nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad address = %d", rec.Code)
	}
	if list := p.devicesOf(a); len(list) != 0 {
		t.Fatalf("a bad address left %v", list)
	}
}

func TestAPhoneCannotMintACodeOrAddAFleet(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	companionA, companionB := p.pair(a, op), p.pair(b, op)
	cookies := []*http.Cookie{companionA, companionB}
	_, session := apiBody[board.APISession](t, p.sendJSON("GET", "/"+a.id+"/api/v1/session", nil, "", cookies, httpsOnly))
	csrfA := session.CSRF
	if csrfA == "" {
		t.Fatal("a phone has no csrf")
	}
	for what, c := range map[string]struct {
		csrf string
		body map[string]any
	}{
		"its own csrf":                   {csrfA, map[string]any{"base": "https://host.example"}},
		"a fleet it is paired with":      {csrfA, map[string]any{"base": "https://host.example", "fleets": []string{b.id}}},
		"a fleet it is not paired with":  {csrfA, map[string]any{"base": "https://host.example", "fleets": []string{c.id}}},
		"the fleet token as its csrf":    {a.token, map[string]any{"base": "https://host.example", "fleets": []string{b.id}}},
		"another fleet's token as csrf":  {b.token, map[string]any{"base": "https://host.example", "fleets": []string{b.id}}},
		"every fleet at once, bad csrf":  {"x", map[string]any{"base": "https://host.example", "fleets": []string{b.id, c.id}}},
		"a body with only the fleet ids": {"", map[string]any{"fleets": []string{a.id, b.id, c.id}}},
	} {
		rec := p.sendJSON("POST", "/"+a.id+"/api/v1/phone/code", c.body, c.csrf, cookies, httpsOnly)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: mint by a phone = %d:\n%s", what, rec.Code, rec.Body.String())
		}
	}
	if rec := p.redeem(a, "AAAAA-AAAAA", nil, op); rec.Code != http.StatusForbidden {
		t.Fatalf("redeem after the refused mints = %d", rec.Code)
	}
}

func TestAPhoneWithAFleetsCookieAndTheHostForAnotherCannotAddThatFleet(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta")
	a, b := p.fleets[0], p.fleets[1]
	companionB := p.pair(b, op)
	rec := p.sendJSON("POST", "/"+a.id+"/api/v1/phone/code", map[string]any{"base": "https://host.example", "fleets": []string{b.id}}, a.token, []*http.Cookie{p.host(a), companionB}, httpsOnly)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("mint with a phone's proof for beta = %d:\n%s", rec.Code, rec.Body.String())
	}
}

func TestThePhoneCannotChangeTheFleetsOfACode(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	code := p.codeOf(p.mint(a, p.hosts(a, b, c), b))
	extra := url.Values{"fleet": {c.id}, "fleets": {c.id, b.id}, "Fleet": {c.id}, "id": {c.id}, "base": {"/" + c.id}}
	rec := p.redeem(a, code, extra, op)
	if rec.Code != http.StatusOK {
		t.Fatalf("redeem = %d %s", rec.Code, rec.Body.String())
	}
	if got := p.devicesOf(c); len(got) != 0 {
		t.Fatalf("a form field added fleet gamma: %+v", got)
	}
	if cookies := companionCookiesOf(rec); len(cookies) != 2 || cookies[c.id] != nil {
		t.Fatalf("cookies = %v", cookies)
	}
	lacks(t, "result page", rec.Body.String(), c.name)
	p.agree(rec, op)
}

func TestACodeStaysOneUseAndGrantsNothingTwice(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	code := p.codeOf(p.mint(a, p.hosts(a, b, c), b, c))
	first := p.redeem(a, code, nil, op)
	if first.Code != http.StatusOK {
		t.Fatalf("first = %d", first.Code)
	}
	for range 3 {
		again := p.redeem(a, code, nil, serving())
		if again.Code != http.StatusForbidden || len(companionCookiesOf(again)) != 0 {
			t.Fatalf("replay = %d with %d cookies", again.Code, len(companionCookiesOf(again)))
		}
		contains(t, "replay", again.Body.String(), "That code was already used.")
	}
	for _, f := range p.fleets {
		if got := len(p.devicesOf(f)); got != 1 {
			t.Fatalf("fleet %s holds %d records after replays", f.name, got)
		}
	}
	p.agree(first, op)
}

func TestACodeMintedHereDoesNotPairAtAnotherFleet(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta")
	a, b := p.fleets[0], p.fleets[1]
	code := p.codeOf(p.mint(a, p.hosts(a, b), b))
	rec := p.redeem(b, code, nil, op)
	if rec.Code != http.StatusForbidden || len(companionCookiesOf(rec)) != 0 {
		t.Fatalf("a code of alpha redeemed at beta = %d", rec.Code)
	}
	for _, f := range p.fleets {
		if got := p.devicesOf(f); len(got) != 0 {
			t.Fatalf("fleet %s holds %+v", f.name, got)
		}
	}
	if rec := p.redeem(a, code, nil, op); rec.Code != http.StatusOK {
		t.Fatalf("the code still pairs at alpha = %d", rec.Code)
	}
}

func TestTenWrongTriesCancelAMultiFleetCodeAndPairNothing(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	code := p.codeOf(p.mint(a, p.hosts(a, b, c), b, c))
	other := p.codeOf(p.mint(b, p.hosts(b)))
	var last *httptest.ResponseRecorder
	for i := range 10 {
		from := map[string]string{"X-Forwarded-For": fmt.Sprintf("100.64.1.%d", i+1), "X-Forwarded-Proto": "https"}
		last = p.redeem(a, "AAAAA-AAAAA", nil, from)
		if last.Code != http.StatusForbidden {
			t.Fatalf("wrong try %d = %d", i, last.Code)
		}
	}
	contains(t, "the tenth wrong try", last.Body.String(), "Too many wrong codes. Every code was cancelled.")
	rec := p.redeem(a, code, nil, map[string]string{"X-Forwarded-For": "100.64.2.1", "X-Forwarded-Proto": "https"})
	if rec.Code != http.StatusForbidden || len(companionCookiesOf(rec)) != 0 {
		t.Fatalf("the cancelled code = %d", rec.Code)
	}
	for _, f := range p.fleets {
		if got := p.devicesOf(f); len(got) != 0 {
			t.Fatalf("fleet %s holds %+v after a burned code", f.name, got)
		}
	}
	if rec := p.redeem(b, other, nil, map[string]string{"X-Forwarded-For": "100.64.2.2", "X-Forwarded-Proto": "https"}); rec.Code != http.StatusSeeOther {
		t.Fatalf("beta's own code, never guessed at, = %d: each fleet keeps its own limit", rec.Code)
	}
}

func TestOneAddressStillCannotGuessAtAMultiFleetCode(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta")
	a, b := p.fleets[0], p.fleets[1]
	code := p.codeOf(p.mint(a, p.hosts(a, b), b))
	from := map[string]string{"X-Forwarded-For": "100.64.3.1", "X-Forwarded-Proto": "https"}
	for i := range 5 {
		if rec := p.redeem(a, "AAAAA-AAAAA", nil, from); rec.Code != http.StatusForbidden {
			t.Fatalf("try %d = %d", i, rec.Code)
		}
	}
	rec := p.redeem(a, code, nil, from)
	if rec.Code != http.StatusTooManyRequests || len(companionCookiesOf(rec)) != 0 {
		t.Fatalf("the sixth try from one address = %d", rec.Code)
	}
	for _, f := range p.fleets {
		if got := p.devicesOf(f); len(got) != 0 {
			t.Fatalf("fleet %s holds %+v", f.name, got)
		}
	}
}

func TestAFleetWhoseStoreFailsLeavesNoRecordAndNoCookie(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	code := p.codeOf(p.mint(a, p.hosts(a, b, c), b, c))
	if err := b.st.Close(); err != nil {
		t.Fatal(err)
	}
	rec := p.redeem(a, code, nil, op)
	if rec.Code != http.StatusOK {
		t.Fatalf("redeem = %d:\n%s", rec.Code, rec.Body.String())
	}
	cookies := companionCookiesOf(rec)
	if len(cookies) != 2 || cookies[b.id] != nil || cookies[a.id] == nil || cookies[c.id] == nil {
		t.Fatalf("cookies = %v", cookies)
	}
	contains(t, "result page", rec.Body.String(), "Paired with alpha and gamma.", "1 fleet was not reachable.")
	lacks(t, "result page", rec.Body.String(), b.name)
	reopened, err := state.Open(p.paths[b.id], p.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if list, err := reopened.Devices(context.Background()); err != nil || len(list) != 0 {
		t.Fatalf("the failed fleet holds %v, %v", list, err)
	}
	for _, f := range []railFleet{a, c} {
		if got := p.opens(f, op, cookies[f.id]); got != http.StatusOK {
			t.Fatalf("fleet %s = %d", f.name, got)
		}
	}
}

func TestAFleetOutsideTheCodeIsNeverPairedByAnyBoard(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta")
	a := p.fleets[0]
	direct := board.New(a.st, a.token, board.Options{Base: "/" + a.id, Now: p.clock}).(board.Pairer)
	for what, rd := range map[string]*board.Redeemed{"a nil grant": nil, "an empty grant": new(board.Redeemed)} {
		if got, err := direct.PairCompanion(context.Background(), rd); err == nil || got != (board.Paired{}) {
			t.Fatalf("%s paired %+v", what, got)
		}
	}
	if list := p.devicesOf(a); len(list) != 0 {
		t.Fatalf("a grant nobody redeemed left %v", list)
	}
}

func TestEveryFleetOfAPairedPhoneSeesOnlyItsOwnSessionAndNeverAToken(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta", "gamma", "delta")
	a, b, c, d := p.fleets[0], p.fleets[1], p.fleets[2], p.fleets[3]
	code := p.codeOf(p.mint(a, p.hosts(a, b, c, d), b, c))
	rec := p.redeem(a, code, nil, op)
	cookies := companionCookiesOf(rec)
	var sent []*http.Cookie
	secret := strings.SplitN(cookies[a.id].Value, ".", 2)[1]
	for _, f := range []railFleet{a, b, c} {
		sent = append(sent, cookies[f.id])
		if got := strings.SplitN(cookies[f.id].Value, ".", 2)[1]; got != secret {
			t.Fatalf("fleet %s holds another secret", f.name)
		}
	}
	tokens := []string{a.token, b.token, c.token, d.token}
	own := map[string]string{}
	for _, f := range []railFleet{a, b, c} {
		_, sess := apiBody[board.APISession](t, p.sendJSON("GET", "/"+f.id+"/api/v1/session", nil, "", sent, httpsOnly))
		own[f.id] = sess.CSRF
	}
	if own[a.id] == own[b.id] || own[b.id] == own[c.id] || own[a.id] == own[c.id] {
		t.Fatalf("two fleets give one phone the same form token: %v", own)
	}
	paths := []string{"/", "/?all=1", "/?pick=1", "/tasks", "/tasks?q=fix", "/task/t1", "/decision/d1", "/ref/t1", "/supervisor/log", "/pair"}
	check := func(what string, r *httptest.ResponseRecorder, csrf string) {
		t.Helper()
		if r.Code >= 500 {
			t.Fatalf("%s = %d", what, r.Code)
		}
		body := r.Body.String()
		for _, tk := range tokens {
			if strings.Contains(body, tk) {
				t.Fatalf("%s holds a fleet token:\n%s", what, body)
			}
			for k, v := range r.Result().Header {
				for _, line := range v {
					if strings.Contains(line, tk) {
						t.Fatalf("%s sends a fleet token in %s", what, k)
					}
				}
			}
		}
		if strings.Contains(body, secret) {
			t.Fatalf("%s holds the phone's secret", what)
		}
		for _, m := range csrfRe.FindAllStringSubmatch(body, -1) {
			if m[1] != csrf {
				t.Fatalf("%s carries csrf %q, want its own %q", what, m[1], csrf)
			}
		}
	}
	check("the result page", rec, "")
	check("the host list", p.send("GET", "/", nil, sent, op), "")
	rails := map[string]string{}
	for _, f := range []railFleet{a, b, c} {
		for _, path := range paths {
			r := p.send("GET", "/"+f.id+path, nil, sent, op)
			check("GET /"+f.name+path, r, own[f.id])
			if path == "/" {
				rails[f.name] = r.Body.String()
			}
		}
	}
	for name, body := range rails {
		contains(t, name, body, `href="/`+a.id+`/"`, `href="/`+b.id+`/"`, `href="/`+c.id+`/"`)
		lacks(t, name, body, d.name, d.id)
	}
	list := p.send("GET", "/", nil, sent, op).Body.String()
	contains(t, "the host list", list, a.name, b.name, c.name)
	lacks(t, "the host list", list, d.name, d.id)
}

func TestRevokingInOneFleetLeavesTheOtherFleetsOfThePhoneAlone(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	code := p.codeOf(p.mint(a, p.hosts(a, b, c), b, c))
	rec := p.redeem(a, code, nil, op)
	cookies := companionCookiesOf(rec)
	sent := []*http.Cookie{cookies[a.id], cookies[b.id], cookies[c.id]}
	p.revoke(b, sent[1])
	if got := p.opens(b, op, sent...); got != http.StatusForbidden {
		t.Fatalf("revoked beta = %d", got)
	}
	for _, f := range []railFleet{a, c} {
		if got := p.opens(f, op, sent...); got != http.StatusOK {
			t.Fatalf("fleet %s = %d after beta was revoked", f.name, got)
		}
		events, _ := f.st.EventsAfter(context.Background(), 0, []string{"board.revoked"}, 10)
		if len(p.devicesOf(f)) != 1 || len(events) != 0 {
			t.Fatalf("fleet %s lost a record or logged a revoke: %v", f.name, events)
		}
	}
	list := p.send("GET", "/", nil, sent, op).Body.String()
	contains(t, "the host list", list, a.name, c.name)
	lacks(t, "the host list", list, b.name)
}

func TestRotatingOneFleetsTokenSignsOutThePhoneOfThatFleetOnly(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	code := p.codeOf(p.mint(a, p.hosts(a, b, c), b, c))
	cookies := companionCookiesOf(p.redeem(a, code, nil, op))
	sent := []*http.Cookie{cookies[a.id], cookies[b.id], cookies[c.id]}
	p.fleets[1].token = strings.Repeat("9", 32)
	p.restart()
	if got := p.opens(b, op, sent...); got != http.StatusForbidden {
		t.Fatalf("beta after its token rotated = %d", got)
	}
	for _, f := range []railFleet{a, c} {
		if got := p.opens(f, op, sent...); got != http.StatusOK {
			t.Fatalf("fleet %s = %d after beta's token rotated", f.name, got)
		}
	}
	list := p.send("GET", "/", nil, sent, op).Body.String()
	lacks(t, "the host list", list, b.name)
}

func TestEightFleetsFitOneCodeAndANinthIsNotOffered(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10")
	a := p.fleets[0]
	over := p.fleets[8]
	rec := p.mint(a, p.hosts(p.fleets...), p.fleets[1:9]...)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a code for nine fleets = %d", rec.Code)
	}
	if rec := p.mint(a, p.hosts(p.fleets...), over); rec.Code != http.StatusForbidden {
		t.Fatalf("a fleet beyond the 7 offered = %d", rec.Code)
	}
	code := p.codeOf(p.mint(a, p.hosts(p.fleets...), p.fleets[1:8]...))
	rec = p.redeem(a, code, nil, op)
	if rec.Code != http.StatusOK {
		t.Fatalf("redeem = %d:\n%s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	var sent []string
	longest := 0
	for _, c := range cookies {
		if c.MaxAge > 0 {
			sent = append(sent, c.Name+"="+c.Value)
			longest = max(longest, len(c.String()))
		}
	}
	if len(sent) != 8 {
		t.Fatalf("%d cookies for 8 fleets", len(sent))
	}
	header := strings.Join(sent, "; ")
	if len(header) > 1024 || longest > 256 {
		t.Fatalf("the cookie header is %d bytes and the longest Set-Cookie %d", len(header), longest)
	}
	setCookies := 0
	for _, v := range rec.Header().Values("Set-Cookie") {
		setCookies += len(v)
	}
	if setCookies > 2048 {
		t.Fatalf("the Set-Cookie headers hold %d bytes", setCookies)
	}
	req := httptest.NewRequest("GET", "/"+a.id+"/", nil)
	req.Header.Set("Cookie", header)
	for k, v := range op {
		req.Header.Set(k, v)
	}
	got := httptest.NewRecorder()
	p.h.ServeHTTP(got, req)
	if got.Code != http.StatusOK {
		t.Fatalf("a request carrying the header of 8 cookies = %d", got.Code)
	}
	for _, f := range p.fleets[:8] {
		if n := len(p.devicesOf(f)); n != 1 {
			t.Fatalf("fleet %s holds %d records", f.name, n)
		}
	}
	for _, f := range p.fleets[8:] {
		if n := len(p.devicesOf(f)); n != 0 {
			t.Fatalf("fleet %s holds %d records", f.name, n)
		}
	}
}

func TestAFunnelRequestPairsNothingAndSpendsNoCode(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta")
	a, b := p.fleets[0], p.fleets[1]
	funnel := map[string]string{"Tailscale-Funnel-Request": "?1", "X-Forwarded-For": "203.0.113.9", "X-Forwarded-Proto": "https"}
	rec := p.sendJSON("POST", "/"+a.id+"/api/v1/phone/code", map[string]any{"base": "https://host.example", "fleets": []string{b.id}}, a.token, p.hosts(a, b), funnel)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a code through Funnel = %d", rec.Code)
	}
	code := p.codeOf(p.mint(a, p.hosts(a, b), b))
	if rec := p.redeem(a, code, nil, funnel); rec.Code != http.StatusForbidden || len(companionCookiesOf(rec)) != 0 {
		t.Fatalf("a redeem through Funnel = %d", rec.Code)
	}
	for _, f := range p.fleets {
		if got := p.devicesOf(f); len(got) != 0 {
			t.Fatalf("fleet %s holds %+v after Funnel", f.name, got)
		}
	}
	if rec := p.redeem(a, code, nil, op); rec.Code != http.StatusOK {
		t.Fatalf("the code after the Funnel refusal = %d", rec.Code)
	}
}

func TestPairingSeveralFleetsWritesNoCodeSecretOrTokenToTheLog(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	code := p.codeOf(p.mint(a, p.hosts(a, b, c), b, c))
	p.setDown(c)
	rec := p.redeem(a, code, nil, op)
	cookies := companionCookiesOf(rec)
	secret := strings.SplitN(cookies[a.id].Value, ".", 2)[1]
	p.redeem(a, code, nil, op)
	p.redeem(a, "AAAAA-AAAAA", nil, op)
	for _, bad := range append([]string{code, secret, strings.ReplaceAll(code, "-", "")}, a.token, b.token, c.token) {
		if strings.Contains(buf.String(), bad) {
			t.Fatalf("the board logged %q in %q", bad, buf.String())
		}
	}
	if !strings.Contains(buf.String(), "pairing could not reach fleet "+c.id) {
		t.Fatalf("the unreachable fleet left no trace in the log: %q", buf.String())
	}
}

func TestThePairPageBeforeRedeemingNamesNoFleetAndTheMarkupHoldsNoInlineCode(t *testing.T) {
	op := serving()
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	codePage := p.mint(a, p.hosts(a, b, c), b)
	code := p.codeOf(codePage)
	pages := map[string]string{
		"pair":     p.send("GET", "/"+a.id+"/pair", nil, nil, op).Body.String(),
		"pair bad": p.redeem(a, "AAAAA-AAAAA", nil, op).Body.String(),
		"result":   p.redeem(a, code, nil, op).Body.String(),
	}
	inline := regexp.MustCompile(`(?i)\sstyle=|<style|<script[^>]*>[^<]|\son[a-z]+=|javascript:`)
	for name, body := range pages {
		if m := inline.FindString(body); m != "" {
			t.Errorf("%s page holds inline code %q", name, m)
		}
		if n := strings.Count(body, "<script"); n != 1 {
			t.Errorf("%s page has %d script tags", name, n)
		}
		lacks(t, name+" page", body, "Desk", "<img ")
	}
	for _, name := range []string{"pair", "pair bad", "result"} {
		for _, f := range p.fleets {
			lacks(t, name+" page", pages[name], f.token)
		}
	}
	for _, name := range []string{"pair", "pair bad"} {
		lacks(t, name+" page", pages[name], a.name, b.name, c.name, b.id, c.id)
	}
	contains(t, "result", pages["result"], "Paired with alpha and beta.")
	lacks(t, "result", pages["result"], `name="csrf"`, `type="hidden"`, c.name)
}
