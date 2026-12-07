package board_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
)

var operator = serving()

func (p *companionHost) companionWith(name string, home railFleet, with ...railFleet) map[string]*http.Cookie {
	p.t.Helper()
	all := append([]railFleet{home}, with...)
	code := p.codeOf(p.mint(home, p.hosts(all...), with...))
	rec := p.redeem(home, code, url.Values{"name": {name}}, operator)
	if rec.Code != http.StatusOK && rec.Code != http.StatusSeeOther {
		p.t.Fatalf("pair %s = %d:\n%s", name, rec.Code, rec.Body.String())
	}
	return companionCookiesOf(rec)
}

func (p *companionHost) labelOf(f railFleet, name string) string {
	p.t.Helper()
	for _, d := range p.devicesOf(f) {
		if d.Name == name {
			return d.Phone
		}
	}
	p.t.Fatalf("fleet %s holds no phone named %s", f.name, name)
	return ""
}

func (p *companionHost) everywhere(home railFleet, label string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return p.sendJSON("POST", "/"+home.id+"/api/v1/phone/revoke", map[string]any{"phone": label}, home.token, cookies, nil)
}

func (p *companionHost) revokeAt(home, target railFleet, label string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return p.sendJSON("POST", "/"+home.id+"/api/v1/phone/revoke", map[string]any{"phone": label, "fleet": target.id}, home.token, cookies, nil)
}

func (p *companionHost) revoked(f railFleet) []string {
	p.t.Helper()
	events, err := f.st.EventsAfter(context.Background(), 0, []string{"board.revoked"}, 100)
	if err != nil {
		p.t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, e.Detail)
	}
	return out
}

func (p *companionHost) resetCounts() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lists, p.revokes, p.proofs = map[string]int{}, map[string]int{}, map[string]int{}
}

func (p *companionHost) counts(m map[string]int, f railFleet) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return m[f.id]
}

func holds(p *companionHost, f railFleet) []string {
	var out []string
	for _, d := range p.devicesOf(f) {
		out = append(out, d.Name)
	}
	return out
}

