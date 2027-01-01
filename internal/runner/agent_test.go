package runner

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/desktop/remote"
	"github.com/atqamz/hand/internal/state"
)

type orderWork struct {
	stop  context.CancelFunc
	got   chan error
	ages  []time.Duration
	first func()
	given OrderGiven
	greet func()
}

func (*orderWork) Items(context.Context) ([]state.RunnerItem, error) { return nil, nil }
func (*orderWork) Trim(context.Context, int64) error                 { return nil }
func (*orderWork) Files(context.Context) ([]state.ReportFile, error) { return nil, nil }
func (*orderWork) OpenFile(state.ReportFile) (*os.File, error)       { return nil, os.ErrNotExist }
func (w *orderWork) Rebase(context.Context, int64) error {
	if w.greet != nil {
		w.greet()
	}
	return nil
}

func (*orderWork) SettleFile(context.Context, state.ReportFile, string) error {
	return nil
}

func (*orderWork) KeepAttached(int64, AttachedFile, int64, []byte) (int64, error) {
	return 0, nil
}

func (w *orderWork) Order(ctx context.Context, o OrderGiven) ([]byte, error) {
	w.given = o
	if w.first != nil && len(w.ages) == 0 {
		w.first()
	}
	if w.ages = append(w.ages, o.Age); len(w.ages) == cap(w.got) {
		w.stop()
	}
	w.got <- ctx.Err()
	return []byte(`{}`), nil
}

func TestAnOrderThatIsRunningIsNotCancelledByTheEndOfItsConnection(t *testing.T) {
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "event: hello\ndata: {\"host\":\"v1\"}\n\nevent: order\ndata: {\"id\":\"o1\",\"kind\":\"attempt.start\",\"body\":{}}\n\n")
	}))
	t.Cleanup(host.Close)
	ctx, cancel := context.WithCancel(context.Background())
	work := &orderWork{stop: cancel, got: make(chan error, 1)}
	a := &Agent{Version: "v1", Work: work, Log: func(string) {}, Dial: func(context.Context, remote.Link, string) (string, func(), error) {
		return strings.TrimPrefix(host.URL, "http://"), func() {}, nil
	}}
	a.Run(ctx)
	if err := <-work.got; err != nil {
		t.Fatalf("the order ran under a context that ended: %v", err)
	}
}

func TestAnOrderIsAsOldAsTheHostSaysPlusItsWaitOnTheRunner(t *testing.T) {
	const given, hold = time.Second, 50 * time.Millisecond
	for _, c := range []struct {
		name    string
		slow    bool
		created []string
		atLeast time.Duration
	}{
		{"it waited behind a slow one", true, []string{"2026-03-01T00:00:00Z", "2026-03-01T00:00:00Z", "2026-03-01T00:00:00Z"}, given + hold/2},
		{"it did not wait and is 25 hours older than the last", false, []string{"2026-03-02T01:00:00Z", "2026-03-01T00:00:00Z"}, given},
	} {
		t.Run(c.name, func(t *testing.T) {
			readAll := make(chan struct{})
			host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					return
				}
				fmt.Fprint(w, "event: hello\ndata: {\"host\":\"v1\"}\n\n")
				for i, created := range c.created {
					fmt.Fprintf(w, "event: order\ndata: {\"id\":\"o%d\",\"kind\":\"attempt.send\",\"body\":{},\"created_at\":%q,\"age_ms\":%d}\n\n", i+1, created, given.Milliseconds())
				}
				if c.slow {
					pad := ":" + strings.Repeat("x", 32<<10) + "\n"
					for range 2048 {
						io.WriteString(w, pad)
					}
					w.(http.Flusher).Flush()
					close(readAll)
				}
			}))
			t.Cleanup(host.Close)
			ctx, cancel := context.WithCancel(context.Background())
			work := &orderWork{stop: cancel, got: make(chan error, len(c.created))}
			if c.slow {
				work.first = func() {
					select {
					case <-readAll:
						time.Sleep(hold)
					case <-time.After(10 * time.Second):
						t.Error("the runner left the stream unread while an order ran")
					}
				}
			}
			a := &Agent{Version: "v1", Work: work, Log: func(string) {}, Dial: func(context.Context, remote.Link, string) (string, func(), error) {
				return strings.TrimPrefix(host.URL, "http://"), func() {}, nil
			}}
			a.Run(ctx)
			if len(work.ages) != len(c.created) {
				t.Fatalf("ages = %v, want %d orders", work.ages, len(c.created))
			}
			for _, age := range work.ages[1:] {
				if age < c.atLeast || age > time.Minute {
					t.Fatalf("ages = %v, want each after the first from %s to a minute", work.ages, c.atLeast)
				}
			}
		})
	}
}

