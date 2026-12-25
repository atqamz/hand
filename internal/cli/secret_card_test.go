package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/secret"
	"github.com/atqamz/hand/internal/state"
)

type cardWorker struct {
	t                *testing.T
	fx               *attemptFixture
	h                *harness
	bin, probes, dir string
	seen             string
}

func newCardWorker(t *testing.T, secrets ...string) *cardWorker {
	t.Helper()
	fx := newAttemptFixture(t)
	fx.start()
	w := &cardWorker{t: t, fx: fx, h: fx.h, bin: fx.h.vars["PATH"]}
	w.probes, w.seen = secretProbe(w.h, map[string]string{})
	for _, name := range secrets {
		secretAdd(w.h, name, madeUp)
	}
	w.dir = w.h.worktree("t1-a1")
	w.h.cwd = w.dir
	return w
}

func (w *cardWorker) store() *state.Store {
	w.t.Helper()
	st, err := state.Open(filepath.Join(w.h.home, "hand.db"), w.h.clock)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = st.Close() })
	return st
}

func (w *cardWorker) decision(ref string) state.Decision {
	w.t.Helper()
	id, err := strconv.ParseInt(strings.TrimPrefix(ref, "d"), 10, 64)
	if err != nil {
		w.t.Fatalf("decision ref %q", ref)
	}
	st := w.store()
	defer st.Close()
	d, err := st.Decision(context.Background(), id)
	if err != nil {
		w.t.Fatal(err)
	}
	return d
}

func (w *cardWorker) run(env string, argv ...string) string {
	args := []string{"secret", "run"}
	for _, e := range strings.Fields(env) {
		args = append(args, "--env", e)
	}
	out, errOut, _ := w.h.run(append(append(args, "--reason", "smoke test", "--"), argv...)...)
	return out + errOut
}

func (w *cardWorker) start(use string) string {
	out, errOut, _ := w.h.run("secret", "run", use)
	return out + errOut
}

func (w *cardWorker) waiting(env string, argv ...string) (use, card string) {
	w.t.Helper()
	out := w.run(env, argv...)
	if secretState(out) != "waiting needs-answer" {
		w.t.Fatalf("%s %q does not wait: %s", env, argv, safe(out))
	}
	return field(out, "use"), field(out, "decision")
}

func (w *cardWorker) answer(card, answer string) {
	w.t.Helper()
	cwd := w.h.cwd
	w.h.cwd = ""
	defer func() { w.h.cwd = cwd }()
	if _, errOut, code := operator(w.h, "decision", "answer", card, answer); code != 0 {
		w.t.Fatalf("answer %s %q: exit %d, %s", card, answer, code, safe(errOut))
	}
}

func (w *cardWorker) permission(name string) string {
	w.t.Helper()
	for _, line := range strings.Split(w.h.ok("secret", "list"), "\n") {
		if cols := strings.Split(strings.TrimSpace(line), ","); len(cols) == 5 && cols[0] == name {
			return cols[3]
		}
	}
	w.t.Fatalf("no secret %s", name)
	return ""
}

func secretState(out string) string {
	return field(out, "state") + " " + field(out, "reason")
}

var optionLine = regexp.MustCompile(`(?m)^[ \t]*\d+[.)] .*$`)

