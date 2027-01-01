package board

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/atqamz/hand/internal/inbox"
	"github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/sidecar"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transfer"
)

const (
	runnerPrefix       = apiPrefix + "/runner"
	runnerVersionHead  = "X-Hand-Version"
	runnerThroughHead  = "X-Hand-Through"
	runnerBatchBytes   = 1 << 20
	runnerPairBytes    = 4096
	runnerVersionLimit = 64
)

type RunnerProver interface {
	RunnerSession(r *http.Request) bool
	RunnerGone(r *http.Request) bool
}

type runnerSession struct {
	Runner state.Runner
	hash   string
}

type runnerKey struct{}

type APIRunnerLink struct {
	Link      string `json:"link"`
	ExpiresAt string `json:"expires_at"`
	Host      string `json:"host"`
}

type APIRunnerPaired struct {
	Runner      string `json:"runner"`
	Fleet       string `json:"fleet"`
	FleetName   string `json:"fleet_name"`
	CookieName  string `json:"cookie_name"`
	CookieValue string `json:"cookie_value"`
	Version     string `json:"version"`
}

type APIRunner struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Version     string `json:"version,omitempty"`
	LastSeen    string `json:"last_seen,omitempty"`
	Through     int64  `json:"through"`
	OpenOrders  int    `json:"open_orders"`
	NeedsUpdate bool   `json:"needs_update,omitempty"`
}

type APIMachine struct {
	Name        string `json:"name"`
	State       string `json:"state"`
	Working     int    `json:"working"`
	OpenOrders  int    `json:"open_orders"`
	LastSeen    string `json:"last_seen,omitempty"`
	NeedsUpdate bool   `json:"needs_update,omitempty"`
}

type APIRunners struct {
	Runners []APIRunner `json:"runners"`
	Host    string      `json:"host"`
}

type APIRunnerHello struct {
	Version int      `json:"version"`
	Host    string   `json:"host"`
	Fleet   APIFleet `json:"fleet"`
	Runner  string   `json:"runner"`
	Through int64    `json:"through"`
	BeatMS  int64    `json:"beat_ms"`
	Now     string   `json:"now"`
}

type APIRunnerOrder struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	Body      json.RawMessage `json:"body"`
	CreatedAt string          `json:"created_at"`
	AgeMS     int64           `json:"age_ms"`
	SinceMS   int64           `json:"since_ms"`
}

type APIRunnerResult struct {
	Order    string          `json:"order"`
	Recorded bool            `json:"recorded"`
	Result   json.RawMessage `json:"result"`
}

type APIRunnerRejected struct {
	Seq    int64  `json:"seq"`
	Reason string `json:"reason"`
}

type APIRunnerBatch struct {
	Through  int64               `json:"through"`
	Kept     int64               `json:"kept"`
	Applied  int                 `json:"applied"`
	Rejected []APIRunnerRejected `json:"rejected"`
}

type APIRunnerFile struct {
	State   string `json:"state"`
	Have    int64  `json:"have"`
	Why     string `json:"why,omitempty"`
	Damaged bool   `json:"damaged,omitempty"`
}

type apiRunnerBatchBody struct {
	Items []state.RunnerItem `json:"items"`
}

type apiRunnerResultBody struct {
	CreatedAt string          `json:"created_at"`
	Result    json.RawMessage `json:"result"`
}

func runnerCookieName(id string, https bool) string {
	name := runnerCookie
	if id != "" {
		name += "_" + id
	}
	if https {
		return hostCookie + name
	}
	return name
}

func (b *Board) runnerCookieFor(r *http.Request) string {
	return runnerCookieName(b.fleetID(), secure(r))
}

func runnerPath(path string) bool {
	return strings.HasPrefix(path, runnerPrefix+"/")
}

func (b *Board) build() string {
	if b.o.Version == "" {
		return "unknown"
	}
	return b.o.Version
}

