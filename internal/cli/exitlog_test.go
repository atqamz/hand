package cli

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestExitLogIgnoresARecordOlderThanExitKeep(t *testing.T) {
	t.Parallel()
	l := &exitLog{m: map[string]exitRecord{
		"old":   {reason: "terminal exited (code 3)", code: 3, at: time.Now().Add(-exitKeep - time.Second)},
		"fresh": {reason: "terminal exited (code 4)", code: 4, at: time.Now()},
	}}
	l.budget()
	if got := l.wait(context.Background(), "old"); got != "terminal exited" {
		t.Fatalf("old record reported as %q", got)
	}
	if got := l.wait(context.Background(), "fresh"); got != "terminal exited (code 4)" {
		t.Fatalf("fresh record reported as %q", got)
	}
}

func TestExitLogNoteReportsSignalOverCode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, detail, want string
		code               int
		hasCode            bool
	}{
		{"signal", `{"exit_code":null,"signal":"SIGKILL"}`, "terminal exited (signal SIGKILL)", 0, false},
		{"signal beats code", `{"exit_code":9,"signal":"SIGTERM"}`, "terminal exited (signal SIGTERM)", 0, false},
		{"code", `{"exit_code":3,"signal":null}`, "terminal exited (code 3)", 3, true},
		{"zero code", `{"exit_code":0}`, "terminal exited (code 0)", 0, true},
		{"empty signal", `{"exit_code":2,"signal":""}`, "terminal exited (code 2)", 2, true},
		{"neither", `{}`, "terminal exited", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &exitLog{m: map[string]exitRecord{}}
			l.note(json.RawMessage(`{"terminal_id":"t","detail":` + tc.detail + `}`))
			l.budget()
			if got := l.wait(context.Background(), "t"); got != tc.want {
				t.Fatalf("reason = %q, want %q", got, tc.want)
			}
			if code, ok := l.codeOf("t"); ok != tc.hasCode || (tc.hasCode && code != tc.code) {
				t.Fatalf("code = %d, %v", code, ok)
			}
		})
	}
}

func TestExitLogWaitStopsWhenTheContextIsCancelled(t *testing.T) {
	l := &exitLog{m: map[string]exitRecord{}}
	old := exitWait
	exitWait = 10 * time.Second
	t.Cleanup(func() { exitWait = old })
	l.budget()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if got := l.wait(ctx, "t"); got != "terminal exited" || time.Since(start) > time.Second {
		t.Fatalf("wait = %q after %v", got, time.Since(start))
	}
}
