package runner

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/desktop/remote"
	"github.com/atqamz/hand/internal/state"
)

type orderWork struct {
	stop context.CancelFunc
	got  chan error
}

func (orderWork) Items(context.Context) ([]state.RunnerItem, error) { return nil, nil }
func (orderWork) Trim(context.Context, int64) error                 { return nil }
func (orderWork) Rebase(context.Context, int64) error               { return nil }

func (w orderWork) Order(ctx context.Context, _ int64, _, _ string, _ []byte) ([]byte, error) {
	w.stop()
	w.got <- ctx.Err()
	return []byte(`{}`), nil
}

func TestAnOrderThatIsRunningIsNotCancelledByTheEndOfItsConnection(t *testing.T) {
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "event: hello\ndata: {\"host\":\"v1\"}\n\nevent: order\ndata: {\"id\":\"o1\",\"kind\":\"attempt.start\",\"body\":{}}\n\n")
	}))
	t.Cleanup(host.Close)
	ctx, cancel := context.WithCancel(context.Background())
	work := orderWork{stop: cancel, got: make(chan error, 1)}
	a := &Agent{Version: "v1", Work: work, Log: func(string) {}, Dial: func(context.Context, remote.Link, string) (string, func(), error) {
		return strings.TrimPrefix(host.URL, "http://"), func() {}, nil
	}}
	a.Run(ctx)
	if err := <-work.got; err != nil {
		t.Fatalf("the order ran under a context that ended: %v", err)
	}
}

func TestAHostOfAnotherBuildGivesNoOrderToRun(t *testing.T) {
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "event: hello\ndata: {\"host\":\"v2\"}\n\nevent: order\ndata: {\"id\":\"o1\",\"kind\":\"attempt.start\",\"body\":{}}\n\n")
	}))
	t.Cleanup(host.Close)
	ctx, cancel := context.WithCancel(context.Background())
	work := orderWork{stop: cancel, got: make(chan error, 1)}
	var said string
	a := &Agent{Version: "v1", Work: work, Dial: func(context.Context, remote.Link, string) (string, func(), error) {
		return strings.TrimPrefix(host.URL, "http://"), func() {}, nil
	}, Log: func(line string) { said = line; cancel() }}
	a.Run(ctx)
	if !strings.HasPrefix(said, "needs update") || len(work.got) != 0 {
		t.Fatalf("said %q, orders run = %d", said, len(work.got))
	}
}