func TestRevokingEverywhereRevokesEveryFleetTheHostIsSignedInTo(t *testing.T) {
	cases := []struct {
		what    string
		paired  []int
		host    []int
		down    []int
		gone    []int
		bare    []int
		closed  []int
		status  int
		said    string
		revoked []int
		kept    []int
	}{
		{"one fleet", []int{0}, []int{0}, nil, nil, nil, nil, http.StatusOK, "", []int{0}, nil},
		{"three fleets", []int{0, 1, 2}, []int{0, 1, 2}, nil, nil, nil, nil, http.StatusOK, "", []int{0, 1, 2}, nil},
		{"the host is signed in to two of three", []int{0, 1, 2}, []int{0, 1}, nil, nil, nil, nil, http.StatusOK, "", []int{0, 1}, []int{2}},
		{"a fleet the host holds a token for and the Companion is not in", []int{0, 1}, []int{0, 1, 2}, nil, nil, nil, nil, http.StatusOK, "", []int{0, 1}, nil},
		{"one fleet is down", []int{0, 1, 2}, []int{0, 1, 2}, []int{1}, nil, nil, nil, http.StatusOK, "Revoked in alpha and gamma. beta could not be reached: its record of this Companion, if it has one, is still active. Press Revoke everywhere again when it is back.", []int{0, 2}, []int{1}},
		{"one fleet's store fails", []int{0, 1, 2}, []int{0, 1, 2}, nil, nil, nil, []int{2}, http.StatusOK, "Revoked in alpha and beta. gamma could not be reached: its record of this Companion, if it has one, is still active. Press Revoke everywhere again when it is back.", []int{0, 1}, []int{2}},
		{"one fleet cannot revoke", []int{0, 1, 2}, []int{0, 1, 2}, nil, nil, []int{1}, nil, http.StatusOK, "Revoked in alpha and gamma. beta could not be reached: its record of this Companion, if it has one, is still active. Press Revoke everywhere again when it is back.", []int{0, 2}, []int{1}},
		{"two fleets are down", []int{0, 1, 2}, []int{0, 1, 2}, []int{1, 2}, nil, nil, nil, http.StatusOK, "Revoked in alpha. beta and gamma could not be reached: their records of this Companion, if they have any, are still active. Press Revoke everywhere again when they are back.", []int{0}, []int{1, 2}},
		{"every fleet that holds it is down", []int{1, 2}, []int{0, 1, 2}, []int{1, 2}, nil, nil, nil, http.StatusOK, "Nothing was revoked. beta and gamma could not be reached: their records of this Companion, if they have any, are still active. Press Revoke everywhere again when they are back.", nil, []int{1, 2}},
		{"a fleet was removed", []int{0, 1, 2}, []int{0, 1, 2}, nil, []int{2}, nil, nil, http.StatusOK, "", []int{0, 1}, nil},
	}
	for _, c := range cases {
		t.Run(c.what, func(t *testing.T) {
			p := newCompanionHost(t, true, "alpha", "beta", "gamma", "delta")
			paired := fleetsAt(p, c.paired...)
			cookies := p.companionWith("Pixel", paired[0], paired[1:]...)
			label := p.labelOf(paired[0], "Pixel")
			home := p.fleets[0]
			for _, i := range c.down {
				p.setDown(p.fleets[i])
			}
			for _, i := range c.gone {
				p.setGone(p.fleets[i])
			}
			for _, i := range c.bare {
				p.bare[p.fleets[i].id] = true
			}
			p.restart()
			for _, i := range c.closed {
				if err := p.fleets[i].st.Close(); err != nil {
					t.Fatal(err)
				}
			}
			rec := p.everywhere(home, label, p.hosts(fleetsAt(p, c.host...)...)...)
			if rec.Code != c.status {
				t.Fatalf("revoke everywhere = %d:\n%s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if c.said != "" {
				contains(t, "the result", body, c.said)
			}
			for i, f := range p.fleets {
				if slices.Contains(c.closed, i) {
					continue
				}
				got := holds(p, f)
				switch {
				case slices.Contains(c.revoked, i):
					if len(got) != 0 || len(p.revoked(f)) != 1 || p.revoked(f)[0] != fmt.Sprint(1)+" Pixel" {
						t.Fatalf("fleet %s holds %v and logged %v", f.name, got, p.revoked(f))
					}
				case slices.Contains(c.paired, i):
					if len(got) != 1 || len(p.revoked(f)) != 0 {
						t.Fatalf("fleet %s should still hold the phone: holds %v and logged %v", f.name, got, p.revoked(f))
					}
				}
			}
			for i, f := range p.fleets {
				if !slices.Contains(c.host, i) || slices.Contains(c.gone, i) {
					if got := p.counts(p.revokes, f); got != 0 {
						t.Fatalf("fleet %s the host is not signed in to was asked to revoke %d times", f.name, got)
					}
					lacks(t, "the result", body, f.name)
				}
			}
			for _, i := range c.revoked {
				f := p.fleets[i]
				if got := p.opens(f, operator, cookies[f.id]); got != http.StatusForbidden {
					t.Fatalf("a revoked phone opens fleet %s = %d", f.name, got)
				}
			}
			for _, i := range c.kept {
				f := p.fleets[i]
				if slices.Contains(c.closed, i) || slices.Contains(c.down, i) {
					continue
				}
				if got := p.opens(f, operator, cookies[f.id]); got != http.StatusOK {
					t.Fatalf("a phone nobody revoked in fleet %s = %d", f.name, got)
				}
			}
			if c.status == http.StatusOK && len(c.down) > 0 && len(c.closed) == 0 && len(c.bare) == 0 {
				for _, i := range c.down {
					p.mu.Lock()
					delete(p.down, p.fleets[i].id)
					p.mu.Unlock()
				}
				again := p.everywhere(home, label, p.hosts(fleetsAt(p, c.host...)...)...)
				if again.Code != http.StatusOK {
					t.Fatalf("the repeat once the fleets are back = %d:\n%s", again.Code, again.Body.String())
				}
				for _, i := range c.paired {
					f := p.fleets[i]
					if got := holds(p, f); len(got) != 0 || len(p.revoked(f)) != 1 {
						t.Fatalf("after the repeat fleet %s holds %v and logged %v", f.name, got, p.revoked(f))
					}
				}
			}
		})
	}
}

func TestRepeatingARevokeEverywhereIsHarmless(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	p.companionWith("Pixel", a, b, c)
	keep := p.companionWith("Tablet", a, b, c)
	label := p.labelOf(a, "Pixel")
	for i := range 4 {
		rec := p.everywhere(a, label, p.hosts(a, b, c)...)
		if rec.Code != http.StatusOK {
			t.Fatalf("revoke %d = %d", i, rec.Code)
		}
	}
	for _, f := range p.fleets {
		if got := holds(p, f); !slices.Equal(got, []string{"Tablet"}) {
			t.Fatalf("fleet %s holds %v", f.name, got)
		}
		if got := p.revoked(f); len(got) != 1 {
			t.Fatalf("fleet %s logged %v", f.name, got)
		}
		if got := p.opens(f, operator, keep[f.id]); got != http.StatusOK {
			t.Fatalf("another phone in fleet %s = %d", f.name, got)
		}
	}
}

func TestRevokingInOneFleetTouchesThatFleetAlone(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	cookies := p.companionWith("Pixel", a, b, c)
	label := p.labelOf(a, "Pixel")
	if rec := p.revokeAt(a, b, label, p.hosts(a, b, c)...); rec.Code != http.StatusOK {
		t.Fatalf("revoke in beta = %d", rec.Code)
	}
	for i, f := range p.fleets {
		want := map[int]int{0: 1, 1: 0, 2: 1}[i]
		if got := len(p.devicesOf(f)); got != want || len(p.revoked(f)) != 1-want {
			t.Fatalf("fleet %s holds %d and logged %v", f.name, got, p.revoked(f))
		}
	}
	if got := p.opens(b, operator, cookies[b.id]); got != http.StatusForbidden {
		t.Fatalf("beta after its revoke = %d", got)
	}
	for _, f := range []railFleet{a, c} {
		if got := p.opens(f, operator, cookies[f.id]); got != http.StatusOK {
			t.Fatalf("fleet %s = %d", f.name, got)
		}
	}
	if rec := p.revokeAt(a, a, label, p.hosts(a, b, c)...); rec.Code != http.StatusOK {
		t.Fatalf("revoke in the current fleet = %d", rec.Code)
	}
	if got := len(p.devicesOf(a)); got != 0 || len(p.devicesOf(c)) != 1 {
		t.Fatalf("alpha holds %d, gamma %d", got, len(p.devicesOf(c)))
	}
	if rec := p.revokeAt(a, b, label, p.hosts(a, b, c)...); rec.Code != http.StatusOK {
		t.Fatalf("a repeated revoke in beta = %d", rec.Code)
	}
	if got := p.revoked(b); len(got) != 1 {
		t.Fatalf("beta logged %v", got)
	}
}

func TestRevokingInAFleetThatIsDownSaysSoAndOffersTheSamePress(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta")
	a, b := p.fleets[0], p.fleets[1]
	cookies := p.companionWith("Pixel", a, b)
	label := p.labelOf(a, "Pixel")
	p.setDown(b)
	rec := p.revokeAt(a, b, label, p.hosts(a, b)...)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke in a fleet that is down = %d", rec.Code)
	}
	contains(t, "the result", rec.Body.String(),
		"Nothing was revoked. beta could not be reached: its record of this Companion, if it has one, is still active. Press Revoke again when it is back.")
	if len(p.devicesOf(a)) != 1 || len(p.revoked(a)) != 0 {
		t.Fatal("a revoke in beta touched alpha")
	}
	p.mu.Lock()
	delete(p.down, b.id)
	p.mu.Unlock()
	if rec := p.revokeAt(a, b, label, p.hosts(a, b)...); rec.Code != http.StatusOK {
		t.Fatalf("revoke once beta is back = %d", rec.Code)
	}
	if got := p.opens(b, operator, cookies[b.id]); got != http.StatusForbidden || len(p.devicesOf(a)) != 1 {
		t.Fatalf("beta = %d, alpha holds %d", got, len(p.devicesOf(a)))
	}
}