func TestAnAccountOrderThatLayInTheConnectionIsNotFresh(t *testing.T) {
	const given, minute = time.Second, time.Minute
	for _, c := range []struct {
		name, kind string
		later      Moment
		since      time.Duration
		ages       []time.Duration
	}{
		{"it was read late", "accounts.remove", Moment{minute, minute}, 0, []time.Duration{given + minute, given}},
		{"the steady clock stood still in sleep", "accounts.remove", Moment{0, minute}, 0, []time.Duration{given + minute, given}},
		{"the wall clock was set back", "accounts.remove", Moment{minute, -time.Hour}, 0, []time.Duration{given + minute, given}},
		{"the clock jumped by a little less than the limit", "accounts.remove", Moment{0, AccountsExpiry - given/2}, 0, []time.Duration{given/2 + AccountsExpiry, given}},
		{"the host gave it a minute after its greeting", "accounts.remove", Moment{minute, minute}, minute, []time.Duration{given}},
		{"another kind", "attempt.send", Moment{minute, minute}, 0, []time.Duration{given}},
	} {
		t.Run(c.name, func(t *testing.T) {
			host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					fmt.Fprintf(w, "event: hello\ndata: {\"host\":\"v1\"}\n\nevent: order\ndata: {\"id\":\"o1\",\"kind\":%q,\"body\":{},\"age_ms\":%d,\"since_ms\":%d}\n\n", c.kind, given.Milliseconds(), c.since.Milliseconds())
					w.(http.Flusher).Flush()
					<-r.Context().Done()
				}
			}))
			t.Cleanup(host.Close)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			work := &orderWork{stop: cancel, got: make(chan error, len(c.ages))}
			asked := false
			a := &Agent{Version: "v1", Work: work, Log: func(string) {}, Dial: func(context.Context, remote.Link, string) (string, func(), error) {
				return strings.TrimPrefix(host.URL, "http://"), func() {}, nil
			}, clock: func() Moment {
				if !asked {
					asked = true
					return Moment{}
				}
				return c.later
			}}
			a.Run(ctx)
			if !slices.Equal(work.ages, c.ages) {
				t.Fatalf("ages = %v, want %v", work.ages, c.ages)
			}
		})
	}
}

func TestASignInNoticeWaitsForTheGreetingAndForNoOrder(t *testing.T) {
	running := make(chan struct{})
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, "event: hello\ndata: {\"host\":\"v1\"}\n\nevent: order\ndata: {\"id\":\"o1\",\"kind\":\"attempt.send\",\"body\":{}}\n\nevent: sign-in\ndata: {\"id\":\"s1\"}\n\nevent: order\ndata: {\"id\":\"o2\",\"kind\":\"attempt.send\",\"body\":{}}\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-running:
				fmt.Fprint(w, "event: sign-in\ndata: {\"id\":\"s2\"}\n\n")
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
			}
			<-r.Context().Done()
		}
	}))
	t.Cleanup(host.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	var clock atomic.Int64
	read, told := make(chan struct{}), make(chan string, 2)
	work := &orderWork{stop: cancel, got: make(chan error, 1), greet: func() {
		select {
		case <-read:
		case <-ctx.Done():
		}
		if len(told) != 0 {
			t.Error("a notice was told before the greeting was done")
		}
	}}
	work.first = func() {
		close(running)
		for _, want := range []string{"s1", "s2"} {
			select {
			case got := <-told:
				if got != want {
					t.Errorf("the notice = %q, want %q", got, want)
				}
			case <-ctx.Done():
				t.Errorf("the notice %s did not come while an order ran", want)
			}
		}
	}
	a := &Agent{Version: "v1", Work: work, Log: func(string) {}, SignIn: func(id string) { told <- id }, Dial: func(context.Context, remote.Link, string) (string, func(), error) {
		return strings.TrimPrefix(host.URL, "http://"), func() {}, nil
	}, clock: func() Moment {
		if clock.Add(1) == 4 {
			close(read)
		}
		return Moment{}
	}}
	a.Run(ctx)
	if len(work.ages) != 1 {
		t.Fatalf("%d orders ran, want 1", len(work.ages))
	}
}

