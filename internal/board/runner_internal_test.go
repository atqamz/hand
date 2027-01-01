package board

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/sidecar"
	"github.com/atqamz/hand/internal/state"
)

const runnerBuild = "0.16.0+abcdef123456"

type runnerRig struct {
	b     *Board
	st    *state.Store
	fleet string
	now   *time.Time
	peer  string
	home  string
	later atomic.Int64
}

func newRunnerRig(t *testing.T) *runnerRig {
	t.Helper()
	rig := &runnerRig{peer: peerIDOf('a'), home: t.TempDir()}
	st, err := state.Open(filepath.Join(rig.home, "hand.db"), func() time.Time { return time.Now().Add(time.Duration(rig.later.Load())) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f, err := st.CreateFleet(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	rig.st, rig.fleet, rig.now = st, f.ID, &now
	rig.b = New(st, "board-token", Options{
		Base:     "/" + f.ID,
		Home:     rig.home,
		Controls: true,
		Version:  runnerBuild,
		Beat:     60 * time.Millisecond,
		Tick:     10 * time.Millisecond,
		Now:      func() time.Time { return *rig.now },
		Iroh: func() sidecar.Status {
			return sidecar.Status{State: sidecar.Ready, ID: peerIDOf('b'), Relay: "https://relay.example.test"}
		},
	}).(*Board)
	return rig
}

type runnerCall struct {
	method, path, body string
	peer               string
	cookie             *http.Cookie
	version            string
	csrf               string
	host               bool
}

func (rig *runnerRig) do(c runnerCall) *httptest.ResponseRecorder {
	req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
	if c.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.peer != "" {
		req = req.WithContext(context.WithValue(req.Context(), peerKey{}, &peerConn{id: c.peer}))
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	if c.version != "" {
		req.Header.Set(runnerVersionHead, c.version)
	}
	if c.csrf != "" {
		req.Header.Set("X-Hand-CSRF", c.csrf)
	}
	if c.host {
		req.AddCookie(&http.Cookie{Name: cookieFor(rig.b.o.Base), Value: rig.b.token})
		req.Header.Set("X-Hand-CSRF", rig.b.token)
	}
	rec := httptest.NewRecorder()
	rig.b.ServeHTTP(rec, req)
	return rec
}

func (rig *runnerRig) link(t *testing.T) string {
	t.Helper()
	rec := rig.do(runnerCall{method: "POST", path: "/api/v1/runners/link", host: true})
	if rec.Code != http.StatusOK {
		t.Fatalf("link = %d: %s", rec.Code, rec.Body)
	}
	var env struct{ Data APIRunnerLink }
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(env.Data.Link, runnerHead) || env.Data.Host != peerIDOf('b') {
		t.Fatalf("link = %+v", env.Data)
	}
	_, code, _ := strings.Cut(env.Data.Link, "&c=")
	return code[:10]
}

func (rig *runnerRig) pair(code, name, version string, peer string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"code": code, "name": name, "version": version})
	return rig.do(runnerCall{method: "POST", path: "/api/v1/runner/pair", body: string(body), peer: peer})
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder, status int) string {
	t.Helper()
	var e APIErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || rec.Code != status {
		t.Fatalf("status %d (want %d), body %s", rec.Code, status, rec.Body)
	}
	return e.Error.Code
}

func (rig *runnerRig) paired(t *testing.T, name string) *http.Cookie {
	t.Helper()
	rec := rig.pair(rig.link(t), name, runnerBuild, rig.peer)
	if rec.Code != http.StatusOK {
		t.Fatalf("pair = %d: %s", rec.Code, rec.Body)
	}
	var env struct{ Data APIRunnerPaired }
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.CookieName != "hand_runner_"+rig.fleet || env.Data.Runner != name {
		t.Fatalf("paired = %+v", env.Data)
	}
	return &http.Cookie{Name: env.Data.CookieName, Value: env.Data.CookieValue}
}

func (rig *runnerRig) call(method, path, body string, c *http.Cookie) *httptest.ResponseRecorder {
	return rig.do(runnerCall{method: method, path: path, body: body, peer: rig.peer, cookie: c, version: runnerBuild})
}

func TestARunnerLinkWorksOnceAndNotAfterFiveMinutes(t *testing.T) {
	rig := newRunnerRig(t)
	code := rig.link(t)
	if rec := rig.pair(code, "laptop", runnerBuild, rig.peer); rec.Code != http.StatusOK {
		t.Fatalf("first redeem = %d: %s", rec.Code, rec.Body)
	}
	if got := errCode(t, rig.pair(code, "second", runnerBuild, rig.peer), pairFailure[pairUsed].status); got != "code_used" {
		t.Fatalf("used code = %q", got)
	}
	code = rig.link(t)
	*rig.now = rig.now.Add(pairLife + time.Second)
	if got := errCode(t, rig.pair(code, "late", runnerBuild, rig.peer), pairFailure[pairExpired].status); got != "code_expired" {
		t.Fatalf("expired code = %q", got)
	}
	if rs, err := rig.st.Runners(context.Background()); err != nil || len(rs) != 1 {
		t.Fatalf("runners = %+v, %v; only the first redeem pairs", rs, err)
	}
}

func TestACodeOfOneKindDoesNotPairTheOther(t *testing.T) {
	rig := newRunnerRig(t)
	runnerCode := rig.link(t)
	companionCode, _ := rig.b.mint(*rig.now, []string{rig.fleet})
	body, _ := json.Marshal(map[string]string{"code": runnerCode, "name": "Pixel"})
	rec := rig.do(runnerCall{method: "POST", path: "/api/v1/pair", body: string(body), peer: rig.peer})
	if got := errCode(t, rec, http.StatusForbidden); got != "wrong_kind" {
		t.Fatalf("runner code on /pair = %q", got)
	}
	if got := errCode(t, rig.pair(companionCode, "laptop", runnerBuild, rig.peer), http.StatusForbidden); got != "wrong_kind" {
		t.Fatalf("Companion code on /runner/pair = %q", got)
	}
	if rec := rig.pair(runnerCode, "laptop", runnerBuild, rig.peer); rec.Code != http.StatusOK {
		t.Fatalf("a wrong-kind try spent the runner code: %d %s", rec.Code, rec.Body)
	}
	if ds, err := rig.st.Devices(context.Background()); err != nil || len(ds) != 0 {
		t.Fatalf("companion devices = %+v, %v; the runner is not one", ds, err)
	}
}

func TestACompanionIsNotARunnerAndARunnerIsNotACompanion(t *testing.T) {
	rig := newRunnerRig(t)
	ctx := context.Background()
	secret := strings.Repeat("c", 64)
	d, err := rig.st.AddDevice(ctx, "Pixel", "iroh:"+rig.peer, rig.b.secretHash(secret), "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	phone := &http.Cookie{Name: companionCookieName(rig.fleet, false), Value: strings.Join([]string{itoa(d.ID), secret}, ".")}
	rec := rig.do(runnerCall{method: "GET", path: "/api/v1/runner/orders", peer: rig.peer, cookie: phone, version: runnerBuild})
	if got := errCode(t, rec, http.StatusForbidden); got != "wrong_kind" {
		t.Fatalf("Companion on a runner route = %q", got)
	}
	runner := rig.paired(t, "laptop")
	asPhone := &http.Cookie{Name: companionCookieName(rig.fleet, false), Value: runner.Value}
	rec = rig.do(runnerCall{method: "GET", path: "/api/v1/status", peer: rig.peer, cookie: asPhone})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("a runner's secret as a Companion cookie = %d: %s", rec.Code, rec.Body)
	}
	rec = rig.do(runnerCall{method: "GET", path: "/api/v1/status", peer: rig.peer, cookie: runner})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("the runner cookie on a Companion route = %d", rec.Code)
	}
	rec = rig.do(runnerCall{method: "GET", path: "/api/v1/runner/orders", host: true, version: runnerBuild})
	if got := errCode(t, rec, http.StatusForbidden); got != "forbidden" {
		t.Fatalf("host session on a runner route = %q", got)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestARunnerCookieWorksOnlyFromThePeerThatPairedWithIt(t *testing.T) {
	rig := newRunnerRig(t)
	cookie := rig.paired(t, "laptop")
	body := `{"items":[]}`
	if rec := rig.call("POST", "/api/v1/runner/batch", body, cookie); rec.Code != http.StatusOK {
		t.Fatalf("the paired peer = %d: %s", rec.Code, rec.Body)
	}
	other := rig.do(runnerCall{method: "POST", path: "/api/v1/runner/batch", body: body, peer: peerIDOf('c'), cookie: cookie, version: runnerBuild})
	if got := errCode(t, other, http.StatusForbidden); got != "forbidden" {
		t.Fatalf("another peer = %q", got)
	}
	none := rig.do(runnerCall{method: "POST", path: "/api/v1/runner/batch", body: body, cookie: cookie, version: runnerBuild})
	if got := errCode(t, none, http.StatusForbidden); got != "forbidden" {
		t.Fatalf("no peer = %q", got)
	}
	bare := rig.do(runnerCall{method: "POST", path: "/api/v1/runner/batch", body: body, peer: rig.peer, version: runnerBuild})
	if got := errCode(t, bare, http.StatusUnauthorized); got != "unauthorized" {
		t.Fatalf("no cookie = %q", got)
	}
	rs, _ := rig.st.Runners(context.Background())
	if _, _, _, err := rig.st.RemoveRunner(context.Background(), rs[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := errCode(t, rig.call("POST", "/api/v1/runner/batch", body, cookie), http.StatusForbidden); got != "revoked" {
		t.Fatalf("a removed runner = %q", got)
	}
}

func TestAnOrderResultIsKeptAndARepeatReturnsTheFirstAnswer(t *testing.T) {
	rig := newRunnerRig(t)
	cookie := rig.paired(t, "laptop")
	other := rig.paired(t, "desk")
	ctx := context.Background()
	rs, _ := rig.st.Runners(ctx)
	o, err := rig.st.EnqueueOrder(ctx, rs[0].ID, "ping", "{}")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/runner/orders/" + state.OrderRef(o.ID) + "/result"
	given := `{"created_at":"` + o.CreatedAt + `",`
	for _, body := range []string{`{"result":{}}`, `{"created_at":"2000-01-01T00:00:00Z","result":{}}`} {
		if got := errCode(t, rig.call("POST", path, body, cookie), http.StatusNotFound); got != "not_found" {
			t.Fatalf("body %s = %q", body, got)
		}
	}
	first := rig.call("POST", path, given+`"result":{"ok":true,"n":1}}`, cookie)
	var env struct{ Data APIRunnerResult }
	if err := json.Unmarshal(first.Body.Bytes(), &env); err != nil || first.Code != 200 || !env.Data.Recorded || string(env.Data.Result) != `{"ok":true,"n":1}` {
		t.Fatalf("first = %d %s", first.Code, first.Body)
	}
	again := rig.call("POST", path, given+`"result":{"ok":false,"n":2}}`, cookie)
	env = struct{ Data APIRunnerResult }{}
	if err := json.Unmarshal(again.Body.Bytes(), &env); err != nil || again.Code != 200 || env.Data.Recorded || string(env.Data.Result) != `{"ok":true,"n":1}` {
		t.Fatalf("repeat = %d %s", again.Code, again.Body)
	}
	if n := countEvents(t, rig.st, "runner.answered"); n != 1 {
		t.Fatalf("runner.answered events = %d, want 1", n)
	}
	if got := errCode(t, rig.call("POST", path, given+`"result":{}}`, other), http.StatusNotFound); got != "not_found" {
		t.Fatalf("another runner's order = %q", got)
	}
	for _, bad := range []string{`{}`, `{"result":[1]}`, `{"result":null}`, `{"result":{},"x":1}`, `[]`} {
		if rec := rig.call("POST", path, bad, cookie); rec.Code != http.StatusBadRequest {
			t.Errorf("body %s = %d, want 400", bad, rec.Code)
		}
	}
}

func countEvents(t *testing.T, st *state.Store, kind string) int {
	t.Helper()
	evs, err := st.RecentEventsOf(context.Background(), []string{kind}, 10_000)
	if err != nil {
		t.Fatal(err)
	}
	return len(evs)
}

func TestABatchMovesTheWatermarkOnceAndAGapIsRefusedWithTheHostsWatermark(t *testing.T) {
	rig := newRunnerRig(t)
	cookie := rig.paired(t, "laptop")
	post := func(body string) *httptest.ResponseRecorder {
		return rig.call("POST", "/api/v1/runner/batch", body, cookie)
	}
	read := func(rec *httptest.ResponseRecorder) APIRunnerBatch {
		t.Helper()
		var env struct{ Data APIRunnerBatch }
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || rec.Code != 200 {
			t.Fatalf("batch = %d %s", rec.Code, rec.Body)
		}
		return env.Data
	}
	first := `{"items":[{"seq":1,"kind":"event","name":"ready","detail":"up"},{"seq":2,"kind":"event","name":"Bad Name"}]}`
	got := read(post(first))
	if got.Through != 2 || got.Kept != 2 || got.Applied != 1 || len(got.Rejected) != 1 || got.Rejected[0].Seq != 2 {
		t.Fatalf("first = %+v", got)
	}
	before := countEvents(t, rig.st, "runner.event")
	got = read(post(first))
	if got.Through != 2 || got.Applied != 0 || len(got.Rejected) != 0 || countEvents(t, rig.st, "runner.event") != before {
		t.Fatalf("resend = %+v", got)
	}
	rec := post(`{"items":[{"seq":5,"kind":"event","name":"late"}]}`)
	if code := errCode(t, rec, http.StatusConflict); code != "gap" || rec.Header().Get(runnerThroughHead) != "2" {
		t.Fatalf("gap = %q, through %q", code, rec.Header().Get(runnerThroughHead))
	}
	got = read(post(`{"items":[]}`))
	if got.Through != 2 {
		t.Fatalf("an empty batch reports %+v", got)
	}
	got = read(post(`{"items":[{"seq":3,"kind":"event","name":"next"}]}`))
	if got.Through != 3 || got.Applied != 1 {
		t.Fatalf("continue = %+v", got)
	}
	for _, bad := range []string{`{"items":[],"x":1}`, `{"items":[{"seq":1,"kind":"event","extra":1}]}`, `[]`} {
		if rec := post(bad); rec.Code != http.StatusBadRequest {
			t.Errorf("body %s = %d, want 400", bad, rec.Code)
		}
	}
	var many bytes.Buffer
	many.WriteString(`{"items":[`)
	for i := 0; i <= state.MaxRunnerBatch; i++ {
		if i > 0 {
			many.WriteByte(',')
		}
		many.WriteString(`{"seq":4,"kind":"event","name":"x"}`)
	}
	many.WriteString(`]}`)
	if rec := post(many.String()); rec.Code != http.StatusBadRequest {
		t.Errorf("an oversize batch = %d, want 400", rec.Code)
	}
}

func TestAVersionMismatchFailsLoudlyOnPairingAndOnEveryRunnerRoute(t *testing.T) {
	rig := newRunnerRig(t)
	code := rig.link(t)
	rec := rig.pair(code, "laptop", "0.15.0+000000000000", rig.peer)
	if got := errCode(t, rec, http.StatusConflict); got != "needs_update" || !strings.Contains(rec.Body.String(), "run `hand update` on the older of the two, then run `hand runner join` again; an updated host needs a new `hand runner link` first") {
		t.Fatalf("pair mismatch = %q: %s", got, rec.Body)
	}
	cookie := &http.Cookie{}
	if rec := rig.pair(code, "laptop", runnerBuild, rig.peer); rec.Code != http.StatusOK {
		t.Fatalf("a version refusal spent the code: %d %s", rec.Code, rec.Body)
	} else {
		var env struct{ Data APIRunnerPaired }
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		cookie = &http.Cookie{Name: env.Data.CookieName, Value: env.Data.CookieValue}
	}
	for _, v := range []string{"", "0.15.0+000000000000"} {
		for _, rt := range [][2]string{{"POST", "/api/v1/runner/batch"}, {"GET", "/api/v1/runner/orders"}, {"POST", "/api/v1/runner/orders/o1/result"}} {
			rec := rig.do(runnerCall{method: rt[0], path: rt[1], body: `{"items":[]}`, peer: rig.peer, cookie: cookie, version: v})
			if got := errCode(t, rec, http.StatusConflict); got != "needs_update" || !strings.Contains(rec.Body.String(), "run `hand update` on the older of the two, then restart `hand runner run`") {
				t.Errorf("%s %s with version %q = %q: %s", rt[0], rt[1], v, got, rec.Body)
			}
		}
	}
	rs, _ := rig.st.Runners(context.Background())
	if rs[0].State == state.RunnerConnected {
		t.Fatal("a refused connection marked the runner connected")
	}
	if n := countEvents(t, rig.st, "runner.refused"); rs[0].Version != "0.15.0+000000000000" || n != 1 {
		t.Fatalf("the host records version %q and %d events for the refused build", rs[0].Version, n)
	}
}

func TestARunnerNameIsValidatedAndUnique(t *testing.T) {
	rig := newRunnerRig(t)
	rig.paired(t, "laptop")
	code := rig.link(t)
	if got := errCode(t, rig.pair(code, "laptop", runnerBuild, rig.peer), http.StatusConflict); got != "conflict" {
		t.Fatalf("duplicate = %q", got)
	}
	if got := errCode(t, rig.pair(code, "bad name!", runnerBuild, rig.peer), http.StatusBadRequest); got != "bad_name" {
		t.Fatalf("bad name = %q", got)
	}
	if rec := rig.pair(code, "desk", runnerBuild, rig.peer); rec.Code != http.StatusOK {
		t.Fatalf("a name refusal spent the code: %d %s", rec.Code, rec.Body)
	}
	if rec := rig.do(runnerCall{method: "POST", path: "/api/v1/runner/pair", body: `{"code":"x","name":"a","version":"v"}`}); rec.Code != http.StatusForbidden {
		t.Fatalf("pairing with no peer = %d", rec.Code)
	}
}

type syncWriter struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	head http.Header
}

func (w *syncWriter) Header() http.Header { return w.head }
func (w *syncWriter) WriteHeader(int)     {}
func (w *syncWriter) Flush()              {}
func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}
func (w *syncWriter) text() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func TestTheOrderStreamSaysHelloSendsOpenOrdersAndBeats(t *testing.T) {
	rig := newRunnerRig(t)
	cookie := rig.paired(t, "laptop")
	ctx := context.Background()
	rs, _ := rig.st.Runners(ctx)
	first, err := rig.st.EnqueueOrder(ctx, rs[0].ID, "ping", `{"n":1}`)
	if err != nil {
		t.Fatal(err)
	}
	reqCtx, cancel := context.WithCancel(context.WithValue(ctx, peerKey{}, &peerConn{id: rig.peer}))
	req := httptest.NewRequest("GET", "/api/v1/runner/orders", nil).WithContext(reqCtx)
	req.AddCookie(cookie)
	req.Header.Set(runnerVersionHead, runnerBuild)
	w := &syncWriter{head: http.Header{}}
	done := make(chan struct{})
	go func() { defer close(done); rig.b.ServeHTTP(w, req) }()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("no %s in the stream:\n%s", what, w.text())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitFor("hello", func() bool { return strings.Contains(w.text(), "event: hello") })
	waitFor("the open order", func() bool {
		return strings.Contains(w.text(), "event: order\ndata: {\"id\":\""+state.OrderRef(first.ID)+"\",\"kind\":\"ping\",\"body\":{\"n\":1}")
	})
	second, err := rig.st.EnqueueOrder(ctx, rs[0].ID, "roster", "{}")
	if err != nil {
		t.Fatal(err)
	}
	waitFor("the later order", func() bool { return strings.Contains(w.text(), `"id":"`+state.OrderRef(second.ID)+`"`) })
	waitFor("a beat", func() bool { return strings.Contains(w.text(), "event: beat") })
	if n := strings.Count(w.text(), `"id":"`+state.OrderRef(first.ID)+`"`); n != 1 {
		t.Fatalf("the first order was sent %d times on one connection", n)
	}
	got, err := rig.st.Runner(ctx, rs[0].ID)
	if err != nil || got.State != state.RunnerConnected || got.Version != runnerBuild {
		t.Fatalf("runner = %+v, %v", got, err)
	}
	beats := func(n int) {
		t.Helper()
		from := strings.Count(w.text(), "event: beat")
		waitFor("more beats", func() bool { return strings.Count(w.text(), "event: beat") >= from+n })
	}
	rig.later.Store(int64(state.RunnerSilentAfter))
	beats(2)
	held, err := rig.st.EnqueueOrder(ctx, rs[0].ID, "ping", "{}")
	if err != nil {
		t.Fatal(err)
	}
	beats(2)
	id := `"id":"` + state.OrderRef(held.ID) + `"`
	if strings.Contains(w.text(), id) {
		t.Fatalf("an order went to a runner that is unreachable:\n%s", w.text())
	}
	if rec := rig.call("POST", "/api/v1/runner/batch", `{"items":[]}`, cookie); rec.Code != http.StatusOK {
		t.Fatalf("beat = %d: %s", rec.Code, rec.Body)
	}
	waitFor("the held order", func() bool { return strings.Contains(w.text(), id) })
	cancel()
	<-done
}

func TestTheHostListsRunnersAndFlagsAVersionThatDiffers(t *testing.T) {
	rig := newRunnerRig(t)
	rig.paired(t, "laptop")
	rs, _ := rig.st.Runners(context.Background())
	if _, err := rig.st.SetRunnerState(context.Background(), rs[0].ID, state.RunnerConnected, "0.15.0+000000000000"); err != nil {
		t.Fatal(err)
	}
	rec := rig.do(runnerCall{method: "GET", path: "/api/v1/runners", host: true})
	var env struct{ Data APIRunners }
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || rec.Code != 200 || len(env.Data.Runners) != 1 {
		t.Fatalf("runners = %d %s", rec.Code, rec.Body)
	}
	if r := env.Data.Runners[0]; r.Name != "laptop" || r.State != state.RunnerConnected || !r.NeedsUpdate {
		t.Fatalf("runner = %+v", r)
	}
	runner := rig.paired(t, "desk")
	rec = rig.do(runnerCall{method: "GET", path: "/api/v1/runners", peer: rig.peer, cookie: runner, version: runnerBuild})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("a runner reading the runner list = %d", rec.Code)
	}
	rig.later.Store(int64(state.RunnerSilentAfter))
	rec = rig.do(runnerCall{method: "GET", path: "/api/v1/status", host: true})
	if !strings.Contains(rec.Body.String(), "needs update, not heard since") {
		t.Fatalf("Needs of a silent runner of another build = %d %s", rec.Code, rec.Body)
	}
}

func TestThePeerListenerAdmitsARunnerCookieOnlyOnRunnerRoutes(t *testing.T) {
	rig := newRunnerRig(t)
	cookie := rig.paired(t, "laptop")
	host := NewHost(HostOptions{
		Loopback: true,
		Resolve:  func(string) (string, error) { return "/home", nil },
		Open:     func(string, string) (http.Handler, io.Closer, error) { return rig.b, io.NopCloser(nil), nil },
	})
	p := NewPeer(host, "secret")
	serve := func(method, path, body string, c *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/"+rig.fleet+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(runnerVersionHead, runnerBuild)
		if c != nil {
			req.AddCookie(c)
		}
		conn := &peerConn{id: rig.peer, gone: make(chan struct{}), eof: make(chan struct{})}
		req = req.WithContext(context.WithValue(req.Context(), peerKey{}, conn))
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		return rec
	}
	if rec := serve("POST", "/api/v1/runner/batch", `{"items":[]}`, cookie); rec.Code != http.StatusOK {
		t.Fatalf("runner route with its cookie = %d: %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/v1/status", "/api/v1/events", "/api/v1/phone"} {
		if rec := serve("GET", path, "", cookie); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s with a runner cookie = %d, want 403", path, rec.Code)
		}
	}
	if rec := serve("POST", "/api/v1/runner/batch", `{"items":[]}`, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("runner route with no cookie = %d", rec.Code)
	}
	secret := strings.Repeat("d", 64)
	d, err := rig.st.AddDevice(context.Background(), "Pixel", "iroh:"+rig.peer, rig.b.secretHash(secret), "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	phone := &http.Cookie{Name: companionCookieName(rig.fleet, false), Value: itoa(d.ID) + "." + secret}
	if rec := serve("POST", "/api/v1/runner/batch", `{"items":[]}`, phone); rec.Code != http.StatusForbidden {
		t.Fatalf("a Companion cookie on a runner route = %d", rec.Code)
	}
	rs, _ := rig.st.Runners(context.Background())
	if _, _, _, err := rig.st.RemoveRunner(context.Background(), rs[0].ID); err != nil {
		t.Fatal(err)
	}
	rec := serve("POST", "/api/v1/runner/batch", `{"items":[]}`, cookie)
	var refusal APIErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &refusal); err != nil || refusal.Error.Code != "revoked" {
		t.Fatalf("a removed runner is told apart from a broken connection by the code revoked, got %q (%v)", rec.Body, err)
	}
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Header().Get("X-Hand-Error"), "no%20longer%20paired") || !strings.Contains(rec.Header().Get("X-Hand-Error"), "hand%20runner%20link") {
		t.Fatalf("a removed runner = %d, %q", rec.Code, rec.Header().Get("X-Hand-Error"))
	}
	code := rig.link(t)
	body, _ := json.Marshal(map[string]string{"code": code, "name": "desk", "version": runnerBuild})
	if rec := serve("POST", "/api/v1/runner/pair", string(body), nil); rec.Code != http.StatusOK {
		t.Fatalf("pairing through the peer listener = %d: %s", rec.Code, rec.Body)
	}
}

func TestABeatFromAnIdleRunnerChangesNothingThatAnyoneReloads(t *testing.T) {
	rig := newRunnerRig(t)
	cookie := rig.paired(t, "laptop")
	ctx := context.Background()
	rs, err := rig.st.Runners(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rig.st.SetRunnerState(ctx, rs[0].ID, state.RunnerConnected, runnerBuild); err != nil {
		t.Fatal(err)
	}
	read := func() (int64, int64, version, uint64, string) {
		t.Helper()
		events, err := rig.st.LastEventSeq(ctx)
		if err != nil {
			t.Fatal(err)
		}
		alerts, err := rig.st.LatestAlertSeq(ctx)
		if err != nil {
			t.Fatal(err)
		}
		v, _, err := rig.b.version(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rn, err := rig.st.Runner(ctx, rs[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		return events, alerts, v, rig.b.versions.gen, rn.LastSeen
	}
	machines := func() string {
		t.Helper()
		data, err := rig.b.apiStatusData(ctx)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(data.Machines)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	events, alerts, v, drops, seen := read()
	listed := machines()
	for range 3 {
		if rec := rig.call("POST", "/api/v1/runner/batch", `{"items":[]}`, cookie); rec.Code != http.StatusOK {
			t.Fatalf("beat = %d: %s", rec.Code, rec.Body)
		}
	}
	events2, alerts2, v2, drops2, seen2 := read()
	if events2 != events || alerts2 != alerts || v2 != v || drops2 != drops {
		t.Fatalf("a beat changed what boards reload on: events %d to %d, alerts %d to %d, cursor %+v to %+v, cache drops %d to %d", events, events2, alerts, alerts2, v, v2, drops, drops2)
	}
	if seen2 <= seen {
		t.Fatalf("a beat did not count as heard: %s then %s", seen, seen2)
	}
	if got := machines(); got != listed {
		t.Fatalf("a beat changed the machines in the status: %s then %s", listed, got)
	}
	rig.later.Store(int64(state.RunnerSilentAfter))
	events3, alerts3, v3, _, _ := read()
	if v3 == v || events3 != events || alerts3 != alerts {
		t.Fatalf("a silent runner must change the cursor and write nothing: events %d to %d, alerts %d to %d, cursor changed=%t", events, events3, alerts, alerts3, v3 != v)
	}
}

func TestAHostNamedLikeARunnerIsToldApart(t *testing.T) {
	runners := []state.Runner{{ID: 1, Name: "studio"}, {ID: 2, Name: "attic"}}
	for host, want := range map[string]string{"kiln": "kiln", "studio": "studio (host)"} {
		names := namedMachines(host, runners)
		if names[0] != want || names[1] != "studio" || names[2] != "attic" {
			t.Errorf("host %q is listed as %q beside %q and %q, want %q", host, names[0], names[1], names[2], want)
		}
	}
}
