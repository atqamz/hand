package board_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	for _, harness := range []string{"copilot"} {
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