func TestAHostOfAnotherBuildGivesNoOrderToRun(t *testing.T) {
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "event: hello\ndata: {\"host\":\"v2\"}\n\nevent: order\ndata: {\"id\":\"o1\",\"kind\":\"attempt.start\",\"body\":{}}\n\n")
	}))
	t.Cleanup(host.Close)
	ctx, cancel := context.WithCancel(context.Background())
	work := &orderWork{stop: cancel, got: make(chan error, 1)}
	var said string
	a := &Agent{Version: "v1", Work: work, Dial: func(context.Context, remote.Link, string) (string, func(), error) {
		return strings.TrimPrefix(host.URL, "http://"), func() {}, nil
	}, Log: func(line string) { said = line; cancel() }}
	a.Run(ctx)
	if !strings.HasPrefix(said, "needs update") || len(work.got) != 0 {
		t.Fatalf("said %q, orders run = %d", said, len(work.got))
	}
}

func TestAnIdleRunnerBeatsWithOneEmptyBatchAndOftenEnough(t *testing.T) {
	if ReportEvery+2*(ReportWait+ReportRetry)+2*time.Second >= state.RunnerSilentAfter {
		t.Fatalf("two lost beats on a slow line make an idle runner unreachable: every %s, waiting %s, again after %s, silent after %s", ReportEvery, ReportWait, ReportRetry, state.RunnerSilentAfter)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	var mu sync.Mutex
	var posts []string
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, "event: hello\ndata: {\"host\":\"v1\"}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		posts = append(posts, r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]+" "+string(body))
		if len(posts) == 3 {
			cancel()
		}
		fmt.Fprint(w, `{"data":{}}`)
	}))
	t.Cleanup(host.Close)
	a := &Agent{Version: "v1", Work: &orderWork{}, Log: func(string) {}, Report: 10 * time.Millisecond, Dial: func(context.Context, remote.Link, string) (string, func(), error) {
		return strings.TrimPrefix(host.URL, "http://"), func() {}, nil
	}}
	a.Run(ctx)
	mu.Lock()
	defer mu.Unlock()
	if len(posts) < 3 {
		t.Fatalf("an idle runner beat %d times", len(posts))
	}
	for _, p := range posts {
		if p != `batch {"items":[]}` {
			t.Fatalf("an idle runner sent %q", posts)
		}
	}
}

func TestAFileThatTheHostRefusesEndsItsStart(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusGone} {
		ctx, cancel := context.WithCancel(context.Background())
		asked := 0
		host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.Contains(r.URL.Path, "/files/"):
				if asked++; asked > 1 {
					cancel()
				}
				w.WriteHeader(status)
			case r.Method == http.MethodGet:
				fmt.Fprint(w, "event: hello\ndata: {\"host\":\"v1\"}\n\nevent: order\ndata: {\"id\":\"o1\",\"kind\":\"attempt.start\",\"body\":{\"attempt\":1,\"files\":[{\"name\":\"note.md\",\"size\":4}]}}\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}
		}))
		work := &orderWork{stop: cancel, got: make(chan error, 1)}
		a := &Agent{Version: "v1", Work: work, Log: func(string) {}, Dial: func(context.Context, remote.Link, string) (string, func(), error) {
			return strings.TrimPrefix(host.URL, "http://"), func() {}, nil
		}}
		a.Run(ctx)
		host.Close()
		if asked != 1 || work.given.Refuse == "" {
			t.Errorf("after a %d the file was asked for %d times and its start was refused with %q, want once and a reason", status, asked, work.given.Refuse)
		}
	}
}