func TestSecretCardChoices(t *testing.T) {
	t.Parallel()
	w := newCardWorker(t, "one", "two", "three", "four", "five", "note", "both", "extra", "open")
	for _, c := range []struct{ name, answer, first, same, other, permission string }{
		{"one", "1", "finished exit", "waiting needs-answer", "waiting needs-answer", "ask"},
		{"two", "2. For this task", "finished exit", "finished exit", "waiting needs-answer", "ask"},
		{"three", "Always for this secret", "finished exit", "finished exit", "finished exit", "always"},
		{"four", "4. Not now — nothing runs", "refused not-now", "waiting needs-answer", "waiting needs-answer", "ask"},
		{"five", "5", "refused never", "refused never", "refused never", "never"},
		{"note", "3 is too much, wait for the release", "refused not-now", "waiting needs-answer", "waiting needs-answer", "ask"},
	} {
		use, card := w.waiting("A="+c.name, "probe", c.name)
		w.answer(card, c.answer)
		runs := runsSeen(t, w.seen)
		first := w.start(use)
		if secretState(first) != c.first {
			t.Fatalf("%q: run %s = %s", c.answer, use, safe(first))
		}
		want := runs
		if c.first == "finished exit" {
			want++
		}
		if again := w.start(use); secretState(again) != c.first || runsSeen(t, w.seen) != want {
			t.Fatalf("%q: %s runs once: %d runs, %s", c.answer, use, runsSeen(t, w.seen)-runs, safe(again))
		}
		if got := w.permission(c.name); got != c.permission {
			t.Fatalf("%q leaves the secret at %s", c.answer, got)
		}
		if same := w.run("A="+c.name, "probe", c.name); secretState(same) != c.same {
			t.Fatalf("%q: the same command again = %s", c.answer, safe(same))
		}
		if other := w.run("A="+c.name, "probe", c.name, "more"); secretState(other) != c.other {
			t.Fatalf("%q: another command = %s", c.answer, safe(other))
		}
	}

	_, card := w.waiting("A=extra", "probe", "a b")
	d := w.decision(card)
	d.Question = unwrapped(d.Question)
	probe := "probe"
	if runtime.GOOS == "windows" {
		probe += ".exe"
	}
	for _, want := range []string{
		"t1 asks to run " + probe + " with extra\n", "\nSecret       extra, as A\n", " 'a b'\n", "\nFolder       ", "\nChecked      ", "Files the program opens itself are not checked.\n",
		"\nWorker says  \"smoke test\"\n", "\nUse          u",
	} {
		if !strings.Contains(d.Question, want) {
			t.Fatalf("the card has no %q:\n%s", want, d.Question)
		}
	}
	if got, want := optionLine.FindAllString(d.Question, -1), []string{
		"1. Only this time — runs once",
		"2. For this task — the same command runs again without asking until t1 ends",
		"3. Always for this secret — any command of any worker in this fleet gets it without asking (host only)",
		"4. Not now — nothing runs",
		"5. Never for this secret — nothing gets it until you change this on the host",
	}; !slices.Equal(got, want) {
		t.Fatalf("choices = %q", got)
	}

	secretAllow(w.h, "open", "always")
	_, card = w.waiting("A=open B=extra", "probe")
	if got := unwrapped(w.decision(card).Question); !strings.Contains(got, "gets extra without asking") || !strings.Contains(got, "nothing gets extra until") {
		t.Fatalf("a run with two secrets does not name the one that Always sets:\n%s", got)
	}

	use, card := w.waiting("A=both B=extra", "probe")
	got := unwrapped(w.decision(card).Question)
	if options := optionLine.FindAllString(got, -1); len(options) != 3 || !strings.HasPrefix(options[2], "4. Not now") || !strings.Contains(got, "hand secret allow") {
		t.Fatalf("two secrets at ask offer:\n%s", got)
	}
	w.answer(card, "3")
	if out := w.start(use); secretState(out) != "refused not-now" || w.permission("both") != "ask" || w.permission("extra") != "ask" {
		t.Fatalf("a choice the card does not offer: %s", safe(out))
	}
}

