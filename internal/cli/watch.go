package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/proc"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
	"github.com/atqamz/hand/internal/transcript"
	"github.com/atqamz/hand/internal/update"
)

const longTurn = 60 * time.Minute

const longDetail = "working for 60m"

var quietGrace = 30 * time.Second

const unreadGrace = 2 * time.Minute

const notifyTimeout = 10 * time.Second

var reconnectDelay = 500 * time.Millisecond

const ledgerPoll = 250 * time.Millisecond

const uncheckedGap = time.Minute

func init() {
	commands["watch"] = cmdWatch
}

type watcher struct {
	r           *runner
	st          *state.Store
	notify      bool
	every       time.Duration
	workers     bool
	checked     time.Time
	seen        map[int64]string
	limited     int64
	alerted     int64
	tried       int64
	gone        int64
	turns       map[int64]*turn
	begun       map[string]time.Time
	kills       map[string]int64
	eventSeq    int64
	handed      int64
	handHeld    map[int64]time.Time
	lookAt      time.Time
	reminded    int64
	unheard     unheardWake
	pending     sync.WaitGroup
	warned      atomic.Bool
	unstored    atomic.Int64
	refused     said
	shareWarned map[string]time.Time
	spareLook   spareLook
	snapped     string
	pruned      string
	reaped      atomic.Value

	looked   time.Time
	watching time.Time
	silent   map[int64]string
	stuck    stuckWake
	out      outage

	rest           rest
	still          stillness
	rollBusy       atomic.Bool
	rollFailed     atomic.Int64
	supContext     atomic.Value
	policyWarned   bool
	inboxWarned    bool
	modelsBusy     atomic.Bool
	sweepBusy      atomic.Bool
	reapBusy       atomic.Bool
	reapWarned     atomic.Bool
	transcripts    *transcript.Reader
	answers        *transcript.Reader
	replies        *transcript.Reader
	replyMarks     map[answerSession]replyMark
	repliesPrev    state.Supervisor
	repliesSeen    bool
	calls          *transcript.Reader
	interrupted    map[int64]bool
	interruptWarn  bool
	matched        map[int64]bool
	sources        map[string]modelSource
	modelSessions  map[int64]modelSession
	contextSeen    map[int64]*contextSeen
	supModel       modelSession
	busy           map[string]bool
	heldAt         map[int64]time.Time
	blockedPending map[int64]struct{}
	unread         map[int64]time.Time
	busyNow        chan busyList
	busyMisses     int
	modelsSaid     map[string]string
	sessionNote    atomic.Value
	saying         sync.Mutex
	alerting       sync.Mutex
	notified       sync.Mutex
	took           atomic.Bool
	bookmark       unreadBookmark
	owed           []owedAlert

	clickCtx  context.Context
	clicks    atomic.Int32
	clickOnce sync.Once
	clickOK   bool
}

type turn struct {
	since time.Time
	long  bool
}

