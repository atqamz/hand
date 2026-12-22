package desktop_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop"
)

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	at      time.Time
	fn      func()
	stopped bool
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) After(d time.Duration, fn func()) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{at: c.now.Add(d), fn: fn}
	c.timers = append(c.timers, t)
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		t.stopped = true
	}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) delay() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range c.timers {
		if !t.stopped {
			return t.at.Sub(c.now)
		}
	}
	return 0
}

func (c *fakeClock) Advance(d time.Duration) int {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due, keep []*fakeTimer
	for _, t := range c.timers {
		if t.stopped {
			continue
		}
		if !t.at.After(c.now) {
			due = append(due, t)
		} else {
			keep = append(keep, t)
		}
	}
	c.timers = keep
	c.mu.Unlock()
	for _, t := range due {
		t.fn()
	}
	return len(due)
}

type boardRequest struct {
	path, since, issued string
}

type fakeBoard struct {
	mu           sync.Mutex
	status       desktop.Status
	timeline     desktop.Timeline
	version      map[string]int
	issued       map[string]string
	requests     []boardRequest
	full         map[string]int
	fail         bool
	failTimeline bool
	failTasks    bool
	reject       bool

	block        chan struct{}
	blockEntered chan struct{}
	blockPath    string
}

func newFakeBoard() *fakeBoard {
	return &fakeBoard{
		status: desktop.Status{Pill: "ready", Line: "first", Needs: desktop.Needs{},
			Supervisor: &desktop.Supervisor{Ref: "s1", Status: "running", Live: true}},
		timeline: desktop.Timeline{Live: true, Entries: []desktop.Entry{{Role: "supervisor", Text: "first", No: 1}}},
		version:  map[string]int{},
		issued:   map[string]string{},
		full:     map[string]int{},
	}
}

func (b *fakeBoard) setStatus(f func(*desktop.Status)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f(&b.status)
	b.version["/api/v1/status"]++
}

func (b *fakeBoard) setTimeline(f func(*desktop.Timeline)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f(&b.timeline)
	b.version["/api/v1/timeline"]++
}

func (b *fakeBoard) setFail(fail bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.fail = fail
}

func (b *fakeBoard) setFailTimeline(fail bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failTimeline = fail
}

func (b *fakeBoard) setFailTasks(fail bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failTasks = fail
}

func (b *fakeBoard) setReject(reject bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reject = reject
}

func (b *fakeBoard) fullReads(path string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.full[path]
}

func (b *fakeBoard) mark() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.requests)
}

func (b *fakeBoard) seen(from int) []boardRequest {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]boardRequest(nil), b.requests[from:]...)
}

func (b *fakeBoard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	prefix := "/" + fleetID
	if r.URL.Path == prefix+"/proof" {
		proof(w, r)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	if rest != "/api/v1/status" && rest != "/api/v1/timeline" && rest != "/api/v1/tasks" {
		http.NotFound(w, r)
		return
	}
	if c, err := r.Cookie("hand_board_" + fleetID); err != nil || c.Value != testToken {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	b.mu.Lock()
	if b.block != nil && rest == b.blockPath {
		block, entered := b.block, b.blockEntered
		b.mu.Unlock()
		if entered != nil {
			entered <- struct{}{}
		}
		select {
		case <-block:
		case <-r.Context().Done():
			return
		}
		b.mu.Lock()
	}
	since := r.URL.Query().Get("since")
	b.requests = append(b.requests, boardRequest{path: rest, since: since, issued: b.issued[rest]})
	if b.reject && since != "" {
		b.mu.Unlock()
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"status": 400, "code": "bad_cursor", "message": "bad cursor"}})
		return
	}
	if (b.fail && rest == "/api/v1/status") || (b.failTimeline && rest == "/api/v1/timeline") || (b.failTasks && rest == "/api/v1/tasks") {
		b.mu.Unlock()
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"status": 500, "code": "internal", "message": "the status store failed"}})
		return
	}
	cur := fmt.Sprintf("%s#%d", rest, b.version[rest])
	data := any(b.status)
	switch rest {
	case "/api/v1/timeline":
		data = b.timeline
	case "/api/v1/tasks":
		data = desktop.Tasks{}
	}
	b.issued[rest] = cur
	if since != cur {
		b.full[rest]++
	}
	body, err := json.Marshal(map[string]any{
		"version": 1, "fleet": map[string]string{"id": fleetID, "name": "fake"},
		"cursor": cur, "generated_at": "2026-11-09T12:00:00Z", "data": data,
	})
	b.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Hand-Cursor", cur)
	if since == cur {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Write(body)
}

func newBoardApp(t *testing.T, b *fakeBoard) (*desktop.App, *fakeClock) {
	t.Helper()
	srv := httptest.NewServer(b)
	t.Cleanup(srv.Close)
	c := &desktop.HTTPClient{
		Base:  srv.URL,
		Known: []desktop.Fleet{{ID: fleetID, Name: "fake"}},
		Token: func(string) (string, error) { return testToken, nil },
		HTTP:  srv.Client(),
	}
	app := newDesktop(func() (desktop.ReadModel, error) { return c, nil })
	app.DraftDir = t.TempDir()
	clock := newFakeClock()
	app.Clock, app.Now = clock, clock.Now
	app.Boot()
	if app.Err != "" {
		t.Fatalf("boot: %s", app.Err)
	}
	return app, clock
}