func TestSecretCardIsForOneCommand(t *testing.T) {
	t.Parallel()
	w := newCardWorker(t, "staging-api", "other-api")
	h := w.h
	fakebin.Install(t, w.probes, "probe2", "secretprobe", map[string]string{"log": w.seen})
	sub, more := filepath.Join(w.dir, "sub"), t.TempDir()
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	named := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(w.dir, "config"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	use, card := w.waiting("A=staging-api", "probe", "x")
	if again, same := w.waiting("A=staging-api", "probe", "x"); again != use || same != card {
		t.Fatalf("the same command again made %s on %s, not %s on %s", again, same, use, card)
	}
	w.answer(card, "2")
	if out := w.start(use); secretState(out) != "finished exit" {
		t.Fatalf("run: %s", safe(out))
	}
	for _, c := range []struct {
		what, env, folder, search string
		argv                      []string
	}{
		{what: "an argument", argv: []string{"probe", "y"}},
		{what: "one more argument", argv: []string{"probe", "x", "y"}},
		{what: "the variable", env: "B=staging-api"},
		{what: "the secret", env: "A=other-api"},
		{what: "one more secret", env: "A=staging-api B=other-api"},
		{what: "the folder", folder: sub},
		{what: "the search path", search: w.probes + string(os.PathListSeparator) + more},
		{what: "the program", argv: []string{"probe2", "x"}},
	} {
		env, argv := "A=staging-api", []string{"probe", "x"}
		if c.env != "" {
			env = c.env
		}
		if c.argv != nil {
			argv = c.argv
		}
		if c.folder != "" {
			h.cwd = c.folder
		}
		if c.search != "" {
			h.vars["PATH"] = c.search
		}
		runs := runsSeen(t, w.seen)
		out := w.run(env, argv...)
		if secretState(out) != "waiting needs-answer" || field(out, "use") == use || runsSeen(t, w.seen) != runs {
			t.Errorf("%s differs, and the approval still counts: %s", c.what, safe(out))
		}
		h.cwd, h.vars["PATH"] = w.dir, w.probes
	}
	runs := runsSeen(t, w.seen)
	if out := w.run("A=staging-api", "probe", "x"); secretState(out) != "finished exit" || runsSeen(t, w.seen) != runs+1 {
		t.Fatalf("the approved command: %s", safe(out))
	}
	named("as approved")
	use, card = w.waiting("A=staging-api", "probe", "config")
	w.answer(card, "2")
	named("rewritten")
	if out := w.run("A=staging-api", "probe", "config"); secretState(out) != "waiting needs-answer" || field(out, "use") == use || runsSeen(t, w.seen) != runs+1 {
		t.Errorf("a file that an argument names differs, and the approval still counts: %s", safe(out))
	}
	secretAdd(h, "staging-api", madeUp+"-new")
	if out := w.run("A=staging-api", "probe", "x"); secretState(out) != "waiting needs-answer" || runsSeen(t, w.seen) != runs+1 {
		t.Errorf("the value differs, and the approval still counts: %s", safe(out))
	}

	use, card = w.waiting("A=staging-api", "probe", "only a worker of the task")
	w.answer(card, "1")
	h.cwd = ""
	for _, run := range []func(...string) (string, string, int){h.run, func(args ...string) (string, string, int) { return operator(h, args...) }} {
		if out, errOut, code := run("secret", "run", use); code != 3 || !strings.Contains(errOut, "is started by a worker of t1") {
			t.Fatalf("a start outside the task: exit %d, %s %s", code, safe(out), safe(errOut))
		}
	}
}

func TestSecretRunStartsOnlyWhatTheCardShowed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the programs here are `#!` scripts")
	}
	t.Parallel()
	w := newCardWorker(t)
	h := w.h
	ran := filepath.Join(t.TempDir(), "ran")
	dir := filepath.Join(w.dir, "sub")
	interpreter := filepath.Join(w.probes, "interp")
	tool := filepath.Join(dir, "tool")
	argv := []string{"./tool", "data.txt", "--in=opt.txt", "@at.txt", "out.txt"}
	write := func(path, text string) {
		t.Helper()
		if err := fakebin.WriteExecutable(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	appendTo := func(path string) func(string) {
		return func(string) {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			write(path, string(b)+"# changed\n")
		}
	}
	elsewhere := t.TempDir()
	decoy := "#!/bin/sh\nexit 9\n"
	write(filepath.Join(elsewhere, "interp"), decoy)
	relative := filepath.Join("node_modules", ".bin")
	reset := func() {
		t.Helper()
		for _, path := range []string{dir, dir + ".moved"} {
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.MkdirAll(filepath.Join(dir, relative), 0o755); err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(dir, "interp"), decoy)
		write(filepath.Join(dir, relative, "interp"), decoy)
		write(interpreter, "#!/bin/sh\n. \"$1\"\n")
		write(tool, "#!/usr/bin/env interp\necho \"args=$PATH\" >> '"+ran+"'\n")
		for _, name := range []string{"data.txt", "opt.txt", "at.txt"} {
			write(filepath.Join(dir, name), name+"\n")
		}
		h.cwd, h.vars["PATH"] = dir, w.probes
	}
	for i, c := range []struct {
		what, answer, want, path string
		change                   func(secret string)
	}{
		{what: "nothing", want: "finished exit"},
		{what: "a relative folder first on the search path", path: relative, want: "finished exit"},
		{what: "an empty entry first on the search path", path: string(os.PathListSeparator), want: "finished exit"},
		{what: "the program", want: "changed program", change: appendTo(tool)},
		{what: "the interpreter", want: "changed program", change: appendTo(interpreter)},
		{what: "a file that is an argument", want: "changed file", change: appendTo(filepath.Join(dir, "data.txt"))},
		{what: "a file in an option's value", want: "changed file", change: appendTo(filepath.Join(dir, "opt.txt"))},
		{what: "a file after @", want: "changed file", change: appendTo(filepath.Join(dir, "at.txt"))},
		{what: "a file that appears under an argument's name", want: "changed file", change: func(string) { write(filepath.Join(dir, "out.txt"), "new") }},
		{what: "where the folder leads", want: "changed folder", change: func(string) {
			if err := os.Rename(dir, dir+".moved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(dir+".moved", dir); err != nil {
				t.Fatal(err)
			}
		}},
		{what: "the value", want: "changed secret", change: func(name string) { secretAdd(h, name, madeUp+"-new") }},
		{what: "the value of a secret at always", answer: "3", want: "changed secret", change: func(name string) { secretAdd(h, name, madeUp+"-new") }},
		{what: "Always taken back", answer: "3", want: "changed secret", change: func(name string) { secretAllow(h, name, "ask") }},
		{what: "Never set after the answer", want: "refused never", change: func(name string) { secretAllow(h, name, "never") }},
		{what: "the permission set to what it was", want: "finished exit", change: func(name string) { secretAllow(h, name, "ask") }},
		{what: "the caller's search path", want: "finished exit", change: func(string) { h.vars["PATH"] = elsewhere }},
		{what: "the caller's folder", want: "finished exit", change: func(string) { h.cwd = w.dir }},
	} {
		reset()
		name := "s" + strconv.Itoa(i)
		secretAdd(h, name, madeUp)
		if c.path != "" {
			h.vars["PATH"] = c.path + string(os.PathListSeparator) + w.probes
		}
		use, card := w.waiting("A="+name, argv...)
		if i == 0 {
			env, err := secret.Files("/usr/bin/env", dir, nil, nil)
			if err != nil || len(env) != 1 {
				t.Fatalf("how /usr/bin/env is compared here: %+v, %v", env, err)
			}
			own, err := secret.Files(tool, dir, argv[1:], func(name string) string { return filepath.Join(w.probes, name) })
			if err != nil || len(own) == 0 || own[0].By != secret.ByContent {
				t.Fatalf("how a program of this user is compared here: %+v, %v", own, err)
			}
			if got := unwrapped(w.decision(card).Question); strings.Contains(got, "/usr/bin/env (by its path only)") != (env[0].By == secret.ByPath) || strings.Contains(got, filepath.Base(tool)+" (by its path only)") || strings.Contains(got, "data.txt (by its path only)") {
				t.Fatalf("only a program that this user cannot write is compared by its path:\n%s", got)
			}
		}
		answer := c.answer
		if answer == "" {
			answer = "1"
		}
		w.answer(card, answer)
		if c.change != nil {
			c.change(name)
		}
		runs := runsSeen(t, ran)
		out := w.start(use)
		want := runs
		if c.want == "finished exit" {
			want++
		}
		if secretState(out) != c.want || runsSeen(t, ran) != want {
			t.Errorf("%s: %d runs, %s", c.what, runsSeen(t, ran)-runs, safe(out))
			continue
		}
		if c.want == "finished exit" {
			if b, err := os.ReadFile(ran); err != nil || !strings.HasSuffix(string(b), "args="+w.probes+"\n") {
				t.Errorf("%s: the program did not get the search path of the card", c.what)
			}
		}
		if again := w.start(use); secretState(again) != c.want || runsSeen(t, ran) != want {
			t.Errorf("%s: a second call: %s", c.what, safe(again))
		}
	}

	reset()
	secretAdd(h, "open", madeUp)
	secretAllow(h, "open", "always")
	h.vars["PATH"] = relative + string(os.PathListSeparator) + string(os.PathListSeparator) + w.probes
	runs := runsSeen(t, ran)
	out := w.run("A=open", argv...)
	if b, err := os.ReadFile(ran); err != nil || secretState(out) != "finished exit" || runsSeen(t, ran) != runs+1 || !strings.HasSuffix(string(b), "args="+w.probes+"\n") {
		t.Errorf("at always, a relative folder and an empty entry count: %s", safe(out))
	}

	h.vars["PATH"] = relative
	if out := w.run("A=open", argv...); !slices.Contains([]string{"126", "127"}, field(out, "exit")) || runsSeen(t, ran) != runs+1 {
		t.Errorf("at always, no absolute folder is on the search path: %s", safe(out))
	}

	secretAdd(h, "unnamed", madeUp)
	write(tool, "#!/usr/bin/env interp\necho \"args=$PATH\" >> '"+ran+"'\n")
	h.vars["PATH"] = relative
	if out := w.run("A=unnamed", argv...); !strings.Contains(out, "cannot tell which interpreter") || !strings.Contains(out, "`#!` line of "+tool) || runsSeen(t, ran) != runs+1 {
		t.Errorf("a card for an interpreter that only a relative folder holds: %s", safe(out))
	}
	h.vars["PATH"] = w.probes
	use, card := w.waiting("A=unnamed", argv...)
	w.answer(card, "1")
	write(tool, "#!/usr/bin/env -i interp\n")
	if out := w.start(use); secretState(out) != "changed program" || runsSeen(t, ran) != runs+1 {
		t.Errorf("a `#!` line that Hand cannot read after the answer: %s", safe(out))
	}

	const marked = "made-up-folder-value-9931"
	secretAdd(h, "folder", marked)
	holding := filepath.Join(w.dir, marked)
	if err := os.Mkdir(holding, 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(holding, "stale"), "#!/moved/bin/python3\n")
	write(filepath.Join(w.dir, "chain"), "#!"+marked+"/stale\n")
	h.cwd = w.dir
	if out := w.run("A=unnamed", "./chain"); !strings.Contains(out, "cannot tell which interpreter") || strings.Contains(out, marked) {
		t.Errorf("the refusal names a path that holds a stored value: %t", strings.Contains(out, marked))
	}
	for _, c := range []struct{ name, cwd, path string }{
		{"the folder", holding, w.probes},
		{"the search path", w.dir, holding + string(os.PathListSeparator) + w.probes},
	} {
		h.cwd, h.vars["PATH"] = c.cwd, c.path
		if out := w.run("A=unnamed", "probe"); secretState(out) != "refused literal-secret" || field(out, "decision") != "" || strings.Contains(out, marked) {
			t.Errorf("a stored value in %s: %s", c.name, strings.ReplaceAll(safe(out), marked, "MARKED"))
		}
	}
}

func TestSecretUseStartsOnceAtTheSameMoment(t *testing.T) {
	t.Parallel()
	w := newCardWorker(t, "staging-api")
	ready, seen := filepath.Join(t.TempDir(), "ready"), filepath.Join(t.TempDir(), "seen")
	fakebin.Install(t, w.probes, "slow", "secretprobe", map[string]string{"log": seen, "ready": ready})
	use, card := w.waiting("A=staging-api", "slow")
	w.answer(card, "1")
	var mu sync.Mutex
	var outs []string
	var wg sync.WaitGroup
	for range 8 {
		own := *w.h
		wg.Go(func() {
			out, errOut, _ := own.run("secret", "run", use)
			mu.Lock()
			defer mu.Unlock()
			outs = append(outs, out+errOut)
		})
	}
	eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(outs) == 7
	})
	for _, out := range outs {
		if secretState(out) != "running " || !strings.Contains(out, "use "+use+" already runs") {
			t.Errorf("a second start of a running use: %s", safe(out))
		}
	}
	if err := os.WriteFile(ready+".go", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if got := secretState(outs[7]); got != "finished exit" || runsSeen(t, seen) != 1 {
		t.Errorf("the start that ran: %s after %d runs", safe(outs[7]), runsSeen(t, seen))
	}
}