func (b *Board) runnerIdentify(r *http.Request) (runnerSession, sessionFault) {
	c, err := r.Cookie(b.runnerCookieFor(r))
	if err != nil {
		return runnerSession{}, noSession
	}
	idText, secret, ok := strings.Cut(c.Value, ".")
	id, err := strconv.ParseInt(idText, 10, 64)
	if !ok || err != nil || id < 1 || len(secret) != 64 {
		return runnerSession{}, companionGone
	}
	hash := b.secretHash(secret)
	rn, login, ok, err := b.st.RunnerWithSecret(r.Context(), id, hash)
	if err != nil {
		return runnerSession{}, companionFailed
	}
	if !ok {
		return runnerSession{}, companionGone
	}
	if login == "" || subtle.ConstantTimeCompare([]byte(login), []byte(deviceLogin(r))) != 1 {
		return runnerSession{}, companionOther
	}
	return runnerSession{Runner: rn, hash: hash}, signedIn
}

func (b *Board) RunnerSession(r *http.Request) bool {
	_, fault := b.runnerIdentify(r)
	return fault == signedIn
}

func (b *Board) RunnerGone(r *http.Request) bool {
	_, fault := b.runnerIdentify(r)
	return fault == companionGone
}

func runnerGoneText() string {
	return "This runner is no longer paired with this fleet. Run `hand runner link` on the host, then `hand runner join` here."
}

func runnerRevoked(w http.ResponseWriter) {
	msg := runnerGoneText()
	w.Header().Set("X-Hand-Error", url.PathEscape(msg))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(APIErrorResponse{Error: APIError{Status: http.StatusForbidden, Code: "revoked", Message: msg}})
}

func runnerOf(ctx context.Context) runnerSession {
	s, _ := ctx.Value(runnerKey{}).(runnerSession)
	return s
}

func apiRunnerTakes(r *http.Request) (known, allowed bool) {
	p := strings.TrimPrefix(r.URL.Path, apiPrefix)
	method := r.Method
	if method == http.MethodHead {
		method = http.MethodGet
	}
	for _, rt := range apiRoutes {
		if !apiRouteMatch(rt.path, p) {
			continue
		}
		known = true
		if rt.method == method {
			allowed = true
		}
	}
	return known, allowed
}

func (b *Board) apiServeRunner(w http.ResponseWriter, r *http.Request) {
	if known, allowed := apiRunnerTakes(r); known && !allowed {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			b.apiUnknown(w, r)
			return
		}
		w.Header().Set("Allow", apiAllow(r))
		b.apiFail(w, http.StatusMethodNotAllowed, "method_not_allowed", "this runner route takes "+apiAllow(r))
		return
	}
	if peerOf(r) == nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "the runner routes answer only to a paired runner on the peer listener")
		return
	}
	rs, fault := b.runnerIdentify(r)
	if fault != signedIn {
		if _, host := b.session(r); host == signedIn {
			b.apiFail(w, http.StatusForbidden, "wrong_kind", "this is a runner route; a Companion or a host session cannot use it")
			return
		}
		switch fault {
		case companionGone:
			b.apiFail(w, http.StatusForbidden, "revoked", runnerGoneText())
		case companionFailed:
			b.apiFail(w, http.StatusInternalServerError, "internal", "the host could not read its runners; try again")
		case companionOther:
			b.apiFail(w, http.StatusForbidden, "forbidden", "this runner was paired on another connection; pair it again with `hand runner link` and `hand runner join`")
		default:
			b.apiFail(w, http.StatusUnauthorized, "unauthorized", "this request needs the runner's cookie")
		}
		return
	}
	if got := r.Header.Get(runnerVersionHead); got != b.build() {
		if saneRunnerVersion(got) {
			if err := b.st.RefusedRunner(r.Context(), rs.Runner.ID, got); err != nil {
				b.apiFailErr(w, err)
				return
			}
		}
		b.apiVersionMismatch(w, got, state.RunnerUpdate)
		return
	}
	if r.Method == http.MethodPost {
		if err := b.runnerSeen(r.Context(), rs, r); err != nil {
			b.apiFailErr(w, err)
			return
		}
	}
	r = r.WithContext(context.WithValue(r.Context(), runnerKey{}, rs))
	markAuthed(w)
	b.mux.ServeHTTP(w, r)
}

func saneRunnerVersion(v string) bool {
	return v != "" && len(v) <= runnerVersionLimit && !strings.ContainsFunc(v, func(c rune) bool { return !unicode.IsPrint(c) })
}

func (b *Board) apiVersionMismatch(w http.ResponseWriter, got, next string) {
	if !saneRunnerVersion(got) {
		got = "no version"
	}
	b.apiFail(w, http.StatusConflict, "needs_update", fmt.Sprintf("this runner is hand %s and the host is hand %s; %s", got, b.build(), next))
}

