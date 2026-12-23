package board_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

func nextSupervisor(t *testing.T, st *state.Store, harness, session string) {
	t.Helper()
	ctx := context.Background()
	if last, ok, err := st.LatestSupervisor(ctx); err != nil {
		t.Fatal(err)
	} else if ok {
		if _, err := st.EndSupervisor(ctx, last.ID, state.AttemptStopped, "test"); err != nil {
			t.Fatal(err)
		}
	}
	sup, err := st.AddSupervisor(ctx, state.SupervisorSpec{Harness: harness, Model: "m", Argv: []string{"/bin/" + harness, "x"}, Session: session})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SupervisorRunning(ctx, sup.ID, state.Terminal{ServerGeneration: "gen-1", TerminalID: "t1", PaneID: "2", PID: 1, StartMarker: "m"}); err != nil {
		t.Fatal(err)
	}
}

type endsAfterOneSession struct {
	context.Context
	read func() int
}

func (c endsAfterOneSession) Err() error {
	if c.read() > 0 {
		return context.Canceled
	}
	return nil
}

func TestWarmStartsNoSessionAfterAStop(t *testing.T) {
	fx := apiFixture(t, func() time.Time { return frozen })
	root := t.TempDir()
	reader := &transcript.Reader{Paths: transcript.Paths{Claude: root}}
	dir := filepath.Join(root, "projects", "-fleet")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := range 20 {
		id := fmt.Sprintf("0f8fad5b-d9cb-469f-a165-%012d", i)
		if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(claudeTurns(0, 2)), 0o644); err != nil {
			t.Fatal(err)
		}
		nextSupervisor(t, fx.st, "claude", id)
		ids = append(ids, id)
	}
	read := func() int {
		n := 0
		for _, id := range ids {
			if reader.Status("claude", id) != (transcript.Status{}) {
				n++
			}
		}
		return n
	}
	board.Warm(endsAfterOneSession{context.Background(), read}, fx.st, board.Options{Transcript: reader})
	if n := read(); n == 0 || n > 8 {
		t.Fatalf("%d of %d sessions were read, want only those that had started before the stop, at most 8", n, len(ids))
	}
}

func TestWarmExportsOnlyTheLatestOpencodeSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake opencode is a shell script")
	}
	fx := apiFixture(t, func() time.Time { return frozen })
	dir := t.TempDir()
	bin := filepath.Join(dir, "opencode")
	script := "#!/bin/sh\necho \"$@\" >> \"$(dirname \"$0\")/called\"\necho '{\"info\":{},\"messages\":[]}'\n"
	if err := fakebin.WriteExecutable(bin, []byte(script)); err != nil {
		t.Fatal(err)
	}
	called := func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "called"))
		return string(b)
	}
	nextSupervisor(t, fx.st, "opencode", "ses_old")
	nextSupervisor(t, fx.st, "opencode", "ses_new")
	fx.options.Transcript = &transcript.Reader{Paths: transcript.Paths{Opencode: bin}}
	board.Warm(context.Background(), fx.st, fx.options)
	if got := called(); !strings.Contains(got, "ses_new") || strings.Contains(got, "ses_old") {
		t.Fatalf("read ahead: %q, want ses_new alone", got)
	}
	apiInto[board.APITimeline](t, fx.handler(), "/api/v1/timeline")
	if !strings.Contains(called(), "ses_old") {
		t.Fatalf("a request did not read the old session: %q", called())
	}
}