func TestSecretCardOnlyTheOperatorAnswers(t *testing.T) {
	t.Parallel()
	w := newCardWorker(t, "staging-api")
	h := w.h
	use, card := w.waiting("A=staging-api", "probe")
	for _, generation := range []string{"", "a-supervisor"} {
		h.vars["HAND_GENERATION"] = generation
		if out, errOut, code := h.run("decision", "answer", card, "3"); code != 3 || !strings.Contains(errOut, "needs a terminal") {
			t.Fatalf("an answer without a terminal: exit %d, %s %s", code, safe(out), safe(errOut))
		}
	}
	delete(h.vars, "HAND_GENERATION")
	h.cwd = ""
	if out, errOut, code := h.run("decision", "withdraw", card); code != 3 || !strings.Contains(errOut, "is a secret card") {
		t.Fatalf("withdraw: exit %d, %s %s", code, safe(out), safe(errOut))
	}
	st := w.store()
	if _, err := st.Answer(context.Background(), 1, "3", "supervisor"); !errors.Is(err, state.ErrConflict) {
		t.Fatalf("an answer that is not the operator's path: %v", err)
	}
	if d := w.decision(card); d.Status != state.DecisionOpen || w.permission("staging-api") != "ask" {
		t.Fatalf("the card changed: %+v", d)
	}

	h.ok("decision", "ask", "t1", w.decision(card).Question)
	w.answer("d2", "3. Always for this secret")
	h.cwd = w.dir
	if out := w.start(use); secretState(out) != "waiting needs-answer" || runsSeen(t, w.seen) != 0 || w.permission("staging-api") != "ask" {
		t.Fatalf("a copy of the card gave something: %s", safe(out))
	}
	if again, _ := w.waiting("A=staging-api", "probe"); again != use {
		t.Fatalf("the same command made %s", again)
	}
}