func TestEachFleetsLoginIsCheckedAgainForEachFleetOfARevoke(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	p.companionWith("Pixel", a, b, c)
	label := p.labelOf(a, "Pixel")
	rotated := &http.Cookie{Name: "hand_board_" + c.id, Value: strings.Repeat("7", 32)}
	rec := p.everywhere(a, label, p.host(a), p.host(b), rotated)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke everywhere = %d", rec.Code)
	}
	if got := holds(p, c); len(got) != 1 || p.counts(p.revokes, c) != 0 {
		t.Fatalf("gamma, whose login the host no longer holds, = %v, asked %d times", got, p.counts(p.revokes, c))
	}
	for _, f := range []railFleet{a, b} {
		if len(p.devicesOf(f)) != 0 {
			t.Fatalf("fleet %s still holds the phone", f.name)
		}
	}
}

func TestARevokedPhoneIsSignedOutOfEveryFleetAndItsStreamsClose(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	cookies := p.companionWith("Pixel", a, b, c)
	keep := p.companionWith("Tablet", a, b, c)
	base := serve(t, p.h)
	open := func(f railFleet) *bufio.Scanner {
		req, _ := http.NewRequest("GET", base+"/"+f.id+"/events", nil)
		req.AddCookie(cookies[f.id])
		for k, v := range operator {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("events of %s = %v, %v", f.name, res, err)
		}
		t.Cleanup(func() { res.Body.Close() })
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		if !sc.Scan() {
			t.Fatal("the stream said nothing")
		}
		return sc
	}
	streams := []*bufio.Scanner{open(a), open(c)}
	rec := p.everywhere(a, p.labelOf(a, "Pixel"), p.hosts(a, b, c)...)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke everywhere = %d", rec.Code)
	}
	for _, f := range p.fleets {
		got := p.send("GET", "/"+f.id+"/", nil, []*http.Cookie{cookies[f.id]}, operator)
		if got.Code != http.StatusForbidden {
			t.Fatalf("a revoked phone opens fleet %s = %d", f.name, got.Code)
		}
		contains(t, "the page of fleet "+f.name, got.Body.String(), "This Companion is no longer paired with this fleet", "Pair it again from the Hand window on the host")
		lacks(t, "the page of fleet "+f.name, got.Body.String(), f.name, a.name+" ")
		if got := p.opens(f, operator, keep[f.id]); got != http.StatusOK {
			t.Fatalf("another phone in fleet %s = %d", f.name, got)
		}
		post := p.send("POST", "/"+f.id+"/supervisor/send", url.Values{"csrf": {"x"}, "text": {"x"}}, []*http.Cookie{cookies[f.id]}, operator)
		if post.Code != http.StatusForbidden {
			t.Fatalf("a revoked phone posts to fleet %s = %d", f.name, post.Code)
		}
	}
	list := p.send("GET", "/", nil, []*http.Cookie{cookies[a.id], cookies[b.id], cookies[c.id]}, operator).Body.String()
	lacks(t, "the host list of a revoked phone", list, a.name, b.name, c.name, a.id, b.id, c.id)
	for i, sc := range streams {
		done := make(chan struct{})
		go func() {
			defer close(done)
			for sc.Scan() {
			}
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("stream %d of a revoked phone stayed open", i)
		}
	}
}

