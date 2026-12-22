package board

import (
	"context"
	"fmt"
	"hash/fnv"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

type version struct {
	seq         int64
	pending     int
	sup         int64
	status      string
	session     string
	agent, hint string
	limited     string
	stale       string
	revision    int64
	entries     uint64
	note        string
	context     transcript.Status
	workers     int
	screens     uint64
	signals     uint64
	unread      uint64
	alerts      int64
	models      int64
	links       uint64
	usage       uint64
	liveUsage   uint64
	boot        int64
	old         string
	day         string
	limits      string
}

type sharedVersion struct {
	mu   sync.Mutex
	at   time.Time
	v    version
	ok   bool
	gen  uint64
	call *versionCall
}

type versionCall struct {
	done chan struct{}
	v    version
	err  error
}

const versionBudget = 30 * time.Second

func (b *Board) sharedVersion(ctx context.Context) (version, error) {
	s := &b.versions
	s.mu.Lock()
	if s.ok && time.Since(s.at) < b.o.Tick*3/4 {
		defer s.mu.Unlock()
		return s.v, nil
	}
	c := s.call
	if c == nil {
		c = &versionCall{done: make(chan struct{})}
		s.call = c
		go b.computeVersion(s, c, s.gen)
	}
	s.mu.Unlock()
	select {
	case <-c.done:
		return c.v, c.err
	case <-ctx.Done():
		return version{}, ctx.Err()
	}
}

func (b *Board) computeVersion(s *sharedVersion, c *versionCall, gen uint64) {
	ctx, cancel := context.WithTimeout(context.Background(), versionBudget)
	defer cancel()
	v, err := b.safeVersion(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.call == c {
		s.call = nil
	}
	if err == nil {
		b.computed.Add(1)
		if s.gen == gen {
			s.v, s.at, s.ok = v, time.Now(), true
		}
	}
	c.v, c.err = v, err
	close(c.done)
}

func (b *Board) safeVersion(ctx context.Context) (v version, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("reading the board version: %v", r)
		}
	}()
	return b.version(ctx)
}

func (b *Board) dropVersions() {
	s := &b.versions
	s.mu.Lock()
	s.ok, s.call = false, nil
	s.gen++
	s.mu.Unlock()
}

func (b *Board) attemptUsage(ctx context.Context, a state.Attempt) transcript.Usage {
	if b.o.Transcript == nil {
		return transcript.Usage{}
	}
	getenv := b.o.Harness.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	return b.usageCache.Attempt(ctx, b.o.Transcript, getenv, b.o.Home, a)
}

func (b *Board) version(ctx context.Context) (version, error) {
	v := version{models: b.refresh.done.Load(), boot: b.boot, day: b.now().Format(time.DateOnly)}
	var err error
	if v.seq, err = b.st.LastEventSeq(ctx); err != nil {
		return v, err
	}
	pending, err := b.st.PendingSupervisorInputs(ctx)
	if err != nil {
		return v, err
	}
	v.pending = len(pending)
	sup, ok, err := b.st.LatestSupervisor(ctx)
	if err != nil {
		return v, err
	}
	if ok {
		v.sup, v.status, v.session = sup.ID, sup.Status, sup.Session
		if sup.Status == state.AttemptRunning {
			live := b.pane(ctx, sup)
			v.agent, v.hint, v.limited, v.stale = live.Agent, live.Hint, live.Limited, live.Stale
			if live.Blocked {
				v.revision = live.Revision
			}
		}
	}
	entries, note := b.conversation(ctx, sup, ok, false)
	sum := fnv.New64a()
	for _, e := range entries {
		_, _ = fmt.Fprintf(sum, "%s\x00%s\x00%t\x00%s\x00", e.Role, e.At, e.Queued, e.Text)
	}
	v.entries, v.note = sum.Sum64(), note
	delivered, err := b.st.DeliveredSupervisorInputs(ctx, deliveredLookback)
	if err != nil {
		return v, err
	}
	sent := make([]transcript.Sent, len(delivered))
	for i, in := range delivered {
		sent[i] = transcript.Sent{ID: in.ID, Body: in.Body, CreatedAt: in.CreatedAt}
	}
	took, latest := map[int64]bool{}, int64(0)
	for id := range transcript.Pair(entries, sent) {
		took[id], latest = true, max(latest, id)
	}
	now, grace := b.now(), fnv.New64a()
	for _, in := range delivered {
		if !took[in.ID] && in.AnsweredAt == "" && in.ID > latest && now.Sub(parse(in.DeliveredAt)) < unreadGrace {
			_, _ = fmt.Fprintf(grace, "%d\x00", in.ID)
		}
	}
	v.unread = grace.Sum64()
	if ok && b.o.Transcript != nil {
		v.context = b.o.Transcript.Status(sup.Harness, sup.Session)
	}
	if v.alerts, err = b.st.LatestAlertSeq(ctx); err != nil {
		return v, err
	}
	limits, err := b.apiLimits(ctx)
	if err != nil {
		return v, err
	}
	v.limits = fmt.Sprint(limits)
	v.old = b.artifactWarning()
	v.links = b.linkDigest()
	usages, err := b.st.Usages(ctx)
	if err != nil {
		return v, err
	}
	usageSum := fnv.New64a()
	for _, u := range usages {
		_, _ = fmt.Fprintf(usageSum, "%s\x00%d\x00%d\x00%s\x00%s\x00%d\x00%d\x00%d\x00%d\x00", u.Kind, u.ID, u.TaskID, u.Model, u.EndedAt, u.Input, u.CacheWrite, u.CacheRead, u.Output)
	}
	v.usage = usageSum.Sum64()
	live, err := b.st.LiveAttempts(ctx)
	if err != nil {
		return v, err
	}
	if b.o.Transcript != nil {
		uctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		type liveResult struct {
			id int64
			u  transcript.Usage
		}
		results := make(chan liveResult, len(live))
		var wg sync.WaitGroup
		for _, a := range live {
			wg.Add(1)
			go func(a state.Attempt) {
				defer wg.Done()
				results <- liveResult{id: a.ID, u: b.attemptUsage(uctx, a)}
			}(a)
		}
		wg.Wait()
		close(results)
		for r := range results {
			h := fnv.New64a()
			_, _ = fmt.Fprintf(h, "%d\x00%d\x00%d\x00%d\x00%d\x00", r.id, r.u.Input, r.u.CacheWrite, r.u.CacheRead, r.u.Output)
			v.liveUsage += h.Sum64()
		}
		cancel()
		b.usageCache.Forget(b.o.Transcript, live)
	}
	signals, err := b.signals(ctx, live)
	if err != nil {
		return v, err
	}
	for id, e := range signals {
		h := fnv.New64a()
		_, _ = fmt.Fprintf(h, "%d\x00%d\x00%s", id, e.Seq, e.Kind)
		v.signals += h.Sum64()
	}
	workers, err := b.workers(ctx, live, signals, ok && sup.Status == state.AttemptRunning, true)
	v.workers = len(workers)
	screens := fnv.New64a()
	for _, w := range workers {
		_, _ = fmt.Fprintf(screens, "%s\x00%d\x00%s\x00%s\x00", w.Ref, w.Revision, w.Digest, w.Screen)
	}
	v.screens = screens.Sum64()
	return v, err
}
