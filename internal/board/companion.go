package board

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/sidecar"
	"github.com/atqamz/hand/internal/state"
)

const (
	pairLife      = 5 * time.Minute
	pairKeep      = time.Hour
	pairFails     = 10
	addrFails     = 5
	addrWindow    = time.Minute
	companionLife = 90 * 24 * time.Hour
	codeChars     = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	hostCookie    = "__Host-"
	companionName = "hand_phone"
	pairWait      = 20 * time.Second
	appLinkMax    = 213
	appLinkHead   = "handboard://c#"
	runnerHead    = "handboard://r#"
	kindRunner    = "runner"
	runnerCookie  = "hand_runner"
	appCodeLen    = 10
)

var (
	errAppLink = errors.New("this fleet cannot show a pairing link")
	appIDre    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	appCodeRe  = regexp.MustCompile(`^[` + codeChars + `]{10}$`)
	appNameRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)
	appRelayRe = regexp.MustCompile(`^https://([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*\.?)(:([1-9][0-9]{0,4}))?/?$`)
)

type pairCode struct {
	until  time.Time
	used   bool
	fleets []string
	kind   string
}

type Redeemed struct {
	mu                         sync.Mutex
	fleets                     []string
	done                       map[string]bool
	secret, name, login, label string
}

type Paired struct {
	ID, Name string
	Device   int64
}

type Pairer interface {
	PairCompanion(ctx context.Context, r *Redeemed) (Paired, error)
}

type pairKey struct{}

type hostKey struct{}

var errNotInCode = errors.New("this pairing code does not name this fleet")

func (r *Redeemed) take(id string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Contains(r.fleets, id) || r.done[id] {
		return false
	}
	if r.done == nil {
		r.done = map[string]bool{}
	}
	r.done[id] = true
	return true
}

type burst struct {
	n     int
	since time.Time
}

type companions struct {
	mu    sync.Mutex
	codes map[string]pairCode
	fails int
	tries map[string]burst
	seen  map[int64]time.Time
	asked map[int64]time.Time
}

type pairResult int

const (
	pairOK pairResult = iota
	pairWrong
	pairExpired
	pairUsed
	pairBurned
	pairBlocked
	pairKind
)

type session struct {
	Device *state.Device
	CSRF   string
	hash   string
}

type sessionKey struct{}

type sessionFault int

const (
	signedIn sessionFault = iota
	noSession
	companionGone
	companionOther
	companionFailed
)

func (b *Board) mac(what string) string {
	m := hmac.New(sha256.New, []byte(b.token))
	m.Write([]byte(what))
	return hex.EncodeToString(m.Sum(nil))
}

func (b *Board) secretHash(secret string) string { return b.mac("device:" + secret) }

func (b *Board) deviceCSRF(secret string) string { return b.mac("csrf:" + secret)[:32] }

func proxied(r *http.Request) bool {
	return len(r.Header.Values("X-Forwarded-For")) > 0 || len(r.Header.Values("Forwarded")) > 0
}

func forwarded(r *http.Request) bool { return peerOf(r) != nil || proxied(r) }

func viaFunnel(r *http.Request) bool { return r.Header.Get("Tailscale-Funnel-Request") != "" }

const funnelRefusal = "This board does not answer the public internet. Turn Tailscale Funnel off for it, for example with `tailscale funnel reset`."

func secure(r *http.Request) bool { return r.Header.Get("X-Forwarded-Proto") == "https" }

func (b *Board) fleetID() string { return strings.TrimPrefix(b.o.Base, "/") }

func companionCookieName(id string, https bool) string {
	name := companionName
	if id != "" {
		name += "_" + id
	}
	if https {
		return hostCookie + name
	}
	return name
}

func (b *Board) companionCookie(r *http.Request) string {
	return companionCookieName(b.fleetID(), secure(r))
}

func deviceLogin(r *http.Request) string {
	if c := peerOf(r); c != nil {
		return c.login()
	}
	return ""
}

func remote(r *http.Request) string {
	if c := peerOf(r); c != nil {
		return c.addr()
	}
	chain := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
	if last := strings.TrimSpace(chain[strings.LastIndex(chain, ",")+1:]); last != "" {
		return "addr:" + last
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return "addr:" + host
	}
	return "addr:" + r.RemoteAddr
}

func (b *Board) session(r *http.Request) (session, sessionFault) {
	s, fault := b.identify(r)
	if fault == signedIn && s.Device != nil {
		b.companions.mu.Lock()
		b.companions.seen[s.Device.ID] = b.now()
		b.companions.mu.Unlock()
	}
	return s, fault
}