func TestRefreshReadsTheStatusInFullWhileAWorkerIsBlocked(t *testing.T) {
	for _, row := range []struct {
		name    string
		screens bool
		want    int
	}{
		{"a board whose status cursor misses worker screens", false, 3},
		{"a board whose status cursor covers them", true, 0},
	} {
		t.Run(row.name, func(t *testing.T) {
			b := newFakeBoard()
			b.setStatus(func(st *desktop.Status) {
				st.Screens = row.screens
				st.Needs.Items = []desktop.Need{{Kind: "worker", Ref: "a1", Word: "BLOCKED", Tone: "fail", Title: "Bash: rm -f x · Proceed?"}}
			})
			app, clock := newBoardApp(t, b)
			app.Show(desktop.BoardScreen)
			app.StartRefresh()
			clock.Advance(desktop.FocusedRefresh)
			before := b.fullReads("/api/v1/status")
			for range 3 {
				clock.Advance(desktop.FocusedRefresh)
			}
			if got := b.fullReads("/api/v1/status") - before; got != row.want {
				t.Fatalf("%d full status reads in 3 ticks with a worker blocked, want %d", got, row.want)
			}
			b.setStatus(func(st *desktop.Status) { st.Needs.Items = nil })
			clock.Advance(desktop.FocusedRefresh)
			before = b.fullReads("/api/v1/status")
			clock.Advance(desktop.FocusedRefresh)
			if got := b.fullReads("/api/v1/status") - before; got != 0 {
				t.Fatalf("%d full status reads with no worker blocked, want 0", got)
			}
		})
	}
}

func TestRefreshSendsTheLastCursorAndLeavesA304Alone(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	app.Show(desktop.BoardScreen)
	status, timeline := app.Status, app.Timeline

	start := b.mark()
	app.StartRefresh()
	if got := clock.delay(); got != desktop.FocusedRefresh {
		t.Fatalf("first interval = %v, want %v", got, desktop.FocusedRefresh)
	}
	if fired := clock.Advance(desktop.FocusedRefresh); fired != 1 {
		t.Fatalf("fired %d timers, want 1", fired)
	}
	if app.Stale != "" {
		t.Fatalf("stale = %q after 304", app.Stale)
	}
	if !reflect.DeepEqual(app.Status, status) || !reflect.DeepEqual(app.Timeline, timeline) {
		t.Fatal("a 304 repainted the screen")
	}
	seen := b.seen(start)
	if len(seen) != 3 {
		t.Fatalf("poll made %d requests, want 3: %+v", len(seen), seen)
	}
	for _, req := range seen {
		if req.since == "" || req.since != req.issued {
			t.Fatalf("%s sent since %q, want the last cursor %q", req.path, req.since, req.issued)
		}
	}

	b.setTimeline(func(tl *desktop.Timeline) {
		tl.Entries = append([]desktop.Entry{{Role: "supervisor", Text: "second", No: 2}}, tl.Entries...)
	})
	start = b.mark()
	clock.Advance(desktop.FocusedRefresh)
	seen = b.seen(start)
	if len(seen) != 3 || seen[0].since == "" || seen[0].since != seen[0].issued || seen[2].since != seen[2].issued {
		t.Fatalf("second poll sent stale cursors: %+v", seen)
	}
	if len(app.Timeline.Entries) == 0 || app.Timeline.Entries[0].Text != "second" {
		t.Fatalf("a 200 did not apply the timeline: %+v", app.Timeline.Entries)
	}
}

func TestRefreshAppliesAChangedStatusOffTheScreen(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	app.Show(desktop.BoardScreen)
	b.setStatus(func(st *desktop.Status) { st.Pill, st.Line = "waiting", "blocked on a decision" })
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	if app.Status.Pill != "waiting" || app.Status.Line != "blocked on a decision" {
		t.Fatalf("status = %+v", app.Status)
	}
}

func TestRefreshIntervalFollowsFocus(t *testing.T) {
	app, clock := newBoardApp(t, newFakeBoard())
	app.StartRefresh()
	if got := clock.delay(); got != desktop.FocusedRefresh {
		t.Fatalf("focused interval = %v, want %v", got, desktop.FocusedRefresh)
	}
	app.SetFocused(false)
	if got := clock.delay(); got != desktop.UnfocusedRefresh {
		t.Fatalf("unfocused interval = %v, want %v", got, desktop.UnfocusedRefresh)
	}
	app.SetFocused(true)
	if got := clock.delay(); got != desktop.FocusedRefresh {
		t.Fatalf("refocused interval = %v, want %v", got, desktop.FocusedRefresh)
	}
}

