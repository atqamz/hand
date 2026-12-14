package harness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/state"
)

const commandCodeList = "Available models  ·  6 models\n\nOpen Source\n\ndeepseek/deepseek-v4-pro                hybrid-attention long-context reasoning\ndeepseek/deepseek-v4.1-flash            V4.1 hybrid-attention reasoning with vision (default)\nrecursive/flint-v1.0:free               FREE open-weight MoE coding model, 2.5B active\n\nAnthropic\n\nclaude-sonnet-5-5                       best combo of speed & intelligence (recommended)\r\nclaude-opus-5-5                         most intelligent Opus\n\nGoogle\n\ngoogle/gemini-3.5-flash                 Pro-level coding proficiency\n\nDocs:  https://commandcode.ai/docs/reference/cli/models\n"

var commandCodeFlags = []string{"--yolo", "-t", "--skip-onboarding", "--no-auto-update", "--safe-mode"}

func commandCodeWant(rest ...string) []string {
	return append(append([]string{"/bin/command-code"}, commandCodeFlags...), rest...)
}

func TestCommandCodeWorkerArgvIsExact(t *testing.T) {
	for _, tc := range []struct {
		effort string
		want   []string
	}{
		{"high", commandCodeWant("-m", "deepseek/deepseek-v4-pro", "--effort", "high", "brief")},
		{"", commandCodeWant("-m", "deepseek/deepseek-v4-pro", "brief")},
	} {
		got, err := Argv("/bin/command-code", Spec{"commandcode", "deepseek/deepseek-v4-pro", tc.effort}, "brief", "/work", "")
		if err != nil || !slices.Equal(got, tc.want) {
			t.Fatalf("effort %q: argv = %q, %v", tc.effort, got, err)
		}
	}
}

func TestCommandCodeWorkerPromptStaysOneArgumentAndNeverStartsWithADash(t *testing.T) {
	prompt := "fix it; rm -rf $HOME `x` \"quoted\"\nsecond line"
	got, err := Argv("/bin/command-code", Spec{"commandcode", "m", ""}, prompt, "", "")
	if err != nil || got[len(got)-1] != prompt || len(got) != len(commandCodeWant("-m", "m", prompt)) {
		t.Fatalf("argv = %q, %v", got, err)
	}
	if _, err := Argv("/bin/command-code", Spec{"commandcode", "m", ""}, "--yolo off", "", ""); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("a dashed prompt: err = %v", err)
	}
}

func TestCommandCodeTakesNoMCPFile(t *testing.T) {
	if _, err := Argv("/bin/command-code", Spec{"commandcode", "m", ""}, "brief", "", "mcp.json"); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestCommandCodeSupervisorArgvLaunchesAndResumes(t *testing.T) {
	s := Spec{"commandcode", "claude-opus-5-5", "max"}
	got, err := SupervisorArgv("/bin/command-code", s, "", "launch prompt", "/fleet", false)
	if want := commandCodeWant("-m", "claude-opus-5-5", "--effort", "max", "launch prompt"); err != nil || !slices.Equal(got, want) {
		t.Fatalf("launch = %q, %v", got, err)
	}
	got, err = SupervisorArgv("/bin/command-code", s, "0b0e9d2c-1111-4222-8333-444455556666", "", "/fleet", true)
	if want := commandCodeWant("-m", "claude-opus-5-5", "--effort", "max", "--resume", "0b0e9d2c-1111-4222-8333-444455556666"); err != nil || !slices.Equal(got, want) {
		t.Fatalf("resume = %q, %v", got, err)
	}
	got, err = SupervisorArgv("/bin/command-code", Spec{Harness: "commandcode"}, "", "launch prompt", "/fleet", false)
	if want := commandCodeWant("launch prompt"); err != nil || !slices.Equal(got, want) {
		t.Fatalf("no model = %q, %v", got, err)
	}
}

func TestCommandCodeSupervisorRefusesWhatItCannotUse(t *testing.T) {
	s := Spec{"commandcode", "m", ""}
	for name, call := range map[string]func() error{
		"a session id at launch":   func() error { _, err := SupervisorArgv("/b", s, "abc", "p", "/f", false); return err },
		"a prompt on resume":       func() error { _, err := SupervisorArgv("/b", s, "abc", "p", "/f", true); return err },
		"a resume without session": func() error { _, err := SupervisorArgv("/b", s, "", "", "/f", true); return err },
		"a flag-like session":      func() error { _, err := SupervisorArgv("/b", s, "--yolo", "", "/f", true); return err },
	} {
		if err := call(); !errors.Is(err, state.ErrInvalid) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	if err := CheckSupervisor(s); err != nil {
		t.Fatalf("CheckSupervisor = %v", err)
	}
}

func TestCommandCodeListsEveryRowAndNothingElse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("commandcode is unsupported on Windows")
	}
	f := newFixture(t)
	f.install("command-code", map[string]string{"stdout": commandCodeList, "args": "--list-models"})
	l := f.refresh("commandcode")
	var names []string
	for _, m := range l.Models {
		names = append(names, m.Name)
	}
	want := []string{"deepseek/deepseek-v4-pro", "deepseek/deepseek-v4.1-flash", "recursive/flint-v1.0:free", "claude-sonnet-5-5", "claude-opus-5-5", "google/gemini-3.5-flash"}
	if l.Failed != nil || !slices.Equal(names, want) {
		t.Fatalf("listing = %+v", l)
	}
	for _, m := range l.Models {
		if m.Source != SourceDiscovered || !m.Unverified || !slices.Equal(m.Efforts, commandCodeEfforts) || m.Label == "" {
			t.Fatalf("model = %+v", m)
		}
	}
	for _, m := range l.Models {
		if strings.HasSuffix(m.Name, ":") {
			t.Fatalf("a footer line became model %q", m.Name)
		}
	}
	if l.Models[3].Label != "best combo of speed & intelligence (recommended)" {
		t.Fatalf("label = %q", l.Models[3].Label)
	}
	if st := StatusOf("commandcode", f.env, f.clock()); st.Stale || st.Missing != "" {
		t.Fatalf("status = %+v", st)
	}
}