func (b *Board) CompanionSession(r *http.Request) bool {
	_, fault := b.companionIdentify(r)
	return fault == signedIn
}

func (b *Board) CompanionGone(r *http.Request) bool {
	_, fault := b.companionIdentify(r)
	return fault == companionGone
}

func (b *Board) identify(r *http.Request) (session, sessionFault) {
	if c, err := r.Cookie(cookieFor(b.o.Base)); err == nil && peerOf(r) == nil && b.valid(c.Value) {
		return session{CSRF: b.token}, signedIn
	}
	return b.companionIdentify(r)
}

func (b *Board) companionIdentify(r *http.Request) (session, sessionFault) {
	c, err := r.Cookie(b.companionCookie(r))
	if err != nil {
		return session{}, noSession
	}
	idText, secret, ok := strings.Cut(c.Value, ".")
	id, err := strconv.ParseInt(idText, 10, 64)
	if !ok || err != nil || id < 1 || len(secret) != 64 {
		return session{}, companionGone
	}
	hash := b.secretHash(secret)
	d, ok, err := b.st.DeviceWithSecret(r.Context(), id, hash)
	if err != nil {
		return session{}, companionFailed
	}
	if !ok {
		return session{}, companionGone
	}
	if b.lapsed(d) {
		return session{}, companionGone
	}
	if d.Login != "" && subtle.ConstantTimeCompare([]byte(d.Login), []byte(deviceLogin(r))) != 1 {
		return session{}, companionOther
	}
	return session{Device: &d, CSRF: b.deviceCSRF(secret), hash: hash}, signedIn
}

func sessionFaults(f sessionFault, viaProxy bool) string {
	switch {
	case f == companionGone || f == companionFailed:
		return "This Companion is no longer paired with this fleet. Pair it again from the Hand window on the host, on its Companion page."
	case f == companionOther:
		return "This Companion was paired on another connection, or reached the Board another way. Open the address it was paired with, or pair it again from the Hand window on the host."
	case viaProxy:
		return "Pair this Companion first: open the Companion page of the Hand window on the host and show a pairing code."
	}
	return "This browser has no login for this fleet, and no command signs one in. Use the Hand window, or pair a Companion on its Companion page."
}

func (b *Board) closePeers(devices ...state.Device) {
	if b.o.ClosePeer == nil {
		return
	}
	for _, d := range devices {
		if id, ok := strings.CutPrefix(d.Login, "iroh:"); ok {
			b.o.ClosePeer(id)
		}
	}
}

func (b *Board) lapsed(d state.Device) bool { return b.now().After(d.PairedAt.Add(companionLife)) }

func (b *Board) csrf(ctx context.Context) string {
	s, _ := ctx.Value(sessionKey{}).(session)
	return s.CSRF
}

func (b *Board) stillSignedIn(ctx context.Context) bool {
	s, _ := ctx.Value(sessionKey{}).(session)
	if s.Device == nil {
		return true
	}
	d, ok, err := b.st.DeviceWithSecret(ctx, s.Device.ID, s.hash)
	return err == nil && ok && !b.lapsed(d)
}

