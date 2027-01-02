package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atqamz/hand/internal/desktop/remote"
	"github.com/atqamz/hand/internal/state"
)

const (
	batchBytes   = 900 << 10
	firstWait    = time.Second
	longestWait  = 30 * time.Second
	answerWait   = 40 * time.Second
	streamLine   = 4 << 20
	missedBeats  = 3
	sweepEvery   = time.Second
	responseSize = 1 << 20
	jsonBody     = "application/json"

	ReportEvery = 20 * time.Second
	ReportRetry = 2 * time.Second
	ReportWait  = 8 * time.Second

	OrderExpiry = 24 * time.Hour

	AccountsExpiry = 30 * time.Second
)

const (
	LinkConnected   = "connected"
	LinkWaiting     = "waiting"
	LinkRemoved     = "removed"
	LinkNeedsUpdate = "needs_update"
)

var ErrNotKnown = errors.New("the host does not know that")

type RemovedError struct{ Message string }

func (e *RemovedError) Error() string { return e.Message }

type Work interface {
	Items(context.Context) ([]state.RunnerItem, error)
	Trim(ctx context.Context, kept int64) error
	Rebase(ctx context.Context, through int64) error
	Order(ctx context.Context, o OrderGiven) ([]byte, error)
	Files(context.Context) ([]state.ReportFile, error)
	OpenFile(f state.ReportFile) (*os.File, error)
	SettleFile(ctx context.Context, f state.ReportFile, why string) error
	KeepAttached(attempt int64, f AttachedFile, offset int64, piece []byte) (have int64, err error)
}

type OrderGiven struct {
	ID      int64
	Kind    string
	Body    []byte
	Created string
	Age     time.Duration
	Refuse  string
}

type Agent struct {
	Grant   Grant
	KeyDir  string
	Version string
	Dial    Dialer
	Work    Work
	Log     func(string)
	Note    func(link, detail string)
	Report  time.Duration
	SignIn  func(id string)

	said  string
	clock func() Moment
	live  atomic.Pointer[session]
}

func (a *Agent) now() Moment {
	if a.clock != nil {
		return a.clock()
	}
	return Now()
}

func (a *Agent) note(link, detail string) {
	if a.Note != nil {
		a.Note(link, detail)
	}
}

func (a *Agent) say(line string) {
	if line != a.said {
		a.said = line
		a.Log(line)
	}
}

func (a *Agent) Run(ctx context.Context) error {
	wait := firstWait
	for {
		connected, err := a.connect(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if connected {
			wait = firstWait
		}
		var removed *RemovedError
		var old *NeedsUpdateError
		switch {
		case errors.As(err, &removed):
			a.note(LinkRemoved, removed.Message)
			a.say(removed.Message)
			return removed
		case errors.As(err, &old):
			a.note(LinkNeedsUpdate, old.Message)
		default:
			a.note(LinkWaiting, err.Error())
		}
		a.say(fmt.Sprintf("%v; trying again", err))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait/2 + rand.N(wait/2)):
		}
		wait = min(2*wait, longestWait)
	}
}

type session struct {
	a     *Agent
	hc    *http.Client
	base  string
	sent  chan struct{}
	asked Moment
}

func (a *Agent) Post(ctx context.Context, path string, body []byte) ([]byte, error) {
	l := a.live.Load()
	if l == nil {
		return nil, errors.New("the host is not connected")
	}
	status, _, raw, err := l.post(ctx, path, jsonBody, body)
	switch {
	case err != nil:
		return nil, err
	case status == http.StatusNotFound:
		return nil, ErrNotKnown
	case status != http.StatusOK:
		return nil, refused(status, raw)
	}
	return raw, nil
}

type event struct {
	name string
	data []byte
	read Moment
}

