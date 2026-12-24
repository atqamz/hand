package board

import (
	"bufio"
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atqamz/hand/internal/state"
)

const (
	prefaceWord  = "HAND-PEER "
	prefaceMax   = 256
	peerRequests = 32
	peerBytes    = 64 << 10
	peerHeaders  = 12 << 10
)

var (
	peerID       = regexp.MustCompile(`^[0-9a-z]{16,64}$`)
	silentClose  = io.EOF
	peerBodyWait = 10 * time.Second
	peerIdleWait = 30 * time.Second
)

type peerKey struct{}

type peerConn struct {
	net.Conn
	peer     *Peer
	br       *bufio.Reader
	secret   string
	once     sync.Once
	err      error
	id       string
	closed   atomic.Bool
	read     atomic.Int64
	requests atomic.Int64
	paired   atomic.Bool
	gone     chan struct{}
	goneOnce sync.Once
	eof      chan struct{}
	eofOnce  sync.Once
}

func (c *peerConn) drop() { c.goneOnce.Do(func() { close(c.gone) }) }

func (c *peerConn) ended() { c.eofOnce.Do(func() { close(c.eof) }) }

func peerOf(r *http.Request) *peerConn {
	c, _ := r.Context().Value(peerKey{}).(*peerConn)
	return c
}

func (c *peerConn) login() string {
	if c.id == "" {
		return ""
	}
	return "iroh:" + c.id
}

func (c *peerConn) addr() string {
	if c.id == "" {
		return "anonymous"
	}
	return c.id
}

func (c *peerConn) Read(p []byte) (int, error) {
	c.once.Do(c.open)
	if c.err != nil {
		return 0, c.err
	}
	n, err := c.br.Read(p)
	if err == io.EOF {
		c.ended()
	}
	var timeout net.Error
	if err != nil && err != io.EOF && !(errors.As(err, &timeout) && timeout.Timeout()) {
		c.drop()
	}
	if c.read.Add(int64(n)) > peerBytes && !c.paired.Load() {
		_ = c.Close()
		return 0, silentClose
	}
	return n, err
}

func (c *peerConn) Close() error {
	c.closed.Store(true)
	c.drop()
	if c.peer != nil {
		c.peer.untrack(c)
	}
	return c.Conn.Close()
}

func (c *peerConn) open() {
	for i := 1; i <= len(prefaceWord); i++ {
		b, err := c.br.Peek(i)
		if err != nil {
			c.err = err
			return
		}
		if b[i-1] != prefaceWord[i-1] {
			return
		}
	}
	line, err := c.br.ReadSlice('\n')
	f := strings.Split(strings.TrimSuffix(string(line), "\n"), " ")
	if err != nil || len(f) != 4 || f[1] != "1" || !peerID.MatchString(f[2]) || c.secret == "" || subtle.ConstantTimeCompare([]byte(f[3]), []byte(c.secret)) != 1 {
		_ = c.Close()
		c.err = silentClose
		return
	}
	c.id = f[2]
	if c.peer != nil {
		c.peer.track(c)
	}
}

type peerListener struct {
	net.Listener
	secret string
	peer   *Peer
}

func (l peerListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &peerConn{Conn: c, peer: l.peer, br: bufio.NewReaderSize(c, prefaceMax), secret: l.secret, gone: make(chan struct{}), eof: make(chan struct{})}, nil
}

type Peer struct {
	h      *Host
	srv    *http.Server
	secret string
	mu     sync.Mutex
	conns  map[*peerConn]struct{}
}

func NewPeer(h *Host, secret string) *Peer {
	p := &Peer{h: h, secret: secret, conns: map[*peerConn]struct{}{}}
	p.srv = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    peerHeaders,
		IdleTimeout:       peerIdleWait,
		ConnContext:       func(ctx context.Context, c net.Conn) context.Context { return context.WithValue(ctx, peerKey{}, c) },
	}
	CloseUnusedOnShutdown(p.srv)
	return p
}

func (p *Peer) Serve(ln net.Listener) error { return p.srv.Serve(peerListener{ln, p.secret, p}) }

func (p *Peer) track(c *peerConn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !c.closed.Load() {
		p.conns[c] = struct{}{}
	}
}