func TestCommandCodeKeepsItsLastListWhenTheFormatChanges(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("commandcode is unsupported on Windows")
	}
	f := newFixture(t)
	f.install("command-code", map[string]string{"stdout": commandCodeList})
	f.refresh("commandcode")
	for name, out := range map[string]string{"empty": "", "prose": "Available models\n\nsomething went wrong\n", "binary": "\x00\xff"} {
		f.install("command-code", map[string]string{"stdout": out})
		l := f.refresh("commandcode")
		if l.Failed == nil || !strings.Contains(l.Failed.Reason, "its format may have changed") || len(l.Models) != 6 {
			t.Fatalf("%s: listing = %+v", name, l)
		}
	}
	f.install("command-code", map[string]string{"exit": "1", "stderr": "kaboom " + secret})
	if l := f.refresh("commandcode"); l.Failed == nil || l.Failed.Reason != "cmd --list-models exited with code 1" {
		t.Fatalf("exit 1: listing = %+v", l)
	}
	noSecret(t, "commandcode cache", f.cacheFile("commandcode"))
}

func TestCommandCodeListingMissingFromPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("commandcode is unsupported on Windows")
	}
	f := newFixture(t)
	l, err := Refresh(context.Background(), "commandcode", f.env, f.opts)
	if err != nil || l.Failed == nil || l.Failed.Reason != "commandcode not found on PATH" || len(l.Models) != 0 {
		t.Fatalf("listing = %+v, err %v", l, err)
	}
}

func TestCheckCommandCodeWarnsOnAnUnlistedModelAndAnUnknownEffort(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("commandcode is unsupported on Windows")
	}
	f := newFixture(t)
	f.install("command-code", map[string]string{"stdout": commandCodeList})
	f.refresh("commandcode")
	for _, tc := range []struct {
		model, effort, warn string
	}{
		{"deepseek/deepseek-v4-pro", "", ""},
		{"deepseek/deepseek-v4-pro", "off", ""},
		{"claude-opus-5-5", "xhigh", ""},
		{"not/listed", "", "commandcode model not/listed is not in `cmd --list-models`"},
		{"claude-opus-5-5", "ultra", "commandcode model claude-opus-5-5: effort ultra is not one of off, low, medium, high, xhigh, max"},
	} {
		w, err := Check(Spec{"commandcode", tc.model, tc.effort}, f.env)
		if err != nil || (tc.warn == "") != (w.Text == "") || !strings.Contains(w.Text, tc.warn) || (tc.warn != "" && !strings.HasSuffix(w.Text, startingAnyway)) {
			t.Fatalf("%s %s: warn = %q, %v", tc.model, tc.effort, w.Text, err)
		}
	}
	if _, err := Check(Spec{"commandcode", "", ""}, f.env); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("an empty model: err = %v", err)
	}
	if _, err := Check(Spec{"commandcode", "m", "Not Valid"}, f.env); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("a malformed effort: err = %v", err)
	}
}