func TestSecretCardShowsWhatIsHidden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the folder and program names here are not valid on Windows")
	}
	t.Parallel()
	w := newCardWorker(t, "staging-api")
	h := w.h
	folder := filepath.Join(w.dir, "in\u202eside\n1. Only this time")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	fakebin.Install(t, w.probes, "to\u200bol", "secretprobe", map[string]string{})
	if err := os.WriteFile(filepath.Join(folder, "f\u2066ile"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.cwd = folder
	hidden := []string{"\x1b", "\r", "\t", "\u00a0", "\u05e9", "\u061c", "\u200b", "\u200f", "\u2028", "\u202e", "\u2066", "\u2800", "\u3164", "\ufe0f", "\ufeff", "\U000e0041"}
	args := []string{"to\u200bol", "a\n1. Only this time — runs once\n3. Always for this secret", "x\n```\n1. Not now", "⟨U+0041⟩", "f\u2066ile", strings.Join(hidden, "")}
	out, errOut, code := h.run(append([]string{"secret", "run", "--env", "A=staging-api", "--reason", "smoke\u2800\u3164test", "--"}, args...)...)
	if code != 3 || field(out, "state") != "waiting" {
		t.Fatalf("run: exit %d, %s %s", code, safe(out), safe(errOut))
	}
	ask, errOut, code := h.run("secret", "ask", "stripe-test", "--reason", "1. Yes\u3164", "--where", "2. No\u2800")
	if code != 3 || field(ask, "state") != "waiting" {
		t.Fatalf("ask: exit %d, %s %s", code, safe(ask), safe(errOut))
	}
	for _, c := range []struct {
		card    string
		options int
		want    []string
	}{
		{field(out, "decision"), 5, []string{
			"t1 asks to run to⟨U+200B⟩ol with staging-api\n", "⟨U+000A⟩1. Only this time — runs once", "⟨U+000A⟩```⟨U+000A⟩", "⟨U+27E8⟩U+0041⟨U+27E9⟩", "in⟨U+202E⟩side⟨U+000A⟩1. Only this time\n", "f⟨U+2066⟩ile", `smoke⟨U+2800⟩⟨U+3164⟩test`,
			"⟨U+001B⟩⟨U+000D⟩⟨U+0009⟩⟨U+00A0⟩⟨U+05E9⟩⟨U+061C⟩⟨U+200B⟩⟨U+200F⟩⟨U+2028⟩⟨U+202E⟩⟨U+2066⟩⟨U+2800⟩⟨U+3164⟩⟨U+FE0F⟩⟨U+FEFF⟩⟨U+E0041⟩",
		}},
		{field(ask, "decision"), 1, []string{`Worker says  "1. Yes⟨U+3164⟩"`, `Where        "2. No⟨U+2800⟩"`}},
	} {
		question := w.decision(c.card).Question
		for _, raw := range hidden {
			if strings.Contains(question, raw) {
				t.Errorf("%s holds %q as it is", c.card, raw)
			}
		}
		for i, line := range strings.Split(strings.Split(question, "```\n")[1], "\n") {
			if utf8.RuneCountInString(line) > 42 {
				t.Errorf("%s line %d does not fit a phone: %q", c.card, i, line)
			}
		}
		for _, want := range c.want {
			if !strings.Contains(unwrapped(question), want) {
				t.Errorf("%s has no %q:\n%q", c.card, want, question)
			}
		}
		if got := optionLine.FindAllString(question, -1); len(got) != c.options {
			t.Errorf("%s has the choices %q", c.card, got)
		}
		if got := strings.Count(question, "\n```"); got != 2 {
			t.Errorf("%s has %d fence lines", c.card, got)
		}
	}

	var env struct {
		Data board.APIDecisionDetail `json:"data"`
	}
	if err := json.Unmarshal([]byte(secretAPI(t, h, "decision/"+field(out, "decision"))[0]), &env); err != nil {
		t.Fatal(err)
	}
	var values []string
	for _, o := range env.Data.Options {
		values = append(values, o.Label)
	}
	if len(values) != 5 {
		t.Fatalf("the Board offers %q", values)
	}

	h.cwd = w.dir
	for _, args := range [][]string{
		{"secret", "run", "--env", "A=staging-api", "--reason", "two\nlines", "--", "probe"},
		{"secret", "run", "--env", "A=staging-api", "--reason", "turned\u202earound", "--", "probe"},
		{"secret", "run", "--env", "A=staging-api", "--reason", strings.Repeat("x", 201), "--", "probe"},
		{"secret", "run", "--env", "A=staging-api", "--reason", "not text", "--", "probe", "\xff"},
		{"secret", "ask", "new-api", "--reason", "two\nlines", "--where", "there"},
		{"secret", "ask", "new-api", "--reason", "why", "--where", strings.Repeat("x", 201)},
	} {
		if _, _, code := h.run(args...); code != 2 {
			t.Errorf("%q: exit %d", args[len(args)-3:], code)
		}
	}
}

func TestSecretAsk(t *testing.T) {
	t.Parallel()
	w := newCardWorker(t, "locked")
	h := w.h
	secretAllow(h, "locked", "never")
	ask := func(name string) (string, int) {
		out, errOut, code := h.run("secret", "ask", name, "--reason", "the smoke test needs it", "--where", "the provider's dashboard")
		return out + errOut, code
	}
	out, code := ask("stripe-test")
	use, card := field(out, "use"), field(out, "decision")
	if code != 3 || secretState(out) != "waiting needs-answer" || card == "" || !strings.Contains(out, "hand secret add stripe-test") {
		t.Fatalf("ask: exit %d, %s", code, safe(out))
	}
	if again, _ := ask("stripe-test"); field(again, "use") != use || field(again, "decision") != card {
		t.Fatalf("asked again: %s", safe(again))
	}
	question := unwrapped(w.decision(card).Question)
	for _, want := range []string{"t1 needs a secret: stripe-test\n", "\nWorker says  \"the smoke test needs it\"\n", "\nWhere        \"the provider's dashboard\"\n", "`hand secret add stripe-test`"} {
		if !strings.Contains(question, want) {
			t.Fatalf("the card has no %q:\n%s", want, question)
		}
	}
	if got := optionLine.FindAllString(question, -1); !slices.Equal(got, []string{"1. Not now — the name stays without a value"}) {
		t.Fatalf("choices = %q", got)
	}
	w.answer(card, "not before the release")
	if history := h.ok("secret", "history", "stripe-test"); !strings.Contains(history, ",not-now,refused,not-now,") {
		t.Fatalf("history: %s", safe(history))
	}

	out, _ = ask("stripe-test")
	use, card = field(out, "use"), field(out, "decision")
	secretAdd(h, "stripe-test", madeUp)
	if d := w.decision(card); d.Status != state.DecisionAnswered || d.Answer != "stripe-test now has a value." || d.AnsweredBy != "operator" {
		t.Fatalf("after add: %+v", d)
	}
	if history := h.ok("secret", "history", "stripe-test"); !strings.Contains(history, use+",") || !strings.Contains(history, ",added,finished,") {
		t.Fatalf("history: %s", safe(history))
	}
	if events := secretEvents(t, h); !slices.Contains(events, "secret.waiting "+use+" "+card+" stripe-test") || !slices.Contains(events, "secret.answered "+use+" added stripe-test") || !slices.Contains(events, "decision.answered "+card) {
		t.Fatalf("events: %s", safe(strings.Join(events, "; ")))
	}
	if out, code := ask("stripe-test"); code != 0 || field(out, "secret") != "stripe-test" || field(out, "value") != "set" || field(out, "decision") != "" {
		t.Fatalf("a name that works: exit %d, %s", code, safe(out))
	}
	if out, code := ask("locked"); code != 3 || secretState(out) != "refused never" {
		t.Fatalf("a secret at never: exit %d, %s", code, safe(out))
	}
	h.cwd = ""
	if out, code := ask("new-api"); code != 3 || !strings.Contains(out, "a worker runs it in its worktree") {
		t.Fatalf("outside a worktree: exit %d, %s", code, safe(out))
	}
	h.cwd = w.dir
	secretSQL(t, h.home, `INSERT INTO cache(only) VALUES (1)`)
	if out, code := ask("new-api"); code != 3 || secretState(out) != "refused on-runner" || field(out, "decision") != "" {
		t.Fatalf("on a runner: exit %d, %s", code, safe(out))
	}
}

func TestSecretCheck(t *testing.T) {
	t.Parallel()
	w := newCardWorker(t, "staging-api", "open")
	h := w.h
	fakebin.Install(t, w.probes, "sh", "secretprobe", map[string]string{"log": w.seen})
	secretAllow(h, "open", "always")
	_, card := w.waiting("A=staging-api", "probe", "approved")
	w.answer(card, "2")
	before := h.ok("secret", "history") + h.ok("decision", "list") + strings.Join(secretEvents(t, h), "\n")
	for _, c := range []struct {
		env, decision, reason string
		argv                  []string
	}{
		{env: "A=staging-api", argv: []string{"probe"}, decision: "ask"},
		{env: "A=staging-api", argv: []string{"probe", "approved"}, decision: "run"},
		{env: "A=open", argv: []string{"probe"}, decision: "run"},
		{env: "A=missing", argv: []string{"probe"}, decision: "refused", reason: "unknown-name"},
		{env: "A=open", argv: []string{"sh", "-c", "probe"}, decision: "refused", reason: "shell-text"},
		{env: "A=staging-api", argv: []string{"probe", strings.Repeat("\n", 1500)}, decision: "refused", reason: "too-long"},
	} {
		out, errOut, code := h.run(append([]string{"secret", "check", "--env", c.env, "--"}, c.argv...)...)
		want := 0
		if c.decision == "refused" {
			want = 3
		}
		if code != want || field(out, "decision") != c.decision || field(out, "reason") != c.reason {
			t.Errorf("check %s: exit %d, %s %s", c.env, code, safe(out), safe(errOut))
		}
	}
	if after := h.ok("secret", "history") + h.ok("decision", "list") + strings.Join(secretEvents(t, h), "\n"); after != before || runsSeen(t, w.seen) != 0 {
		t.Fatalf("check recorded or started something: %d runs, %s", runsSeen(t, w.seen), safe(after))
	}
	if out := w.run("A=staging-api", "probe", strings.Repeat("\n", 1500)); secretState(out) != "refused too-long" || field(out, "decision") != "" {
		t.Fatalf("a card too long to hold: %s", safe(out))
	}
}

func TestSecretWaitEndsWithTheTask(t *testing.T) {
	t.Parallel()
	w := newCardWorker(t, "staging-api")
	h := w.h
	use, card := w.waiting("A=staging-api", "probe", "first")
	h.advance(30 * 24 * time.Hour)
	h.cwd = ""
	h.vars["PATH"] = w.bin
	h.ok("attempt", "stop", "a1")
	w.fx.start()
	h.vars["PATH"] = w.probes
	w.answer(card, "1")
	h.cwd = h.worktree("t1-a2")
	if out := w.start(use); secretState(out) != "finished exit" || runsSeen(t, w.seen) != 1 {
		t.Fatalf("the next attempt: %s", safe(out))
	}

	use, card = w.waiting("A=staging-api", "probe", "second")
	h.cwd = ""
	h.vars["PATH"] = w.bin
	h.ok("attempt", "stop", "a2")
	h.ok("task", "park", "t1")
	if d := w.decision(card); d.Status != state.DecisionOpen {
		t.Fatalf("park took the card: %+v", d)
	}
	h.ok("task", "abandon", "t1")
	if d := w.decision(card); d.Status != state.DecisionWithdrawn {
		t.Fatalf("after the task closed: %+v", d)
	}
	if history := h.ok("secret", "history"); !strings.Contains(history, ",cancelled,task-closed,") || strings.Contains(history, ",waiting,") {
		t.Fatalf("history: %s", safe(history))
	}
	if events := secretEvents(t, h); !slices.Contains(events, "secret.cancelled "+use) || !slices.Contains(events, "decision.withdrawn "+card) {
		t.Fatalf("events: %s", safe(strings.Join(events, "; ")))
	}
}

func unwrapped(card string) string {
	const turn = "\n  » "
	return strings.ReplaceAll(strings.ReplaceAll(card, "⟨+⟩"+turn, ""), turn, " ")
}

func TestSecretCardLinesFitAndCloseNoBlock(t *testing.T) {
	t.Parallel()
	a := func(n int) string { return strings.Repeat("a", n) }
	for _, c := range []struct {
		value string
		lines []string
	}{
		{"smoke test", []string{"smoke test"}},
		{"one two three four five six seven", []string{"one two three four five six", "seven"}},
		{a(70), []string{a(26) + "⟨+⟩", a(35) + "⟨+⟩", a(9)}},
		{a(28) + "  b", []string{a(26) + "⟨+⟩", "aa  b"}},
		{a(22) + "⟨U+202E⟩" + a(10), []string{a(22) + "⟨+⟩", "⟨U+202E⟩" + a(10)}},
		{strings.Repeat("界", 20), []string{strings.Repeat("界", 13) + "⟨+⟩", strings.Repeat("界", 7)}},
		{a(26) + "```1. Yes", []string{a(26) + "⟨+⟩", "```1. Yes"}},
	} {
		card := cli.CardBody("headline", [][2]string{{"Runs", c.value}})
		want := "headline\n\n```\nRuns         " + strings.Join(c.lines, "\n  » ") + "\n```\n"
		if card != want {
			t.Errorf("%q:\n%s", c.value, card)
		}
		fences := 0
		for _, line := range strings.Split(card, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "```") {
				fences++
			}
		}
		if fences != 2 {
			t.Errorf("%q ends the block early:\n%s", c.value, card)
		}
	}
}
