package usage_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
	tokenusage "github.com/atqamz/hand/internal/usage"
)

const opencodeUsageExport = `{"messages":[` +
	`{"info":{"role":"assistant","finish":"stop","time":{"created":1790570001000},"tokens":{"input":10,"output":5,"reasoning":2,"cache":{"read":1,"write":1}}},"parts":[{"type":"text","text":"first"}]}]}`

var opencodeUsageWant = transcript.Usage{Input: 10, CacheWrite: 1, CacheRead: 1, Output: 7}

func TestMain(m *testing.M) {
	fakebin.Main(map[string]func([]string) int{"opencode": func(args []string) int {
		p := fakebin.Params()
		if a := strings.Join(args, " "); p["args"] != "" && a != p["args"] {
			fmt.Fprintln(os.Stderr, "bad args:", a)
			return 1
		}
		resp, err := http.Get(p["url"])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer resp.Body.Close()
		if _, err := io.Copy(os.Stdout, resp.Body); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println()
		return 0
	}})
	os.Exit(m.Run())
}

type stalledCacheFixture struct {
	rd      *transcript.Reader
	getenv  func(string) string
	home    string
	a       state.Attempt
	b       state.Attempt
	started chan struct{}
	release func()
}

func newStalledCacheFixture(t *testing.T) stalledCacheFixture {
	t.Helper()
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude", "projects", "-fleet")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	session := "33333333-3333-4333-8333-333333333333"
	line := `{"type":"assistant","timestamp":"2026-09-26T00:00:00Z","message":{"id":"m1","model":"sonnet","stop_reason":"end_turn","usage":{"input_tokens":10,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0},"content":[{"type":"text","text":"x"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(claudeDir, session+".jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	releaseCh := make(chan struct{})
	var once, startOnce sync.Once
	unblock := func() { once.Do(func() { close(releaseCh) }) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		startOnce.Do(func() { close(started) })
		<-releaseCh
		_, _ = io.WriteString(w, opencodeUsageExport)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(unblock)
	bin := fakebin.Install(t, t.TempDir(), "opencode", "opencode", map[string]string{"url": srv.URL, "args": "session export --standalone ses_1"})
	return stalledCacheFixture{
		rd: &transcript.Reader{Paths: transcript.Paths{Claude: filepath.Join(home, ".claude"), Opencode: bin, OpencodeData: t.TempDir()}},
		getenv: func(k string) string {
			if k == "HOME" {
				return home
			}
			return ""
		},
		home:    home,
		a:       state.Attempt{ID: 1, TaskID: 1, Harness: "opencode", Status: state.AttemptRunning, Argv: []string{"opencode", "--session", "ses_1"}},
		b:       state.Attempt{ID: 2, TaskID: 1, Harness: "claude", Status: state.AttemptRunning, Argv: []string{"claude", "--session-id", session}},
		started: started,
		release: unblock,
	}
}

func startStalledAttempt(t *testing.T, cache *tokenusage.Cache, f stalledCacheFixture) <-chan transcript.Usage {
	t.Helper()
	done := make(chan transcript.Usage, 1)
	go func() { done <- cache.Attempt(context.Background(), f.rd, f.getenv, f.home, f.a) }()
	select {
	case <-f.started:
	case <-time.After(5 * time.Second):
		t.Fatal("opencode export did not start")
	}
	return done
}

func TestCacheAttemptDoesNotBlockAnotherAttemptDuringAStalledRead(t *testing.T) {
	f := newStalledCacheFixture(t)
	var cache tokenusage.Cache
	aDone := startStalledAttempt(t, &cache, f)
	bDone := make(chan transcript.Usage, 1)
	go func() { bDone <- cache.Attempt(context.Background(), f.rd, f.getenv, f.home, f.b) }()
	select {
	case got := <-bDone:
		if got.Input != 10 {
			t.Fatalf("second attempt usage = %+v, want input 10", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second Attempt blocked while another read was stalled")
	}
	select {
	case got := <-aDone:
		t.Fatalf("stalled Attempt returned early: %+v", got)
	default:
	}
	f.release()
	select {
	case got := <-aDone:
		if got != opencodeUsageWant {
			t.Fatalf("stalled attempt usage = %+v, want %+v", got, opencodeUsageWant)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stalled Attempt did not finish after release")
	}
}

func TestCacheForgetDoesNotBlockDuringAStalledRead(t *testing.T) {
	f := newStalledCacheFixture(t)
	var cache tokenusage.Cache
	aDone := startStalledAttempt(t, &cache, f)
	forgetDone := make(chan struct{})
	go func() {
		cache.Forget(f.rd, nil)
		close(forgetDone)
	}()
	select {
	case <-forgetDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Forget blocked while a read was stalled")
	}
	f.release()
	select {
	case got := <-aDone:
		if got != opencodeUsageWant {
			t.Fatalf("stalled attempt usage = %+v, want %+v", got, opencodeUsageWant)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stalled Attempt did not finish after release")
	}
	if got := f.rd.Usage("opencode", "ses_1"); got != (transcript.Usage{}) {
		t.Fatalf("Reader kept the forgotten session: %+v", got)
	}
	noArgv := f.a
	noArgv.Argv = nil
	if got := cache.Attempt(context.Background(), f.rd, f.getenv, f.home, noArgv); got != (transcript.Usage{}) {
		t.Fatalf("Cache kept the session after Forget: %+v", got)
	}
}

func TestCacheConcurrentReadsOfTheSameAttempt(t *testing.T) {
	f := newStalledCacheFixture(t)
	var cache tokenusage.Cache
	const readers = 16
	for range 2 {
		start := make(chan struct{})
		results := make(chan transcript.Usage, readers)
		var wg sync.WaitGroup
		for range readers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				results <- cache.Attempt(context.Background(), f.rd, f.getenv, f.home, f.b)
			}()
		}
		close(start)
		wg.Wait()
		close(results)
		for got := range results {
			if got.Input != 10 {
				t.Fatalf("usage = %+v, want input 10", got)
			}
		}
	}
}