func (b *Board) apiRunnerPair(w http.ResponseWriter, r *http.Request) {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send the pairing request as application/json")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, runnerPairBytes+1))
	if err != nil || len(raw) > runnerPairBytes {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object under 4 KiB")
		return
	}
	var in map[string]*string
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&in); err != nil || len(in) != 3 || in["code"] == nil || in["name"] == nil || in["version"] == nil {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send a JSON object with exactly code, name and version, all strings")
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "send one JSON object with code, name and version")
		return
	}
	name := *in["name"]
	if !state.ValidRunnerName(name) {
		b.apiFail(w, http.StatusBadRequest, "bad_name", "a runner's name is 1 to 40 lowercase letters, digits, dashes or underscores")
		return
	}
	if got := *in["version"]; got != b.build() {
		b.apiVersionMismatch(w, got, "run `hand update` on the older of the two, then run `hand runner join` again; an updated host needs a new `hand runner link` first")
		return
	}
	ctx := r.Context()
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	if _, err := b.st.RunnerNamed(ctx, name); err == nil {
		b.apiFail(w, http.StatusConflict, "conflict", "a runner called "+name+" is already paired with this fleet; choose another name")
		return
	} else if !errors.Is(err, state.ErrNotFound) {
		b.apiFailErr(w, err)
		return
	}
	res, set := b.redeemKind(remote(r), *in["code"], kindRunner, b.now())
	if res != pairOK {
		x := pairFailure[res]
		b.apiFail(w, x.status, x.code, x.text)
		return
	}
	if !slices.Contains(set, b.fleetID()) {
		b.apiFail(w, http.StatusForbidden, "forbidden", "this pairing code does not name this fleet")
		return
	}
	secret := randomText(32)
	rn, err := b.st.AddRunner(context.WithoutCancel(ctx), name, deviceLogin(r), b.secretHash(secret))
	if err != nil {
		if errors.Is(err, state.ErrConflict) || errors.Is(err, state.ErrInvalid) || errors.Is(err, state.ErrNotFound) {
			b.apiFail(w, http.StatusConflict, "conflict", "the runner could not be paired and the code is spent; run `hand runner link` again")
			return
		}
		b.apiFailErr(w, err)
		return
	}
	b.apiOK(w, f, "", APIRunnerPaired{
		Runner:      rn.Name,
		Fleet:       f.ID,
		FleetName:   f.Name,
		CookieName:  runnerCookieName(f.ID, false),
		CookieValue: strconv.FormatInt(rn.Device, 10) + "." + secret,
		Version:     b.build(),
	})
}

func (b *Board) apiRunnerHostOnly(w http.ResponseWriter, r *http.Request) bool {
	if s, _ := r.Context().Value(sessionKey{}).(session); s.Device != nil {
		b.apiFail(w, http.StatusForbidden, "forbidden", "a paired Companion cannot manage runners; use the host's session")
		return false
	}
	return true
}

func (b *Board) apiRunnersLink(w http.ResponseWriter, r *http.Request) {
	if !b.apiCSRF(w, r) || !b.apiRunnerHostOnly(w, r) {
		return
	}
	var in struct{}
	if !b.apiObjectStrict(w, r, &in, "send nothing, or an empty JSON object", true) {
		return
	}
	st := b.irohStatus()
	if st.State != sidecar.Ready || st.ID == "" || st.Relay == "" || st.Relay == "none" {
		b.apiFail(w, http.StatusConflict, "conflict", "Runner access over iroh is not ready with a relay, so a runner cannot reach this host yet. Start the Board with `--iroh`.")
		return
	}
	if _, err := runnerLink(st.ID, st.Relay, b.fleetID(), "K7QM3XRD2P"); err != nil {
		b.apiFail(w, http.StatusInternalServerError, "internal", "This host cannot show a pairing link: its iroh relay address does not fit one.")
		return
	}
	f, err := b.st.Fleet(r.Context())
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	code, until := b.mintKind(b.now(), kindRunner, []string{b.fleetID()})
	link, err := runnerLink(st.ID, st.Relay, b.fleetID(), code)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiOK(w, f, "", APIRunnerLink{Link: link, ExpiresAt: apiClock(until), Host: st.ID})
}

