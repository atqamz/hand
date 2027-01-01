package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/gitcfg"
	runnerpkg "github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
)

func TestARunnerRunsAnOrderOnceAndNeverAStaleOrInterruptedSend(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	r := &runner{env: Env{Now: time.Now, Stderr: io.Discard, Environ: func() []string { return nil },
		Getenv: func(k string) string { return map[string]string{"SECONDHAND_HOME": root}[k] }}}
	joined := func(id string) joinedFleet {
		return joinedFleet{dir: filepath.Join(root, "runner", id), grant: runnerpkg.Grant{Fleet: id, FleetName: "hand"}}
	}
	c, err := r.openCache(ctx, joined("f0000000000aa"))
	if err != nil {
		t.Fatal(err)
	}
	if p, found, err := fleet.ReadVersion(c.home); err != nil || !found || p != selfPin() {
		t.Fatalf("a new cache's pin = %+v found=%v err=%v", p, found, err)
	}
	newer := filepath.Join(root, "runner", "f0000000000bb", "home")
	if err := os.MkdirAll(newer, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fleet.WriteVersion(newer, fleet.VersionPin{Version: "99.0.0", Schema: state.SchemaVersion}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.openCache(ctx, joined("f0000000000bb")); err == nil || !strings.Contains(err.Error(), "99.0.0") {
		t.Fatalf("a cache with a newer pin: %v", err)
	}
	if left, err := os.ReadDir(newer); err != nil || len(left) != 1 {
		t.Fatalf("a refused cache holds %v, %v", left, err)
	}
	for _, id := range []int64{1, 21} {
		if err := c.with(func(st *state.Store) error { _, _, err := st.ClaimOrder(ctx, id, "then"); return err }); err != nil {
			t.Fatal(err)
		}
	}
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://github.com/atqamz/hand"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	cfg, err := gitcfg.Read(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.with(func(st *state.Store) error { return st.PutProject(ctx, "app", repo, cfg.Digest()) }); err != nil {
		t.Fatal(err)
	}
	old, day := 25*time.Hour, 23*time.Hour
	for _, o := range []struct {
		id               int64
		kind, body, want string
		age              time.Duration
	}{
		{1, "attempt.send", `{"attempt":1,"text":"go"}`, "may or may not have arrived", 0},
		{2, "ping", `{}`, "pong", old},
		{3, "shell.run", `{"argv":["true"]}`, "does not take shell.run orders", 0},
		{4, "attempt.start", `{"attempt":1,"task":1,"project":"web"}`, "has no project", 0},
		{5, "attempt.start", `{"attempt":2,"task":1,"project":"app","origin":"github.com/other/repo"}`, "must be the same repository", day},
		{6, "attempt.start", `{"attempt":3,"task":1,"project":"app"}`, "given 25 hours ago", old},
		{7, "attempt.send", `{"attempt":9,"text":"go"}`, "given 25 hours ago", old},
		{8, "attempt.send", `{"attempt":9,"text":"go"}`, "luvus not found", day},
		{9, "attempt.stop", `{"attempt":9,"start_created_at":"then"}`, "no record of the attempt", old},
		{10, "attempt.clean", `{"attempt":9,"discard":true,"start_created_at":"then"}`, "cleaned: a9", old},
		{21, "accounts.add", `{"harness":"claude","account":"desk"}`, `"unknown":true`, 0},
		{22, "accounts.add", `{"harness":"claude","account":"desk"}`, "this took 31 seconds to arrive", 31 * time.Second},
	} {
		given := runnerpkg.OrderGiven{ID: o.id, Created: "then", Kind: o.kind, Body: []byte(o.body), Age: o.age}
		first, err := c.Order(ctx, given)
		if err != nil || !strings.Contains(string(first), o.want) {
			t.Fatalf("order %d = %s, %v, want %q", o.id, first, err, o.want)
		}
		if again, err := c.Order(ctx, runnerpkg.OrderGiven{ID: o.id, Created: "then", Kind: "ping"}); err != nil || string(again) != string(first) {
			t.Fatalf("order %d again = %s, %v, want the kept %s", o.id, again, err, first)
		}
	}
	items, err := c.Items(ctx)
	var got []string
	for _, i := range items {
		got = append(got, strings.TrimSpace(fmt.Sprintf("%s %d %s", i.Kind, i.Attempt, i.Status+i.Name)))
	}
	if want := "ended 1 failed|ended 2 failed|ended 3 failed|ended 9 interrupted|cleaned 9"; err != nil || strings.Join(got, "|") != want {
		t.Fatalf("items = %q, %v, want %q", got, err, want)
	}
	var kept state.Attempt
	if err := c.with(func(st *state.Store) error {
		if err := st.PutTask(ctx, state.Task{ID: 1, Project: "app", Title: "Fix login"}); err != nil {
			return err
		}
		if _, err := st.ClaimStart(ctx, 5, "then"); err != nil {
			return err
		}
		if _, err := st.AddAttempt(ctx, state.AttemptSpec{ID: 5, TaskID: 1, Harness: "claude", Argv: []string{"claude"}}, t.TempDir()); err != nil {
			return err
		}
		for _, o := range []struct {
			continues int64
			created   string
			want      string
		}{
			{5, "then", ""},
			{5, "now", "is another attempt, from before the host's database was restored"},
			{5, "", "does not say which attempt"},
			{-5, "then", "does not say which attempt"},
			{6, "then", "does not say which attempt"},
			{4, "then", "no record of attempt a4"},
		} {
			prev, err := c.continued(ctx, st, runnerpkg.StartOrder{Attempt: 6, Task: 1, Continues: o.continues, ContinuesCreatedAt: o.created})
			if o.want == "" && (err != nil || prev.ID != 5) || o.want != "" && (err == nil || !strings.Contains(err.Error(), o.want)) {
				t.Errorf("continue %d of %q = %d, %v, want %q", o.continues, o.created, prev.ID, err, o.want)
			}
		}
		kept, err = st.EndAttempt(ctx, 5, state.AttemptFailed, "no start")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	refused, err := c.Order(ctx, runnerpkg.OrderGiven{ID: 11, Created: "then", Kind: "attempt.clean", Body: []byte(`{"attempt":5,"discard":true,"start_created_at":"then"}`), Age: old})
	if err != nil || !strings.Contains(string(refused), "given 25 hours ago") {
		t.Fatalf("a stale clean that discards = %s, %v", refused, err)
	}
	if err := c.with(func(st *state.Store) error {
		now, err := st.Attempt(ctx, kept.ID)
		if now.CleanedAt != "" {
			t.Errorf("a stale clean cleaned %+v", now)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	least, err := json.Marshal(runnerpkg.Answer{Output: "last line"})
	if err != nil {
		t.Fatal(err)
	}
	for _, screen := range []string{strings.Repeat("é", state.MaxOrderAnswer), strings.Repeat("a", state.MaxOrderAnswer-25), strings.Repeat("a", state.MaxOrderAnswer-len(`{"result":}`)-len(least))} {
		long, err := fitAnswer(runnerpkg.Answer{Output: screen + "last line"})
		if err != nil || !strings.Contains(string(long), "last line") || strings.Contains(string(long), `\ufffd`) {
			t.Fatalf("answer of a long screen = %d bytes, %v", len(long), err)
		}
		sent, err := json.Marshal(map[string]any{"created_at": "2006-01-02T15:04:05.999999999Z", "result": json.RawMessage(long)})
		if err != nil || len(sent) > state.MaxOrderAnswer {
			t.Fatalf("the request with a long answer = %d bytes, over the host's limit, %v", len(sent), err)
		}
	}
}
