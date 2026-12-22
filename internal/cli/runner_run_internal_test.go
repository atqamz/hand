package cli

import (
	"context"
	"encoding/json"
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

func TestARunnerNeverRunsAnOrderTwiceNorResendsAnInterruptedSend(t *testing.T) {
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
	if err := c.with(func(st *state.Store) error { _, _, err := st.ClaimOrder(ctx, 1, "then"); return err }); err != nil {
		t.Fatal(err)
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
	for _, o := range []struct {
		id               int64
		kind, body, want string
	}{
		{1, "attempt.send", `{"attempt":1,"text":"go"}`, "may or may not have arrived"},
		{2, "ping", `{}`, "pong"},
		{3, "shell.run", `{"argv":["true"]}`, "does not take shell.run orders"},
		{4, "attempt.start", `{"attempt":1,"task":1,"project":"web"}`, "has no project"},
		{5, "attempt.start", `{"attempt":2,"task":1,"project":"app","origin":"github.com/other/repo"}`, "must be the same repository"},
	} {
		first, err := c.Order(ctx, o.id, "then", o.kind, []byte(o.body))
		if err != nil || !strings.Contains(string(first), o.want) {
			t.Fatalf("order %d = %s, %v, want %q", o.id, first, err, o.want)
		}
		if again, err := c.Order(ctx, o.id, "then", "ping", nil); err != nil || string(again) != string(first) {
			t.Fatalf("order %d again = %s, %v, want the kept %s", o.id, again, err, first)
		}
	}
	items, err := c.Items(ctx)
	if err != nil || len(items) != 2 || items[0].Kind != "ended" || items[1].Status != state.AttemptFailed {
		t.Fatalf("items after a refused start = %+v, %v", items, err)
	}
	for _, screen := range []string{strings.Repeat("é", state.MaxOrderAnswer), strings.Repeat("a", state.MaxOrderAnswer-25)} {
		long, err := fitAnswer(runnerpkg.Answer{Output: screen + "last line"})
		if err != nil || !strings.Contains(string(long), "last line") || strings.Contains(string(long), `\ufffd`) {
			t.Fatalf("answer of a long screen = %d bytes, %v", len(long), err)
		}
		sent, err := json.Marshal(map[string]json.RawMessage{"result": long})
		if err != nil || len(sent) > state.MaxOrderAnswer {
			t.Fatalf("the request with a long answer = %d bytes, over the host's limit, %v", len(sent), err)
		}
	}
}