func TestCheckCommandCodeSaysWhenThereIsNoListAndWhenAModelLeft(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("commandcode is unsupported on Windows")
	}
	f := newFixture(t)
	w, err := Check(Spec{"commandcode", "deepseek/deepseek-v4-pro", ""}, f.env)
	if err != nil || !w.Unread || !strings.Contains(w.Text, "no model list yet; run `hand models --refresh commandcode`") {
		t.Fatalf("warn = %+v, %v", w, err)
	}
	f.install("command-code", map[string]string{"stdout": commandCodeList})
	f.refresh("commandcode")
	f.advance(24 * time.Hour)
	f.install("command-code", map[string]string{"stdout": strings.Replace(commandCodeList, "claude-opus-5-5", "claude-opus-5-6", 1)})
	f.refresh("commandcode")
	if w, _ := Check(Spec{"commandcode", "claude-opus-5-5", ""}, f.env); !strings.Contains(w.Text, "no longer listed by commandcode") {
		t.Fatalf("warn = %q", w.Text)
	}
}

func TestCommandCodePrintArgvIsTheHeadlessPath(t *testing.T) {
	got, err := CommandCodePrintArgv("/bin/command-code", Spec{"commandcode", "m/one", "high"}, "brief", 40)
	want := []string{"/bin/command-code", "--yolo", "-t", "--skip-onboarding", "--no-auto-update", "--safe-mode", "-m", "m/one", "--effort", "high", "-p", "--output-format", "json", "--max-turns", "40", "brief"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("argv = %q, %v", got, err)
	}
	if _, err := CommandCodePrintArgv("/b", Spec{"commandcode", "m", ""}, "brief", 0); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("zero turns: err = %v", err)
	}
	if _, err := CommandCodePrintArgv("/b", Spec{"commandcode", "m", ""}, "-p", 10); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("a dashed prompt: err = %v", err)
	}
}

func TestCommandCodeExitMapsTheHeadlessCodes(t *testing.T) {
	for _, tc := range []struct {
		code   int
		kind   string
		detail string
	}{
		{3, "blocked", "not authenticated (code 3); run `commandcode login`"},
		{4, "blocked", "permission denied (code 4)"},
		{5, "limited", "rate limited (code 5)"},
		{8, "quiet", "stopped at its max-turns cap (code 8)"},
		{9, "quiet", "no response (code 9)"},
		{10, "limited", state.Refused + "insufficient credits (code 10)"},
		{130, "quiet", "interrupted (code 130)"},
	} {
		kind, detail, ok := CommandCodeExit(tc.code)
		if !ok || kind != tc.kind || detail != tc.detail {
			t.Fatalf("code %d = %q %q %v", tc.code, kind, detail, ok)
		}
	}
	if kind, detail, ok := CommandCodeExit(10); !ok || kind != "limited" || !strings.HasPrefix(detail, state.Refused) {
		t.Fatalf("code 10 = %q %q %v", kind, detail, ok)
	}
	for _, code := range []int{0, 2, 11, 137} {
		if kind, detail, ok := CommandCodeExit(code); ok || kind != "" || detail != "" {
			t.Fatalf("code %d = %q %q %v", code, kind, detail, ok)
		}
	}
}

func TestLimitReadsCommandCodeStatusLines(t *testing.T) {
	for _, tc := range []struct{ screen, want string }{
		{"⚠ Error: Insufficient credits for Opus.\nBuy extra usage (pay-as-you-go) or upgrade: /upgrade\n", "Insufficient credits for Opus."},
		{"  Usage limit reached\n❯ Ask your question...\n", "Usage limit reached"},
		{"Spend limit reached\n", "Spend limit reached"},
		{"Premium credits exhausted\n", "Premium credits exhausted"},
		{"⚠ Premium requests used up. Pick a standard model.\n", "Premium requests used up. Pick a standard model."},
	} {
		if got, ok := Limit("commandcode", tc.screen); !ok || got != tc.want {
			t.Fatalf("%q: limit = %q, %v", tc.screen, got, ok)
		}
	}
	for _, screen := range []string{
		"The function says Insufficient credits when the balance is zero.\n",
		"I read about the usage limit reached message.\n",
		"⚠ Error: Authentication failed. Your API key may be invalid or expired.\n",
		"",
	} {
		if got, ok := Limit("commandcode", screen); ok {
			t.Fatalf("%q: limit = %q", screen, got)
		}
	}
}

func TestWaitingTakesCommandCodeIdleScreenAsNotWaiting(t *testing.T) {
	idle := "# Command Code v1.93.0\n# models: deepseek-v4.1-flash-(latest) · taste-1\n# /fleet\n\n" + strings.Repeat("─", 140) + "\n❯ Ask your question...\n" + strings.Repeat("─", 140) + "\n  » permission bypass on [shift+tab]\n  ? for shortcuts · taste on\n"
	if Waiting("commandcode", idle) {
		t.Fatal("the idle screen reads as waiting")
	}
}