func RunnersData(ctx context.Context, st *state.Store, build, host string) (APIRunners, error) {
	list, err := st.Runners(ctx)
	if err != nil {
		return APIRunners{}, err
	}
	out := APIRunners{Runners: make([]APIRunner, 0, len(list)), Host: host}
	for _, rn := range list {
		orders, err := st.OpenOrders(ctx, rn.ID)
		if err != nil {
			return APIRunners{}, err
		}
		out.Runners = append(out.Runners, APIRunner{
			ID:          rn.ID,
			Name:        rn.Name,
			State:       rn.State,
			Version:     rn.Version,
			LastSeen:    rn.LastSeen,
			Through:     rn.Through,
			OpenOrders:  len(orders),
			NeedsUpdate: rn.Version != "" && rn.Version != build,
		})
	}
	return out, nil
}

func hostName() string {
	name, _ := os.Hostname()
	return name
}

func (b *Board) machineNames(ctx context.Context) (map[int64]string, error) {
	runners, err := b.st.Runners(ctx)
	if err != nil || len(runners) == 0 {
		return nil, err
	}
	return namedMachines(hostName(), runners), nil
}

func namedMachines(host string, runners []state.Runner) map[int64]string {
	names := map[int64]string{0: host}
	for _, rn := range runners {
		names[rn.ID] = rn.Name
		if rn.Name == host {
			names[0] = host + " (host)"
		}
	}
	return names
}

func (b *Board) apiMachines(ctx context.Context) ([]APIMachine, error) {
	runners, err := RunnersData(ctx, b.st, b.build(), "")
	if err != nil || len(runners.Runners) == 0 {
		return nil, err
	}
	live, err := b.st.LiveAttempts(ctx)
	if err != nil {
		return nil, err
	}
	names, err := b.machineNames(ctx)
	if err != nil {
		return nil, err
	}
	working := map[int64]int{}
	for _, a := range live {
		working[a.RunnerID]++
	}
	out := []APIMachine{{Name: names[0], State: state.RunnerConnected, Working: working[0]}}
	for _, rn := range runners.Runners {
		m := APIMachine{Name: rn.Name, State: rn.State, Working: working[rn.ID], OpenOrders: rn.OpenOrders, NeedsUpdate: rn.NeedsUpdate}
		if rn.State == state.RunnerUnreachable {
			m.LastSeen = rn.LastSeen
		}
		out = append(out, m)
	}
	return out, nil
}

func (b *Board) apiRunners(w http.ResponseWriter, r *http.Request) {
	if !b.apiRunnerHostOnly(w, r) {
		return
	}
	f, since, ok := b.apiSince(w, r)
	if !ok {
		return
	}
	v, err := RunnersData(r.Context(), b.st, b.build(), b.irohStatus().ID)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.apiOK(w, f, since, v)
}

func (b *Board) runnerSeen(ctx context.Context, rs runnerSession, r *http.Request) error {
	_, err := b.st.SetRunnerState(ctx, rs.Runner.ID, state.RunnerConnected, r.Header.Get(runnerVersionHead))
	return err
}

func (b *Board) orderAge(o state.Order) time.Duration {
	age := b.st.Age(o.CreatedAt)
	if given, ok := b.ordered.Load(o.ID); ok {
		age = max(age, b.clock().Longest(given.(runner.Moment)))
	}
	return age
}

func orderEvent(o state.Order, since, age time.Duration) APIRunnerOrder {
	body := json.RawMessage(o.Body)
	if !json.Valid(body) {
		body = json.RawMessage("{}")
	}
	return APIRunnerOrder{ID: state.OrderRef(o.ID), Kind: o.Kind, Body: body, CreatedAt: o.CreatedAt, AgeMS: age.Milliseconds(), SinceMS: since.Milliseconds()}
}

