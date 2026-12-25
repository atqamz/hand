package harness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/agydb/agytest"
	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/state"
)

const uuid = "0f8fad5b-d9cb-469f-a165-70867728950e"

func spacedDirs(t *testing.T) []string {
	t.Helper()
	base := t.TempDir()
	return []string{filepath.Join(base, "fleet"), filepath.Join(base, "my fleet"), filepath.Join(base, "flotte café")}
}

func TestSupervisorArgvIsExact(t *testing.T) {
	cases := []struct {
		name    string
		bin     string
		spec    Spec
		session string
		prompt  string
		resume  bool
		want    []string
	}{
		{"claude new", "/bin/claude", Spec{"claude", "sonnet", "medium"}, uuid, "go", false, []string{"/bin/claude", "--dangerously-skip-permissions", "--session-id", uuid, "--model", "sonnet", "--effort", "medium", "go"}},
		{"claude resume", "/bin/claude", Spec{"claude", "sonnet", "medium"}, uuid, "", true, []string{"/bin/claude", "--dangerously-skip-permissions", "--resume", uuid, "--model", "sonnet", "--effort", "medium"}},
		{"claude bare", "/bin/claude", Spec{Harness: "claude"}, uuid, "go", false, []string{"/bin/claude", "--dangerously-skip-permissions", "--session-id", uuid, "go"}},
		{"codex new", "/bin/codex", Spec{"codex", "gpt-6-luna", "low"}, "", "go", false, []string{"/bin/codex", "--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", "DIR", "-m", "gpt-6-luna", "-c", "model_reasoning_effort=low", "go"}},
		{"codex resume", "/bin/codex", Spec{"codex", "gpt-6-luna", "low"}, "abc", "", true, []string{"/bin/codex", "resume", "--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", "DIR", "-m", "gpt-6-luna", "-c", "model_reasoning_effort=low", "abc"}},
		{"opencode new", "/bin/opencode", Spec{Harness: "opencode"}, opencodeSession, "go", false, []string{"/bin/opencode", "--standalone", "--auto", "--session", opencodeSession, "--prompt", "go"}},
		{"opencode resume", "/bin/opencode", Spec{Harness: "opencode"}, "ses_1", "", true, []string{"/bin/opencode", "--standalone", "--auto", "--session", "ses_1"}},
		{"omp new", "/bin/omp", Spec{"omp", "commandcode/deepseek/deepseek-v4.1-flash", "low"}, "", "go", false, []string{"/bin/omp", "--auto-approve", "--no-title", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--thinking", "low", "--", "go"}},
		{"omp resume", "/bin/omp", Spec{"omp", "commandcode/deepseek/deepseek-v4.1-flash", "low"}, "01a1abdf-088f-707d-8973-c784c54b54eb", "", true, []string{"/bin/omp", "--auto-approve", "--no-title", "--model", "commandcode/deepseek/deepseek-v4.1-flash", "--thinking", "low", "--resume", "01a1abdf-088f-707d-8973-c784c54b54eb"}},
		{"omp bare new", "/bin/omp", Spec{Harness: "omp"}, "", "go", false, []string{"/bin/omp", "--auto-approve", "--no-title", "--", "go"}},
	}
	for _, dir := range spacedDirs(t) {
		for _, c := range cases {
			got, err := SupervisorArgv(c.bin, c.spec, c.session, c.prompt, dir, c.resume)
			want := slices.Clone(c.want)
			for i := range want {
				if want[i] == "DIR" {
					want[i] = dir
				}
			}
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("%s in %q: argv = %q, %v", c.name, dir, got, err)
			}
		}
	}
	for name, bad := range map[string]func() ([]string, error){
		"resume with a prompt": func() ([]string, error) {
			return SupervisorArgv("/bin/claude", Spec{Harness: "claude"}, uuid, "go", "", true)
		},
		"resume without session": func() ([]string, error) {
			return SupervisorArgv("/bin/codex", Spec{Harness: "codex"}, "", "", "/fleet", true)
		},
		"new without a prompt": func() ([]string, error) {
			return SupervisorArgv("/bin/codex", Spec{Harness: "codex"}, "", "", "/fleet", false)
		},
		"claude session not uuid": func() ([]string, error) {
			return SupervisorArgv("/bin/claude", Spec{Harness: "claude"}, "nope", "go", "", false)
		},
		"opencode without a session": func() ([]string, error) {
			return SupervisorArgv("/bin/opencode", Spec{Harness: "opencode"}, "", "go", "", false)
		},
		"opencode session not ours": func() ([]string, error) {
			return SupervisorArgv("/bin/opencode", Spec{Harness: "opencode"}, "ses_other", "go", "", false)
		},
		"codex with a session": func() ([]string, error) {
			return SupervisorArgv("/bin/codex", Spec{Harness: "codex"}, "abc", "go", "/fleet", false)
		},
		"omp with a session": func() ([]string, error) {
			return SupervisorArgv("/bin/omp", Spec{Harness: "omp"}, "abc", "go", "/fleet", false)
		},
		"codex relative dir": func() ([]string, error) {
			return SupervisorArgv("/bin/codex", Spec{Harness: "codex"}, "", "go", "fleet", false)
		},
		"unknown harness": func() ([]string, error) {
			return SupervisorArgv("/bin/x", Spec{Harness: "gemini"}, "", "go", "", false)
		},
	} {
		if _, err := bad(); !errors.Is(err, state.ErrInvalid) {
			t.Fatalf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

const opencodeSession = "ses_hand0123456789abcdef0123456789"

func TestNewOpencodeSessionIDIsAHandSessionID(t *testing.T) {
	a, b := NewOpencodeSessionID(), NewOpencodeSessionID()
	if !opencodeID.MatchString(a) || !opencodeID.MatchString(b) || a == b || !sessionPattern.MatchString(a) {
		t.Fatalf("ids %q %q", a, b)
	}
}

func TestNewSessionIDIsAV4UUID(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	a, b := NewSessionID(), NewSessionID()
	if !re.MatchString(a) || !re.MatchString(b) || a == b {
		t.Fatalf("ids %q %q", a, b)
	}
}

const marker = "You are supervisor s1 of the Hand fleet "

func rollout(t *testing.T, home string, at time.Time, id, cwd, prompt string) {
	t.Helper()
	dir := filepath.Join(home, "sessions", at.Format("2006"), at.Format("01"), at.Format("02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	quoted, err := json.Marshal(cwd)
	if err != nil {
		t.Fatal(err)
	}
	line := `{"timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","type":"session_meta","payload":{"id":"` + id + `","cwd":` + string(quoted) + `,"timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `"}}` + "\n"
	user := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"` + prompt + `"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "rollout-"+id+".jsonl"), []byte(line+`{"type":"event_msg"}`+"\n"+user), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCodexSessionFindsTheFirstRolloutForTheFolderSinceLaunch(t *testing.T) {
	home := t.TempDir()
	since := time.Now().Add(-time.Minute)
	rollout(t, home, time.Now(), "elsewhere", "/other", marker+"x.")
	rollout(t, home, since.Add(-time.Hour), "too-old", "/fleet", marker+"x.")
	rollout(t, home, since.Add(time.Second/4), "operator", "/fleet", "Trust this folder for me")
	rollout(t, home, since.Add(time.Second/2), "quoting", "/fleet", "Why did Hand say "+marker+"x.?")
	rollout(t, home, since.Add(time.Second), "mine", "/fleet", "\\n"+marker+"x. Follow AGENTS.md")
	rollout(t, home, since.Add(2*time.Second), "later", "/fleet", marker+"x.")
	if id, err := CodexSession(home, "/fleet", since, marker); err != nil || id != "mine" {
		t.Fatalf("session = %q, %v", id, err)
	}
	if id, err := CodexSession(t.TempDir(), "/fleet", since, marker); err != nil || id != "" {
		t.Fatalf("empty home = %q, %v", id, err)
	}
}

func TestCodexSessionFindsASessionStartedWithCd(t *testing.T) {
	for _, dir := range spacedDirs(t) {
		home := t.TempDir()
		since := time.Now().Add(-time.Minute)
		rollout(t, home, since.Add(time.Second), "mine", dir, "\\n"+marker+"x. Follow AGENTS.md")
		if id, err := CodexSession(home, dir, since, marker); err != nil || id != "mine" {
			t.Fatalf("session in %q = %q, %v", dir, id, err)
		}
		if id, err := CodexSession(home, filepath.Join(dir, "elsewhere"), since, marker); err != nil || id != "" {
			t.Fatalf("session for another folder = %q, %v", id, err)
		}
	}
}

func TestAgySupervisorArgv(t *testing.T) {
	spec := Spec{Harness: "agy", Model: "gemini-3.8-flash-low"}
	if got, err := SupervisorArgv("/bin/agy", spec, "", "You are supervisor s1", "", false); err != nil || !slices.Equal(got, []string{"/bin/agy", "--model", "gemini-3.8-flash-low", "--dangerously-skip-permissions", "-i", "You are supervisor s1"}) {
		t.Fatalf("new = %q, %v", got, err)
	}
	if got, err := SupervisorArgv("/bin/agy", spec, "c1", "", "", true); err != nil || !slices.Equal(got, []string{"/bin/agy", "--model", "gemini-3.8-flash-low", "--dangerously-skip-permissions", "--conversation", "c1"}) {
		t.Fatalf("resume = %q, %v", got, err)
	}
	if _, err := SupervisorArgv("/bin/agy", spec, "c1", "You are supervisor s1", "", false); err == nil || !strings.Contains(err.Error(), "picks its own session id") {
		t.Fatalf("new with a session = %v", err)
	}
}

func TestAgySessionPicksTheLaunchedConversation(t *testing.T) {
	dir, fleet := t.TempDir(), t.TempDir()
	since := time.Now().Add(-time.Minute)
	marker := "You are supervisor s2 of the Hand fleet "
	at := since.Add(time.Second)
	old := agytest.Conversation(t, dir, "old", fleet, 0, 0, agytest.Step{Type: 14, Text: marker + "demo.", At: at})
	if err := os.Chtimes(old, since.Add(-time.Hour), since.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	agytest.Conversation(t, dir, "other", fleet, 0, 0, agytest.Step{Type: 14, Text: "hello", At: at})
	agytest.Conversation(t, dir, "mine", fleet, 0, 0, agytest.Step{Type: 14, Text: marker + "demo.", At: at})
	if id, err := AgySession(dir, fleet, since, marker); err != nil || id != "mine" {
		t.Fatalf("session = %q, %v", id, err)
	}
	elsewhere := t.TempDir()
	agytest.Conversation(t, elsewhere, "mine", "/srv/elsewhere", 0, 0, agytest.Step{Type: 14, Text: marker + "demo.", At: at})
	if id, err := AgySession(elsewhere, fleet, since, marker); err != nil || id != "" {
		t.Fatalf("another folder = %q, %v", id, err)
	}
	if id, err := AgySession(filepath.Join(dir, "absent"), fleet, since, marker); err != nil || id != "" {
		t.Fatalf("no folder = %q, %v", id, err)
	}
}

func TestSessionDiscoveryHonorsCanceledContext(t *testing.T) {
	since := time.Now().Add(-time.Minute)
	at := since.Add(time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	codex := t.TempDir()
	rollout(t, codex, at, "mine", "/fleet", marker+"x.")
	if id, err := CodexSessionContext(ctx, codex, "/fleet", since, marker); !errors.Is(err, context.Canceled) || id != "" {
		t.Fatalf("codex canceled = %q, %v", id, err)
	}
	omp := t.TempDir()
	ompRollout(t, omp, "-fleet", "a.jsonl", "mine", "/fleet", marker+"x.", at)
	if id, err := OmpSessionContext(ctx, omp, "/fleet", since, marker); !errors.Is(err, context.Canceled) || id != "" {
		t.Fatalf("omp canceled = %q, %v", id, err)
	}
	commandCode := t.TempDir()
	commandCodeSession(t, commandCode, "-fleet", "mine", "/fleet", marker+"x.", at, nil)
	if id, err := CommandCodeSessionContext(ctx, commandCode, "/fleet", since, marker); !errors.Is(err, context.Canceled) || id != "" {
		t.Fatalf("commandcode canceled = %q, %v", id, err)
	}
	agy := t.TempDir()
	fleet := t.TempDir()
	agytest.Conversation(t, agy, "mine", fleet, 0, 0, agytest.Step{Type: 14, Text: marker + "demo.", At: at})
	if id, err := AgySessionContext(ctx, agy, fleet, since, marker); !errors.Is(err, context.Canceled) || id != "" {
		t.Fatalf("agy canceled = %q, %v", id, err)
	}
}

func ompRollout(t *testing.T, home, project, name, id, cwd, prompt string, at time.Time) string {
	t.Helper()
	dir := filepath.Join(home, "sessions", project)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	quoted, err := json.Marshal(cwd)
	if err != nil {
		t.Fatal(err)
	}
	title := `{"type":"title","v":1,"title":"","updatedAt":"` + at.UTC().Format(time.RFC3339Nano) + `"}` + "\n"
	header := `{"type":"session","version":3,"id":"` + id + `","timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","cwd":` + string(quoted) + `}` + "\n"
	user := `{"type":"message","timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","message":{"role":"user","content":[{"type":"text","text":` + strconv.Quote(prompt) + `}]}}` + "\n"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(title+header+user), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOmpSessionFindsTheFirstSessionForTheFolderSinceLaunch(t *testing.T) {
	home := t.TempDir()
	since := time.Now().Add(-time.Minute)
	ompRollout(t, home, "-other", "a.jsonl", "elsewhere", "/other", marker+"x.", time.Now())
	ompRollout(t, home, "-fleet", "b.jsonl", "too-old", "/fleet", marker+"x.", since.Add(-time.Hour))
	ompRollout(t, home, "-fleet", "c.jsonl", "operator", "/fleet", "Trust this folder for me", since.Add(time.Second/4))
	ompRollout(t, home, "-fleet", "d.jsonl", "quoting", "/fleet", "Why did Hand say "+marker+"x.?", since.Add(time.Second/2))
	ompRollout(t, home, "-fleet", "e.jsonl", "mine", "/fleet", marker+"x. Follow AGENTS.md", since.Add(time.Second))
	ompRollout(t, home, "-fleet", "f.jsonl", "later", "/fleet", marker+"x.", since.Add(2*time.Second))
	if id, err := OmpSession(home, "/fleet", since, marker); err != nil || id != "mine" {
		t.Fatalf("session = %q, %v", id, err)
	}
	if id, err := OmpSession(t.TempDir(), "/fleet", since, marker); err != nil || id != "" {
		t.Fatalf("empty home = %q, %v", id, err)
	}
	partial := ompRollout(t, home, "-fleet", "g.jsonl", "partial", "/fleet", "", since.Add(3*time.Second))
	if err := os.WriteFile(partial, []byte(`{"type":"session","version":3,"id":"partial","timestamp":"`+since.Add(3*time.Second).UTC().Format(time.RFC3339Nano)+`","cwd":"/fleet"}`+"\n"+`{"type":"message"`), 0o644); err != nil {
		t.Fatal(err)
	}
	if id, err := OmpSession(home, "/fleet", since, marker); err != nil || id != "mine" {
		t.Fatalf("partial file = %q, %v", id, err)
	}
	windows := `C:\Users\me\my fleet`
	ompRollout(t, home, "-windows", "h.jsonl", "windows", windows, marker+"x.", since.Add(4*time.Second))
	if id, err := OmpSession(home, windows, since, marker); err != nil || id != "windows" {
		t.Fatalf("windows path = %q, %v", id, err)
	}
}

func TestOmpSessionReadsAnAgentFolderWithGlobCharacters(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home[1]")
	since := time.Now().Add(-time.Minute)
	ompRollout(t, home, "-fleet", "a.jsonl", "mine", "/fleet", marker+"x.", since.Add(time.Second))
	if id, err := OmpSession(home, "/fleet", since, marker); err != nil || id != "mine" {
		t.Fatalf("session = %q, %v", id, err)
	}
}

func TestOmpSessionSkipsAnUnreadableFile(t *testing.T) {
	home := t.TempDir()
	since := time.Now().Add(-time.Minute)
	bad := ompRollout(t, home, "-fleet", "a.jsonl", "unreadable", "/fleet", marker+"x.", since.Add(time.Second))
	if err := os.Chmod(bad, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(bad, 0o644) })
	if f, err := os.Open(bad); err == nil {
		f.Close()
		t.Skip("the file is still readable, as for root or on Windows")
	}
	ompRollout(t, home, "-fleet", "b.jsonl", "mine", "/fleet", marker+"x.", since.Add(2*time.Second))
	if id, err := OmpSession(home, "/fleet", since, marker); err != nil || id != "mine" {
		t.Fatalf("session = %q, %v", id, err)
	}
}

func TestLaunchesNormalisesTheMarkerAndTheSessionTextTheSameWay(t *testing.T) {
	for _, c := range []struct {
		text, marker string
		want         bool
	}{
		{`"quoted brief`, `"quoted brief`, true},
		{"  spaced brief", "spaced brief", true},
		{"\nnewline brief", "newline brief", true},
		{`"brief`, "other", false},
	} {
		if got := launches(c.text, c.marker); got != c.want {
			t.Fatalf("launches(%q, %q) = %v", c.text, c.marker, got)
		}
	}
}

func TestOpencodeReturnsItsOutputWhileAChildHoldsStdout(t *testing.T) {
	bin := fakebin.Install(t, t.TempDir(), "opencode", "lister", map[string]string{"stdout": `{"messages":[]}`, "hold": "1", "holders": holders(t)})
	began := time.Now()
	out, err := Opencode(context.Background(), bin, t.TempDir(), "session", "export")
	if err != nil || string(out) != `{"messages":[]}` {
		t.Fatalf("output = %q, %v", out, err)
	}
	if took := time.Since(began); took > 4*time.Second {
		t.Fatalf("a child holding stdout kept the call waiting %s", took)
	}
}

func TestOpencodeSwitchSendsTheModelAndTheVariantOnlyWhenGiven(t *testing.T) {
	cases := map[string]struct {
		spec Spec
		body string
	}{
		"variant":    {Spec{Model: "local/m2", Effort: "deep"}, `{"model":{"providerID":"local","id":"m2","variant":"deep"}}`},
		"no variant": {Spec{Model: "local/m2"}, `{"model":{"providerID":"local","id":"m2"}}`},
		"slashes":    {Spec{Model: "openrouter/anthropic/claude"}, `{"model":{"providerID":"openrouter","id":"anthropic/claude"}}`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "args")
			bin := fakebin.Install(t, t.TempDir(), "opencode", "lister", map[string]string{"args": log})
			if err := OpencodeSwitch(context.Background(), bin, t.TempDir(), "ses_1", c.spec); err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(log)
			want := "api --standalone session.switchModel --param sessionID=ses_1 -d " + c.body
			if got := strings.TrimSpace(string(b)); got != want {
				t.Fatalf("argv = %q, want %q", got, want)
			}
		})
	}
}

func TestOpencodeSwitchFailsOnAnythingButAnEmptyReply(t *testing.T) {
	cases := map[string]struct {
		params map[string]string
		wants  []string
	}{
		"exit code":    {map[string]string{"exit": "1", "stderr": "database is locked"}, []string{"switching opencode session ses_1 to local/m2: ", "database is locked"}},
		"HTTP message": {map[string]string{"exit": "1", "stderr": "HTTP 400", "stdout": `{"_tag":"InvalidRequestError","message":"Unknown provider nope"}`}, []string{"HTTP 400", "Unknown provider nope"}},
		"an answer":    {map[string]string{"stdout": `{"data":{}}`}, []string{"opencode answered", "not an empty reply"}},
		"blank reply":  {map[string]string{"stdout": " \n"}, nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			bin := fakebin.Install(t, t.TempDir(), "opencode", "lister", c.params)
			err := OpencodeSwitch(context.Background(), bin, t.TempDir(), "ses_1", Spec{Model: "local/m2"})
			if len(c.wants) == 0 {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("no error")
			}
			for _, want := range c.wants {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %q, missing %q", err, want)
				}
			}
		})
	}
}

func TestOpencodeSessionModelReadsWhatTheSessionRunsOn(t *testing.T) {
	cases := map[string]struct {
		stdout string
		want   Spec
	}{
		"variant":    {`{"data":{"id":"ses_1","model":{"id":"m2","providerID":"local","variant":"deep"}}}`, Spec{Harness: "opencode", Model: "local/m2", Effort: "deep"}},
		"no variant": {`{"data":{"id":"ses_1","model":{"id":"anthropic/m2","providerID":"or"}}}`, Spec{Harness: "opencode", Model: "or/anthropic/m2"}},
		"no model":   {`{"data":{"id":"ses_1"}}`, Spec{}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			bin := fakebin.Install(t, t.TempDir(), "opencode", "lister", map[string]string{"stdout": c.stdout})
			if got, err := OpencodeSessionModel(context.Background(), bin, t.TempDir(), "ses_1"); err != nil || got != c.want {
				t.Fatalf("model = %+v, %v, want %+v", got, err, c.want)
			}
		})
	}
	bin := fakebin.Install(t, t.TempDir(), "opencode", "lister", map[string]string{"stdout": "not json"})
	if _, err := OpencodeSessionModel(context.Background(), bin, t.TempDir(), "ses_1"); err == nil {
		t.Fatal("an unreadable reply was accepted")
	}
}