func (a *Agent) connect(ctx context.Context) (connected bool, err error) {
	g := a.Grant
	addr, stop, err := a.Dial(ctx, remote.Link{Host: g.Host, Relay: g.Relay, Fleet: g.Fleet}, a.KeyDir)
	if err != nil {
		return false, err
	}
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	var reporting sync.WaitGroup
	defer func() {
		cancel()
		reporting.Wait()
	}()
	tr := &http.Transport{ResponseHeaderTimeout: answerWait, IdleConnTimeout: 20 * time.Second}
	defer tr.CloseIdleConnections()
	l := session{a: a, hc: &http.Client{Transport: tr}, base: "http://" + addr + "/" + g.Fleet + "/api/v1/runner/", sent: make(chan struct{}, 1), asked: a.now()}
	defer a.live.Store(nil)

	quiet := time.AfterFunc(answerWait, cancel)
	defer quiet.Stop()
	req, err := l.request(ctx, http.MethodGet, "orders", "", nil)
	if err != nil {
		return false, err
	}
	res, err := l.hc.Do(req)
	if err != nil {
		return false, errors.New("the host did not answer")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, responseSize))
		return false, refused(res.StatusCode, raw)
	}

	events := make(chan event, 256)
	idle := answerWait
	var notice atomic.Pointer[string]
	tell := func() {
		if id := notice.Swap(nil); id != nil && a.SignIn != nil {
			a.SignIn(*id)
		}
	}
	go func() {
		defer close(events)
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(nil, streamLine)
		var e event
		for sc.Scan() {
			quiet.Stop()
			switch line := sc.Text(); {
			case line == "":
				if e.name == "hello" {
					var h struct {
						BeatMS int64 `json:"beat_ms"`
					}
					if json.Unmarshal(e.data, &h) == nil && h.BeatMS > 0 {
						idle = missedBeats * time.Duration(h.BeatMS) * time.Millisecond
					}
				}
				if e.name == "sign-in" {
					var in struct {
						ID string `json:"id"`
					}
					if json.Unmarshal(e.data, &in) == nil && in.ID != "" {
						notice.Store(&in.ID)
						if a.live.Load() != nil {
							tell()
						}
					}
				} else if e.name != "beat" && e.name != "" {
					e.read = a.now()
					select {
					case events <- e:
					case <-ctx.Done():
						return
					}
				}
				e = event{}
			case strings.HasPrefix(line, "event: "):
				e.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data:"):
				e.data = []byte(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			}
			quiet.Reset(idle)
		}
	}()

	held := map[int64]heldStart{}
	fetched := make(chan fetchedFiles)
	tick := time.NewTicker(sweepEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return connected, errors.New("the host went quiet")
		case e, ok := <-events:
			if !ok {
				return connected, errors.New("the connection to the host ended")
			}
			switch e.name {
			case "hello":
				if err := l.hello(ctx, e.data); err != nil {
					return connected, err
				}
				if !connected {
					reporting.Go(func() { l.report(ctx) })
					reporting.Go(func() { l.sendFiles(ctx) })
				}
				connected = true
				a.live.Store(&l)
				tell()
				a.note(LinkConnected, "")
				a.said = ""
				a.say(fmt.Sprintf("connected to fleet %s as runner %s", g.FleetName, g.Name))
			case "order":
				if !connected {
					return false, errors.New("the host sent an order before its greeting")
				}
				id, attempt, files := attachedTo(e)
				if start, ok := held[attempt]; ok {
					if id == start.id {
						continue
					}
					start.cancel()
					<-start.done
					delete(held, attempt)
					if err := l.order(ctx, start.data, start.read, "it was stopped before its attached files arrived"); err != nil {
						return connected, err
					}
				}
				if len(files) > 0 {
					wait, cancel := context.WithCancel(ctx)
					defer cancel()
					over := make(chan struct{})
					held[attempt] = heldStart{event: e, id: id, cancel: cancel, done: over}
					a.Log(fmt.Sprintf("order %s: its worker starts once its attached files are here", id))
					reporting.Go(func() {
						defer close(over)
						done := fetchedFiles{attempt: attempt, id: id, why: l.fetchFiles(wait, id, attempt, files)}
						select {
						case fetched <- done:
						case <-wait.Done():
						}
					})
					continue
				}
				if err := l.order(ctx, e.data, e.read, ""); err != nil {
					return connected, err
				}
				continue
			}
		case done := <-fetched:
			start, ok := held[done.attempt]
			if !ok || start.id != done.id {
				continue
			}
			start.cancel()
			delete(held, done.attempt)
			if err := l.order(ctx, start.data, start.read, done.why); err != nil {
				return connected, err
			}
			continue
		case <-tick.C:
		}
		if connected {
			if err := l.flush(ctx); err != nil {
				return connected, err
			}
		}
	}
}

func refused(status int, raw []byte) error {
	var e struct {
		Error struct{ Code, Message string }
	}
	_ = json.Unmarshal(raw, &e)
	if e.Error.Message == "" {
		return fmt.Errorf("the host answered %d", status)
	}
	if e.Error.Code == "revoked" {
		return &RemovedError{Message: "removed: " + e.Error.Message}
	}
	if e.Error.Code == "needs_update" {
		return &NeedsUpdateError{Message: "needs update: " + e.Error.Message}
	}
	return errors.New("the host refused: " + e.Error.Message)
}

func (l session) request(ctx context.Context, method, path, kind string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, l.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("the request to the host could not be made")
	}
	req.Header.Set("Cookie", l.a.Grant.CookieName+"="+l.a.Grant.CookieValue)
	req.Header.Set("X-Hand-Version", l.a.Version)
	if body != nil {
		req.Header.Set("Content-Type", kind)
	}
	return req, nil
}

func (l session) post(ctx context.Context, path, kind string, body []byte) (int, http.Header, []byte, error) {
	return l.call(ctx, http.MethodPost, path, kind, body)
}

func (l session) call(ctx context.Context, method, path, kind string, body []byte) (int, http.Header, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, answerWait)
	defer cancel()
	req, err := l.request(ctx, method, path, kind, body)
	if err != nil {
		return 0, nil, nil, err
	}
	res, err := l.hc.Do(req)
	if err != nil {
		return 0, nil, nil, errors.New("the host did not answer")
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, responseSize))
	if err != nil {
		return 0, nil, nil, errors.New("the host's answer was cut off")
	}
	return res.StatusCode, res.Header, raw, nil
}

