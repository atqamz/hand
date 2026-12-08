package board

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/sidecar"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

const (
	cookieName = "hand_board"
	hostLife   = 400 * 24 * time.Hour
	csp        = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; media-src 'self'; frame-src 'self'; form-action 'self'; frame-ancestors 'none'"
)

func cookieFor(base string) string { return cookieName + strings.ReplaceAll(base, "/", "_") }

var eventKind = regexp.MustCompile(`\b(attempt|decision|report|supervisor|task|timer)\.([a-z]+)\b`)

var finished = []string{state.StatusDone, state.StatusAbandoned}

var (
	taskPill     = map[string]string{state.StatusActive: "running", state.StatusInbox: "neutral", state.StatusDone: "passing", state.StatusAbandoned: "neutral"}
	decisionPill = map[string]string{state.DecisionOpen: "waiting", state.DecisionAnswered: "passing", state.DecisionWithdrawn: "neutral"}
)

const (
	maxCards       = 500
	historyLimit   = 50
	railFinished   = 5
	archivePage    = 50
	maxArchivePage = 1_000_000
)

type Options struct {
	Controls   bool
	Control    func(ctx context.Context, args ...string) (warn string, err error)
	Luvus      luvus.Client
	Transcript *transcript.Reader
	Home       string
	Base       string
	Tick       time.Duration
	Beat       time.Duration
	Now        func() time.Time
	Zone       *time.Location
	Harness    harness.Env
	Models     harness.Options
	Iroh       func() sidecar.Status
	HostName   string
	ClosePeer  func(string)
	Lifetime   context.Context
	Skills     func(context.Context, SkillsQuery) (APISkills, error)
	SkillsRun  func(context.Context, SkillsAction) (APISkillsRun, error)
}

type trackedMux struct {
	*http.ServeMux
	patterns []string
}

func (m *trackedMux) HandleFunc(pattern string, handler http.HandlerFunc) {
	if _, path, ok := strings.Cut(pattern, " "); ok && apiPath(path) {
		m.patterns = append(m.patterns, pattern)
	}
	m.ServeMux.HandleFunc(pattern, handler)
}

type Board struct {
	st         *state.Store
	token      string
	o          Options
	mux        *trackedMux
	companions companions
	refresh    refresher
	skillsBusy sync.Mutex
	artifacts  artifactCache
	links      linkSet
	versions   sharedVersion
	computed   atomic.Int64
	boot       int64
}

type card struct {
	Task      state.Task
	Plan      *state.Plan
	Attempts  []state.Attempt
	Report    *state.Report
	Decisions []state.Decision
	Delivered []Deliverable
	Waits     *state.Timer
}

func New(st *state.Store, token string, o Options) http.Handler {
	if o.Tick <= 0 {
		o.Tick = time.Second
	}
	if o.Beat <= 0 {
		o.Beat = 15 * time.Second
	}
	b := &Board{st: st, token: token, o: o, mux: &trackedMux{ServeMux: http.NewServeMux()}, companions: companions{codes: map[string]pairCode{}, tries: map[string]burst{}, seen: map[int64]time.Time{}}, refresh: refresher{busy: map[string]bool{}, started: map[string]time.Time{}}}
	b.boot = b.now().UnixNano()
	b.mux.HandleFunc("GET /alerts/feed", b.alertFeed)
	add := func(rt apiRoute) {
		if rt.handle == nil {
			return
		}
		b.mux.HandleFunc(rt.method+" "+apiPrefix+rt.path, rt.handle(b))
	}
	for _, rt := range apiRoutes {
		add(rt)
	}
	for _, rt := range apiFallbacks {
		add(rt)
	}
	return b
}

func (b *Board) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		sw := &writeStatus{ResponseWriter: w}
		w = sw
		defer func() {
			if sw.authed && sw.code >= 200 && sw.code < 400 {
				b.dropVersions()
			}
		}()
	}
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if viaFunnel(r) {
		if apiPath(r.URL.Path) {
			b.apiFail(w, http.StatusForbidden, "forbidden", funnelRefusal)
		} else {
			b.failNeutral(w, http.StatusForbidden, funnelRefusal)
		}
		return
	}
	if apiPath(r.URL.Path) {
		b.apiServe(w, r)
		return
	}
	if r.URL.Path == "/proof" && r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, Proof(b.token, r.URL.Query().Get("nonce")))
		return
	}
	if pageGated(r.URL.Path) {
		pagesOff(w, r)
		return
	}
	s, fault := b.session(r)
	if fault != signedIn {
		b.failNeutral(w, http.StatusForbidden, sessionFaults(fault, forwarded(r)))
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), sessionKey{}, s))
	markAuthed(w)
	b.mux.ServeHTTP(w, r)
}

type writeStatus struct {
	http.ResponseWriter
	code   int
	authed bool
}

