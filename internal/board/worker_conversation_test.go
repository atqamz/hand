package board_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

const workerHome = "/home/someone"

func conversationFixture(t *testing.T) *fixture {
	t.Helper()
	fx := apiFixture(t, func() time.Time { return frozen })
	fx.options.Root = t.TempDir()
	fx.options.Transcript = &transcript.Reader{Paths: transcript.Paths{Claude: fx.claude, Copilot: t.TempDir()}}
	fx.options.Harness.Getenv = func(name string) string {
		if name == "HOME" {
			return workerHome
		}
		return ""
	}
	return fx
}

func workerOn(t *testing.T, fx *fixture, harness, session string, lines ...string) state.Attempt {
	t.Helper()
	a, err := fx.st.AddAttempt(t.Context(), state.AttemptSpec{
		TaskID: active(t, fx.st, "Work of "+session).ID, Harness: harness, Model: "made-up", Effort: "low",
		Argv: []string{"/bin/" + harness, "--session-id", session, "brief"},
	}, workerHome+"/worktrees")
	if err != nil {
		t.Fatal(err)
	}
	if a, err = fx.st.AttemptRunning(t.Context(), a.ID, state.Terminal{ServerGeneration: "g", TerminalID: session, PaneID: session, PID: 1, StartMarker: "1"}); err != nil {
		t.Fatal(err)
	}
	if len(lines) > 0 {
		writeSession(t, fx, harness, session, lines...)
	}
	return a
}

func writeSession(t *testing.T, fx *fixture, harness, session string, lines ...string) string {
	t.Helper()
	path := filepath.Join(fx.claude, "projects", "-work", session+".jsonl")
	if harness == "copilot" {
		path = filepath.Join(fx.options.Transcript.Paths.Copilot, "session-state", session, "events.jsonl")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
	return path
}

func quoted(text string) string {
	b, _ := json.Marshal(text)
	return string(b)
}

func says(harness, text string) string {
	if harness == "copilot" {
		return `{"type":"assistant.message","data":{"content":` + quoted(text) + `},"timestamp":"2026-11-01T04:00:00Z"}`
	}
	return `{"type":"assistant","timestamp":"2026-11-01T04:00:00Z","message":{"stop_reason":"end_turn","content":[{"type":"text","text":` + quoted(text) + `}]}}`
}

func runs(harness, command string) string {
	if harness == "copilot" {
		return `{"type":"tool.execution_start","data":{"toolName":"bash","arguments":{"command":` + quoted(command) + `}},"timestamp":"2026-11-01T04:00:00Z"}`
	}
	return `{"type":"assistant","timestamp":"2026-11-01T04:00:00Z","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":` + quoted(command) + `}}]}}`
}

func conversation(t *testing.T, fx *fixture, a state.Attempt) (board.APIAttemptDetail, string) {
	t.Helper()
	_, d := apiInto[board.APIAttemptDetail](t, fx.handler(), "/api/v1/attempt/"+state.AttemptRef(a.ID))
	var out []string
	for _, turn := range d.Transcript.Turns {
		out = append(out, turn.Role+": "+turn.Text)
	}
	return d, strings.Join(out, "\n")
}

func TestAWorkersConversationHidesSecretsBeforeItIsCut(t *testing.T) {
	part := func(n int) string { return strings.Repeat("aB3dE5gH7j", n/10+1)[:n] }
	kinds := map[string]string{
		"github token":     "ghp_" + part(36),
		"github pat":       "github_pat_" + part(30),
		"gitlab token":     "glpat-" + part(20),
		"api key":          "sk-" + part(40),
		"stripe key":       "sk_live_" + part(24),
		"npm token":        "npm_" + part(36),
		"slack token":      "xoxb-" + part(30),
		"aws key":          "AKIA" + strings.Repeat("Q7", 8),
		"google key":       "AIza" + part(35),
		"jwt":              "eyJ" + part(12) + "." + part(20) + "." + part(20),
		"bearer header":    "Authorization: Bearer " + part(30),
		"assignment":       "export API_TOKEN=" + part(24),
		"address":          "https://someone:" + part(16) + "@example.org/x",
		"address, no user": "redis://:" + part(16) + "@example.org/0",
		"address, query":   "https://example.org/x?access_token=" + part(24),
		"stored value":     madeUpValue,
	}
	for _, harness := range []string{"claude", "copilot"} {
		t.Run(harness, func(t *testing.T) {
			fx := conversationFixture(t)
			if rec := apiPost(t, fx.handler(), "/api/v1/secrets", map[string]string{"name": "stored", "note": "", "value": madeUpValue}, token, true); rec.Code != 200 {
				t.Fatalf("adding the stored value = %d", rec.Code)
			}
			n := 0
			for kind, secret := range kinds {
				n++
				half := len(secret) - 12
				cut := strings.Repeat("word ", 796)
				a := workerOn(t, fx, harness, fmt.Sprintf("00000000-0000-4000-8000-%012d", n),
					says(harness, "In a message: "+secret+" ends."),
					says(harness, "Over two lines: "+secret[:half]+"\n"+secret[half:]),
					says(harness, cut+"at the cut: "+secret),
					runs(harness, "curl -H '"+secret+"' "+secret),
					runs(harness, secret+" go test ./harbour"),
					runs(harness, "mysql -p \\\n"+secret),
					says(harness, "The last one: "+secret))
				d, text := conversation(t, fx, a)
				if len(d.Transcript.Turns) != 7 || d.Doing == nil {
					t.Fatalf("%s: %d turns, doing %v, note %q", kind, len(d.Transcript.Turns), d.Doing, d.Transcript.Note)
				}
				for from := 0; from+8 <= len(secret); from++ {
					piece := secret[from : from+8]
					if !strings.ContainsAny(piece, "357") || strings.Contains("example.org/0", piece) {
						continue
					}
					if strings.Contains(text, piece) || strings.Contains(d.Doing.Text, piece) {
						t.Fatalf("%s: %q is shown in\n%s\ndoing %s", kind, piece, text, d.Doing.Text)
					}
				}
				if kind == "stored value" && (strings.Contains(text, "value+Zq") || strings.Contains(text, "Kd2=")) {
					t.Fatalf("a stored value is shown in\n%s", text)
				}
			}
		})
	}
}

func TestAWorkersConversationHidesASecretLongerThanWhatItShows(t *testing.T) {
	fx := conversationFixture(t)
	var stored strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&stored, "made%dup ", i)
	}
	if rec := apiPost(t, fx.handler(), "/api/v1/secrets", map[string]string{"name": "long", "note": "", "value": stored.String()}, token, true); rec.Code != 200 {
		t.Fatalf("adding the stored value = %d", rec.Code)
	}
	key := strings.Repeat("-", 5) + "BEGIN PRIVATE KEY" + strings.Repeat("-", 5) + strings.Repeat("aB3dE5gH7j", 600)
	a := workerOn(t, fx, "claude", "33333333-3333-4333-8333-333333333333",
		says("claude", "The file holds "+stored.String()+" and more."),
		says("claude", "The key is "+key+" and it ends."),
		says("claude", "A long key: "+key+key))
	_, text := conversation(t, fx, a)
	if strings.Contains(text, "made1up") || strings.Contains(text, "aB3d") || !strings.Contains(text, "The file holds [redacted:secret]") || strings.Count(text, "\n") != 2 {
		t.Fatalf("shown %.300s", text)
	}
}