func TestRefreshClearsAForegroundReadError(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	b.setFail(true)
	b.setStatus(func(st *desktop.Status) { st.Pill = "waiting" })
	app.Refresh()
	if app.Err == "" {
		t.Fatal("the failed refresh left no error")
	}
	b.setFail(false)
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	if app.Err != "" {
		t.Fatalf("error = %q after the poll recovered", app.Err)
	}
	if app.Status.Pill != "waiting" {
		t.Fatalf("status = %+v", app.Status)
	}
}

func TestRefreshKeepsAnErrorWhileTheBoardStillFailsAndClearsItOnceItAnswers(t *testing.T) {
	t.Run("screen", func(t *testing.T) {
		b := newFakeBoard()
		app, clock := newBoardApp(t, b)
		app.Show(desktop.BoardScreen)
		b.setStatus(func(st *desktop.Status) { st.Pill = "waiting" })
		app.StartRefresh()
		clock.Advance(desktop.FocusedRefresh)

		b.setFailTimeline(true)
		app.Refresh()
		if app.Err != "" || app.TimelineErr == "" {
			t.Fatalf("a failed timeline read left error %q and timeline error %q, want only the chat pane's", app.Err, app.TimelineErr)
		}
		if len(app.Timeline.Entries) == 0 {
			t.Fatal("a failed timeline read wiped the held conversation")
		}
		tt := newTester(app)
		mustText(t, tt, "The conversation could not be read", "Waiting on you", "Tasks")
		mustNotText(t, tt, "The board could not be read")
		b.setStatus(func(st *desktop.Status) { st.Line = "still moving" })
		clock.Advance(desktop.FocusedRefresh)
		if app.TimelineErr == "" {
			t.Fatal("a poll that still failed on the timeline cleared the error")
		}

		b.setFailTimeline(false)
		timelineBefore, statusBefore := b.fullReads("/api/v1/timeline"), b.fullReads("/api/v1/status")
		for i := 0; i < 8; i++ {
			clock.Advance(desktop.FocusedRefresh)
		}
		if app.TimelineErr != "" {
			t.Fatalf("timeline error = %q after the timeline answered", app.TimelineErr)
		}
		if got := b.fullReads("/api/v1/timeline") - timelineBefore; got != 1 {
			t.Fatalf("%d full timeline reads after the failure, want 1", got)
		}
		if got := b.fullReads("/api/v1/status") - statusBefore; got != 0 {
			t.Fatalf("%d full status reads after a timeline-only failure, want none", got)
		}
	})

	t.Run("screen with a held cursor", func(t *testing.T) {
		b := newFakeBoard()
		app, clock := newBoardApp(t, b)
		app.Show(desktop.BoardScreen)
		app.StartRefresh()
		b.setTimeline(func(tl *desktop.Timeline) {
			tl.Entries = append(tl.Entries, desktop.Entry{Role: "supervisor", Text: "second", No: 2})
		})
		clock.Advance(desktop.FocusedRefresh)
		b.setTimeline(func(tl *desktop.Timeline) {
			tl.Entries = append(tl.Entries, desktop.Entry{Role: "supervisor", Text: "third", No: 3})
		})
		clock.Advance(desktop.FocusedRefresh)

		b.setFailTimeline(true)
		app.Show(desktop.BoardScreen)
		if app.TimelineErr == "" {
			t.Fatal("a failed timeline read left no error")
		}
		b.setFailTimeline(false)
		timelineBefore := b.fullReads("/api/v1/timeline")
		for i := 0; i < 12; i++ {
			clock.Advance(desktop.FocusedRefresh)
		}
		if app.Err != "" {
			t.Fatalf("error = %q after the timeline answered", app.Err)
		}
		if len(app.Timeline.Entries) == 0 {
			t.Fatal("the timeline was not fetched after the error")
		}
		if got := b.fullReads("/api/v1/timeline") - timelineBefore; got != 1 {
			t.Fatalf("%d full timeline reads after the failure, want 1", got)
		}
	})

	t.Run("status", func(t *testing.T) {
		b := newFakeBoard()
		app, clock := newBoardApp(t, b)
		app.Show(desktop.BoardScreen)
		b.setStatus(func(st *desktop.Status) { st.Pill = "waiting" })
		app.StartRefresh()
		clock.Advance(desktop.FocusedRefresh)

		b.setFail(true)
		app.Refresh()
		if app.Err == "" {
			t.Fatal("a failed status read left no error")
		}
		clock.Advance(desktop.FocusedRefresh)
		if app.Err == "" {
			t.Fatal("a poll the board failed cleared the error")
		}

		b.setFail(false)
		statusBefore, timelineBefore := b.fullReads("/api/v1/status"), b.fullReads("/api/v1/timeline")
		for i := 0; i < 8; i++ {
			clock.Advance(desktop.FocusedRefresh)
		}
		if app.Err != "" {
			t.Fatalf("error = %q after the board answered", app.Err)
		}
		if got := b.fullReads("/api/v1/status") - statusBefore; got != 1 {
			t.Fatalf("%d full status reads after the failure, want 1", got)
		}
		if got := b.fullReads("/api/v1/timeline") - timelineBefore; got != 0 {
			t.Fatalf("%d full timeline reads after a status-only failure, want none", got)
		}
		if app.Status.Pill != "waiting" {
			t.Fatalf("status = %+v", app.Status)
		}
	})
}

