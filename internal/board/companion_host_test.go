package board_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/sidecar"
	"github.com/atqamz/hand/internal/state"
)

var companionEpoch = time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)

type companionHost struct {
	t         *testing.T
	skillRuns atomic.Int32
	loopback  bool
	fleets    []railFleet
	h         *board.Host
	mu        sync.Mutex
	now       time.Time
	opened    map[string]int
	resolved  []string
	proofs    map[string]int
	lists     map[string]int
	revokes   map[string]int
	bare      map[string]bool
	down      map[string]bool
	gone      map[string]bool
	failWith  map[string]error
	paths     map[string]string
	boards    map[string]*board.Board
	closePeer func(string)
	control   func(ctx context.Context, args ...string) (string, error)
	iroh      func() sidecar.Status
	android   func() string
	name      string
	tick      time.Duration
	zone      *time.Location
}

type counted struct {
	http.Handler
	p  *companionHost
	id string
}

func (c counted) PairCompanion(ctx context.Context, rd *board.Redeemed) (board.Paired, error) {
	return c.Handler.(board.Pairer).PairCompanion(ctx, rd)
}

func (c counted) PhoneRecords(ctx context.Context) ([]board.PhoneRecord, error) {
	c.p.mu.Lock()
	c.p.lists[c.id]++
	c.p.mu.Unlock()
	return c.Handler.(board.Lister).PhoneRecords(ctx)
}

func (c counted) RevokePhone(ctx context.Context, rv *board.Revocation) (int, error) {
	c.p.mu.Lock()
	c.p.revokes[c.id]++
	c.p.mu.Unlock()
	return c.Handler.(board.Revoker).RevokePhone(ctx, rv)
}

func (c counted) FleetSummary(ctx context.Context) (board.APIFleetSummary, error) {
	return c.Handler.(board.Summarizer).FleetSummary(ctx)
}

func (c counted) APIRead(r *http.Request) bool { return c.Handler.(board.Reader).APIRead(r) }

type bare struct {
	http.Handler
}

func (b bare) CompanionSession(r *http.Request) bool {
	return b.Handler.(board.Prover).CompanionSession(r)
}

func (b bare) CompanionGone(r *http.Request) bool {
	return b.Handler.(board.Prover).CompanionGone(r)
}

func (c counted) CompanionGone(r *http.Request) bool {
	return c.Handler.(board.Prover).CompanionGone(r)
}

func (c counted) CompanionSession(r *http.Request) bool {
	c.p.mu.Lock()
	c.p.proofs[c.id]++
	c.p.mu.Unlock()
	return c.Handler.(board.Prover).CompanionSession(r)
}

func (p *companionHost) clock() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.now
}

func (p *companionHost) advance(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = p.now.Add(d)
}

