package cli_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func fleetFile(t *testing.T, h *harness, rel string, size int, age time.Duration) {
	t.Helper()
	path := filepath.Join(h.home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, h.now.Add(-age), h.now.Add(-age)); err != nil {
		t.Fatal(err)
	}
}

func homeHas(t *testing.T, h *harness, rel string) bool {
	t.Helper()
	_, err := os.Lstat(filepath.Join(h.home, filepath.FromSlash(rel)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func TestGCListsDeletesNothingWithoutYes(t *testing.T) {
	h := newHarness(t)
	h.ok("init")
	fleetFile(t, h, "reports/t1/a.md", 100, 40*day)
	fleetFile(t, h, "reports/t1/sub/b.md", 50, 35*day)
	fleetFile(t, h, "reports/t2/c.md", 10, 2*day)
	fleetFile(t, h, "shots/big.png", 1000, 31*day)
	fleetFile(t, h, "memory/old.md", 7, 400*day)
	fleetFile(t, h, "briefs/old.md", 7, 400*day)
	want := "older_than: 30d\napplied: false\n" +
		"candidates[2]{path,files,bytes,oldest}:\n  shots/big.png,1,1000,2026-08-26\n  reports/t1,2,150,2026-08-17\n" +
		"total_files: 3\ntotal_bytes: 1150\n"
	out := h.ok("gc", "--older-than", "30d")
	if !strings.HasPrefix(out, want) || !strings.Contains(out, "--yes") {
		t.Fatalf("gc = %q, want prefix %q", out, want)
	}
	for _, rel := range []string{"reports/t1/a.md", "reports/t1/sub/b.md", "reports/t2/c.md", "shots/big.png", "memory/old.md", "briefs/old.md"} {
		if !homeHas(t, h, rel) {
			t.Fatalf("a dry run deleted %s", rel)
		}
	}
}

func TestGCYesDeletesExactlyTheListedFiles(t *testing.T) {
	h := newHarness(t)
	h.ok("init")
	fleetFile(t, h, "reports/t1/a.md", 100, 40*day)
	fleetFile(t, h, "reports/t1/sub/b.md", 50, 35*day)
	fleetFile(t, h, "reports/t1/new.md", 5, day)
	fleetFile(t, h, "shots/big.png", 1000, 31*day)
	fleetFile(t, h, "memory/old.md", 7, 400*day)
	fleetFile(t, h, "briefs/old.md", 7, 400*day)
	out := h.ok("gc", "--older-than", "30d", "--yes")
	if !strings.Contains(out, "applied: true\n") || !strings.Contains(out, "total_files: 3\ntotal_bytes: 1150\n") ||
		!strings.Contains(out, "deleted[2]{path,files,bytes,oldest}:\n  shots/big.png,1,1000,") || !strings.Contains(out, "\n  reports/t1,2,150,") {
		t.Fatalf("gc --yes = %q", out)
	}
	for rel, want := range map[string]bool{"reports/t1/a.md": false, "reports/t1/sub": false, "shots/big.png": false, "reports/t1/new.md": true, "reports": true, "shots": true, "memory/old.md": true, "briefs/old.md": true} {
		if got := homeHas(t, h, rel); got != want {
			t.Fatalf("%s exists = %v, want %v", rel, got, want)
		}
	}
	has(t, "orient", h.ok("orient"), ",gc.removed,")
	if out := h.ok("gc", "--older-than", "30d", "--yes"); !strings.Contains(out, "total_files: 0\n") {
		t.Fatalf("second gc = %q", out)
	}
}

func TestGCOffersOnlyOldHandoffCopiesOfMemory(t *testing.T) {
	h := newHarness(t)
	h.ok("init")
	const old, young = "memory/archive/handoffs/handoff-20260101T000000Z.md", "memory/archive/handoffs/handoff-20260102T000000Z.md"
	kept := []string{"memory/handoff.md", "memory/handoff-s1.md", "memory/archive/handoff-s2.md", "memory/archive/handoffs/notes.md"}
	fleetFile(t, h, old, 10, 31*day)
	fleetFile(t, h, young, 10, 10*day)
	for _, rel := range kept {
		fleetFile(t, h, rel, 10, 400*day)
	}
	if out := h.ok("gc", "--older-than", "1d"); !strings.Contains(out, "memory/archive/handoffs,1,10,") || !strings.Contains(out, "total_files: 1\n") {
		t.Fatalf("gc 1d = %q", out)
	}
	if out := h.ok("gc", "--older-than", "1d", "memory/archive/handoffs"); !strings.Contains(out, "--yes "+toon.ShellWord("memory/archive/handoffs")+"`") {
		t.Fatalf("gc with a scope suggests another scope = %q", out)
	}
	if out := h.ok("gc", "--older-than", "60d"); !strings.Contains(out, "total_files: 0\n") {
		t.Fatalf("gc 60d = %q", out)
	}
	if out := h.ok("gc", "--older-than", "1d", "--yes", "memory/archive/handoffs"); !strings.Contains(out, "total_files: 1\n") {
		t.Fatalf("gc --yes = %q", out)
	}
	for _, rel := range append(kept, old, young) {
		if got, want := homeHas(t, h, rel), rel != old; got != want {
			t.Fatalf("%s exists = %v, want %v", rel, got, want)
		}
	}
}

func TestGCScopeLimitsTheDeletion(t *testing.T) {
	h := newHarness(t)
	h.ok("init")
	fleetFile(t, h, "reports/t1/a.md", 100, 40*day)
	fleetFile(t, h, "reports/t10/a.md", 100, 40*day)
	fleetFile(t, h, "shots/t1/a.png", 100, 40*day)
	out := h.ok("gc", "--older-than", "30d", "--yes", "reports/t1", "shots/t1/")
	if !strings.Contains(out, "total_files: 2\n") {
		t.Fatalf("gc = %q", out)
	}
	for rel, want := range map[string]bool{"reports/t1/a.md": false, "shots/t1/a.png": false, "reports/t10/a.md": true} {
		if got := homeHas(t, h, rel); got != want {
			t.Fatalf("%s exists = %v, want %v", rel, got, want)
		}
	}
}

func TestGCRefusesWhatItMayNotTouch(t *testing.T) {
	h := newHarness(t)
	h.ok("init")
	fleetFile(t, h, "memory/old.md", 7, 400*day)
	for args, want := range map[string]string{
		"gc":                         "usage: hand gc --older-than DURATION",
		"gc --older-than 12h":        `--older-than "12h" is not a number of days`,
		"gc --older-than 30d memory": `scope "memory" is not inside reports or shots`,
		"gc --older-than 30d reports/../memory/old.md": `is not inside reports or shots`,
		"gc --older-than 30d reports --yes":            "usage: hand gc --older-than DURATION",
		"gc --older-than 30d briefs --yes":             `is not inside reports or shots`,
	} {
		if _, errOut, code := h.run(strings.Fields(args)...); code != 2 || !strings.Contains(errOut, want) {
			t.Fatalf("hand %s: code=%d stderr=%q, want %q", args, code, errOut, want)
		}
	}
	if !homeHas(t, h, "memory/old.md") {
		t.Fatal("memory lost")
	}
}

func gcSection(out, name string) map[string]string {
	rows := map[string]string{}
	_, rest, ok := strings.Cut("\n"+out, "\n"+name+"[")
	if !ok {
		return rows
	}
	for _, line := range strings.Split(rest, "\n")[1:] {
		row, in := strings.CutPrefix(line, "  ")
		if !in {
			break
		}
		path, reason, _ := strings.Cut(row, ",")
		rows[strings.Trim(path, `"`)] = strings.Trim(reason, `"`)
	}
	return rows
}

func TestGCKeepsFilesInUse(t *testing.T) {
	t.Parallel()
	h := initWithProject(t)
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	task := func(steps ...string) int64 {
		t.Helper()
		added, err := st.AddTask(ctx, "hand", "Work", "")
		must(err)
		for _, to := range steps {
			_, err = st.Transition(ctx, added.ID, to)
			must(err)
		}
		return added.ID
	}
	abs := func(rel string) string { return filepath.Join(h.home, filepath.FromSlash(rel)) }
	report := func(id int64, body string, read bool) {
		t.Helper()
		r, err := st.AddTaskReport(ctx, id, state.ReportProgress, body)
		must(err)
		if read {
			_, err = st.AckReport(ctx, r.ID, "operator")
			must(err)
		}
	}

	active := task(state.StatusActive)
	parked := task(state.StatusActive)
	finished := task(state.StatusActive)
	asker := task(state.StatusActive)

	keep := map[string]string{
		"reports/t1/a.md":              "active task t1",
		"shots/t2/p.png":               "inbox task t2",
		"reports/t20/d.md":             "delivered by t1",
		"reports/t21/line.md":          "delivered by t1",
		"reports/t22/d.md":             "delivered by t2",
		"reports/t30/relative.md":      "named in d1",
		"reports/t31/absolute.md":      "named in d1",
		"reports/t32/dotdot.md":        "named in d1",
		"reports/t34/sub/deep/a.md":    "named in d1",
		"shots/t35/shown.png":          "named in d1",
		"reports/t36/release note.pdf": "named in d1",
		"reports/t37/my file.md":       "named in d1",
		"reports/t38/both.md":          "named in d1",
		"reports/t40/unread.md":        "named in unread r4",
		"reports/t43/review-a.md":      "named in d1",
		"reports/t44/s1/a.md":          "named in d1",
		"reports/t45/review-1.md":      "named in d1",
		"reports/t46/review-1.md":      "named in d1",
		"reports/t47/review-1.md":      "named in d1",
		"reports/t48/rev-x.md":         "named in d1",
		"reports/t49/asked.md":         "named in d1",
		"reports/t50/bold.md":          "named in d1",
		"reports/t51/italic.md":        "named in d1",
		"reports/t52/app.log.1":        "named in d1",
		"shots/stage-1.png":            "named in d1",
	}
	delivered := map[string]string{
		"reports/t23/d.md":      "delivered by t3, finished",
		"reports/t24/set/a.md":  "delivered by t3, finished",
		"reports/t25/line.md":   "delivered by t3, finished",
		"shots/t23/finished.md": "delivered by t3, finished",
	}
	free := []string{
		"reports/t3/own.md",
		"reports/t30/neighbour.md",
		"reports/t34/beside.md",
		"reports/t41/read.md",
		"reports/t42/answered.md",
		"reports/t49/other.md",
		"reports/t50/other.md",
		"reports/t52/app.old",
		"shots/other.png",
	}
	question := []string{
		"Which of these stay?",
		"Everything under reports/ and shots/ is old.",
		"See reports/t30/relative.md, then " + abs("reports/t31/absolute.md") + ".",
		"And reports/t99/../t32/dotdot.md in `reports/t34/sub/`.",
		"![shown](shots/t35/shown.png)",
		"Keep reports/t36/release note.pdf and \"reports/t9/../t37/my file.md\" and reports/t38/both.md",
		"Globs: reports/t43/review-*.md, reports/t44/s*/a.md and `reports/t45/review-?.md`.",
		"Also reports/t46/review-[12].md, " + abs("reports/t47") + "/review-{1,2}.md and reports/t48/rev-*",
		"Is it **reports/t50/bold.md** or _reports/t51/italic.md_ or reports/t49/asked.md?",
		"Logs: shots/stage-*.png and reports/t52/app.log*, but not all of reports/t4?",
	}
	alias := filepath.Join(t.TempDir(), "alias.md")
	fleetFile(t, h, "reports/t39/outside.md", 1, 40*day)
	if err := os.Symlink(abs("reports/t39/outside.md"), alias); err == nil {
		fleetFile(t, h, "reports/t33/linked.md", 1, 40*day)
		must(os.MkdirAll(abs("scratch"), 0o755))
		must(os.Symlink(abs("reports/t33"), abs("scratch/latest")))
		keep["reports/t33/linked.md"] = "named in d1"
		keep["reports/t39/outside.md"] = "named in d1"
		question = append(question, "Latest: scratch/latest/linked.md, also "+alias)
	} else {
		free = append(free, "reports/t39/outside.md")
	}
	for rel := range keep {
		fleetFile(t, h, rel, 1, 40*day)
	}
	for rel := range delivered {
		fleetFile(t, h, rel, 1, 40*day)
	}
	for _, rel := range free {
		fleetFile(t, h, rel, 1, 40*day)
	}

	_, _, err = st.Deliver(ctx, active, abs("reports/t20/d.md"))
	must(err)
	report(active, "Delivered: "+abs("reports/t21/line.md"), true)
	_, _, err = st.Deliver(ctx, parked, abs("reports/t22/d.md"))
	must(err)
	_, err = st.Transition(ctx, parked, state.StatusInbox)
	must(err)
	report(finished, "Delivered: "+abs("reports/t25/line.md"), true)
	_, err = st.Transition(ctx, finished, state.StatusDone, state.TransitionOpts{Delivered: []string{
		abs("reports/t23/d.md"), abs("reports/t24/set"), abs("shots/t23/finished.md"), abs("reports/t38/both.md"),
	}})
	must(err)
	_, err = st.Ask(ctx, asker, strings.Join(question, "\n"))
	must(err)
	answered, err := st.Ask(ctx, asker, "Keep reports/t42/answered.md?")
	must(err)
	_, err = st.Answer(ctx, answered.ID, "no", "operator")
	must(err)
	report(asker, "Read it: reports/t41/read.md", true)
	report(asker, "Look at reports/t40/unread.md", false)

	dry := h.ok("gc", "--older-than", "30d")
	if got := gcSection(dry, "in_use"); !maps.Equal(got, keep) {
		t.Fatalf("in_use = %v, want %v\n%s", got, keep, dry)
	}
	if got := gcSection(dry, "delivered"); !maps.Equal(got, delivered) {
		t.Fatalf("delivered = %v, want %v\n%s", got, delivered, dry)
	}
	if strings.Index(dry, "\nin_use[") < strings.Index(dry, "\ntotal_bytes:") {
		t.Fatalf("the long list is printed before the totals\n%s", dry)
	}
	gone := len(free) + len(delivered)
	has(t, "dry run", dry, fmt.Sprintf("total_files: %d\n", gone))

	out := h.ok("gc", "--older-than", "30d", "--yes")
	has(t, "gc --yes", out, fmt.Sprintf("total_files: %d\ntotal_bytes: %d\nkept_in_use: %d\n", gone, gone, len(keep)))
	for rel := range keep {
		if !homeHas(t, h, rel) {
			t.Fatalf("--yes deleted %s, which is in use", rel)
		}
	}
	for rel := range delivered {
		free = append(free, rel)
	}
	for _, rel := range free {
		if homeHas(t, h, rel) {
			t.Fatalf("--yes kept %s", rel)
		}
	}
	has(t, "scoped gc --yes", h.ok("gc", "--older-than", "30d", "--yes", "reports/t1"), "total_files: 0\ntotal_bytes: 0\nkept_in_use: 1\n")
}

func TestGCDeletesNothingWhenTheStateCannotBeRead(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	fleetFile(t, h, "reports/t1/a.md", 1, 40*day)
	importExec(t, h.home, `ALTER TABLE decision RENAME TO decision_gone`)
	if out, errOut, code := h.run("gc", "--older-than", "30d", "--yes"); code == 0 || !strings.Contains(errOut, "decision") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if !homeHas(t, h, "reports/t1/a.md") {
		t.Fatal("a file was deleted with no list of what is in use")
	}
}

func TestGCKeepsFilesThatATaskNames(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, source := range []string{"goal", "brief"} {
		t.Run(source, func(t *testing.T) {
			t.Parallel()
			h := initWithProject(t)
			st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			naming := func(rel, then string) string {
				t.Helper()
				fleetFile(t, h, rel, 1, 40*day)
				text, goal := "Rows 22 and 23 of "+rel+".", ""
				if source == "goal" {
					goal = text
				}
				task, err := st.AddTask(ctx, "hand", "Work", goal)
				must(err)
				_, err = st.Transition(ctx, task.ID, state.StatusActive)
				must(err)
				if source == "brief" {
					a, err := st.AddAttempt(ctx, state.AttemptSpec{TaskID: task.ID, Harness: "claude", Model: "sonnet", Argv: []string{"/bin/claude", text}}, t.TempDir())
					must(err)
					_, err = st.EndAttempt(ctx, a.ID, state.AttemptFailed, "")
					must(err)
				}
				if then != "" {
					_, err = st.Transition(ctx, task.ID, then)
					must(err)
				}
				return "named in " + state.TaskRef(task.ID)
			}
			want := map[string]string{
				"reports/t900/active.md": naming("reports/t900/active.md", ""),
				"reports/t901/parked.md": naming("reports/t901/parked.md", state.StatusInbox),
			}
			naming("reports/t902/finished.md", state.StatusDone)

			dry := h.ok("gc", "--older-than", "30d")
			if got := gcSection(dry, "in_use"); !maps.Equal(got, want) {
				t.Fatalf("in_use = %v, want %v\n%s", got, want, dry)
			}
			has(t, "gc --yes", h.ok("gc", "--older-than", "30d", "--yes"), "total_files: 1\ntotal_bytes: 1\nkept_in_use: 2\n")
			for rel := range want {
				if !homeHas(t, h, rel) {
					t.Fatalf("--yes deleted %s, which a %s of an unfinished task names", rel, source)
				}
			}
		})
	}
}