func TestAPartialPollClearsTheErrorOfTheHalfItAnswered(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	app.Show(desktop.BoardScreen)

	b.setFail(true)
	app.Retry()
	if app.Err == "" {
		t.Fatal("the failed status read left no error")
	}

	b.setFail(false)
	b.setStatus(func(st *desktop.Status) { st.Line = "moving" })
	b.setFailTimeline(true)
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	if app.TimelineErr == "" {
		t.Fatal("the failed timeline read left no error in the chat pane")
	}

	b.setFailTimeline(false)
	for range 4 {
		clock.Advance(desktop.FocusedRefresh)
	}
	if app.Err != "" || app.TimelineErr != "" {
		t.Fatalf("error = %q, timeline error = %q after the status recovered, then a clean poll", app.Err, app.TimelineErr)
	}
	if app.Stale != "" {
		t.Fatalf("stale = %q after a clean poll", app.Stale)
	}
	if app.Status.Line != "moving" {
		t.Fatalf("status = %+v, want the answered half's data", app.Status)
	}
}

func TestAFailedTimelinePollDoesNotBackOffTheOtherReads(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	b.setFailTimeline(true)
	b.setStatus(func(st *desktop.Status) { st.Pill = "waiting" })
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	if app.Status.Pill != "waiting" || app.TimelineErr == "" || app.Stale != "" {
		t.Fatalf("status %q, timeline error %q, stale %q", app.Status.Pill, app.TimelineErr, app.Stale)
	}
	if got := clock.delay(); got != desktop.FocusedRefresh {
		t.Fatalf("a failed timeline backed the next tick off to %v", got)
	}
}

func TestAFailedScreenReadDoesNotStopTheConversation(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	b.setFailTasks(true)
	b.setTimeline(func(tl *desktop.Timeline) {
		tl.Entries = append([]desktop.Entry{{Role: "supervisor", Text: "while tasks failed", No: 2}}, tl.Entries...)
	})
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	if app.Stale == "" {
		t.Fatal("the failed tasks read left no stale note")
	}
	if len(app.Timeline.Entries) == 0 || app.Timeline.Entries[0].Text != "while tasks failed" {
		t.Fatalf("the conversation stopped refreshing: %+v", app.Timeline.Entries)
	}
}

func TestRefreshRecoversFromABadCursor(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	app.Show(desktop.BoardScreen)
	b.setReject(true)
	b.setStatus(func(st *desktop.Status) { st.Pill = "waiting" })
	start := b.mark()
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	if app.Status.Pill != "waiting" {
		t.Fatalf("status = %+v, want the full read after bad_cursor", app.Status)
	}
	if app.Stale != "" {
		t.Fatalf("stale = %q after the retry succeeded", app.Stale)
	}
	seen := b.seen(start)
	if len(seen) != 6 {
		t.Fatalf("poll made %d requests, want a retry of each read: %+v", len(seen), seen)
	}
	for i, want := range []bool{true, false, true, false, true, false} {
		if got := seen[i].since != ""; got != want {
			t.Fatalf("request %d sent since %q, want the full read after bad_cursor: %+v", i, seen[i].since, seen)
		}
	}
}

func readsOf(b *fakeBoard, start int, path string) int {
	n := 0
	for _, req := range b.seen(start) {
		if req.path == path {
			n++
		}
	}
	return n
}

func TestAFailingReadBacksOffOnItsOwn(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	app.Show(desktop.BoardScreen)
	b.setFail(true)
	app.StartRefresh()
	for tick, want := range []int{1, 0, 1, 0, 0, 0, 1} {
		start := b.mark()
		clock.Advance(desktop.FocusedRefresh)
		if got := readsOf(b, start, "/api/v1/status"); got != want {
			t.Fatalf("tick %d read the failing status %d times, want %d", tick+1, got, want)
		}
		for _, path := range []string{"/api/v1/tasks", "/api/v1/timeline"} {
			if got := readsOf(b, start, path); got != 1 {
				t.Fatalf("tick %d read %s %d times, want 1: the failing status must not slow it", tick+1, path, got)
			}
		}
		if got := clock.delay(); got != desktop.FocusedRefresh {
			t.Fatalf("the tick slowed to %v", got)
		}
	}
	mustText(t, newTester(app), "Stale · retrying")

	b.setFail(false)
	for range 20 {
		clock.Advance(desktop.FocusedRefresh)
	}
	if app.Stale != "" {
		t.Fatalf("stale = %q after the board answered", app.Stale)
	}
	mustNotText(t, newTester(app), "Stale · retrying")
	start := b.mark()
	clock.Advance(desktop.FocusedRefresh)
	if got := readsOf(b, start, "/api/v1/status"); got != 1 {
		t.Fatalf("a recovered status is read %d times a tick, want 1", got)
	}
}