func TestARecordOlderThanNinetyDaysIsListedAndRevokedLikeAnyOther(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta")
	a, b := p.fleets[0], p.fleets[1]
	p.companionWith("Pixel", a, b)
	label := p.labelOf(a, "Pixel")
	p.advance(91 * 24 * time.Hour)
	_, got := apiBody[board.APIPhone](t, p.papi(a, "GET", "/phone", nil, p.hosts(a, b)))
	if len(got.Devices) != 1 || len(got.Devices[0].Fleets) != 2 || !got.Devices[0].Fleets[0].Expired || !got.Devices[0].Fleets[1].Expired {
		t.Fatalf("devices = %+v", got.Devices)
	}
	if rec := p.everywhere(a, label, p.hosts(a, b)...); rec.Code != http.StatusOK || len(p.devicesOf(a))+len(p.devicesOf(b)) != 0 {
		t.Fatalf("revoke = %d", rec.Code)
	}
}

func TestTwoPhonesWithOneNameAndLoginNeverMerge(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	const n = 12
	for range n {
		p.companionWith("Pixel", a, b, c)
		p.advance(time.Second)
	}
	labels := map[string]bool{}
	for _, d := range p.devicesOf(a) {
		labels[d.Phone] = true
	}
	if len(labels) != n {
		t.Fatalf("%d labels for %d pairings", len(labels), n)
	}
	_, listed := apiBody[board.APIPhone](t, p.papi(a, "GET", "/phone", nil, p.hosts(a, b, c)))
	if len(listed.Devices) != n {
		t.Fatalf("%d rows for %d phones", len(listed.Devices), n)
	}
	first := p.devicesOf(a)[0].Phone
	if rec := p.everywhere(a, first, p.hosts(a, b, c)...); rec.Code != http.StatusOK {
		t.Fatalf("revoke = %d", rec.Code)
	}
	for _, f := range p.fleets {
		list := p.devicesOf(f)
		if len(list) != n-1 {
			t.Fatalf("fleet %s holds %d records after revoking one of %d phones", f.name, len(list), n)
		}
		for _, d := range list {
			if d.Phone == first {
				t.Fatalf("fleet %s still holds a record of the revoked phone", f.name)
			}
		}
		if len(p.revoked(f)) != 1 {
			t.Fatalf("fleet %s logged %v", f.name, p.revoked(f))
		}
	}
}

