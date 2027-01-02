package orient

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/memory"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func padded(prefix string, n int) string {
	return prefix + strings.Repeat("x", n-len(prefix))
}

func TestRulesAndTopicsStayWhileTheRestOfABusyFleetGivesWay(t *testing.T) {
	st, home := setup(t)
	ctx := context.Background()
	if _, err := st.AddProject(ctx, "hand", handRepo, ""); err != nil {
		t.Fatal(err)
	}
	add := func(i int, status string) state.Task {
		t.Helper()
		task, err := st.AddTask(ctx, "hand", "Task "+strconv.Itoa(i)+" "+strings.Repeat("x", 60), "")
		if err != nil {
			t.Fatal(err)
		}
		if status == state.StatusActive {
			if _, err := st.Transition(ctx, task.ID, status); err != nil {
				t.Fatal(err)
			}
		}
		return task
	}
	for i := range 5 {
		task := add(i, state.StatusActive)
		a := runningAttempt(t, st, task.ID)
		r, err := st.AddReport(ctx, a.ID, state.ReportDone, "Done")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.EndAttempt(ctx, a.ID, state.AttemptStopped, "done"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AckReport(ctx, r.ID, "supervisor"); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 25 {
		task := add(5+i, state.StatusActive)
		if i < 5 {
			if _, err := st.Ask(ctx, task.ID, "Question "+strconv.Itoa(i)); err != nil {
				t.Fatal(err)
			}
		}
		if i < 10 {
			if _, err := st.AddTaskReport(ctx, task.ID, state.ReportProgress, "Halfway "+strconv.Itoa(i)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := range 10 {
		add(30+i, state.StatusInbox)
	}
	for i := range 20 {
		if _, err := st.AddTimer(ctx, state.TimerSpec{After: time.Duration(i+1) * time.Minute, Note: "check " + strconv.Itoa(i) + " " + strings.Repeat("n", 60)}); err != nil {
			t.Fatal(err)
		}
	}
	var rules []string
	for i := range 22 {
		rules = append(rules, padded("- rule "+strconv.Itoa(i)+" ", 180))
	}
	rules[21] += strings.Repeat("y", DefaultBudget.MemoryBytes-22*181)
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(strings.Join(rules, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTopics(t, home, 12, "topic")

	rows := func(out, name string) int {
		m := regexp.MustCompile(`(?m)^` + name + `\[(\d+)\]`).FindStringSubmatch(out)
		if m == nil {
			return 0
		}
		n, _ := strconv.Atoi(m[1])
		return n
	}
	build := func(bytes int) string {
		t.Helper()
		b := DefaultBudget
		b.Bytes = bytes
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, b)
		if err != nil {
			t.Fatal(err)
		}
		out := doc.String()
		if got := shownMemory(out); !slices.Equal(got, rules) || strings.Contains(out, "operator_memory_over") {
			t.Fatalf("at %d bytes %d of %d rules shown:\n%s", bytes, len(got), len(rules), out)
		}
		if rows(out, "operator_topics") != 12 || rows(out, "open_decisions") != 5 {
			t.Fatalf("at %d bytes topics or decisions were cut:\n%s", bytes, out)
		}
		return out
	}
	full := build(DefaultBudget.Bytes)
	if len(full) >= DefaultBudget.FullBytes {
		t.Fatalf("orient is %d bytes, want < %d", len(full), DefaultBudget.FullBytes)
	}
	t.Logf("busy fleet: %d bytes", len(full))
	kept := []struct {
		name string
		all  int
	}{{"active", 15}, {"unacked_reports", 10}, {"closable", 5}, {"inbox", 10}, {"timers", 20}, {"recent", 10}}
	for bytes := 20000; bytes > 0; bytes -= 37 {
		b := DefaultBudget
		b.Bytes, b.FullBytes = bytes, 1<<20
		doc, err := Build(ctx, st, home, "", true, true, Turn{}, b)
		if err != nil {
			t.Fatal(err)
		}
		out := doc.String()
		for i, s := range kept[:len(kept)-1] {
			if rows(out, s.name) == s.all {
				continue
			}
			for _, sooner := range kept[i+1:] {
				if rows(out, sooner.name) > 0 {
					t.Fatalf("at %d bytes %s lost rows while %s still has some:\n%s", bytes, s.name, sooner.name, out)
				}
			}
		}
	}
	bare := build(1)
	for _, want := range []string{"active_more: 0 of 30 shown", "unacked_reports_more: 0 of 10 shown", "inbox_more: 0 of 10 shown", "timers_more: 0 of 20 shown; run `hand wake list`", "recent_more: 0 of 10 shown\n"} {
		if !strings.Contains(bare, want) {
			t.Fatalf("orient missing %q:\n%s", want, bare)
		}
	}
}

func TestOverBudgetCoreShowsWholeLinesAndNamesWhatIsHidden(t *testing.T) {
	st, home := setup(t)
	const total = 48995
	var fixture []string
	heading := func(i int) bool { return i == 1 || i%9 == 0 }
	fixed := func(i int) int {
		switch {
		case i == 66:
			return 1721
		case heading(i):
			return 20
		case i <= 19:
			return 250
		}
		return 0
	}
	fixedBytes, free := 0, 0
	for i := 1; i <= 106; i++ {
		if n := fixed(i); n > 0 {
			fixedBytes += n + 1
		} else {
			free++
		}
	}
	rest := (total-fixedBytes)/free - 1
	spare := total - fixedBytes - free*(rest+1)
	for i := 1; i <= 106; i++ {
		n := fixed(i)
		if n == 0 {
			n = rest
			if i == 106 {
				n += spare
			}
		}
		prefix := "- bullet " + strconv.Itoa(i) + " "
		if heading(i) {
			prefix = "## heading " + strconv.Itoa(i) + " "
		}
		fixture = append(fixture, padded(prefix, n))
	}
	body := strings.Join(fixture, "\n") + "\n"
	if len(body) != total {
		t.Fatalf("fixture is %d bytes, want %d", len(body), total)
	}
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	whole := "RULES ARE MISSING: 18 of 106 lines shown; before you act read all of " + filepath.Join(home, "memory", memory.OperatorFile) + ","
	for _, want := range []string{"operator_memory_over: ", strings.Trim(toon.Value(whole), `"`), "48995 bytes, budget 4000", "18 of 106 lines shown", "largest: 66=1721, ", "split it, see the secondhand skill", "Operator memory is over budget"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "operator_memory_truncated") || len(out) >= DefaultBudget.FullBytes {
		t.Fatalf("orient is %d bytes or names the old field:\n%s", len(out), out)
	}
	got := shownMemory(out)
	if len(got) != 18 {
		t.Fatalf("%d memory lines shown, want 18", len(got))
	}
	for i, l := range got {
		if l != fixture[i] {
			t.Fatalf("shown line %d is not whole fixture line %d", i, i+1)
		}
	}
	if strings.Index(out, "operator_memory_over:") > strings.Index(out, "operator_memory[") {
		t.Fatalf("the warning must come before the rules:\n%s", out)
	}
}

func TestSplitCoreIsPrintedWholeWithTheTopicIndex(t *testing.T) {
	st, home := setup(t)
	var core []string
	for i := range 11 {
		core = append(core, padded("- rule "+strconv.Itoa(i)+" [topic"+strconv.Itoa(i%7)+"] ", 208))
	}
	core[0] = "# Operator memory"
	body := strings.Join(core, "\n") + "\n"
	if pad := 2299 - len(body); pad > 0 {
		core[10] += strings.Repeat("y", pad)
		body = strings.Join(core, "\n") + "\n"
	}
	if len(body) != 2299 {
		t.Fatalf("core is %d bytes", len(body))
	}
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "memory", "operator")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var rows []string
	for i := range 7 {
		name := "topic" + strconv.Itoa(i) + ".md"
		text := "# topic" + strconv.Itoa(i) + ": when to read it\n" + strings.Repeat("- verbatim line\n", i+1)
		if i == 3 {
			text += padded("- big ", 48995-len(text)-1) + "\n"
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, "  "+name+","+strconv.FormatInt(fi.Size(), 10)+","+toon.Value("topic"+strconv.Itoa(i)+": when to read it"))
	}
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if strings.Contains(out, "operator_memory_over") || strings.Contains(out, "operator_topics_more") || len(out) >= DefaultBudget.Bytes {
		t.Fatalf("split core flagged or too big (%d):\n%s", len(out), out)
	}
	if got := shownMemory(out); strings.Join(got, "\n")+"\n" != body {
		t.Fatalf("core not printed byte for byte:\n%s", out)
	}
	want := "operator_topics[7]{file,bytes,title}:\n" + strings.Join(rows, "\n") + "\n"
	if !strings.Contains(out, want) {
		t.Fatalf("orient missing\n%s\nin\n%s", want, out)
	}
	if !strings.Contains(out, ",48995,") {
		t.Fatalf("big topic size missing:\n%s", out)
	}
}

func TestTopicIndexIsCappedAndTitlesClipped(t *testing.T) {
	st, home := setup(t)
	writeTopics(t, home, 26, "t")
	long := "# " + strings.Repeat("long title ", 20) + "\n"
	if err := os.WriteFile(filepath.Join(home, "memory", "operator", "t100.md"), []byte(long), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	for _, want := range []string{"operator_topics[24]{file,bytes,title}:\n  t100.md,", "\n  t123.md,", "operator_topics_more: 24 of 26 shown; list memory/operator/\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "t124.md") || strings.Contains(out, "t125.md") {
		t.Fatalf("more than 24 rows:\n%s", out)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "  t100.md,") {
			if title := strings.TrimPrefix(l, "  t100.md,"+strconv.Itoa(len(long))+","); len(title) > 50 || !strings.HasSuffix(title, "…") {
				t.Fatalf("title %q is not cut to 50 bytes", title)
			}
		}
	}
}

func TestOrientIgnoresATopicFolderItCannotRead(t *testing.T) {
	st, home := setup(t)
	dir := filepath.Join(home, "memory", "operator")
	if err := os.WriteFile(dir, []byte("not a folder\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil || strings.Contains(doc.String(), "operator_topics") {
		t.Fatalf("regular file: err %v:\n%s", err, doc)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	writeTopics(t, home, 2, "t")
	if err := os.Chmod(dir, 0); err != nil {
		t.Skip("chmod unavailable:", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("folder stays readable with mode 000 here")
	}
	doc, err = Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil || strings.Contains(doc.String(), "operator_topics") || !strings.Contains(doc.String(), "operator_memory[") {
		t.Fatalf("mode 000: err %v:\n%s", err, doc)
	}
}

func TestOnlyARuleFileOverItsBudgetLosesLines(t *testing.T) {
	st, home := setup(t)
	var lines []string
	for i := range 5 {
		lines = append(lines, padded("- rule "+strconv.Itoa(i)+" ", 600))
	}
	core := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(core), 0o644); err != nil {
		t.Fatal(err)
	}
	b := DefaultBudget
	b.Bytes, b.FullBytes = 1, 1
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, b)
	if err != nil {
		t.Fatal(err)
	}
	if out := doc.String(); !slices.Equal(shownMemory(out), lines) || strings.Contains(out, "over budget") {
		t.Fatalf("a core within budget was cut:\n%s", out)
	}

	big := core + strings.Repeat("- more "+strings.Repeat("y", 400)+"\n", 3)
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err = Build(context.Background(), st, home, "", true, true, Turn{}, b)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"RULES ARE MISSING: 7 of 8 lines shown", "split it, see the secondhand skill", "Operator memory is over budget"} {
		if !strings.Contains(doc.String(), want) {
			t.Fatalf("orient missing %q:\n%s", want, doc)
		}
	}
}

func TestBytesOverBudgetWithEveryLineShownIsNotOver(t *testing.T) {
	st, home := setup(t)
	core := "- rule one\n- rule two\n" + strings.Repeat("\n", 4100)
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(core), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if strings.Contains(out, "operator_memory_over") || strings.Contains(out, "over budget") || len(shownMemory(out)) != 2 {
		t.Fatalf("a core with every line shown is flagged:\n%s", out)
	}
}