func randomText(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func newCode() string {
	buf := make([]byte, 10)
	_, _ = rand.Read(buf)
	for i, c := range buf {
		buf[i] = codeChars[c&31]
	}
	return string(buf[:5]) + "-" + string(buf[5:])
}

func normCode(s string) string {
	if len(s) > 32 {
		return ""
	}
	s = strings.ToUpper(strings.NewReplacer("-", "", " ", "", "O", "0", "o", "0", "I", "1", "i", "1", "L", "1", "l", "1").Replace(s))
	if len(s) != 10 {
		return ""
	}
	return s[:5] + "-" + s[5:]
}

func (b *Board) mint(now time.Time, fleets []string) (string, time.Time) {
	return b.mintKind(now, "", fleets)
}

func (b *Board) mintKind(now time.Time, kind string, fleets []string) (string, time.Time) {
	code, until := newCode(), now.Add(pairLife)
	b.companions.mu.Lock()
	defer b.companions.mu.Unlock()
	b.companions.prune(now)
	for c, v := range b.companions.codes {
		if v.kind == kind && !v.used && !now.After(v.until) {
			delete(b.companions.codes, c)
		}
	}
	b.companions.codes[code] = pairCode{until: until, fleets: slices.Clone(fleets), kind: kind}
	return code, until
}

func (b *Board) showing(now time.Time) (string, pairCode, bool) {
	b.companions.mu.Lock()
	defer b.companions.mu.Unlock()
	var code string
	var live pairCode
	for c, v := range b.companions.codes {
		if v.kind == "" && !v.used && !now.After(v.until) && (code == "" || v.until.After(live.until)) {
			code, live = c, v
		}
	}
	return code, live, code != ""
}

func (p *companions) prune(now time.Time) {
	for c, v := range p.codes {
		if now.After(v.until.Add(pairKeep)) {
			delete(p.codes, c)
		}
	}
	for a, v := range p.tries {
		if now.Sub(v.since) >= addrWindow {
			delete(p.tries, a)
		}
	}
}

func (p *companions) burn() {
	clear(p.codes)
	clear(p.tries)
	p.fails = 0
}

func (b *Board) redeem(addr, typed string, now time.Time) (pairResult, []string) {
	return b.redeemKind(addr, typed, "", now)
}

func (b *Board) redeemKind(addr, typed, kind string, now time.Time) (pairResult, []string) {
	p := &b.companions
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prune(now)
	if len(p.codes) == 0 {
		return pairWrong, nil
	}
	if t := p.tries[addr]; t.n >= addrFails {
		return pairBlocked, nil
	}
	want := normCode(typed)
	var hit string
	for c := range p.codes {
		if subtle.ConstantTimeCompare([]byte(c), []byte(want)) == 1 {
			hit = c
		}
	}
	entry, found := p.codes[hit]
	live := found && !entry.used && !now.After(entry.until)
	if live && entry.kind == kind {
		entry.used = true
		p.codes[hit] = entry
		p.fails = 0
		delete(p.tries, addr)
		return pairOK, slices.Clone(entry.fleets)
	}
	t := p.tries[addr]
	if t.n == 0 {
		t.since = now
	}
	t.n++
	p.tries[addr] = t
	if p.fails++; p.fails >= pairFails {
		p.burn()
		return pairBurned, nil
	}
	switch {
	case !found:
		return pairWrong, nil
	case entry.used:
		return pairUsed, nil
	case live:
		return pairKind, nil
	}
	return pairExpired, nil
}

type fleetChoice struct {
	ID, Name        string
	Current, Ticked bool
}

func (b *Board) pairFleets(ctx context.Context) []railLink { return capRail(b.hostFleets(ctx)) }

func (b *Board) pairChoices(ctx context.Context, set []string) []fleetChoice {
	list := b.pairFleets(ctx)
	if len(list) < 2 {
		return nil
	}
	out := make([]fleetChoice, len(list))
	for i, l := range list {
		out[i] = fleetChoice{ID: l.ID, Name: l.Name, Current: l.Current, Ticked: l.Current || slices.Contains(set, l.ID)}
	}
	slices.SortStableFunc(out, func(x, y fleetChoice) int {
		switch {
		case x.Current == y.Current:
			return 0
		case x.Current:
			return -1
		}
		return 1
	})
	return out
}

type irohInfo struct{ Tone, State, Text, ID string }

func irohView(st sidecar.Status) *irohInfo {
	switch st.State {
	case sidecar.Ready:
		if st.Relay == "none" {
			return &irohInfo{Tone: "wait", State: "no relay", ID: st.ID, Text: "running, but it reached no relay, so a Companion elsewhere cannot dial it."}
		}
		return &irohInfo{Tone: "pass", State: "ready", ID: st.ID, Text: "online. The Companion can pair with this host."}
	case sidecar.Starting:
		text := "starting."
		if st.Reason != "" {
			text = "restarting after: " + Scrub(st.Reason) + "."
		}
		return &irohInfo{Tone: "wait", State: "starting", Text: text}
	case sidecar.Failed:
		return &irohInfo{Tone: "fail", State: "failed", Text: Scrub(st.Reason) + "."}
	}
	return nil
}

func (b *Board) chosenFleetsFrom(ctx context.Context, ids []string) ([]string, bool) {
	own := b.fleetID()
	offered := map[string]bool{}
	for _, l := range b.pairFleets(ctx) {
		offered[l.ID] = true
	}
	set := []string{own}
	for _, id := range ids {
		if id == own || slices.Contains(set, id) {
			continue
		}
		if !offered[id] {
			return nil, false
		}
		set = append(set, id)
	}
	return set, true
}

func joined(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func (b *Board) fleetNames(ctx context.Context, set []string) []string {
	byID := map[string]string{}
	for _, l := range b.hostFleets(ctx) {
		byID[l.ID] = l.Name
	}
	names := make([]string, 0, len(set))
	for _, id := range set {
		names = append(names, byID[id])
	}
	return names
}

var pairFailure = map[pairResult]struct {
	status     int
	code, text string
}{
	pairWrong:   {http.StatusForbidden, "wrong_code", "That code is not right. Check the link, or show a new link in the Hand window on the host."},
	pairExpired: {http.StatusForbidden, "code_expired", "That code has expired. A code works for 5 minutes. Show a new link in the Hand window on the host."},
	pairUsed:    {http.StatusForbidden, "code_used", "That code was already used. A code works once. Show a new link in the Hand window on the host."},
	pairBurned:  {http.StatusForbidden, "codes_cancelled", "Too many wrong codes. Every code was cancelled. Show a new link in the Hand window on the host."},
	pairBlocked: {http.StatusTooManyRequests, "rate_limited", "Too many wrong codes from this Companion. Wait a minute, then try again."},
	pairKind:    {http.StatusForbidden, "wrong_kind", "That code is for another kind of device. A Companion pairs with the link on the Companion page of the Hand window; a runner pairs with `hand runner link` on the host."},
}

func (b *Board) pairFleet(ctx context.Context, rd *Redeemed, id string) (Paired, error) {
	if id == b.fleetID() {
		return b.PairCompanion(ctx, rd)
	}
	if grant, ok := ctx.Value(pairKey{}).(func(context.Context, *Redeemed, string) (Paired, error)); ok {
		return grant(ctx, rd, id)
	}
	return Paired{}, errors.New("this board cannot reach another fleet")
}

func (b *Board) PairCompanion(ctx context.Context, rd *Redeemed) (Paired, error) {
	id := b.fleetID()
	if !rd.take(id) {
		return Paired{}, errNotInCode
	}
	f, err := b.st.Fleet(ctx)
	if err != nil {
		return Paired{}, err
	}
	d, err := b.st.AddDevice(ctx, rd.name, rd.login, b.secretHash(rd.secret), rd.label)
	if err != nil {
		return Paired{}, err
	}
	return Paired{ID: id, Name: f.Name, Device: d.ID}, nil
}

func (b *Board) pairSet(r *http.Request, set []string, name string) (*Redeemed, []Paired, error) {
	rd := &Redeemed{fleets: set, done: map[string]bool{}, secret: randomText(32), name: name, login: deviceLogin(r), label: randomText(state.PhoneLabelLen / 2)}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), pairWait)
	defer cancel()
	var paired []Paired
	var failed error
	for _, id := range set {
		p, err := b.pairFleet(ctx, rd, id)
		if err == nil && p.ID != id {
			err = errNotInCode
		}
		if err != nil {
			failed = err
			continue
		}
		paired = append(paired, p)
	}
	return rd, paired, failed
}

