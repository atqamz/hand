package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
)

func TestWatchExitsWhenItsHomeMoves(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("moving a home whose files are open is Unix-only")
	}
	fx := newAttemptFixture(t)
	fx.start()
	awaitScratch(t, fx.h.home)
	type result struct {
		errOut string
		code   int
	}
	done := make(chan result, 1)
	go func() {
		_, errOut, code := fx.h.runCtx(context.Background(), "watch", "--every", "50ms", "--notify=false")
		done <- result{errOut, code}
	}()
	eventually(t, func() bool { return fx.rt.srv.Subscribers() == 1 })
	old := fx.h.home
	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(old, moved); err != nil {
		t.Fatal(err)
	}
	adopt := *fx.h
	adopt.home = moved
	adopt.ok("init")
	select {
	case r := <-done:
		if r.code != 3 || !strings.Contains(r.errOut, "restart hand watch") {
			t.Fatalf("watch after a move: code=%d stderr=%q", r.code, r.errOut)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watch kept running after its home moved")
	}
	if _, err := os.Stat(old); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the watcher recreated the old home: %v", err)
	}
}

func TestWatchStopsOnTheFirstEventAfterAMove(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("moving a home whose files are open is Unix-only")
	}
	fx := newAttemptFixture(t)
	fx.start()
	awaitScratch(t, fx.h.home)
	done := make(chan int, 1)
	go func() {
		_, _, code := fx.h.runCtx(context.Background(), "watch", "--every", "1h", "--notify=false")
		done <- code
	}()
	eventually(t, func() bool { return fx.rt.srv.Subscribers() == 1 })
	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(fx.h.home, moved); err != nil {
		t.Fatal(err)
	}
	adopt := *fx.h
	adopt.home = moved
	adopt.ok("init")
	if err := os.Remove(filepath.Join(moved, "watch.pid")); err != nil {
		t.Fatal(err)
	}
	fx.rt.set(func(rt *fakeRuntime) { rt.status, rt.hint = "blocked", "Do you want to proceed?" })
	fx.rt.srv.Publish("pane.agent_status_changed", map[string]any{"pane": "2", "status": "blocked", "agent": "claude"})
	select {
	case code := <-done:
		if code != 3 {
			t.Fatalf("watch exit = %d, want 3", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watch handled an event after its home moved")
	}
	if strings.Contains(adopt.ok("wait", "--after", "0", "--timeout", "1ms"), ",attempt.blocked,") {
		t.Fatal("the moved watcher still recorded the event")
	}
}

func TestWatchDoesNotRecreateAHomeThatMovesDuringAWrite(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("moving a home whose files are open is Unix-only")
	}
	dropRuntime := func(fx *attemptFixture) {
		if err := os.Remove(fx.rt.srv.Socket); err != nil {
			fx.h.t.Fatal(err)
		}
		fx.rt.srv.DropSubscribers()
	}
	installLuvus := func(t *testing.T, fx *attemptFixture) {
		fx.h.vars["PATH"] += string(os.PathListSeparator) + filepath.Dir(fakeLuvusAt(t, t.TempDir(), "0.14.3"))
	}
	for _, c := range []struct {
		name string
		arm  func(t *testing.T, fx *attemptFixture, move func()) (subscribed func())
	}{
		{"between a due model listing and its refresh", func(t *testing.T, _ *attemptFixture, move func()) func() {
			was := *cli.ModelsDue
			*cli.ModelsDue = move
			t.Cleanup(func() { *cli.ModelsDue = was })
			return func() {}
		}},
		{"before a reconnect", func(t *testing.T, fx *attemptFixture, move func()) func() {
			installLuvus(t, fx)
			return func() {
				move()
				dropRuntime(fx)
			}
		}},
		{"between the reconnect's home check and the runtime start", func(t *testing.T, fx *attemptFixture, move func()) func() {
			installLuvus(t, fx)
			var dropped, reconnecting atomic.Bool
			fx.h.onGetenv = func(k string) {
				switch {
				case k == "HAND_LUVUS_SOCKET" && dropped.Load():
					reconnecting.Store(true)
				case k == "PATH" && reconnecting.Load():
					move()
				}
			}
			return func() {
				dropped.Store(true)
				dropRuntime(fx)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := newAttemptFixture(t)
			fx.start()
			awaitScratch(t, fx.h.home)
			old, moved := fx.h.home, filepath.Join(t.TempDir(), "moved")
			subscribed := c.arm(t, fx, sync.OnceFunc(func() {
				if err := os.Rename(old, moved); err != nil {
					t.Error(err)
				}
			}))
			type result struct {
				errOut string
				code   int
			}
			done := make(chan result, 1)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() {
				_, errOut, code := fx.h.runCtx(ctx, "watch", "--every", "50ms", "--notify=false")
				done <- result{errOut, code}
			}()
			eventually(t, func() bool { return fx.rt.srv.Subscribers() == 1 || len(done) == 1 })
			subscribed()
			select {
			case r := <-done:
				if r.code != 3 || !strings.Contains(r.errOut, "restart hand watch") {
					t.Fatalf("watch after a move: code=%d stderr=%q", r.code, r.errOut)
				}
			case <-time.After(5 * time.Second):
				cancel()
				<-done
				t.Error("watch kept running after its home moved")
			}
			if _, err := os.Stat(old); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("the watcher recreated the old home: %v", err)
			}
		})
	}
}