func (b *Board) apiRunnerOrders(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := b.untilStop(r.Context())
	defer cancel()
	rs := runnerOf(ctx)
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	if b.runnerSeen(ctx, rs, r) != nil {
		return
	}
	deadline := func() { _ = rc.SetWriteDeadline(time.Now().Add(2 * b.o.Beat)) }
	write := func(name string, data any) error {
		deadline()
		raw, err := json.Marshal(data)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, raw)
		return err
	}
	greeted := b.clock()
	hello := APIRunnerHello{Version: apiVersion, Host: b.build(), Fleet: APIFleet{ID: f.ID, Name: f.Name}, Runner: rs.Runner.Name, Through: rs.Runner.Through, BeatMS: b.o.Beat.Milliseconds(), Now: b.now().UTC().Format(time.RFC3339Nano)}
	if write("hello", hello) != nil || rc.Flush() != nil {
		return
	}
	tick := time.NewTicker(b.o.Tick)
	defer tick.Stop()
	signIns := make(chan string, 1)
	b.signIns.streams.Store(rs.Runner.ID, signIns)
	defer b.signIns.streams.CompareAndDelete(rs.Runner.ID, signIns)
	sent := map[int64]bool{}
	wrote := time.Now()
	for {
		rn, _, ok, err := b.st.RunnerWithSecret(ctx, rs.Runner.Device, rs.hash)
		if err != nil || !ok {
			return
		}
		orders, err := b.st.OpenOrders(ctx, rs.Runner.ID)
		if err != nil {
			return
		}
		for _, o := range orders {
			if sent[o.ID] || rn.State == state.RunnerUnreachable {
				continue
			}
			since := b.clock().Shortest(greeted)
			if write("order", orderEvent(o, since, b.orderAge(o))) != nil {
				return
			}
			sent[o.ID] = true
			wrote = time.Now()
		}
		if rc.Flush() != nil {
			return
		}
		if time.Since(wrote) >= b.o.Beat {
			deadline()
			if _, err := io.WriteString(w, "event: beat\ndata:\n\n"); err != nil || rc.Flush() != nil {
				return
			}
			wrote = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case id := <-signIns:
			if write("sign-in", machineSignInID{id}) != nil {
				return
			}
			wrote = time.Now()
		case <-tick.C:
		}
	}
}

func (b *Board) apiRunnerResult(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rs := runnerOf(ctx)
	id, err := pathID(r, "o")
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	const bad = "send one JSON object with result, itself a JSON object"
	var in apiRunnerResultBody
	if !b.apiObjectStrict(w, r, &in, bad, true) {
		return
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(in.Result, &obj) != nil || obj == nil {
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return
	}
	var compact bytes.Buffer
	if json.Compact(&compact, in.Result) != nil || compact.Len() > state.MaxOrderAnswer {
		b.apiFail(w, http.StatusBadRequest, "bad_request", fmt.Sprintf("a result is under %d bytes", state.MaxOrderAnswer))
		return
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	o, first, err := b.st.AnswerOrder(ctx, rs.Runner.ID, id, in.CreatedAt, compact.String())
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.ordered.Delete(o.ID)
	b.apiOK(w, f, "", APIRunnerResult{Order: state.OrderRef(o.ID), Recorded: first, Result: json.RawMessage(o.Answer)})
}

func (b *Board) apiRunnerAttached(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "o")
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	o, err := b.st.Order(ctx, runnerOf(ctx).Runner.ID, id)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	offset, oerr := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	n, nerr := strconv.Atoi(r.PathValue("n"))
	var start runner.StartOrder
	if o.Kind != "attempt.start" || o.Answered() || json.Unmarshal([]byte(o.Body), &start) != nil || nerr != nil || n < 1 || n > len(start.Files) {
		b.apiFail(w, http.StatusNotFound, "not_found", "this order has no such attached file, or it is already answered")
		return
	}
	named := start.Files[n-1]
	if oerr != nil || offset < 0 || offset >= named.Size || !inbox.Stored.MatchString(named.Name) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "name an offset inside the file")
		return
	}
	f, err := transfer.Open(b.o.Home, inbox.Folder+"/"+named.Name)
	if errors.Is(err, transfer.ErrRefused) {
		b.apiFail(w, http.StatusGone, "gone", transfer.Reason(err))
		return
	}
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	same := err == nil && info.Size() == named.Size
	if same && offset == 0 {
		sum, _, err := transfer.Read(f, state.MaxReportFile, io.Discard)
		if err != nil && !errors.Is(err, transfer.ErrRefused) {
			b.apiFailErr(w, err)
			return
		}
		same = err == nil && sum == named.SHA256
	}
	if !same {
		b.apiFail(w, http.StatusGone, "gone", "it changed on the host after the start was given")
		return
	}
	piece := make([]byte, min(transfer.Piece, named.Size-offset))
	if _, err := f.ReadAt(piece, offset); err != nil {
		b.apiFailErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(piece)
}