func (l session) report(ctx context.Context) {
	every := l.a.Report
	if every <= 0 {
		every = ReportEvery
	}
	next := time.NewTimer(every)
	defer next.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-next.C:
		}
		once, done := context.WithTimeout(ctx, ReportWait)
		status, _, _, err := l.post(once, "batch", jsonBody, []byte(`{"items":[]}`))
		done()
		wait := every
		if err != nil || status != http.StatusOK {
			wait = min(every, ReportRetry)
		}
		next.Reset(wait)
	}
}

func (l session) hello(ctx context.Context, data []byte) error {
	var h struct {
		Host    string `json:"host"`
		Through int64  `json:"through"`
	}
	if err := json.Unmarshal(data, &h); err != nil {
		return errors.New("the host's greeting cannot be read")
	}
	if h.Host != l.a.Version {
		return &NeedsUpdateError{Message: fmt.Sprintf("needs update: this runner is hand %s and the host is hand %s; %s", l.a.Version, h.Host, state.RunnerUpdate)}
	}
	return l.a.Work.Rebase(ctx, h.Through)
}

func (l session) order(ctx context.Context, data []byte, read Moment, refuse string) error {
	var o struct {
		ID        string          `json:"id"`
		Kind      string          `json:"kind"`
		Body      json.RawMessage `json:"body"`
		CreatedAt string          `json:"created_at"`
		AgeMS     int64           `json:"age_ms"`
		SinceMS   int64           `json:"since_ms"`
	}
	if err := json.Unmarshal(data, &o); err != nil {
		return errors.New("an order cannot be read")
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(o.ID, "o"), 10, 64)
	if err != nil || id < 1 {
		return errors.New("an order has no readable id")
	}
	now := l.a.now()
	given, wait, late := time.Duration(o.AgeMS)*time.Millisecond, now.Longest(read), false
	if strings.HasPrefix(o.Kind, "accounts.") {
		wait = max(wait, now.Longest(l.asked)-time.Duration(max(o.SinceMS, 0))*time.Millisecond)
		late = given <= AccountsExpiry && given+wait > AccountsExpiry
	}
	l.a.Log(fmt.Sprintf("order %s: %s", o.ID, o.Kind))
	result, err := l.a.Work.Order(context.WithoutCancel(ctx), OrderGiven{ID: id, Kind: o.Kind, Body: o.Body, Created: o.CreatedAt, Age: given + wait, Refuse: refuse})
	if err != nil {
		return err
	}
	if err := l.flush(ctx); err != nil {
		return err
	}
	body, err := json.Marshal(map[string]any{"created_at": o.CreatedAt, "result": json.RawMessage(result)})
	if err != nil {
		return err
	}
	status, _, raw, err := l.post(ctx, "orders/"+o.ID+"/result", jsonBody, body)
	switch {
	case err != nil:
		return err
	case status == http.StatusNotFound:
		l.a.Log(fmt.Sprintf("the host no longer knows order %s", o.ID))
	case status != http.StatusOK:
		return refused(status, raw)
	}
	if late {
		return fmt.Errorf("order %s lay in the connection for %d seconds", o.ID, int(wait.Seconds()))
	}
	return nil
}

func (l session) flush(ctx context.Context) error {
	items, err := l.a.Work.Items(ctx)
	if err != nil {
		return err
	}
	for len(items) > 0 {
		var batch []json.RawMessage
		for size := 0; len(batch) < len(items) && len(batch) < state.MaxRunnerBatch; {
			b, err := json.Marshal(items[len(batch)])
			if err != nil {
				return err
			}
			if size += len(b) + 1; size > batchBytes && len(batch) > 0 {
				break
			}
			batch = append(batch, b)
		}
		body, err := json.Marshal(map[string][]json.RawMessage{"items": batch})
		if err != nil {
			return err
		}
		status, head, raw, err := l.post(ctx, "batch", jsonBody, body)
		if err != nil {
			return err
		}
		if status == http.StatusConflict {
			if through, err := strconv.ParseInt(head.Get("X-Hand-Through"), 10, 64); err == nil {
				return l.a.Work.Rebase(ctx, through)
			}
		}
		if status != http.StatusOK {
			return refused(status, raw)
		}
		var ans struct {
			Data struct {
				Kept     int64 `json:"kept"`
				Rejected []struct {
					Seq    int64  `json:"seq"`
					Reason string `json:"reason"`
				} `json:"rejected"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &ans); err != nil {
			return errors.New("the host's answer to a batch cannot be read")
		}
		for _, r := range ans.Data.Rejected {
			l.a.Log(fmt.Sprintf("the host refused item #%d: %s", r.Seq, r.Reason))
		}
		if err := l.a.Work.Trim(ctx, ans.Data.Kept); err != nil {
			return err
		}
		select {
		case l.sent <- struct{}{}:
		default:
		}
		items = items[len(batch):]
	}
	return nil
}