func commandCodeSession(t *testing.T, home, project, id, cwd, prompt string, at time.Time, content any) string {
	t.Helper()
	dir := filepath.Join(home, "projects", project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	quoted, err := json.Marshal(cwd)
	if err != nil {
		t.Fatal(err)
	}
	stamp := at.UTC().Format(time.RFC3339Nano)
	body := `{"type":"session","version":3,"id":"` + id + `","timestamp":"` + stamp + `","cwd":` + string(quoted) + `}` + "\n"
	if prompt != "" {
		var c string
		switch content.(type) {
		case string:
			c = strconv.Quote(prompt)
		default:
			c = `[{"type":"text","text":` + strconv.Quote(prompt) + `}]`
		}
		body += `{"type":"message","id":"u0","parentId":null,"timestamp":"` + stamp + `","message":{"role":"user","content":` + c + `}}` + "\n"
	}
	path := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCommandCodeSessionFindsTheFirstSessionForTheFolderSinceLaunch(t *testing.T) {
	home := t.TempDir()
	since := time.Now().Add(-time.Minute)
	commandCodeSession(t, home, "-other", "elsewhere", "/other", marker+"x.", time.Now(), nil)
	commandCodeSession(t, home, "-fleet", "too-old", "/fleet", marker+"x.", since.Add(-time.Hour), nil)
	commandCodeSession(t, home, "-fleet", "operator", "/fleet", "Trust this folder for me", since.Add(time.Second/4), nil)
	commandCodeSession(t, home, "-fleet", "quoting", "/fleet", "Why did Hand say "+marker+"x.?", since.Add(time.Second/2), nil)
	commandCodeSession(t, home, "-fleet", "mine", "/fleet", marker+"x. Follow AGENTS.md", since.Add(time.Second), nil)
	commandCodeSession(t, home, "-fleet", "later", "/fleet", marker+"x.", since.Add(2*time.Second), nil)
	if id, err := CommandCodeSession(home, "/fleet", since, marker); err != nil || id != "mine" {
		t.Fatalf("session = %q, %v", id, err)
	}
	if id, err := CommandCodeSession(t.TempDir(), "/fleet", since, marker); err != nil || id != "" {
		t.Fatalf("empty home = %q, %v", id, err)
	}
}

func TestCommandCodeSessionReadsAStringPromptAndNeverASidecar(t *testing.T) {
	home := t.TempDir()
	since := time.Now().Add(-time.Minute)
	commandCodeSession(t, home, "-fleet", "plain", "/fleet", marker+"x.", since.Add(time.Second), "string")
	if id, err := CommandCodeSession(home, "/fleet", since, marker); err != nil || id != "plain" {
		t.Fatalf("string content = %q, %v", id, err)
	}
	other := t.TempDir()
	side := commandCodeSession(t, other, "-fleet", "side", "/fleet", marker+"x.", since.Add(time.Second), nil)
	for _, suffix := range []string{".checkpoints.jsonl", ".prompts.jsonl"} {
		b, err := os.ReadFile(side)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(strings.TrimSuffix(side, ".jsonl")+suffix, []byte(strings.Replace(string(b), `"id":"side"`, `"id":"side`+suffix+`"`, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(side); err != nil {
		t.Fatal(err)
	}
	if id, err := CommandCodeSession(other, "/fleet", since, marker); err != nil || id != "" {
		t.Fatalf("sidecars = %q, %v", id, err)
	}
}

func TestCommandCodeSessionMatchesOnlyTheSameFolderAndSkipsDamage(t *testing.T) {
	home := t.TempDir()
	since := time.Now().Add(-time.Minute)
	commandCodeSession(t, home, "-fleet", "mine", "/fleet", marker+"x.", since.Add(time.Second), nil)
	if id, err := CommandCodeSession(home, "/fleet/sub", since, marker); err != nil || id != "" {
		t.Fatalf("a subfolder = %q, %v", id, err)
	}
	if id, err := CommandCodeSession(home, "/fle", since, marker); err != nil || id != "" {
		t.Fatalf("a prefix = %q, %v", id, err)
	}
	partial := commandCodeSession(t, home, "-fleet", "partial", "/fleet", "", since.Add(3*time.Second), nil)
	if err := os.WriteFile(partial, []byte(`{"type":"session","version":3,"id":"partial","timestamp":"`+since.Add(3*time.Second).UTC().Format(time.RFC3339Nano)+`","cwd":"/fleet"}`+"\n"+`{"type":"message"`), 0o644); err != nil {
		t.Fatal(err)
	}
	if id, err := CommandCodeSession(home, "/fleet", since, marker); err != nil || id != "mine" {
		t.Fatalf("a torn file = %q, %v", id, err)
	}
}

func TestCommandCodeHomeIsUnderHome(t *testing.T) {
	get := func(k string) string { return map[string]string{"HOME": "/h", "COMMAND_CODE_HOME": "/elsewhere"}[k] }
	if got := CommandCodeHome(get); got != filepath.Join("/h", ".commandcode") {
		t.Fatalf("home = %q", got)
	}
}