func TestAFailingReadBacksOffUpToTheCap(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	b.setFail(true)
	app.StartRefresh()
	var got []int
	for tick := 1; tick <= 125; tick++ {
		start := b.mark()
		clock.Advance(desktop.FocusedRefresh)
		if readsOf(b, start, "/api/v1/status") > 0 {
			got = append(got, tick)
		}
	}
	if want := []int{1, 3, 7, 15, 31, 63, 123}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the failing status was read at ticks %v, want %v", got, want)
	}
}

func TestAFailingReadRetriesWithinItsCapAfterABlur(t *testing.T) {
	down := errors.New("the board did not answer")
	for _, row := range []struct {
		name string
		open func(t *testing.T) (app *desktop.App, fail func(*ui.Tester), reads func() int)
	}{
		{"status", func(t *testing.T) (*desktop.App, func(*ui.Tester), func() int) {
			b := newFakeBoard()
			app, _ := newBoardApp(t, b)
			start := b.mark()
			return app, func(*ui.Tester) { b.setFail(true) }, func() int { return readsOf(b, start, "/api/v1/status") }
		}},
		{"page report", func(t *testing.T) (*desktop.App, func(*ui.Tester), func() int) {
			m := &failingReportRead{ReadModel: &notModifiedPoll{ReadModel: retriedPageReportFixture(t)}}
			app := reportPageApp(t, m)
			return app, func(tt *ui.Tester) {
				m.fails = 1000
				app.OpenRef("a1")
				tt.Frame()
				app.OpenRef("r99")
				tt.Frame()
			}, func() int { return m.reads }
		}},
		{"Companion page", func(t *testing.T) (*desktop.App, func(*ui.Tester), func() int) {
			m := phoneFixture(t)
			return phoneApp(t, m), func(*ui.Tester) { m.readErr = down }, func() int { return m.reads }
		}},
		{"history", func(t *testing.T) (*desktop.App, func(*ui.Tester), func() int) {
			m := newHistModel(goldenFixture(t))
			app := newDesktop(func() (desktop.ReadModel, error) { return m, nil })
			app.DraftDir = t.TempDir()
			app.Boot()
			app.Show(desktop.HistoryScreen)
			return app, func(*ui.Tester) {
				m.timelineErr = down
				app.RetryHistory()
			}, func() int { return len(m.befores) }
		}},
		{"task search", func(t *testing.T) (*desktop.App, func(*ui.Tester), func() int) {
			f := searchFixture(t)
			app, _ := quietApp(t, f, false)
			return app, func(*ui.Tester) {
				f.searchErr = down
				app.SearchNow()
			}, func() int { return f.count("search") }
		}},
		{"project list", func(t *testing.T) (*desktop.App, func(*ui.Tester), func() int) {
			f := searchFixture(t)
			app, _ := quietApp(t, f, false)
			return app, func(*ui.Tester) {
				f.projectsErr = down
				app.Show(desktop.BoardScreen)
				app.Show(desktop.TasksScreen)
			}, func() int { return f.count("projects:" + fleetID) }
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			app, fail, reads := row.open(t)
			clock := newFakeClock()
			app.Clock, app.Now = clock, clock.Now
			tt := newTesterAt(app, 1100, 900)
			fail(tt)
			app.StartRefresh()
			read := func(d time.Duration) bool {
				before := reads()
				clock.Advance(d)
				tt.Frame()
				return reads() != before
			}
			for range 100 {
				read(desktop.FocusedRefresh)
			}
			for tick := 0; !read(desktop.FocusedRefresh); tick++ {
				if tick == 100 {
					t.Fatal("the failing read was never tried again")
				}
			}
			waited := time.Duration(0)
			for range 30 {
				waited += desktop.FocusedRefresh
				if read(desktop.FocusedRefresh) {
					t.Fatalf("the failing read was tried again after %v", waited)
				}
			}
			app.SetFocused(false)
			for {
				waited += desktop.UnfocusedRefresh
				if read(desktop.UnfocusedRefresh) || waited >= 5*time.Minute {
					break
				}
			}
			if waited != time.Minute {
				t.Fatalf("blurred 30 s into a 60 s wait, the failing read was tried again after %v", waited)
			}
		})
	}
}

func TestAFailingTimelineAndAFailingScreenBackOffApart(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	b.setFailTimeline(true)
	b.setFailTasks(true)
	app.StartRefresh()
	for tick, want := range [][3]int{{1, 1, 1}, {1, 0, 0}, {1, 1, 1}, {1, 0, 0}} {
		start := b.mark()
		clock.Advance(desktop.FocusedRefresh)
		got := [3]int{readsOf(b, start, "/api/v1/status"), readsOf(b, start, "/api/v1/tasks"), readsOf(b, start, "/api/v1/timeline")}
		if got != want {
			t.Fatalf("tick %d read status, tasks, timeline %v, want %v", tick+1, got, want)
		}
	}
}

