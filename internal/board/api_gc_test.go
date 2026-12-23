package board_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
)

func gcWrite(t *testing.T, home, rel string, size int, age time.Duration) string {
	t.Helper()
	p := filepath.Join(home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	when := frozen.Add(-age)
	if err := os.Chtimes(p, when, when); err != nil {
		t.Fatal(err)
	}
	return p
}

func gcFixture(t *testing.T) (*fixture, http.Handler, map[string]string) {
	t.Helper()
	fx := apiFixture(t, func() time.Time { return frozen })
	home := fx.options.Home
	if err := os.WriteFile(filepath.Join(home, "routing.json"), []byte(`{"retention":{"warn_size":"1MB","warn_days":"30d"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	old := 40 * 24 * time.Hour
	files := map[string]string{
		"active": gcWrite(t, home, "reports/t1/a.md", 600<<10, old),
		"done":   gcWrite(t, home, "reports/t9/b.md", 700<<10, old),
		"shot":   gcWrite(t, home, "shots/t9/c.png", 100, old),
		"fresh":  gcWrite(t, home, "reports/t9/fresh.md", 100, 48*time.Hour),
		"loose":  gcWrite(t, home, "reports/loose.md", 100, old),
	}
	return fx, fx.handler(), files
}

func gcList(t *testing.T, h http.Handler, query string) board.APIGC {
	t.Helper()
	_, got := apiInto[board.APIGC](t, h, "/api/v1/gc"+query)
	return got
}

func gcBody(g board.APIGC, paths ...string) map[string]any {
	files, bytes := 0, int64(0)
	for _, row := range g.Groups {
		for _, p := range paths {
			if row.Path == p {
				files += row.Files
				bytes += row.Bytes
			}
		}
	}
	return map[string]any{"older_than": g.OlderThan, "groups": paths, "expect_files": files, "expect_bytes": bytes, "digest": g.Digest}
}

func gcExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestAPIGCDryRunListsGroupsAndDeletesNothing(t *testing.T) {
	_, h, files := gcFixture(t)
	got := gcList(t, h, "")
	if got.OlderThan != "30d" || got.TotalFiles != 4 || got.TotalBytes != 600<<10+700<<10+200 || len(got.Digest) != 64 || len(got.Groups) != 4 {
		t.Fatalf("dry run = %+v", got)
	}
	by := map[string]board.APIGCGroup{}
	for _, g := range got.Groups {
		by[g.Path] = g
	}
	if g := by["reports/t1"]; g.Task != "t1" || g.TaskStatus != state.StatusActive || !g.InUse || g.Reason != "active task t1" || g.Files != 1 || g.Oldest == "" {
		t.Fatalf("active task's group = %+v", g)
	}
	if g := by["reports/t9"]; g.Task != "t9" || g.InUse || g.Files != 1 {
		t.Fatalf("group of a task with no work in flight = %+v", g)
	}
	if g := by["reports/loose.md"]; g.Task != "" || g.InUse {
		t.Fatalf("a file under no task = %+v", g)
	}
	for name, p := range files {
		if !gcExists(p) {
			t.Fatalf("the dry run deleted %s", name)
		}
	}
	if again := gcList(t, h, "?older_than=30d"); again.Digest != got.Digest {
		t.Fatal("the digest changed with no file change")
	}
	if g := gcList(t, h, "?older_than=1d"); g.TotalFiles != 5 || g.Digest == got.Digest {
		t.Fatalf("a shorter age = %+v", g)
	}
}

func TestAPIGCFlagsWhatIsStillInUse(t *testing.T) {
	fx, h, _ := gcFixture(t)
	ctx := context.Background()
	home := fx.options.Home
	old := 40 * 24 * time.Hour
	gcWrite(t, home, "reports/t50/x.md", 10, old)
	gcWrite(t, home, "reports/t51/x.md", 10, old)
	gcWrite(t, home, "shots/t52/x.png", 10, old)
	gcWrite(t, home, "reports/t7/x.md", 10, old)
	gcWrite(t, home, "reports/t8/x.md", 10, old)
	gcWrite(t, home, "reports/t77/x.md", 10, old)
	gcWrite(t, home, "reports/release notes.pdf", 10, old)
	inbox, err := fx.st.AddTask(ctx, "hand", "Waiting", "")
	if err != nil || inbox.ID != 7 {
		t.Fatalf("inbox task = %+v, %v", inbox, err)
	}
	named, err := fx.st.Ask(ctx, 1, "Delete "+filepath.Join(home, "reports/t50/x.md")+"?\n\n1. Yes\n2. No")
	if err != nil {
		t.Fatal(err)
	}
	live, err := fx.st.LiveAttempts(ctx)
	if err != nil || len(live) < 2 {
		t.Fatalf("live attempts = %d, %v", len(live), err)
	}
	delivered, err := fx.st.AddReport(ctx, live[0].ID, state.ReportDone, "Done\nDelivered: "+filepath.Join(home, "reports/t51/x.md"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.AckReport(ctx, delivered.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	spaced, err := fx.st.AddReport(ctx, live[0].ID, state.ReportDone, "Done\nDelivered: \""+filepath.Join(home, "reports/release notes.pdf")+"\"")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.AckReport(ctx, spaced.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	seen, err := fx.st.AddReport(ctx, live[1].ID, state.ReportProgress, "see "+filepath.Join(home, "shots/t52/x.png"))
	if err != nil {
		t.Fatal(err)
	}
	gcWrite(t, home, "reports/t53/x.md", 10, old)
	if _, err := fx.st.EndAttempt(ctx, live[0].ID, state.AttemptExited, ""); err != nil {
		t.Fatal(err)
	}
	reader, err := fx.st.AddAttempt(ctx, state.AttemptSpec{TaskID: live[0].TaskID, Reader: true, Harness: "claude", Model: "sonnet", Argv: []string{"/bin/claude", "x"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.AttemptRunning(ctx, reader.ID, state.Terminal{ServerGeneration: "g", TerminalID: "t", PaneID: "2", PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	read, err := fx.st.AddReport(ctx, reader.ID, state.ReportDone, "Done\nDelivered: "+filepath.Join(home, "reports/t53/x.md"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.AckReport(ctx, read.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	gcWrite(t, home, "reports/t54/x.md", 10, old)
	over, err := fx.st.AddTask(ctx, "hand", "Over", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.Transition(ctx, over.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.Transition(ctx, over.ID, state.StatusDone, state.TransitionOpts{Delivered: []string{filepath.Join(home, "reports/t54/x.md")}}); err != nil {
		t.Fatal(err)
	}
	gcWrite(t, home, "reports/t55/old.png", 10, old)
	gcWrite(t, home, "reports/t55/recent.md", 10, time.Hour)
	recent, err := fx.st.AddTask(ctx, "hand", "Recent", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.Transition(ctx, recent.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.Transition(ctx, recent.ID, state.StatusDone, state.TransitionOpts{Delivered: []string{filepath.Join(home, "reports/t55/recent.md")}}); err != nil {
		t.Fatal(err)
	}
	got := map[string]board.APIGCGroup{}
	for _, g := range gcList(t, h, "").Groups {
		got[g.Path] = g
	}
	task := func(id int64) string { return state.TaskRef(id) }
	want := map[string]string{
		"reports/t53": "",
		"reports/t1":  "active task t1",
		"reports/t50": "named in " + state.DecisionRef(named.ID),
		"reports/t51": "delivered by " + task(live[0].TaskID),
		"reports/t54": "delivered by " + task(over.ID) + ", finished",
		"reports/t55": "delivered by " + task(recent.ID) + ", finished",
		"shots/t52":   "named in unread " + state.ReportRef(seen.ID),
		"reports/t7":  "inbox task t7",
		"reports/t8":  "",
		"reports/t77": "",
		"reports/t9":  "",

		"reports/release notes.pdf": "delivered by " + task(live[0].TaskID),
	}
	for path, reason := range want {
		if g, ok := got[path]; !ok || g.Reason != reason || g.InUse != (reason != "") {
			t.Fatalf("%s = %+v, want reason %q", path, g, reason)
		}
	}
}

func TestAPIGCRemovesTheSelectionAndClearsTheTicket(t *testing.T) {
	fx, h, files := gcFixture(t)
	g := gcList(t, h, "")
	_, status := apiInto[board.APIStatus](t, h, "/api/v1/status")
	if !hasNeed(status, "artifacts") {
		t.Fatalf("no old files ticket before the cleanup: %+v", status.Needs.Items)
	}
	rec := apiPost(t, h, "/api/v1/gc", gcBody(g, "reports/t9", "shots/t9"), token, true)
	env, out := apiBody[board.APIGCRemoved](t, rec)
	if out.RemovedFiles != 2 || out.RemovedBytes != 700<<10+100 || len(out.Groups) != 2 || len(out.Failed) != 0 || out.OlderThan != "30d" {
		t.Fatalf("removed = %+v", out)
	}
	if !strings.HasPrefix(env.Receipt, "Deleted 2 files (") {
		t.Fatalf("receipt = %q", env.Receipt)
	}
	for name, want := range map[string]bool{"active": true, "done": false, "shot": false, "fresh": true, "loose": true} {
		if gcExists(files[name]) != want {
			t.Fatalf("%s exists = %v, want %v", name, !want, want)
		}
	}
	if gcExists(filepath.Dir(files["shot"])) {
		t.Fatal("the emptied folder stayed")
	}
	events, err := fx.st.RecentEventsOf(context.Background(), []string{"gc.removed"}, 5)
	if err != nil || len(events) != 1 || !strings.Contains(events[0].Detail, "2 files") || !strings.Contains(events[0].Detail, "older than 30d by operator (desktop)") {
		t.Fatalf("events = %+v, %v", events, err)
	}
	_, status = apiInto[board.APIStatus](t, h, "/api/v1/status")
	if hasNeed(status, "artifacts") {
		t.Fatalf("the old files ticket stayed after the cleanup: %+v", status.Needs.Items)
	}
	if status.Needs.ClearedToday != 1 {
		t.Fatalf("cleared_today = %d, want 1", status.Needs.ClearedToday)
	}
}

func hasNeed(s board.APIStatus, kind string) bool {
	for _, n := range s.Needs.Items {
		if n.Kind == kind {
			return true
		}
	}
	return false
}

func TestAPIGCRefusesAListThatAFileCameIntoUseAfter(t *testing.T) {
	fx, h, files := gcFixture(t)
	ctx := context.Background()
	over, err := fx.st.AddTask(ctx, "hand", "Over", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.Transition(ctx, over.ID, state.StatusActive); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.Transition(ctx, over.ID, state.StatusDone, state.TransitionOpts{Delivered: []string{files["done"]}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ group, file, path string }{
		{"reports/t9", "done", "reports/t9/b.md"},
		{"shots/t9", "shot", "shots/t9/c.png"},
	} {
		listed := gcList(t, h, "")
		if _, err := fx.st.Ask(ctx, 1, "Keep "+c.path+"?"); err != nil {
			t.Fatal(err)
		}
		testAPIError(t, apiPost(t, h, "/api/v1/gc", gcBody(listed, c.group), token, true), http.StatusConflict, "conflict")
		if !gcExists(files[c.file]) {
			t.Fatalf("a refused removal deleted %s", c.path)
		}
	}
	used := gcList(t, h, "")
	_, out := apiBody[board.APIGCRemoved](t, apiPost(t, h, "/api/v1/gc", gcBody(used, "reports/t9"), token, true))
	if out.RemovedFiles != 1 || gcExists(files["done"]) {
		t.Fatalf("the selected group in use stayed: %+v", out)
	}
}

func TestAPIGCRefusesAStaleSelection(t *testing.T) {
	_, h, files := gcFixture(t)
	g := gcList(t, h, "")
	home := filepath.Dir(filepath.Dir(files["done"]))
	cases := map[string]func(map[string]any){
		"files":  func(b map[string]any) { b["expect_files"] = b["expect_files"].(int) + 1 },
		"bytes":  func(b map[string]any) { b["expect_bytes"] = b["expect_bytes"].(int64) - 1 },
		"digest": func(b map[string]any) { b["digest"] = strings.Repeat("0", 64) },
		"changed": func(map[string]any) {
			gcWrite(t, home, "reports/t3/new.md", 10, 41*24*time.Hour)
		},
	}
	for name, mutate := range cases {
		body := gcBody(g, "reports/t9")
		mutate(body)
		testAPIError(t, apiPost(t, h, "/api/v1/gc", body, token, true), http.StatusConflict, "conflict")
		for file, p := range files {
			if !gcExists(p) {
				t.Fatalf("%s: a 409 deleted %s", name, file)
			}
		}
	}
}

func TestAPIGCRefusesABadRequest(t *testing.T) {
	_, h, _ := gcFixture(t)
	g := gcList(t, h, "")
	ok := gcBody(g, "reports/t9")
	with := func(k string, v any) map[string]any {
		b := map[string]any{}
		for key, val := range ok {
			b[key] = val
		}
		if v == nil {
			delete(b, k)
		} else {
			b[k] = v
		}
		return b
	}
	for name, body := range map[string]map[string]any{
		"no groups":     with("groups", []string{}),
		"no age":        with("older_than", nil),
		"bad age":       with("older_than", "soon"),
		"no files":      with("expect_files", nil),
		"no bytes":      with("expect_bytes", nil),
		"no digest":     with("digest", nil),
		"a file":        with("groups", []string{"reports/t9/b.md"}),
		"a folder":      with("groups", []string{"reports"}),
		"an escape":     with("groups", []string{"reports/../memory"}),
		"another place": with("groups", []string{"memory/t9"}),
		"an extra key":  with("all", true),
	} {
		t.Run(name, func(t *testing.T) {
			testAPIError(t, apiPost(t, h, "/api/v1/gc", body, token, true), http.StatusBadRequest, "bad_request")
		})
	}
	testAPIError(t, apiPost(t, h, "/api/v1/gc", ok, "", true), http.StatusForbidden, "csrf_required")
	testAPIError(t, apiPost(t, h, "/api/v1/gc", ok, "", false), http.StatusUnauthorized, "unauthorized")
	testAPIError(t, request(h, "GET", "/api/v1/gc?older_than=0d", nil, true), http.StatusBadRequest, "bad_request")
}