func TestRevokingWritesNoLabelCodeSecretOrTokenToTheLogOrTheEvents(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	code := p.codeOf(p.mint(a, p.hosts(a, b, c), b, c))
	rec := p.redeem(a, code, nil, operator)
	cookies := companionCookiesOf(rec)
	secret := strings.SplitN(cookies[a.id].Value, ".", 2)[1]
	label := p.labelOf(a, "Pixel")
	p.setDown(b)
	if err := c.st.Close(); err != nil {
		t.Fatal(err)
	}
	p.everywhere(a, label, p.hosts(a, b, c)...)
	p.revokeAt(a, b, label, p.hosts(a, b, c)...)
	p.papi(a, "GET", "/phone", nil, p.hosts(a, b, c))
	hidden := []string{label, secret, code, strings.ReplaceAll(code, "-", ""), a.token, b.token, c.token}
	for _, bad := range hidden {
		if strings.Contains(buf.String(), bad) {
			t.Fatalf("the board logged %q in %q", bad, buf.String())
		}
	}
	for _, want := range []string{"revoking a Companion could not reach fleet " + b.id, "revoking a Companion in fleet " + c.id + " failed"} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("the log lacks %q: %q", want, buf.String())
		}
	}
	events, err := a.st.RecentEvents(context.Background(), 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		for _, bad := range hidden {
			if strings.Contains(e.Detail, bad) {
				t.Fatalf("event %s %q holds %q", e.Kind, e.Detail, bad)
			}
		}
	}
	if got := p.revoked(a); len(got) != 1 || got[0] != "1 Pixel" {
		t.Fatalf("alpha's revoked events = %v", got)
	}
}

func TestTheLabelsOfSeveralPhonesAreNeverShownToAPhone(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta")
	a, b := p.fleets[0], p.fleets[1]
	cookies := p.companionWith("Pixel", a, b)
	label := p.labelOf(a, "Pixel")
	sent := []*http.Cookie{cookies[a.id], cookies[b.id]}
	for _, f := range p.fleets {
		for _, path := range []string{"/", "/tasks", "/supervisor/log", "/pair"} {
			rec := p.send("GET", "/"+f.id+path, nil, sent, operator)
			lacks(t, "GET /"+f.name+path, rec.Body.String(), label)
			for k, v := range rec.Result().Header {
				if strings.Contains(strings.Join(v, ""), label) {
					t.Fatalf("the label is in the %s header", k)
				}
			}
		}
	}
	for _, c := range sent {
		if strings.Contains(c.Value, label) || strings.Contains(c.Name, label) {
			t.Fatalf("the label is in the cookie %s", c.Name)
		}
	}
}

func TestTheOnlyPairingRevokedAnswersTheFeedWithTheNoLongerPairedHeader(t *testing.T) {
	r := newPeerRig(t, "alpha")
	f := r.fleets[0]
	feed := "/" + f.id + "/alerts/feed?after=0&wait=0"
	companion := r.mustPair(r.as(peerA), f)
	if rep := r.as(peerA).do("GET", feed, nil, nil, companion); rep.Code != http.StatusOK {
		t.Fatalf("paired feed = %d:\n%s", rep.Code, rep.Body)
	}
	other := r.as(peerB).do("GET", feed, nil, nil, companion)
	r.revoke(f, companion)
	gone := r.as(peerA).do("GET", feed, nil, nil, companion)
	none := r.as(peerA).do("GET", feed, nil, nil)
	for what, rep := range map[string]peerReply{"revoked": gone, "no cookie": none, "other endpoint": other} {
		if rep.Code != http.StatusForbidden {
			t.Fatalf("%s = %d:\n%s", what, rep.Code, rep.Body)
		}
	}
	if msg, err := url.PathUnescape(gone.Header.Get("X-Hand-Error")); err != nil || !strings.Contains(msg, "no longer paired") {
		t.Fatalf("revoked X-Hand-Error = %q, %v", gone.Header.Get("X-Hand-Error"), err)
	}
	contains(t, "revoked page", gone.Body, "This Companion is no longer paired with this fleet")
	lacks(t, "revoked page", gone.Body, "Pair this Companion first")
	for what, rep := range map[string]peerReply{"no cookie": none, "other endpoint": other} {
		if h := rep.Header.Values("X-Hand-Error"); len(h) != 0 {
			t.Fatalf("%s carries X-Hand-Error %q", what, h)
		}
	}
	contains(t, "no cookie page", none.Body, "Pair this Companion first")
	contains(t, "other endpoint page", other.Body, "Pair this Companion first")
	lacks(t, "other endpoint page", other.Body, "no longer paired")
}