func TestAManualRefreshClearsTheStaleNote(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	app.Show(desktop.BoardScreen)
	b.setFail(true)
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	clock.Advance(2 * desktop.FocusedRefresh)
	if app.Stale == "" {
		t.Fatal("the failed polls left no stale note")
	}

	b.setFail(false)
	app.Refresh()
	if app.Stale != "" {
		t.Fatalf("stale = %q after a successful manual refresh", app.Stale)
	}
	if got := clock.delay(); got != desktop.FocusedRefresh {
		t.Fatalf("interval after the manual refresh = %v, want %v", got, desktop.FocusedRefresh)
	}
}

func TestRefreshPausesWithoutAFleet(t *testing.T) {
	f := &fixture{}
	app := newDesktop(func() (desktop.ReadModel, error) { return f, nil })
	app.DraftDir = t.TempDir()
	clock := newFakeClock()
	app.Clock = clock
	app.Boot()
	app.StartRefresh()
	if fired := clock.Advance(time.Minute); fired != 0 {
		t.Fatalf("fired %d ticks with no fleet", fired)
	}
	if got := clock.delay(); got != 0 {
		t.Fatalf("armed a tick in %v with no fleet", got)
	}
	if got := f.count("poll:" + fleetID); got != 0 {
		t.Fatalf("polled %d times with no fleet", got)
	}
}

func TestAPollThatOutrunsItsTimeoutLeavesTheStaleNote(t *testing.T) {
	f := goldenFixture(t)
	f.pollBlock = make(chan struct{})
	app := newApp(t, f)
	app.PollTimeout = 20 * time.Millisecond
	clock := newFakeClock()
	app.Clock, app.Now = clock, clock.Now
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	if app.Stale != "the board did not answer in time" {
		t.Fatalf("stale = %q after the tick timed out", app.Stale)
	}
	close(f.pollBlock)
	polls := f.count("poll:" + fleetID)
	clock.Advance(desktop.FocusedRefresh)
	if got := f.count("poll:" + fleetID); got != polls {
		t.Fatalf("a tick inside the backoff polled again")
	}
	clock.Advance(desktop.FocusedRefresh)
	if got := f.count("poll:" + fleetID); got != polls+1 {
		t.Fatalf("the retry after the backoff made %d polls, want %d", got, polls+1)
	}
}

func TestFleetSwitchCancelsTheOldLoop(t *testing.T) {
	f := goldenFixture(t)
	f.pollBlock = make(chan struct{})
	f.pollEntered = make(chan struct{}, 1)
	f.pollExited = make(chan struct{}, 1)
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	posted := make(chan func(), 16)
	app.Post = func(fn func()) { posted <- fn }
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	runPosted(t, posted)
	select {
	case <-f.pollEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("the poll never started")
	}
	app.SelectFleet(secondID)
	select {
	case <-f.pollExited:
	case <-time.After(2 * time.Second):
		t.Fatal("the fleet switch did not cancel the poll")
	}
	settle(t, posted)
	if got := f.count("poll:" + fleetID); got != 1 {
		t.Fatalf("the old fleet was polled %d times, want 1", got)
	}
	close(f.pollBlock)
	if fired := clock.Advance(desktop.FocusedRefresh); fired != 1 {
		t.Fatalf("fired %d timers for the new fleet, want 1", fired)
	}
	pumpUntil(t, posted, func() bool { return f.count("poll:"+secondID) > 0 })
	if got := f.count("poll:" + secondID); got == 0 {
		t.Fatal("the selected fleet was not polled")
	}
}

func TestCloseCancelsAPollInFlight(t *testing.T) {
	f := goldenFixture(t)
	f.pollBlock = make(chan struct{})
	f.pollEntered = make(chan struct{}, 1)
	f.pollExited = make(chan struct{}, 1)
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	runPosted(t, posted)
	select {
	case <-f.pollEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("the poll never started")
	}

	app.Close()
	select {
	case <-f.pollExited:
	case <-time.After(2 * time.Second):
		t.Fatal("Close left the poll running")
	}
	settle(t, posted)
	if fired := clock.Advance(time.Minute); fired != 0 {
		t.Fatalf("fired %d ticks after Close", fired)
	}
}

func TestRefreshDropsAScreenTheOperatorLeft(t *testing.T) {
	f := goldenFixture(t)
	f.pollBlock = make(chan struct{})
	f.pollEntered = make(chan struct{}, 1)
	f.pollDone = make(chan struct{}, 1)
	app := newApp(t, f)
	app.Clock = newFakeClock()
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	app.Show(desktop.BoardScreen)
	settle(t, posted)
	app.StartRefresh()
	app.Clock.(*fakeClock).Advance(desktop.FocusedRefresh)
	runPosted(t, posted)
	select {
	case <-f.pollEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("the poll never started")
	}
	f.mu.Lock()
	tl := f.timeline[fleetID]
	tl.Entries = append([]desktop.Entry{{Role: "supervisor", Text: "while away", No: 9}}, tl.Entries...)
	f.timeline[fleetID] = tl
	f.mu.Unlock()

	app.OpenRef("t1")
	settle(t, posted)
	tasks, task := app.Tasks, app.Task
	close(f.pollBlock)
	select {
	case <-f.pollDone:
	case <-time.After(2 * time.Second):
		t.Fatal("the released poll never returned")
	}
	settle(t, posted)

	if app.Screen != desktop.TaskScreen || !reflect.DeepEqual(app.Tasks, tasks) || !reflect.DeepEqual(app.Task, task) {
		t.Fatal("a poll of the old screen replaced the new one")
	}
}