func TestWatchEndsForAMovedHomeButNotForAnUnreadableBookmark(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	fx.awaitWorker()
	fakeNotify(t, fx)
	fx.watchExited = make(chan struct{})
	var checks atomic.Int64
	fx.rt.srv.Handle("terminal.backend.validate", func(p json.RawMessage) (any, error) {
		checks.Add(1)
		return fx.rt.validate(p)
	})
	stop := startWatch(t, fx, "--every", "20ms")
	root := fx.h.vars["SECONDHAND_HOME"]
	entries, err := os.ReadDir(filepath.Join(root, "index"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("index = %v, %v", entries, err)
	}
	path := filepath.Join(root, "index", entries[0].Name())
	kept, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	replace := func(b []byte) {
		t.Helper()
		next := filepath.Join(root, "bookmark.next")
		if err := os.WriteFile(next, b, 0o600); err != nil {
			t.Fatal(err)
		}
		eventually(t, func() bool { return os.Rename(next, path) == nil })
	}
	passes := func() {
		t.Helper()
		want := checks.Load() + 3
		eventually(t, func() bool { return checks.Load() >= want })
	}
	told := func() (n int) {
		for _, a := range alertRows(t, fx) {
			if a.Kind == "supervisor.blocked" && strings.Contains(a.Text, "home moved") {
				n++
			}
		}
		return n
	}
	for outage := 1; outage <= 2; outage++ {
		replace(nil)
		passes()
		if n := told(); n != outage-1 {
			t.Fatalf("outage %d: %d alerts before five minutes", outage, n)
		}
		fx.h.advance(6 * time.Minute)
		eventually(t, func() bool { return told() == outage })
		fx.h.advance(2 * time.Hour)
		passes()
		replace(kept)
		passes()
		if n := told(); n != outage {
			t.Fatalf("outage %d: %d alerts", outage, n)
		}
	}
	for i, c := range []struct {
		name string
		code int
		fill func(dir string)
	}{
		{"an empty folder", 3, func(string) {}},
		{"a damaged database", 2, func(dir string) {
			if err := os.WriteFile(filepath.Join(dir, "hand.db"), []byte(strings.Repeat("damaged ", 1024)), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"a database of a newer schema", 2, func(dir string) { secretSQL(t, dir, "PRAGMA user_version = 100000") }},
	} {
		if i > 0 {
			replace(kept)
			fx.watchExited = make(chan struct{})
			stop = startWatch(t, fx, "--every", "20ms")
			passes()
		}
		other := t.TempDir()
		c.fill(other)
		replace([]byte(other + "\n"))
		select {
		case <-fx.watchExited:
		case <-time.After(30 * time.Second):
			t.Fatalf("watch still runs for a home whose bookmark names %s", c.name)
		}
		if _, code := stop(); code != c.code || !strings.Contains(fx.watchStderr, "restart hand watch") {
			t.Fatalf("%s: watch exit = %d, want %d, stderr:\n%s", c.name, code, c.code, fx.watchStderr)
		}
	}
}

func TestWatchGoesOnWhenItCannotLookAtItsDatabase(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder mode that stops a look inside: not on Windows, and not as root")
	}
	fx := newAttemptFixture(t)
	fx.start()
	fx.awaitWorker()
	var checks atomic.Int64
	fx.rt.srv.Handle("terminal.backend.validate", func(p json.RawMessage) (any, error) {
		checks.Add(1)
		return fx.rt.validate(p)
	})
	out := &syncBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	env := fx.h.env(out, io.Discard)
	env.Context = ctx
	done := make(chan int, 1)
	go func() { done <- cli.Run([]string{"watch", "--every", "20ms"}, env) }()
	stop := sync.OnceValue(func() int {
		cancel()
		return <-done
	})
	t.Cleanup(func() { stop() })
	running := func(ok func() bool) {
		t.Helper()
		eventually(t, func() bool {
			select {
			case code := <-done:
				done <- code
				t.Fatalf("watch ended with exit %d:\n%s", code, out.String())
			default:
			}
			return ok()
		})
	}
	running(func() bool { return checks.Load() > 0 })
	mode, err := os.Stat(fx.h.home)
	if err != nil {
		t.Fatal(err)
	}
	open := func() {
		if err := os.Chmod(fx.h.home, mode.Mode()); err != nil {
			t.Error(err)
		}
	}
	if err := os.Chmod(fx.h.home, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(open)
	running(func() bool { return strings.Contains(out.String(), "home check: stat ") })
	open()
	want := checks.Load() + 3
	running(func() bool { return checks.Load() >= want })
	if code := stop(); code != 0 {
		t.Fatalf("watch exit = %d:\n%s", code, out.String())
	}
}