func goneNotice(rep peerReply) string {
	msg, _ := url.PathUnescape(strings.Join(rep.Header.Values("X-Hand-Error"), "|"))
	return msg
}

func TestAnUnpairedPeerOpensNoFleetForAnythingButAFleetIDInItsCookie(t *testing.T) {
	r := newPeerRig(t, "alpha")
	f := r.fleets[0]
	value := &http.Cookie{Value: "1." + strings.Repeat("a", 64)}
	anonymous := r.as(peerA).do("GET", "/"+f.id+"/alerts/feed?after=0&wait=0", nil, nil)
	r.mu.Lock()
	opened, resolved := len(r.opened), len(r.resolved)
	r.mu.Unlock()
	if anonymous.Code != http.StatusForbidden || opened != 0 || resolved != 0 || goneNotice(anonymous) != "" {
		t.Fatalf("no cookie: %d, opened %d, resolved %d, notice %q", anonymous.Code, opened, resolved, goneNotice(anonymous))
	}
	for _, id := range []string{"zzz", "..", ".", "api", strings.Repeat("a", 200), ""} {
		name := "hand_phone"
		if id != "" {
			name += "_" + id
		}
		rep := r.as(peerA).do("GET", "/"+id+"/alerts/feed", nil, nil, &http.Cookie{Name: name, Value: value.Value})
		r.mu.Lock()
		resolved := slices.Clone(r.resolved)
		r.mu.Unlock()
		if rep.Code != http.StatusForbidden || len(resolved) != 0 || goneNotice(rep) != "" {
			t.Fatalf("id %q: %d, resolved %q, notice %q", id, rep.Code, resolved, goneNotice(rep))
		}
	}
}

func TestAStoreFailureIsNotTheNoLongerPairedAnswer(t *testing.T) {
	r := newPeerRig(t, "alpha")
	f := r.fleets[0]
	feed := "/" + f.id + "/alerts/feed?after=0&wait=0"
	companion := r.mustPair(r.as(peerA), f)
	if err := f.st.Close(); err != nil {
		t.Fatal(err)
	}
	rep := r.as(peerA).do("GET", feed, nil, nil, companion)
	if rep.Code != http.StatusForbidden || goneNotice(rep) != "" {
		t.Fatalf("closed store: %d, notice %q:\n%s", rep.Code, goneNotice(rep), rep.Body)
	}
	contains(t, "closed store page", rep.Body, "Pair this Companion first")
	lacks(t, "closed store page", rep.Body, "no longer paired")
}

func TestARevokedPeerCookieStillReachesThePairPage(t *testing.T) {
	r := newPeerRig(t, "alpha", "bravo")
	a, b := r.fleets[0], r.fleets[1]
	cA, cB := r.mustPair(r.as(peerA), a), r.mustPair(r.as(peerA), b)
	r.revoke(a, cA)
	feed := "/" + a.id + "/alerts/feed?after=0&wait=0"
	for what, cookies := range map[string][]*http.Cookie{"alone": {cA}, "beside a live pairing": {cA, cB}} {
		rep := r.as(peerA).do("GET", feed, nil, nil, cookies...)
		if rep.Code != http.StatusForbidden || !strings.Contains(goneNotice(rep), "no longer paired") {
			t.Fatalf("%s: %d, notice %q", what, rep.Code, goneNotice(rep))
		}
	}
	if rep := r.as(peerA).do("GET", "/"+a.id+"/pair", nil, nil, cA); rep.Code != http.StatusOK || goneNotice(rep) != "" {
		t.Fatalf("pair page with a revoked cookie: %d, notice %q", rep.Code, goneNotice(rep))
	}
}