func TestRefreshDropsAPollOlderThanTheLastRead(t *testing.T) {
	f := goldenFixture(t)
	f.pollBlock = make(chan struct{})
	f.pollEntered = make(chan struct{}, 1)
	f.pollDone = make(chan struct{}, 1)
	app := newApp(t, f)
	app.Clock = newFakeClock()
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	app.Show(desktop.BoardScreen)
	settle(t, posted)
	app.StartRefresh()
	app.Clock.(*fakeClock).Advance(desktop.FocusedRefresh)
	runPosted(t, posted)
	select {
	case <-f.pollEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("the poll never started")
	}

	app.Retry()
	settle(t, posted)
	reloaded := app.Timeline
	if len(reloaded.Entries) == 0 {
		t.Fatal("the retry read no timeline")
	}
	f.mu.Lock()
	tl := f.timeline[fleetID]
	tl.Entries = append([]desktop.Entry{{Role: "supervisor", Text: "newer than the poll", No: 8}}, tl.Entries...)
	f.timeline[fleetID] = tl
	f.mu.Unlock()
	close(f.pollBlock)
	select {
	case <-f.pollDone:
	case <-time.After(2 * time.Second):
		t.Fatal("the released poll never returned")
	}
	settle(t, posted)
	if !reflect.DeepEqual(app.Timeline, reloaded) {
		t.Fatalf("a poll older than the last read replaced the screen: %+v", app.Timeline)
	}
}

func TestRearmDropsAQueuedTick(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	posted := make(chan func(), 4)
	app.Post = func(fn func()) { posted <- fn }
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	app.SetFocused(false)
	runPosted(t, posted)
	if got := f.count("poll:" + fleetID); got != 0 {
		t.Fatalf("the tick queued before the rearm ran: %d polls", got)
	}
	if got := clock.delay(); got != desktop.UnfocusedRefresh {
		t.Fatalf("rearmed interval = %v, want %v", got, desktop.UnfocusedRefresh)
	}
	clock.Advance(desktop.UnfocusedRefresh)
	pumpUntil(t, posted, func() bool { return f.count("poll:"+fleetID) > 0 })
}

func TestPollWaitsWhileAnActionRuns(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	app.Clock = newFakeClock()
	posted := make(chan func(), 4)
	app.Post = func(fn func()) { posted <- fn }
	app.Busy = true
	app.StartRefresh()
	app.Clock.(*fakeClock).Advance(desktop.FocusedRefresh)
	runPosted(t, posted)
	if got := f.count("poll:" + fleetID); got != 0 {
		t.Fatalf("a poll overlapped an action: %d polls", got)
	}
	app.Busy = false
	app.Clock.(*fakeClock).Advance(desktop.FocusedRefresh)
	pumpUntil(t, posted, func() bool { return f.count("poll:"+fleetID) > 0 })
}

func TestPollWaitsWhileTheScreenLoads(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	app.StartRefresh()
	app.Reload()
	runPosted(t, posted)
	if !app.Loading {
		t.Fatal("the load is not marked while its fetch runs")
	}
	clock.Advance(desktop.FocusedRefresh)
	if got := f.count("poll:" + fleetID); got != 0 {
		t.Fatalf("a poll overlapped a load: %d polls", got)
	}
	for app.Loading {
		runPosted(t, posted)
	}
	clock.Advance(desktop.FocusedRefresh)
	pumpUntil(t, posted, func() bool { return f.count("poll:"+fleetID) > 0 })
}

func TestAFailedReportLookupDoesNotStallThePoll(t *testing.T) {
	f := goldenFixture(t)
	app := newApp(t, f)
	clock := newFakeClock()
	app.Clock = clock
	posted := make(chan func(), 8)
	app.Post = func(fn func()) { posted <- fn }
	app.StartRefresh()
	app.OpenRef("t1")
	runPosted(t, posted)
	app.OpenRef("r9")
	if app.Loading {
		t.Fatal("the dropped load left Loading set")
	}
	pumpUntil(t, posted, func() bool { return f.count("report:r9") == 1 })
	tt := newTester(app)
	tt.Frame()
	mustText(t, tt, "The report could not be read")
	clock.Advance(desktop.FocusedRefresh)
	pumpUntil(t, posted, func() bool { return f.count("poll:"+fleetID) > 0 })
}