func appLink(endpoint, relay, fleet, code, name string) (string, error) {
	return pairLink(appLinkHead, endpoint, relay, fleet, code, name)
}

func runnerLink(endpoint, relay, fleet, code string) (string, error) {
	return pairLink(runnerHead, endpoint, relay, fleet, code, "")
}

func pairLink(head, endpoint, relay, fleet, code, name string) (string, error) {
	code = strings.ReplaceAll(code, "-", "")
	if !appIDre.MatchString(endpoint) || !state.FleetID.MatchString(fleet) || len(code) != appCodeLen || !appCodeRe.MatchString(code) {
		return "", errAppLink
	}
	link := head + "v=1&e=" + endpoint + "&f=" + fleet + "&c=" + code
	if !publicRelay(relay) {
		if !appRelay(relay) {
			return "", errAppLink
		}
		link += "&r=" + appEscape(relay)
	}
	if len(link) > appLinkMax {
		return "", errAppLink
	}
	if appNameRe.MatchString(name) && len(link)+len("&n=")+len(name) <= appLinkMax {
		link += "&n=" + name
	}
	return link, nil
}

func publicRelay(relay string) bool {
	if relay == "" || relay == "none" {
		return true
	}
	u, err := url.Parse(relay)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return host == "n0.iroh.link" || strings.HasSuffix(host, ".n0.iroh.link")
}

func appRelay(relay string) bool {
	m := appRelayRe.FindStringSubmatch(relay)
	if m == nil || len(m[1]) > 253 {
		return false
	}
	labels := strings.Split(strings.TrimSuffix(m[1], "."), ".")
	if numericLabel(labels[len(labels)-1]) {
		return false
	}
	if m[6] != "" {
		if port, _ := strconv.Atoi(m[6]); port > 65535 {
			return false
		}
	}
	return true
}

func numericLabel(label string) bool {
	if strings.Trim(label, "0123456789") == "" {
		return true
	}
	rest, ok := strings.CutPrefix(label, "0x")
	return ok && rest != "" && strings.Trim(rest, "0123456789abcdef") == ""
}

func appEscape(s string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
		} else {
			const hex = "0123456789ABCDEF"
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}