var goneFiles = map[string]string{
	"missing": "the runner no longer has the copy that it kept of the file",
	"damaged": "its copy arrived damaged twice",
}

func (b *Board) apiRunnerFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rs := runnerOf(ctx)
	q := r.URL.Query()
	attempt, aerr := strconv.ParseInt(strings.TrimPrefix(q.Get("attempt"), "a"), 10, 64)
	offset, oerr := strconv.ParseInt(q.Get("offset"), 10, 64)
	sum, gone := q.Get("sha256"), q.Get("gone")
	if aerr != nil || oerr != nil || offset < 0 || gone != "" && goneFiles[gone] == "" {
		b.apiFail(w, http.StatusBadRequest, "bad_request", "name the attempt, the sha256 and the offset of the piece")
		return
	}
	piece, err := io.ReadAll(io.LimitReader(r.Body, transfer.Piece+1))
	if err != nil || len(piece) > transfer.Piece {
		b.apiFail(w, http.StatusRequestEntityTooLarge, "too_large", "a piece of a file is at most 256 KiB")
		return
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	b.filesMu.Lock()
	defer b.filesMu.Unlock()
	file, err := b.st.RunnerFile(ctx, rs.Runner.ID, attempt, sum)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	out := APIRunnerFile{State: file.State, Why: file.Why}
	if file.State != state.FileWaiting {
		b.apiOK(w, f, "", out)
		return
	}
	dir, name := path.Split(file.Place)
	why := goneFiles[gone]
	if why != "" {
		err = transfer.Drop(b.o.Home, dir, sum)
	} else if out.Have, err = transfer.Append(b.o.Home, dir, sum, file.Size, offset, bytes.NewReader(piece)); err == nil && out.Have == file.Size {
		err = transfer.Finish(b.o.Home, dir, name, sum, file.Size)
		switch {
		case errors.Is(err, transfer.ErrDamaged):
			b.apiOK(w, f, "", APIRunnerFile{State: file.State, Damaged: true})
			return
		case errors.Is(err, transfer.ErrExists):
			why, err = "another file already lies in its place on the host", nil
		}
	}
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	if why == "" && out.Have < file.Size {
		b.apiOK(w, f, "", out)
		return
	}
	if _, err := b.st.SettleFile(ctx, attempt, sum, why); err != nil {
		b.apiFailErr(w, err)
		return
	}
	out.State, out.Why = state.FileArrived, why
	if why != "" {
		out.State = state.FileLeftOut
	}
	b.apiOK(w, f, "", out)
}

func (b *Board) apiRunnerBatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rs := runnerOf(ctx)
	const bad = "send one JSON object with items, a list of at most 500 items"
	raw, err := io.ReadAll(io.LimitReader(r.Body, runnerBatchBytes+1))
	if err != nil || len(raw) > runnerBatchBytes {
		b.apiFail(w, http.StatusRequestEntityTooLarge, "too_large", "a batch is under 1 MiB")
		return
	}
	var in apiRunnerBatchBody
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || len(in.Items) > state.MaxRunnerBatch {
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		b.apiFail(w, http.StatusBadRequest, "bad_request", bad)
		return
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	if len(in.Items) == 0 {
		keepCaches(w)
		b.apiOK(w, f, "", APIRunnerBatch{Through: rs.Runner.Through, Kept: rs.Runner.Through, Rejected: []APIRunnerRejected{}})
		return
	}
	res, err := b.st.ApplyRunnerBatch(ctx, rs.Runner.ID, in.Items)
	if errors.Is(err, state.ErrGap) {
		w.Header().Set(runnerThroughHead, strconv.FormatInt(res.Through, 10))
		b.apiFail(w, http.StatusConflict, "gap", fmt.Sprintf("the host holds this runner's batches through %d and kept %d; send from %d on", res.Through, res.Kept, res.Through+1))
		return
	}
	if err != nil {
		b.apiFailErr(w, err)
		return
	}
	out := APIRunnerBatch{Through: res.Through, Kept: res.Kept, Applied: res.Applied, Rejected: make([]APIRunnerRejected, 0, len(res.Rejected))}
	for _, x := range res.Rejected {
		out.Rejected = append(out.Rejected, APIRunnerRejected{Seq: x.Seq, Reason: x.Reason})
	}
	b.apiOK(w, f, "", out)
}