func TestRefreshKeepsTimelineHistory(t *testing.T) {
	f := goldenFixture(t)
	tl := f.timeline[fleetID]
	tl.Older = 42
	f.timeline[fleetID] = tl
	f.older = map[string]desktop.Timeline{fleetID: {
		Entries: []desktop.Entry{{Role: "operator", Text: "the earlier message", At: "2026-10-31T04:40:00Z"}},
	}}
	app := newApp(t, f)
	app.Show(desktop.BoardScreen)
	app.Older()
	f.mu.Lock()
	tl = f.timeline[fleetID]
	tl.Entries = append([]desktop.Entry{{Role: "supervisor", Text: "newer", No: 2}}, tl.Entries...)
	f.timeline[fleetID] = tl
	f.mu.Unlock()
	app.Clock = newFakeClock()
	app.StartRefresh()
	app.Clock.(*fakeClock).Advance(desktop.FocusedRefresh)
	if len(app.Timeline.Entries) == 0 || app.Timeline.Entries[0].Text != "newer" {
		t.Fatalf("the refresh did not apply: %+v", app.Timeline.Entries)
	}
	found := false
	for _, entry := range app.Timeline.Entries {
		if entry.Text == "the earlier message" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the refresh dropped the loaded history: %+v", app.Timeline.Entries)
	}
	if app.Timeline.Older != 0 {
		t.Fatalf("pagination boundary = %d, want the loaded end", app.Timeline.Older)
	}
}

func TestRefreshKeepsTheComposerDraft(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	app.Show(desktop.BoardScreen)
	app.Draft = "half a message"
	b.setTimeline(func(tl *desktop.Timeline) {
		tl.Entries = append([]desktop.Entry{{Role: "supervisor", Text: "newer", No: 2}}, tl.Entries...)
	})
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	if app.Draft != "half a message" {
		t.Fatalf("draft = %q", app.Draft)
	}
	if len(app.Timeline.Entries) == 0 || app.Timeline.Entries[0].Text != "newer" {
		t.Fatalf("timeline = %+v", app.Timeline.Entries)
	}
}

func TestRefreshDoesNotBlockTheRenderPath(t *testing.T) {
	b := newFakeBoard()
	app, clock := newBoardApp(t, b)
	app.Show(desktop.BoardScreen)
	posted := make(chan func(), 4)
	app.Post = func(fn func()) { posted <- fn }
	app.StartRefresh()

	b.mu.Lock()
	b.block, b.blockEntered, b.blockPath = make(chan struct{}), make(chan struct{}, 1), "/api/v1/timeline"
	b.mu.Unlock()
	clock.Advance(desktop.FocusedRefresh)

	render := func() {
		done := make(chan struct{})
		go func() {
			defer close(done)
			newTester(app).Image()
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("the render path waited for the poll")
		}
	}
	render()
	runPosted(t, posted)
	select {
	case <-b.blockEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("the poll never started")
	}
	render()
	b.mu.Lock()
	block := b.block
	b.mu.Unlock()
	close(block)
	settle(t, posted)
}

func runPosted(t *testing.T, posted <-chan func()) {
	t.Helper()
	select {
	case fn := <-posted:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("nothing was posted to the window")
	}
}

func settle(t *testing.T, posted <-chan func()) {
	t.Helper()
	for {
		select {
		case fn := <-posted:
			fn()
		case <-time.After(100 * time.Millisecond):
			return
		}
	}
}

func pumpUntil(t *testing.T, posted <-chan func(), until func() bool) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for !until() {
		select {
		case fn := <-posted:
			fn()
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			t.Fatal("the expected work never ran")
		}
	}
	settle(t, posted)
}

func TestRefreshKeepsTheLastStatusAndClearsAFailedReadOnTheNextAnsweredPoll(t *testing.T) {
	b := newFakeBoard()
	b.setStatus(func(st *desktop.Status) { st.Pill = "waiting" })
	app, clock := newBoardApp(t, b)
	app.StartRefresh()
	clock.Advance(desktop.FocusedRefresh)
	if app.Status.Pill != "waiting" {
		t.Fatalf("status = %+v before the failure", app.Status)
	}
	b.setFail(true)
	app.Show(desktop.BoardScreen)
	if app.Err == "" {
		t.Fatal("the failed read left no error")
	}
	if app.Status.Pill != "waiting" {
		t.Fatalf("the failed read wiped the status: %+v", app.Status)
	}
	if app.Stale == "" {
		t.Fatal("the failed read left no stale mark")
	}
	b.setFail(false)
	statusBefore := b.fullReads("/api/v1/status")
	clock.Advance(desktop.FocusedRefresh)
	if app.Err != "" || app.Stale != "" {
		t.Fatalf("after one answered poll: Err=%q Stale=%q", app.Err, app.Stale)
	}
	if got := b.fullReads("/api/v1/status") - statusBefore; got != 1 {
		t.Fatalf("%d full status reads after the failure, want 1", got)
	}
	if app.Status.Pill != "waiting" {
		t.Fatalf("status = %+v after recovery", app.Status)
	}
}