func (p *Peer) untrack(c *peerConn) {
	p.mu.Lock()
	delete(p.conns, c)
	p.mu.Unlock()
}

func (p *Peer) CloseEndpoint(id string) {
	if id == "" {
		return
	}
	p.mu.Lock()
	var live []*peerConn
	for c := range p.conns {
		if c.id == id {
			live = append(live, c)
		}
	}
	p.mu.Unlock()
	for _, c := range live {
		_ = c.Close()
	}
}

func (p *Peer) Shutdown(ctx context.Context) error { return p.srv.Shutdown(ctx) }

func fleetID(path string) string {
	id, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	return id
}

func fleetRest(path string) string {
	id, rest, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if !state.FleetID.MatchString(id) {
		return ""
	}
	return rest
}

func unpairedPath(path string) bool {
	rest := fleetRest(path)
	return rest == apiPrefix[1:]+"/pair" || rest == runnerPrefix[1:]+"/pair"
}

func runnerRoute(path string) bool {
	return strings.HasPrefix(fleetRest(path), runnerPrefix[1:]+"/") && !unpairedPath(path)
}

func carriesCompanionCookie(r *http.Request) bool {
	return slices.ContainsFunc(r.Cookies(), func(c *http.Cookie) bool {
		return strings.HasPrefix(c.Name, companionName+"_") || strings.HasPrefix(c.Name, runnerCookie+"_")
	})
}

func (p *Peer) gone(r *http.Request) bool {
	if runnerRoute(r.URL.Path) {
		return p.h.runnerGone(fleetID(r.URL.Path), r)
	}
	if r.URL.Path != apiPrefix+"/meta" && r.URL.Path != apiPrefix+"/fleets" {
		return p.h.companionGone(fleetID(r.URL.Path), r)
	}
	return slices.ContainsFunc(r.Cookies(), func(c *http.Cookie) bool {
		id, ok := strings.CutPrefix(c.Name, companionName+"_")
		return ok && p.h.companionGone(id, r)
	})
}

func (p *Peer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	harden(w)
	c := peerOf(r)
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	var eof <-chan struct{}
	if rest := fleetRest(r.URL.Path); rest == "events" || rest == apiPrefix[1:]+"/events" || rest == runnerPrefix[1:]+"/orders" {
		eof = c.eof
	}
	go func() {
		select {
		case <-c.gone:
			cancel()
		case <-eof:
			cancel()
		case <-ctx.Done():
		}
	}()
	r = r.WithContext(ctx)
	funnel := viaFunnel(r)
	for k := range r.Header {
		if k == "Forwarded" || strings.HasPrefix(k, "X-Forwarded-") || strings.HasPrefix(k, "Tailscale-") {
			delete(r.Header, k)
		}
	}
	proved := !funnel && len(p.h.companionFleets(r, "")) > 0
	if !funnel && runnerRoute(r.URL.Path) {
		proved = p.h.runnerProves(fleetID(r.URL.Path), r)
	}
	if proved {
		c.paired.Store(true)
	} else if carriesCompanionCookie(r) {
		c.paired.Store(false)
	}
	counted := !c.paired.Load()
	if counted {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(peerBodyWait))
	}
	over := counted && c.requests.Add(1) > peerRequests
	public := unpairedPath(r.URL.Path)
	switch {
	case over:
		w.Header().Set("Connection", "close")
		hostFail(w, http.StatusTooManyRequests, "This connection has asked for too much before pairing. Pair this Companion first, or open a new connection.")
	case funnel:
		hostFail(w, http.StatusForbidden, funnelRefusal)
	case !public && !proved && p.gone(r) && runnerRoute(r.URL.Path):
		runnerRevoked(w)
	case !public && !proved && p.gone(r):
		msg := sessionFaults(companionGone, true)
		w.Header().Set("X-Hand-Error", url.PathEscape(msg))
		hostFail(w, http.StatusForbidden, msg)
	case !public && !proved:
		hostFail(w, http.StatusForbidden, sessionFaults(noSession, true))
	case fleetRest(r.URL.Path) == "proof":
		hostFail(w, http.StatusForbidden, "The proof check is not served on the peer listener.")
	default:
		p.h.ServeHTTP(w, r)
	}
}