func TestAWorkersConversationIsReadWhereverItCanBeAndSaysWhyNot(t *testing.T) {
	fx := conversationFixture(t)
	const one, two = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	first := workerOn(t, fx, "claude", one, says("claude", "I read "+workerHome+"/notes/a.md, not "+workerHome+"2/b.md."), runs("claude", "go test ./harbour"))
	second := workerOn(t, fx, "claude", two)
	d, text := conversation(t, fx, first)
	if want := "worker: I read ~/notes/a.md, not " + workerHome + "2/b.md.\ntool: Ran go test ./harbour"; text != want || !d.Transcript.Shown || d.Transcript.Turns[0].At != "2026-11-01T04:00:00Z" {
		t.Fatalf("shown %+v\nwant %s", d.Transcript, want)
	}
	if d, _ := conversation(t, fx, second); !d.Transcript.Shown || len(d.Transcript.Turns) != 0 || !strings.HasPrefix(d.Transcript.Note, "There is no session file") {
		t.Fatalf("no file: %+v", d.Transcript)
	}
	h := fx.handler()
	var wg sync.WaitGroup
	for range 4 {
		for a, want := range map[int64]string{first.ID: "./harbour", second.ID: "message"} {
			wg.Go(func() {
				for range 10 {
					rec := request(h, "GET", "/api/v1/attempt/"+state.AttemptRef(a), nil, true)
					if rec.Code != 200 || a == first.ID && !strings.Contains(rec.Body.String(), want) || a == second.ID && strings.Contains(rec.Body.String(), "./harbour") {
						t.Errorf("a%d = %d %s", a, rec.Code, rec.Body)
					}
				}
			})
		}
		path := writeSession(t, fx, "claude", two, says("claude", "A new message."))
		later := time.Now().Add(time.Second)
		if err := os.Chtimes(path, later, later); err != nil {
			t.Error(err)
		}
	}
	wg.Wait()
	if _, text := conversation(t, fx, second); strings.Count(text, "A new message.") != 4 {
		t.Fatalf("after four lines: %s", text)
	}
	if _, err := fx.st.EndAttempt(t.Context(), first.ID, state.AttemptStopped, "stopped by operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.st.CleanAttempt(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	if _, text := conversation(t, fx, first); !strings.Contains(text, "./harbour") {
		t.Fatalf("after stop and clean: %s", text)
	}
	codex := attempt(t, fx.st, active(t, fx.st, "Codex work").ID, state.AttemptRunning, "")
	if d, _ := conversation(t, fx, codex); d.Transcript.Shown || d.Transcript.Note != "The conversation of a worker on codex is not shown yet." {
		t.Fatalf("another harness: %+v", d.Transcript)
	}
	if err := fx.st.SetSecret(t.Context(), "one", []byte("sealed"), nil); err != nil {
		t.Fatal(err)
	}
	if d, text := conversation(t, fx, second); text != "" || d.Doing != nil || !strings.HasPrefix(d.Transcript.Note, "A stored secret of this fleet cannot be read") {
		t.Fatalf("a secret that cannot be read: %+v, doing %v", d.Transcript, d.Doing)
	}
}