func newCompanionHost(t *testing.T, loopback bool, names ...string) *companionHost {
	t.Helper()
	p := &companionHost{t: t, loopback: loopback, now: companionEpoch, name: "workstation", iroh: func() sidecar.Status { return readyIroh }, down: map[string]bool{}, gone: map[string]bool{}, bare: map[string]bool{}, paths: map[string]string{}, boards: map[string]*board.Board{}}
	for i, name := range names {
		path := filepath.Join(t.TempDir(), "hand.db")
		st, err := state.Open(path, p.clock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		if _, err := st.CreateFleet(context.Background(), "test"); err != nil {
			t.Fatal(err)
		}
		f, err := st.RenameFleet(context.Background(), name)
		if err != nil {
			t.Fatal(err)
		}
		p.paths[f.ID] = path
		p.fleets = append(p.fleets, railFleet{id: f.ID, name: name, token: fmt.Sprintf("%032x", i+1), st: st})
	}
	p.restart()
	return p
}

func (p *companionHost) restart() {
	p.mu.Lock()
	p.opened, p.proofs, p.lists, p.revokes = map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	p.mu.Unlock()
	byID := map[string]railFleet{}
	var all []board.FleetLink
	for _, f := range p.fleets {
		byID[f.id] = f
		all = append(all, board.FleetLink{ID: f.id, Name: f.name})
	}
	p.h = board.NewHost(board.HostOptions{
		Loopback: p.loopback,
		Version:  "9.9.9-test",
		Name:     p.name,
		Iroh:     p.iroh,
		Android:  p.android,
		Resolve: func(id string) (string, error) {
			p.mu.Lock()
			p.resolved = append(p.resolved, id)
			down, gone, fail := p.down[id], p.gone[id], p.failWith[id]
			p.mu.Unlock()
			if _, ok := byID[id]; !ok || gone {
				return "", state.ErrNotFound
			}
			if fail != nil {
				return "", fail
			}
			if down {
				return "", errors.New("fleet is down")
			}
			return "/homes/" + id, nil
		},
		Open: func(id, _ string) (http.Handler, io.Closer, error) {
			f := byID[id]
			p.mu.Lock()
			p.opened[id]++
			control := p.control
			p.mu.Unlock()
			z := p.zone
			if z == nil {
				z = time.UTC
			}
			opts := board.Options{Base: "/" + id, Controls: p.loopback, Control: control, Now: p.clock, ClosePeer: p.closePeer, Iroh: p.iroh, Tick: p.tick, HostName: p.name, Zone: z}
			opts.Skills = func(context.Context, board.SkillsQuery) (board.APISkills, error) {
				return board.APISkills{Scopes: []board.APISkillScope{{Scope: "fleet", Skills: []board.APISkill{}}}}, nil
			}
			opts.SkillsRun = func(context.Context, board.SkillsAction) (board.APISkillsRun, error) {
				p.skillRuns.Add(1)
				return board.APISkillsRun{}, nil
			}
			b := board.New(f.st, f.token, opts)
			p.mu.Lock()
			p.boards[id] = b.(*board.Board)
			p.mu.Unlock()
			if p.bare[id] {
				return bare{b}, closer(func() error { return nil }), nil
			}
			return counted{b, p, id}, closer(func() error { return nil }), nil
		},
		List: func() ([]board.FleetLink, error) {
			p.mu.Lock()
			defer p.mu.Unlock()
			var out []board.FleetLink
			for _, l := range all {
				if !p.gone[l.ID] {
					out = append(out, l)
				}
			}
			return out, nil
		},
		Valid: func(id, token string) bool {
			p.mu.Lock()
			defer p.mu.Unlock()
			f, ok := byID[id]
			return ok && !p.gone[id] && f.token == token
		},
	})
}

func (p *companionHost) send(method, path string, form url.Values, cookies []*http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	p.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	asPair := false
	if to, raw, ok := pairFormTarget(method, path, form); ok {
		path, body, asPair = to, strings.NewReader(raw), true
	}
	req := httptest.NewRequest(method, path, body)
	if asPair {
		req.Header.Set("Content-Type", "application/json")
	} else if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	if asPair {
		https := req.Header.Get("X-Forwarded-Proto") == "https"
		p.mu.Lock()
		b := p.boards[strings.Split(path, "/")[1]]
		p.mu.Unlock()
		board.PairWithoutKey(p.h, b, rec, req)
		return pairRecorder(rec, https)
	}
	p.h.ServeHTTP(rec, req)
	return rec
}

func (p *companionHost) sendJSON(method, path string, body any, csrf string, cookies []*http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	p.t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			p.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf != "" {
		req.Header.Set("X-Hand-CSRF", csrf)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	p.h.ServeHTTP(rec, req)
	return rec
}

func serving() map[string]string {
	return map[string]string{"X-Forwarded-For": "100.64.0.7", "X-Forwarded-Proto": "https"}
}

func (p *companionHost) host(f railFleet) *http.Cookie {
	return &http.Cookie{Name: "hand_board_" + f.id, Value: f.token}
}

func (p *companionHost) pair(f railFleet, headers map[string]string) *http.Cookie {
	p.t.Helper()
	rec := p.mint(f, []*http.Cookie{p.host(f)})
	code := p.codeOf(rec)
	rec = p.send("POST", "/"+f.id+"/pair", url.Values{"code": {code}, "name": {"Pixel"}}, nil, headers)
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge > 0 {
			cookie = c
		}
	}
	if rec.Code != http.StatusSeeOther || cookie == nil {
		p.t.Fatalf("pair %s = %d:\n%s", f.name, rec.Code, rec.Body.String())
	}
	return cookie
}

func (p *companionHost) revoke(f railFleet, companion *http.Cookie) {
	p.t.Helper()
	id := strings.SplitN(companion.Value, ".", 2)[0]
	n, _ := strconv.ParseInt(id, 10, 64)
	rec := p.sendJSON("POST", "/"+f.id+"/api/v1/phone/revoke", map[string]any{"id": n}, f.token, []*http.Cookie{p.host(f)}, nil)
	if rec.Code != http.StatusOK {
		p.t.Fatalf("revoke %s = %d", f.name, rec.Code)
	}
}

func companionNamed(name string, c *http.Cookie) *http.Cookie {
	return &http.Cookie{Name: name, Value: c.Value}
}