func TestALapsedPeerCookieIsAnsweredAsNoLongerPaired(t *testing.T) {
	r := newPeerRig(t, "alpha")
	f := r.fleets[0]
	feed := "/" + f.id + "/alerts/feed?after=0&wait=0"
	companion := r.mustPair(r.as(peerA), f)
	r.advance(91 * 24 * time.Hour)
	rep := r.as(peerA).do("GET", feed, nil, nil, companion)
	if rep.Code != http.StatusForbidden || !strings.Contains(goneNotice(rep), "no longer paired") {
		t.Fatalf("lapsed: %d, notice %q", rep.Code, goneNotice(rep))
	}
}

func TestABareFleetDelegatesTheNoLongerPairedAnswer(t *testing.T) {
	p := newCompanionHost(t, true, "alpha")
	f := p.fleets[0]
	first := servePeerRig(t, p)
	live := first.mustPair(first.as(peerA), f)
	p.bare[f.id] = true
	p.restart()
	r := servePeerRig(t, p)
	feed := "/" + f.id + "/alerts/feed?after=0&wait=0"
	if rep := r.as(peerB).do("GET", feed, nil, nil, live); rep.Code != http.StatusForbidden || goneNotice(rep) != "" {
		t.Fatalf("bare other endpoint: %d, notice %q", rep.Code, goneNotice(rep))
	}
	p.revoke(f, live)
	if rep := r.as(peerA).do("GET", feed, nil, nil, live); rep.Code != http.StatusForbidden || !strings.Contains(goneNotice(rep), "no longer paired") {
		t.Fatalf("bare revoked: %d, notice %q", rep.Code, goneNotice(rep))
	}
}

func TestAHostLevelReadWithOnlyRevokedCookiesIsAnsweredAsNoLongerPaired(t *testing.T) {
	r := newPeerRig(t, "alpha", "bravo")
	a, b := r.fleets[0], r.fleets[1]
	cA, cB := r.mustPair(r.as(peerA), a), r.mustPair(r.as(peerA), b)
	r.revoke(a, cA)
	for _, path := range []string{"/api/v1/meta", "/api/v1/fleets"} {
		rep := r.as(peerA).do("GET", path, nil, nil, cA)
		if rep.Code != http.StatusForbidden || !strings.Contains(goneNotice(rep), "no longer paired") {
			t.Fatalf("%s with the revoked cookie alone = %d, notice %q", path, rep.Code, goneNotice(rep))
		}
		if rep := r.as(peerA).do("GET", path, nil, nil, cA, cB); rep.Code != http.StatusOK {
			t.Fatalf("%s beside a live cookie = %d", path, rep.Code)
		}
		if rep := r.as(peerB).do("GET", path, nil, nil, cB); rep.Code != http.StatusForbidden || goneNotice(rep) != "" {
			t.Fatalf("%s from another endpoint = %d, notice %q", path, rep.Code, goneNotice(rep))
		}
		if rep := r.as(peerA).do("GET", path, nil, nil); rep.Code != http.StatusForbidden || goneNotice(rep) != "" {
			t.Fatalf("%s with no cookie = %d, notice %q", path, rep.Code, goneNotice(rep))
		}
	}
}

func TestAFleetReadWithOnlyTheRevokedCookieIsAnsweredAsNoLongerPaired(t *testing.T) {
	r := newPeerRig(t, "alpha", "bravo")
	a, b := r.fleets[0], r.fleets[1]
	cA, cB := r.mustPair(r.as(peerA), a), r.mustPair(r.as(peerA), b)
	r.revoke(a, cA)
	for _, path := range []string{"status", "events"} {
		rep := r.as(peerA).do("GET", "/"+a.id+"/api/v1/"+path, nil, nil, cA)
		if rep.Code != http.StatusForbidden || !strings.Contains(goneNotice(rep), "no longer paired") {
			t.Fatalf("%s with the revoked cookie alone = %d, notice %q", path, rep.Code, goneNotice(rep))
		}
		if rep := r.as(peerA).do("GET", "/"+a.id+"/api/v1/"+path, nil, nil, cA, cB); rep.Code != http.StatusUnauthorized {
			t.Fatalf("%s beside a live cookie = %d", path, rep.Code)
		}
	}
}