func (w *writeStatus) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *writeStatus) Write(p []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

func (w *writeStatus) Flush() {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *writeStatus) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func markAuthed(w http.ResponseWriter) {
	if sw, ok := w.(*writeStatus); ok {
		sw.authed = true
	}
}

var (
	optionLine  = regexp.MustCompile(`^\s*(\d+|[A-Z])[.)]\s+(.+)$`)
	recommended = regexp.MustCompile(`(?i)\s*\(recommended\)`)
	consequence = regexp.MustCompile(`\s+[—–-]\s+`)
	other       = regexp.MustCompile(`(?i)^other\b`)
)

type option struct {
	Key, Label, Note, Value  string
	Recommended, Other, Long bool
}

func parseOption(line string) (option, bool) {
	m := optionLine.FindStringSubmatch(line)
	if m == nil {
		return option{}, false
	}
	text := strings.TrimSpace(m[2])
	o := option{Key: m[1], Recommended: recommended.MatchString(text)}
	text = strings.TrimSpace(recommended.ReplaceAllString(text, ""))
	o.Label = text
	if parts := consequence.Split(text, 2); len(parts) == 2 {
		o.Label, o.Note = parts[0], parts[1]
	}
	o.Other, o.Long = other.MatchString(o.Label), utf8.RuneCountInString(o.Label) > 90
	o.Value = o.Key + ". " + o.Label
	return o, o.Label != ""
}

func parseBody(body string) ([]option, string) {
	var opts []option
	var keep []string
	seen := map[string]bool{}
	fenced := false
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
		} else if o, ok := parseOption(line); ok && !fenced && !seen[o.Key] {
			seen[o.Key] = true
			opts = append(opts, o)
			continue
		}
		keep = append(keep, line)
	}
	if len(opts) == 0 {
		return nil, body
	}
	return opts, strings.TrimSpace(strings.Join(keep, "\n"))
}

func options(body string) []option {
	opts, _ := parseBody(body)
	return opts
}

func prose(body string) string {
	_, rest := parseBody(body)
	return rest
}

func (b *Board) zone() *time.Location {
	if b.o.Zone != nil {
		return b.o.Zone
	}
	return time.Local
}

func (b *Board) now() time.Time {
	if b.o.Now != nil {
		return b.o.Now()
	}
	return time.Now()
}

func Proof(token, nonce string) string {
	mac := hmac.New(sha256.New, []byte(token))
	_, _ = io.WriteString(mac, nonce)
	return hex.EncodeToString(mac.Sum(nil))
}

func (b *Board) valid(t string) bool {
	return subtle.ConstantTimeCompare([]byte(t), []byte(b.token)) == 1
}

func (b *Board) failNeutral(w http.ResponseWriter, status int, msg string) {
	b.failWith(w, status, msg, map[string]any{"Neutral": true})
}

func (b *Board) failWith(w http.ResponseWriter, status int, msg string, extra map[string]any) {
	w.Header().Set("X-Hand-Error", url.PathEscape(strings.Join(strings.Fields(msg), " ")))
	plainFail(w, status, sentence(msg))
}

func plainFail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg+"\n")
}

func sentence(msg string) string {
	msg = strings.TrimSpace(msg)
	if rest, ok := strings.CutPrefix(msg, "not found: "); ok {
		msg = rest + " was not found"
	}
	if msg == "" {
		return msg
	}
	if !strings.HasSuffix(msg, ".") && !strings.HasSuffix(msg, "?") && !strings.HasSuffix(msg, "!") {
		msg += "."
	}
	r, n := utf8.DecodeRuneInString(msg)
	return string(unicode.ToUpper(r)) + msg[n:]
}

func (b *Board) failErr(w http.ResponseWriter, err error) {
	status, msg := failure(err)
	b.failWith(w, status, msg, map[string]any{"StripData": b.stripData(context.Background())})
}

func failure(err error) (int, string) {
	status, msg := http.StatusInternalServerError, Scrub(err.Error())
	switch {
	case errors.Is(err, state.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, state.ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, state.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, syscall.ENOSPC):
		status, msg = http.StatusInsufficientStorage, "the disk is full; free some space and try again"
	}
	return status, msg
}

var absPath = regexp.MustCompile(`(^|[\s"'(=])(?:/|[A-Za-z]:[\\/]|\\\\[?]\\[A-Za-z]:[\\/]|\\\\)(?:[^\s"'():,/\\]+(?: [^\s"'():,/\\]+)*[/\\])*[^\s"'():,]+`)

func Scrub(msg string) string {
	return absPath.ReplaceAllStringFunc(msg, func(m string) string {
		lead := absPath.FindStringSubmatch(m)[1]
		p := strings.TrimRight(m[len(lead):], `/\`)
		return lead + p[strings.LastIndexAny(p, `/\`)+1:]
	})
}

func pathID(r *http.Request, prefix string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimPrefix(r.PathValue("id"), prefix), 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%w: %q is not a %s id", state.ErrNotFound, r.PathValue("id"), prefix)
	}
	return n, nil
}

func (b *Board) card(ctx context.Context, t state.Task, attempts int) (card, error) {
	c := card{Task: t}
	p, ok, err := b.st.CurrentPlan(ctx, t.ID)
	if err != nil {
		return c, err
	}
	if ok {
		c.Plan = &p
	}
	if c.Attempts, err = b.st.Attempts(ctx, t.ID, attempts); err != nil {
		return c, err
	}
	slices.Reverse(c.Attempts)
	if c.Decisions, err = b.st.OpenDecisions(ctx, t.ID, 20); err != nil {
		return c, err
	}
	reports, err := b.st.Reports(ctx, state.ReportFilter{TaskID: t.ID}, 20)
	if err != nil {
		return c, err
	}
	events, err := b.st.DeliveredEvents(ctx, t.ID)
	if err != nil {
		return c, err
	}
	c.Delivered = b.linked(Newest(reports, events))
	if len(reports) > 0 {
		c.Report = &reports[len(reports)-1]
	}
	waits, err := b.st.Waits(ctx)
	if err != nil {
		return c, err
	}
	if w, ok := waits[t.ID]; ok {
		c.Waits = &w
	}
	return c, nil
}

func (b *Board) asksForANote(ctx context.Context, id int64, choice string) bool {
	d, err := b.st.Decision(ctx, id)
	return err == nil && slices.ContainsFunc(options(d.Body()), func(o option) bool { return o.Other && o.Value == choice })
}

func hmIn(z *time.Location, at string) string { return parse(at).In(z).Format("15:04") }
