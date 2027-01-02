package orient

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/memory"
	"github.com/atqamz/hand/internal/toon"
)

func padded(prefix string, n int) string {
	return prefix + strings.Repeat("x", n-len(prefix))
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
	for _, want := range []string{"operator_memory_over:", "48995 bytes, budget 4000", "18 of 106 lines shown", "largest: 66=1721, ", "split it, see the secondhand skill", "Operator memory is over budget"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "operator_memory_truncated") || len(out) > 6000 {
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
	if strings.Index(out, "operator_memory[") > strings.Index(out, "operator_memory_over:") {
		t.Fatalf("operator_memory must come first:\n%s", out)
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
	if strings.Contains(out, "operator_memory_over") || strings.Contains(out, "operator_topics_more") || len(out) > 6000 {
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
	writeTopics(t, home, 14, "t")
	long := "# " + strings.Repeat("long title ", 20) + "\n"
	if err := os.WriteFile(filepath.Join(home, "memory", "operator", "t100.md"), []byte(long), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	for _, want := range []string{"operator_topics[12]{file,bytes,title}:\n  t100.md,", "\n  t111.md,", "operator_topics_more: 12 of 14 shown; list memory/operator/\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "t112.md") || strings.Contains(out, "t113.md") {
		t.Fatalf("more than 12 rows:\n%s", out)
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

func TestOverLineSaysSplitOnlyWhenTheCoreIsOverBudget(t *testing.T) {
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
	b.Bytes = 2000
	doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, b)
	if err != nil {
		t.Fatal(err)
	}
	out := doc.String()
	if shown := len(shownMemory(out)); shown == 0 || shown == 5 {
		t.Fatalf("%d of 5 lines shown, want the size cap to cut some:\n%s", shown, out)
	}
	for _, want := range []string{"operator_memory_over: \"3005 bytes, budget 4000;", "within budget, cut by the output size cap"} {
		if !strings.Contains(out, want) {
			t.Fatalf("orient missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "split it") || strings.Contains(out, "over budget") {
		t.Fatalf("a core within budget is told to split:\n%s", out)
	}

	big := core + strings.Repeat("- more "+strings.Repeat("y", 400)+"\n", 3)
	if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err = Build(context.Background(), st, home, "", true, true, Turn{}, b)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"split it, see the secondhand skill", "Operator memory is over budget"} {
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

func TestOrientCountsMemoryFaultsInOneLine(t *testing.T) {
	st, home := setup(t)
	line := func() string {
		t.Helper()
		doc, err := Build(context.Background(), st, home, "", true, true, Turn{}, DefaultBudget)
		if err != nil {
			t.Fatal(err)
		}
		var found []string
		for _, l := range strings.Split(doc.String(), "\n") {
			if strings.HasPrefix(l, "memory:") {
				found = append(found, l)
			}
		}
		return strings.Join(found, "\n")
	}
	if err := os.RemoveAll(filepath.Join(home, "memory")); err != nil {
		t.Fatal(err)
	}
	if got := line(); got != "" {
		t.Fatalf("a fleet without memory shows %q", got)
	}
	if err := os.MkdirAll(filepath.Join(home, "memory"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, "memory", memory.OperatorFile), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("- Holds.\n")
	if got := line(); got != "" {
		t.Fatalf("memory without a fault shows %q", got)
	}
	write("- Old (until 2020-01-01).\n- Older (until 2019-01-01).\n")
	if got := line(); !strings.Contains(got, "2 rules past their date") || !strings.Contains(got, "`hand doctor`") || strings.Contains(got, "\n") {
		t.Fatalf("memory line = %q", got)
	}
}