func TestACrossFleetRevokeNeedsTheHostsProofForEveryFleet(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta", "gamma")
	a, b, c := p.fleets[0], p.fleets[1], p.fleets[2]
	cookies := p.companionWith("Pixel", a, b, c)
	label := p.labelOf(a, "Pixel")
	stale := func(f railFleet, token string) *http.Cookie {
		return &http.Cookie{Name: "hand_board_" + f.id, Value: token}
	}
	untouched := func(what string) {
		t.Helper()
		for _, f := range p.fleets {
			if len(p.devicesOf(f)) != 1 || len(p.revoked(f)) != 0 {
				t.Fatalf("%s: fleet %s holds %v and logged %v", what, f.name, holds(p, f), p.revoked(f))
			}
		}
	}
	send := func(home railFleet, csrf string, target railFleet, jar ...*http.Cookie) *httptest.ResponseRecorder {
		body := map[string]any{"phone": label}
		if target.id != "" {
			body["fleet"] = target.id
		}
		return p.sendJSON("POST", "/"+home.id+"/api/v1/phone/revoke", body, csrf, jar, nil)
	}
	for what, c := range map[string]*httptest.ResponseRecorder{
		"alpha's token at beta's route":            send(b, a.token, railFleet{}, p.hosts(a, b)...),
		"alpha's token at beta's route, one fleet": send(b, a.token, b, p.hosts(a, b)...),
		"beta's token at alpha's route":            send(a, b.token, b, p.hosts(a, b)...),
		"no token":                                 send(a, "", railFleet{}, p.hosts(a, b, c)...),
		"alpha's token with no login for beta":     send(a, a.token, b, p.hosts(a)...),
		"a stale login for beta":                   send(a, a.token, b, p.host(a), stale(b, strings.Repeat("0", 32))),
		"gamma's login under beta's name":          send(a, a.token, b, p.host(a), stale(b, c.token)),
		"a Companion's own cookie for beta":        send(a, a.token, b, p.host(a), cookies[b.id]),
		"an unregistered fleet":                    send(a, a.token, railFleet{id: "f00000000dead"}, p.hosts(a, b)...),
		"a fleet id that is a path":                send(a, a.token, railFleet{id: "../" + b.id}, p.hosts(a, b)...),
	} {
		if c.Code != http.StatusForbidden {
			t.Fatalf("%s = %d:\n%s", what, c.Code, c.Body.String())
		}
		untouched(what)
	}
	if got := p.counts(p.revokes, b) + p.counts(p.revokes, c); got != 0 {
		t.Fatalf("beta and gamma were asked to revoke %d times", got)
	}
	if rec := send(a, a.token, b, p.host(a), p.host(b), cookies[c.id]); rec.Code != http.StatusOK {
		t.Fatalf("alpha's token with a login for beta = %d", rec.Code)
	}
	if len(p.devicesOf(b)) != 0 || len(p.devicesOf(a)) != 1 || len(p.devicesOf(c)) != 1 {
		t.Fatalf("holds %v, %v, %v", holds(p, a), holds(p, b), holds(p, c))
	}
	if got := p.counts(p.proofs, a) + p.counts(p.proofs, b); got != 0 {
		t.Fatalf("a host's revoke asked for %d phone proofs", got)
	}
}

func TestARevokeThroughFunnelRevokesNothing(t *testing.T) {
	p := newCompanionHost(t, true, "alpha", "beta")
	a, b := p.fleets[0], p.fleets[1]
	p.companionWith("Pixel", a, b)
	label := p.labelOf(a, "Pixel")
	funnel := map[string]string{"Tailscale-Funnel-Request": "?1", "X-Forwarded-For": "203.0.113.9", "X-Forwarded-Proto": "https"}
	for _, body := range []map[string]any{{"phone": label, "fleet": b.id}, {"phone": label}} {
		rec := p.sendJSON("POST", "/"+a.id+"/api/v1/phone/revoke", body, a.token, p.hosts(a, b), funnel)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%v through Funnel = %d", body, rec.Code)
		}
	}
	if len(p.devicesOf(a)) != 1 || len(p.devicesOf(b)) != 1 {
		t.Fatal("a Funnel request revoked a phone")
	}
}