func cmdWatch(r *runner, args []string) error {
	if len(args) > 0 && args[0] == "stop" {
		return cmdWatchStop(r, args[1:])
	}
	args = helpWord(args)
	fs := flags("watch")
	notify := fs.Bool("notify", true, "send notifications: the routing.json notify command, else notify-send on Linux or osascript on macOS")
	every := fs.Duration("every", 30*time.Second, "reconcile attempts at least this often")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if *every <= 0 {
		return usageError{"watch: --every must be positive"}
	}
	if err := r.accountsRefusal(); err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	r.recordGeneration()
	lock, err := os.OpenFile(filepath.Join(r.home, "watch.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer flock.Release(lock)
	for try := 1; ; try++ {
		ok, err := flock.Lock(lock, false)
		if err != nil {
			return err
		}
		if ok {
			break
		}
		if try == 5 {
			return fmt.Errorf("%w: another hand watch is running for %s", state.ErrConflict, r.home)
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.writeWatchGeneration()
	defer r.writePID(filepath.Join(r.home, "watch.pid"))()
	sig, stop := signal.NotifyContext(r.ctx(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := r.beatHost(); errors.Is(err, errHostLost) {
		return err
	} else if err != nil {
		fmt.Fprintf(r.env.Stderr, "warning: cannot write %s: %v; another host may take this fleet over\n", filepath.Join(r.home, fleet.HostFile), err)
	}
	ctx, lost := context.WithCancelCause(sig)
	beating := make(chan struct{})
	go func() {
		defer close(beating)
		r.heartbeat(ctx, lost)
	}()
	defer func() {
		lost(nil)
		<-beating
		if err := r.releaseHost(); err != nil {
			fmt.Fprintf(r.env.Stderr, "warning: cannot clear %s: %v; the next host to open this fleet takes over\n", filepath.Join(r.home, fleet.HostFile), err)
		}
	}()
	clickCtx, clickStop := context.WithCancel(ctx)
	w := newWatcher(r, st, *every)
	w.notify, w.clickCtx = *notify, clickCtx
	defer func() {
		clickStop()
		w.pending.Wait()
	}()
	if w.eventSeq, err = st.LastEventSeq(ctx); err != nil {
		return err
	}
	w.pending.Add(1)
	go func() {
		defer w.pending.Done()
		w.alertAlong(clickCtx)
	}()
	for ctx.Err() == nil {
		err := w.session(ctx)
		if errors.Is(err, luvus.ErrIncompatible) {
			return err
		}
		if errors.Is(err, errHomeMoved) {
			return fmt.Errorf("%w; restart hand watch from the fleet's new place", err)
		}
		if ctx.Err() == nil {
			w.lost(ctx, err)
		}
		w.snapshot(ctx)
		w.pruneInbox(ctx)
		w.refreshModels(ctx)
		w.sweepModels(ctx)
		w.retry(ctx)
	}
	if cause := context.Cause(ctx); errors.Is(cause, errHostLost) {
		return cause
	}
	return nil
}

func newWatcher(r *runner, st *state.Store, every time.Duration) *watcher {
	r.exits = &exitLog{m: map[string]exitRecord{}}
	r.slice = &sliceWatch{}
	r.screens = &screenLog{m: map[int64]string{}}
	return &watcher{r: r, st: st, every: every, turns: map[int64]*turn{}, kills: map[string]int64{}, unread: map[int64]time.Time{}, busyNow: make(chan busyList, 1)}
}

func (r *runner) writePID(path string) func() {
	forget, err := update.WritePID(path)
	if err != nil {
		fmt.Fprintf(r.env.Stderr, "warning: cannot write %s: %v; hand update will not stop this process\n", path, err)
		return func() {}
	}
	return forget
}

func (w *watcher) session(ctx context.Context) error {
	if err := w.stillHome(ctx); err != nil {
		return err
	}
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var c luvus.Client
	var caps luvus.Capabilities
	var stream *luvus.Stream
	var err error
	w.alertWhile(ctx, func() { c, caps, stream, err = w.r.subscribe(ctx, sctx) })
	if err != nil {
		return err
	}
	defer stream.Close()
	events := make(chan luvus.Event, 64)
	failed := make(chan error, 1)
	go func() {
		for {
			ev, err := stream.Next()
			if err != nil {
				failed <- err
				return
			}
			if ev.Event == "terminal.exited" {
				w.r.exits.note(ev.Data)
			}
			select {
			case events <- ev:
			case <-sctx.Done():
				return
			}
		}
	}()
	carried := map[int64]bool{}
	for id, seen := range w.seen {
		carried[id] = seen == "held"
	}
	w.seen, w.heldAt, w.blockedPending = map[int64]string{}, map[int64]time.Time{}, map[int64]struct{}{}
	w.begun = nil
	seq, err := w.st.LastEventSeq(sctx)
	if err != nil {
		return err
	}
	w.unheard = unheardWake{base: seq}
	if err := w.reconcile(sctx, c, caps); err != nil {
		return err
	}
	w.reached(sctx)
	if err := w.catchUp(sctx, c, caps, carried); err != nil {
		return err
	}
	if err := w.sendHanded(sctx, c, caps); err != nil {
		return err
	}
	w.autoresume(sctx, c, caps)
	if err := w.timers(sctx, c, caps); err != nil {
		return err
	}
	if err := w.limits(sctx, c, caps); err != nil {
		return err
	}
	if !w.workers {
		w.refreshModels(ctx)
	}
	w.sweepModels(ctx)
	tick := time.NewTicker(w.every)
	defer tick.Stop()
	ledger := time.NewTicker(ledgerPoll)
	defer ledger.Stop()
	preemptTick := time.NewTicker(preemptEvery)
	defer preemptTick.Stop()
	for {
		select {
		case <-sctx.Done():
			return sctx.Err()
		case err := <-failed:
			if errors.Is(err, io.EOF) {
				return errors.New("event stream closed; reconnecting")
			}
			return err
		case <-tick.C:
			if err = w.reconcile(sctx, c, caps); err == nil {
				err = w.confirmBlocked(sctx, c)
			}
			if err == nil {
				err = w.firstTurns(sctx, c, caps)
			}
			if err == nil {
				err = w.longTurns(sctx)
			}
			if err == nil {
				err = w.unblock(sctx, c, caps)
			}
			if err == nil {
				err = w.sendHanded(sctx, c, caps)
			}
			if err == nil {
				err = w.timers(sctx, c, caps)
			}
			if err == nil {
				err = w.limits(sctx, c, caps)
			}
			if err == nil {
				err = w.stall(sctx, c, caps)
			}
			if err == nil {
				err = w.unansweredWake(sctx, c, caps)
			}
			if err == nil {
				w.ended(sctx, c, caps)
				w.rollover(sctx, c, caps)
			}
			if err == nil && !w.workers {
				w.snapshot(sctx)
				w.pruneInbox(sctx)
				w.reapWorktrees(sctx)
				w.refreshModels(ctx)
			}
			if err == nil {
				w.sweepModels(ctx)
			}
		case <-preemptTick.C:
			if live, err := w.st.LiveAttempts(sctx); err == nil {
				markWorkerCommands(w.r.fleet.ID, live)
				w.countMemory(sctx, live)
			}
			w.preempt(sctx, c, caps)
		case <-ledger.C:
			if !w.workers {
				if err := w.silentRunners(sctx); err != nil {
					return err
				}
			}
			seq, err := w.st.LastEventSeq(sctx)
			if err != nil {
				return err
			}
			if seq == w.eventSeq {
				if !w.lookAt.IsZero() && !w.r.env.Now().Before(w.lookAt) {
					if err := w.lookAgain(sctx, c, caps); err != nil {
						return err
					}
				}
				continue
			}
			w.eventSeq = seq
			if err := w.sendHanded(sctx, c, caps); err != nil {
				return err
			}
			if err := w.alertEvents(sctx); err != nil {
				return err
			}
			w.deliver(sctx, c, caps)
		case ev := <-events:
			err = w.handle(sctx, c, caps, ev)
			eventHandled(ev.Event)
		case b := <-w.busyNow:
			err = w.held(sctx, c, caps, b)
		}
		if err != nil {
			return err
		}
	}
}

var eventHandled = func(string) {}

func (w *watcher) handle(ctx context.Context, c luvus.Client, caps luvus.Capabilities, ev luvus.Event) error {
	switch ev.Event {
	case "pane.agent_status_changed":
		if err := w.stillHome(ctx); err != nil {
			return err
		}
		return w.agentStatus(ctx, c, caps, ev.Data)
	case "terminal.exited", "pane.closed":
		if err := w.reconcile(ctx, c, caps); err != nil {
			return err
		}
		w.ended(ctx, c, caps)
	case "events.resync_required":
		return errors.New("event stream overflowed; reconnecting")
	}
	return nil
}

type exitRecord struct {
	reason string
	code   int
	at     time.Time
}

const exitKeep = 10 * time.Minute

type exitLog struct {
	mu       sync.Mutex
	m        map[string]exitRecord
	deadline time.Time
}

type screenLog struct {
	mu sync.Mutex
	m  map[int64]string
}

func (l *screenLog) put(id int64, text string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.m[id] = text
}

func (l *screenLog) take(id int64) string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	text := l.m[id]
	delete(l.m, id)
	return text
}

var exitWait = time.Second

func (l *exitLog) budget() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.deadline = time.Now().Add(exitWait)
}

func (l *exitLog) wait(ctx context.Context, id string) string {
	for {
		l.mu.Lock()
		rec, ok := l.m[id]
		deadline := l.deadline
		l.mu.Unlock()
		if ok && time.Since(rec.at) <= exitKeep {
			return rec.reason
		}
		left := time.Until(deadline)
		if left <= 0 {
			return "terminal exited"
		}
		timer := time.NewTimer(min(left, 10*time.Millisecond))
		select {
		case <-ctx.Done():
			timer.Stop()
			return "terminal exited"
		case <-timer.C:
		}
	}
}

func (l *exitLog) note(data json.RawMessage) {
	var ev struct {
		TerminalID string `json:"terminal_id"`
		Detail     struct {
			ExitCode *int    `json:"exit_code"`
			Signal   *string `json:"signal"`
		} `json:"detail"`
	}
	if json.Unmarshal(data, &ev) != nil || ev.TerminalID == "" {
		return
	}
	var reason string
	code := -1
	switch {
	case ev.Detail.Signal != nil && *ev.Detail.Signal != "":
		reason = "terminal exited (signal " + *ev.Detail.Signal + ")"
	case ev.Detail.ExitCode != nil:
		code = *ev.Detail.ExitCode
		reason = "terminal exited (code " + strconv.Itoa(code) + ")"
	default:
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for id, rec := range l.m {
		if now.Sub(rec.at) > exitKeep {
			delete(l.m, id)
		}
	}
	l.m[ev.TerminalID] = exitRecord{reason: reason, code: code, at: now}
}

func (l *exitLog) codeOf(id string) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rec, ok := l.m[id]
	return rec.code, ok && rec.code >= 0
}

func (w *watcher) reconcile(ctx context.Context, c luvus.Client, caps luvus.Capabilities) error {
	if err := w.stillHome(ctx); err != nil {
		return err
	}
	w.r.exits.budget()
	before, err := w.st.LiveAttempts(ctx)
	if err != nil {
		return err
	}
	if gap, now := w.every+uncheckedGap, w.r.env.Now().Round(0); w.checked.IsZero() || now.Sub(w.checked) > gap {
		if err := w.st.RestartAttemptChecks(ctx, before, gap); err != nil {
			return err
		}
	}
	err = w.r.sync(ctx, w.st, c, caps)
	w.checked = w.r.env.Now().Round(0)
	if err != nil {
		return err
	}
	for _, a := range before {
		now, err := w.st.Attempt(ctx, a.ID)
		if err != nil {
			return err
		}
		if !now.Live() {
			delete(w.seen, a.ID)
			w.r.screens.take(a.ID)
		}
	}
	if err := w.alertEvents(ctx); err != nil {
		return err
	}
	w.nearShare(ctx)
	w.deliver(ctx, c, caps)
	return nil
}

func (w *watcher) alertEvents(ctx context.Context) error {
	w.alerting.Lock()
	defer w.alerting.Unlock()
	for {
		events, err := w.st.AlertEventsAfterCursor(ctx, wakeBatch)
		if err != nil {
			return err
		}
		for _, e := range events {
			kind, ref, text, skip, err := w.eventAlert(ctx, e)
			if err != nil {
				return err
			}
			if skip != "" {
				w.say(skip)
				if err := w.st.SkipAlertEvent(ctx, e.Seq); err != nil {
					return err
				}
				continue
			}
			if !w.notify {
				w.say(text)
				if err := w.st.SkipAlertEvent(ctx, e.Seq); err != nil {
					return err
				}
				continue
			}
			inserted, err := w.st.RecordEventAlert(ctx, e.Seq, kind, ref, text, w.appURL(ctx, ref))
			if err != nil {
				w.unstored.Add(1)
				w.sayOnce(&w.refused, "alert feed: "+err.Error())
				return nil
			}
			w.refused = said{}
			if inserted {
				w.say(text)
				w.send(ctx, kind, ref, text)
			}
		}
		if len(events) < wakeBatch {
			return nil
		}
	}
}

func (w *watcher) eventAlert(ctx context.Context, e state.Event) (kind, ref, text, skip string, err error) {
	if e.Kind == "decision.asked" {
		id, err := parseID("d", e.Detail)
		if err != nil {
			return "", "", "", "decision alert: " + err.Error(), nil
		}
		d, err := w.st.Decision(ctx, id)
		if errors.Is(err, state.ErrNotFound) {
			return "", "", "", "decision alert: " + err.Error(), nil
		}
		if err != nil {
			return "", "", "", "", err
		}
		return e.Kind, e.Detail, state.TaskRef(e.TaskID) + " decision: " + d.Headline(), "", nil
	}
	ref, reason, _ := strings.Cut(e.Detail, ": ")
	if e.Kind == "supervisor.resume_held" {
		return "supervisor.blocked", "supervisor", "supervisor " + ref + " held: " + reason + "; press Resume or run `" + w.r.env.command() + " supervisor resume`", "", nil
	}
	return e.Kind, ref, ref + " " + strings.TrimPrefix(e.Kind, "attempt.") + ": " + reason, "", nil
}

func (w *watcher) deliver(ctx context.Context, c luvus.Client, caps luvus.Capabilities) {
	if w.limited != 0 && w.limitCleared(ctx, c) {
		w.limited = 0
	}
	w.r.noLimit = 0
	why, err := w.r.deliver(ctx, w.st, c, caps, false, "")
	w.flushWarns()
	if w.r.noLimit == w.limited {
		w.limited = 0
	}
	if err != nil {
		w.say("supervisor delivery: " + err.Error())
	} else if err := w.refusedWake(ctx, c, why); err != nil {
		w.feedFailed(err)
	}
	if strings.HasPrefix(why, ompSessionNote) {
		if prev, _ := w.sessionNote.Load().(string); prev != why {
			w.sessionNote.Store(why)
			w.say("supervisor: " + why)
		}
		return
	}
	w.sessionNote.Store("")
	if strings.HasPrefix(why, state.NoteLost) {
		if sup, ok, err := w.st.LiveSupervisor(ctx); err == nil && ok && sup.ID != w.alerted {
			w.alerted = sup.ID
			w.alert(ctx, "supervisor.blocked", "supervisor", why)
		}
		return
	}
	if !strings.HasPrefix(why, supervisorLimited) {
		return
	}
	if sup, ok, err := w.st.LiveSupervisor(ctx); err == nil && ok && sup.ID != w.limited {
		w.limited = sup.ID
		w.alert(ctx, "supervisor.limited", "supervisor", why)
	}
}

func (w *watcher) limitCleared(ctx context.Context, c luvus.Client) bool {
	sup, ok, err := w.st.LiveSupervisor(ctx)
	if err != nil || !ok {
		return err == nil
	}
	line, served, err := w.r.supervisorLimit(ctx, w.st, c, sup)
	return err == nil && (line == "" || served)
}

func (w *watcher) autoresume(ctx context.Context, c luvus.Client, caps luvus.Capabilities) {
	if last, ok, err := w.st.LastStartedSupervisor(ctx); err == nil && ok && last.Interrupted() {
		w.tried = last.ID
	}
	p, err := harness.LoadPolicy(w.r.home)
	if err != nil {
		w.say("autoresume: " + err.Error())
		return
	}
	if !p.Supervisor.Autoresume {
		return
	}
	sup, err := w.r.resumeSupervisor(ctx, w.st, c, true, false)
	w.flushWarns()
	switch {
	case err != nil:
		w.say("autoresume: " + err.Error())
	case sup.ID != 0:
		var trust trustReport
		if w.r.trust.id == sup.ID {
			trust = w.r.trust
		}
		if _, fresh, err := w.st.SupervisorFresh(ctx, sup); err != nil {
			w.say("autoresume: " + err.Error())
		} else if fresh {
			if trust.fields, trust.help, err = w.r.settleLaunch(w.r.ctx(), w.st, c, sup); err != nil {
				w.say("autoresume: " + err.Error())
				return
			}
		}
		ref := "supervisor " + state.SupervisorRef(sup.ID)
		w.say(ref + " resumed")
		for _, f := range trust.fields {
			w.say(ref + " " + f[0] + ": " + f[1])
		}
		for _, h := range trust.help {
			w.say(ref + ": " + h)
		}
		w.deliver(ctx, c, caps)
	}
}

func (w *watcher) agentStatus(ctx context.Context, c luvus.Client, caps luvus.Capabilities, data json.RawMessage) error {
	var ev struct {
		Pane   string `json:"pane"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(data, &ev); err != nil {
		return err
	}
	sup, ok, err := w.st.LiveSupervisor(ctx)
	if err != nil {
		return err
	}
	if ok && sup.Status == state.AttemptRunning && sup.PaneID == ev.Pane && sup.ServerGeneration == caps.ServerGeneration {
		from := w.turnBegan(state.SupervisorRef(sup.ID), sup.CreatedAt, ev.Status)
		if ev.Status == "idle" || ev.Status == "done" {
			if err := w.st.NoteSupervisorTurn(ctx, sup); err != nil {
				return err
			}
			turn := paneTurn{state.SupervisorRef(sup.ID), sup.Harness, sup.Account, sup.PaneID, func() string { return sup.Session }}
			if err := w.liftLimit(ctx, c, turn, from); err != nil {
				return err
			}
		}
		if err := w.turnSeen(ctx, ev.Status); err != nil {
			return err
		}
		w.deliver(ctx, c, caps)
		return nil
	}
	live, err := w.st.LiveAttempts(ctx)
	if err != nil {
		return err
	}
	for _, a := range live {
		if a.Status == state.AttemptRunning && !a.Reader && a.PaneID == ev.Pane && a.ServerGeneration == caps.ServerGeneration {
			if stands, err := w.limitStands(ctx, c, a, ev.Status); err != nil || stands {
				return err
			}
			return w.observe(ctx, c, a, ev.Status)
		}
	}
	return nil
}

func (w *watcher) catchUp(ctx context.Context, c luvus.Client, caps luvus.Capabilities, carried map[int64]bool) error {
	sup, ok, err := w.st.LiveSupervisor(ctx)
	if err != nil {
		return err
	}
	if ok && sup.ServerGeneration == caps.ServerGeneration {
		if ag, err := c.Explain(ctx, sup.PaneID); err == nil && ag.Status != "working" {
			w.turnBegan(state.SupervisorRef(sup.ID), sup.CreatedAt, ag.Status)
		}
	}
	live, err := w.st.LiveAttempts(ctx)
	if err != nil {
		return err
	}
	for _, a := range live {
		if a.Status != state.AttemptRunning || a.Reader || a.ServerGeneration != caps.ServerGeneration {
			continue
		}
		ag, err := c.Explain(ctx, a.PaneID)
		if err != nil {
			continue
		}
		last, err := w.st.LastAttemptEvent(ctx, a.ID)
		if err != nil {
			return err
		}
		prev := "working"
		switch {
		case carried[a.ID]:
		case (last == "attempt.quiet" || last == "attempt.idle" || last == "attempt.limited") && ag.Status != "blocked":
			prev = ag.Status
		case last == "attempt.blocked" && (ag.Status != "working" || harness.Prefills(a.Harness)):
			prev = "blocked"
		case last == "attempt.long", last == "attempt.working", last == "attempt.blocked":
		case ag.Status == "idle" && last != "attempt.keys" && last != "attempt.sent":
			prev = "idle"
			if a.Harness == "opencode" && argvSession(a.Argv) != "" {
				prev = "idle?"
			}
		}
		w.seen[a.ID] = prev
		if prev == "idle?" {
			w.heldAt[a.ID] = w.r.env.Now()
			continue
		}
		if ag.Status == "working" && w.turns[a.ID] == nil {
			since, long, err := w.st.TurnStart(ctx, a.ID)
			if err != nil {
				return err
			}
			if since.IsZero() {
				since = w.r.env.Now()
			}
			w.turns[a.ID] = &turn{since: since, long: long}
		}
		if err := w.observe(ctx, c, a, ag.Status); err != nil {
			return err
		}
	}
	return nil
}

func (w *watcher) unblock(ctx context.Context, c luvus.Client, caps luvus.Capabilities) error {
	live, err := w.st.LiveAttempts(ctx)
	if err != nil {
		return err
	}
	for _, a := range live {
		if a.Status != state.AttemptRunning || a.ServerGeneration != caps.ServerGeneration || w.seen[a.ID] == "blocked" || !harness.Prefills(a.Harness) {
			continue
		}
		last, err := w.st.LastAttemptEvent(ctx, a.ID)
		if err != nil {
			return err
		}
		if last != "attempt.blocked" {
			continue
		}
		if ag, err := c.Explain(ctx, a.PaneID); err == nil && ag.Status == "working" {
			if err := w.observe(ctx, c, a, "working"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *watcher) longTurns(ctx context.Context) error {
	live, err := w.st.LiveAttempts(ctx)
	if err != nil {
		return err
	}
	running := map[int64]bool{}
	for _, a := range live {
		running[a.ID] = a.Status == state.AttemptRunning
	}
	for id, t := range w.turns {
		if !running[id] {
			delete(w.turns, id)
			continue
		}
		if t.long || w.r.env.Now().Sub(t.since) < longTurn {
			continue
		}
		err := w.st.NoteAttempt(ctx, id, "long", longDetail)
		if errors.Is(err, state.ErrConflict) {
			continue
		}
		if err != nil {
			return err
		}
		t.long = true
		w.say(state.AttemptRef(id) + " long: " + longDetail)
	}
	return nil
}

func (w *watcher) observe(ctx context.Context, c luvus.Client, a state.Attempt, status string) error {
	from := w.turnBegan(state.AttemptRef(a.ID), a.CreatedAt, status)
	if err := w.liftLimit(ctx, c, w.attemptTurn(ctx, a), from); err != nil {
		return err
	}
	if held, err := w.firstTurn(ctx, a, status); err != nil || held {
		return err
	}
	prev := w.seen[a.ID]
	if prev == "held" && (status == "done" || status == "idle") {
		delete(w.blockedPending, a.ID)
		return nil
	}
	var screen string
	if status == "blocked" {
		if _, pending := w.blockedPending[a.ID]; !pending {
			if prev != "blocked" {
				w.blockedPending[a.ID] = struct{}{}
			}
			return nil
		}
		if s, err := c.Read(ctx, a.PaneID, luvus.ScreenLines); err == nil && s.TerminalID == a.TerminalID {
			if !harness.Waiting(a.Harness, s.Text) {
				return nil
			}
			screen = s.Text
		}
	}
	delete(w.blockedPending, a.ID)
	if status == "working" {
		delete(w.unread, a.ID)
	}
	t := w.turns[a.ID]
	switch {
	case status != "working":
		delete(w.turns, a.ID)
	case t == nil:
		w.turns[a.ID] = &turn{since: w.r.env.Now()}
	}
	resumed := prev == "blocked"
	if status == "working" && !resumed {
		last, err := w.st.LastAttemptEvent(ctx, a.ID)
		if err != nil {
			return err
		}
		switch {
		case last == "attempt.blocked" && harness.Prefills(a.Harness):
			prev, resumed = "blocked", true
		case last == "attempt.quiet", last == "attempt.idle", last == "attempt.limited":
			prev, resumed = strings.TrimPrefix(last, "attempt."), true
		}
	}
	if prev == status {
		return nil
	}
	w.seen[a.ID] = status
	delete(w.heldAt, a.ID)
	ref := state.AttemptRef(a.ID)
	switch status {
	case "working":
		if resumed {
			if err := w.st.NoteAttempt(ctx, a.ID, "working", ""); !errors.Is(err, state.ErrConflict) {
				return err
			}
		}
	case "blocked":
		return w.noteBlocked(ctx, c, a, "", screen)
	case "done", "idle":
		if status == "idle" && prev != "working" && prev != "blocked" {
			return nil
		}
		if session := argvSession(a.Argv); a.Harness == "opencode" && session != "" && (w.busy == nil || w.busy[session]) {
			if t == nil {
				since, long, err := w.st.TurnStart(ctx, a.ID)
				if err != nil {
					return err
				}
				if since.IsZero() {
					since = w.r.env.Now()
				}
				t = &turn{since: since, long: long}
			}
			w.turns[a.ID] = t
			w.hold(ctx, a)
			return nil
		}
		s, err := c.Read(ctx, a.PaneID, luvus.ScreenLines)
		if err != nil && terminalFault(ctx, c, err) {
			if first, ok := w.unread[a.ID]; !ok {
				w.unread[a.ID] = w.r.env.Now()
				return err
			} else if w.r.env.Now().Sub(first) < unreadGrace {
				return err
			}
		} else if err != nil {
			return err
		} else {
			delete(w.unread, a.ID)
			w.r.screens.put(a.ID, s.Text)
		}
		line, ok := harness.LimitAt(a.Harness, s.Text, time.Local, w.r.env.Now())
		refusal, refused := harness.Refusal(a.Harness, s.Text)
		if refused {
			line, ok = state.Refused+refusal, true
		}
		var end time.Time
		var ended bool
		if stands, known := harness.LimitStands(a.Harness, s.Text); ok && !refused && known {
			if end, ended, err = w.st.EndedLimit(ctx, a.Harness, a.Account); err != nil {
				return err
			}
			if ok = stands || !ended; !ok {
				session := w.attemptTurn(ctx, a).session()
				w.r.proofReader().Prefer(session, harness.AccountFolder(w.r.env.Getenv, a.Harness, a.Account))
				ok = w.r.refusedOneModel(ctx, a.Harness, session, line, end)
			}
		}
		if ok {
			seen, err := w.st.LastLimit(ctx, a.ID)
			if err != nil {
				return err
			}
			again := ended && from.After(end)
			if !refused && seen != line {
				prev, known := harness.LimitUntil(a.Harness, seen, time.Local, w.r.env.Now())
				again = again || known && !prev.After(w.r.env.Now())
			}
			if shown(seen) != shown(line) || again {
				var err error
				if refused {
					err = w.st.NoteAttempt(ctx, a.ID, "limited", line)
				} else {
					until, _ := harness.LimitUntil(a.Harness, line, time.Local, w.r.env.Now())
					if err = fireLimitResets(ctx, w.st); err == nil {
						err = w.st.NoteAttemptLimited(ctx, a.ID, line, harness.LimitProvider(a.Harness), until)
					}
				}
				if errors.Is(err, state.ErrConflict) {
					return nil
				}
				if err != nil {
					return err
				}
				w.alert(ctx, "attempt.limited", ref, ref+" limited: "+line)
				return nil
			}
		}
		since, _, err := w.st.TurnStart(ctx, a.ID)
		if err != nil {
			return err
		}
		start := since
		if t != nil {
			start = t.since
		}
		apiError, _ := harness.APIError(a.Harness, s.Text)
		if age := w.r.env.Now().Sub(start); apiError == "" && !since.IsZero() && age >= 0 && age < quietGrace {
			return nil
		}
		if refused {
			apiError = state.Refused + refusal
		}
		left, _, err := w.st.LeftSpare(ctx, a)
		if err != nil {
			return err
		}
		if !ok && left == "" && apiError == "" && !w.workers && a.RunnerID == 0 && s.TerminalID == a.TerminalID && !harness.Interrupted(a.Harness, s.Text) && !harness.Waiting(a.Harness, s.Text) && w.shareHeld(a.Harness, a.Account) {
			waits, err := w.st.NoteHeldTurnEnd(ctx, a.ID)
			if errors.Is(err, state.ErrConflict) {
				return nil
			}
			if err != nil {
				return err
			}
			if waits {
				w.say(ref + " waits at your own share")
				return nil
			}
		}
		remind := false
		if !ok && apiError == "" {
			if remind, err = w.canRemind(ctx, a, s); err != nil {
				return err
			}
		}
		kind, detail, reminded, err := w.st.RecordTurnEnd(ctx, a.ID, apiError, remind)
		if errors.Is(err, state.ErrConflict) {
			return nil
		}
		if err != nil {
			return err
		}
		if reminded {
			return w.remind(ctx, c, a)
		}
		w.alert(ctx, kind, ref, ref+" quiet: "+detail)
	}
	return nil
}

func (w *watcher) confirmBlocked(ctx context.Context, c luvus.Client) error {
	if len(w.blockedPending) == 0 {
		return nil
	}
	live, err := w.st.LiveAttempts(ctx)
	if err != nil {
		return err
	}
	checked := map[int64]bool{}
	for _, a := range live {
		if _, ok := w.blockedPending[a.ID]; !ok {
			continue
		}
		checked[a.ID] = true
		ag, err := c.Explain(ctx, a.PaneID)
		if err != nil {
			continue
		}
		if err := w.observe(ctx, c, a, ag.Status); err != nil {
			return err
		}
	}
	for id := range w.blockedPending {
		if !checked[id] {
			delete(w.blockedPending, id)
		}
	}
	return nil
}

func (w *watcher) noteBlocked(ctx context.Context, c luvus.Client, a state.Attempt, title, screen string) error {
	if screen != "" && title == "" && !harness.Waiting(a.Harness, screen) {
		return nil
	}
	detail := title
	if detail == "" {
		if ag, err := c.Explain(ctx, a.PaneID); err == nil {
			detail = ag.Hint
		}
	}
	if a.Harness == "codex" {
		if q, ok := harness.Question(a.Harness, screen); ok {
			detail = q
		}
	}
	err := w.st.NoteAttempt(ctx, a.ID, "blocked", detail)
	if errors.Is(err, state.ErrConflict) {
		return nil
	}
	if err != nil {
		return err
	}
	w.seen[a.ID] = "blocked"
	ref := state.AttemptRef(a.ID)
	w.alert(ctx, "attempt.blocked", ref, ref+" blocked: "+detail)
	return nil
}

func shown(line string) string {
	line, _, _ = strings.Cut(line, " (~")
	return line
}

func (w *watcher) alert(ctx context.Context, kind, ref, text string) {
	w.say(text)
	if !w.notify || kind == "attempt.idle" {
		return
	}
	w.record(ctx, owedAlert{kind, ref, text})
	w.send(ctx, kind, ref, text)
}

type owedAlert struct{ kind, ref, text string }

func (w *watcher) record(ctx context.Context, add ...owedAlert) {
	w.alerting.Lock()
	defer w.alerting.Unlock()
	w.owed = append(w.owed, add...)
	for len(w.owed) > 0 {
		a := w.owed[0]
		if err := w.st.RecordAlert(ctx, a.kind, a.ref, a.text, w.appURL(ctx, a.ref)); err != nil {
			w.sayOnce(&w.refused, "alert feed: "+err.Error())
			return
		}
		w.owed, w.refused = w.owed[1:], said{}
	}
}

func (w *watcher) feedFailed(err error) {
	w.alerting.Lock()
	defer w.alerting.Unlock()
	w.sayOnce(&w.refused, "alert feed: "+err.Error())
}

func (w *watcher) send(ctx context.Context, kind, ref, text string) {
	name, args, extra := w.notifier(ctx, kind, ref, text)
	bin, err := harness.LookPath(name, w.r.env.Getenv("PATH"))
	if err != nil {
		if extra != nil {
			w.noteNotify(err)
		}
		return
	}
	env := append(w.r.env.Environ(), extra...)
	w.pending.Add(1)
	go func() {
		defer w.pending.Done()
		if extra == nil && w.notifyClick(ctx, bin, w.r.fleet.Name, text, ref) {
			return
		}
		nctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), notifyTimeout)
		defer cancel()
		cmd := exec.CommandContext(nctx, bin, args...)
		cmd.Env = env
		proc.KillGroupOnCancel(cmd)
		proc.NoWindow(cmd)
		err := cmd.Run()
		if err == nil {
			w.took.Store(true)
		}
		if extra == nil {
			return
		}
		if err != nil && nctx.Err() != nil {
			err = nctx.Err()
		}
		w.noteNotify(err)
	}()
}

func (w *watcher) notifier(ctx context.Context, kind, ref, text string) (string, []string, []string) {
	p, err := harness.LoadPolicy(w.r.home)
	if err == nil && len(p.Notify) > 0 {
		return p.Notify[0], p.Notify[1:], []string{"HAND_NOTIFY_KIND=" + kind, "HAND_NOTIFY_REF=" + ref, "HAND_NOTIFY_TEXT=" + text, "HAND_NOTIFY_URL=", "HAND_NOTIFY_APP_URL=" + w.appURL(ctx, ref)}
	}
	if _, serr := os.Stat(filepath.Join(w.r.home, harness.PolicyFile)); err != nil && serr == nil && w.warned.CompareAndSwap(false, true) {
		w.say(harness.PolicyFile + " unreadable, using the desktop notifier: " + err.Error())
	}
	name, args := notifyArgv(w.r.fleet.Name, text)
	return name, args, nil
}

func (w *watcher) appURL(ctx context.Context, ref string) string {
	if strings.HasPrefix(ref, "runner:") || strings.HasPrefix(ref, "share:") {
		ref = ""
	}
	path, fragment, err := boardPage(ctx, w.st, ref)
	if err != nil {
		return ""
	}
	return appLink(w.r.fleet.ID, path, fragment)
}

func (w *watcher) flushWarns() {
	w.r.warnMu.Lock()
	warns, lost := w.r.warns, w.r.noteLost
	w.r.warns = nil
	w.r.warnMu.Unlock()
	for _, x := range warns {
		if x != lost {
			w.say(x)
		}
	}
}

func (w *watcher) say(text string) {
	var d toon.Doc
	d.Field("observed", text)
	w.saying.Lock()
	defer w.saying.Unlock()
	_ = w.r.print(&d)
}
