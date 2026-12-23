package harness_test

import (
	"os"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/harness"
)

func TestOnlyAnEmptyInputBoxIsSeenAsEmpty(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	rule := strings.Repeat("─", 20)
	box := func(row string) string { return "● Done\n" + rule + "\n" + row + "\n" + rule + "\n" }
	rail := func(row string) string {
		return "  ┃\n  ┃  " + row + "\n  ┃                                          Claude, GPT, Gemini etc\n  ┃  Build auto · Model One\n  ╹" + strings.Repeat("▀", 20) + "\n"
	}
	for _, tc := range []struct {
		name, harness, screen string
		want                  bool
	}{
		{"claude idle", "claude", read("claude-2.1.316-idle.txt"), true},
		{"claude with a status line", "claude", read("claude-2.1.316-idle_statusline2.txt"), true},
		{"claude text", "claude", box("❯ wait, also"), false},
		{"claude second row of text", "claude", "● Done\n" + rule + "\n❯\u00a0\n  also\n" + rule + "\n", false},
		{"claude dialog", "claude", read("claude-2.1.316-long16_last20.txt"), false},
		{"claude no box", "claude", "● Done\n", false},
		{"copilot idle", "copilot", read("copilot-limit-idle.txt"), true},
		{"copilot text", "copilot", box("❯ wait"), false},
		{"commandcode idle", "commandcode", box("❯ Ask your question..."), true},
		{"commandcode text", "commandcode", box("❯ wait"), false},
		{"codex idle", "codex", "• Done\n\n› Ask Codex to do anything\n", true},
		{"codex text", "codex", "• Done\n\n› wait\n", false},
		{"codex queued", "codex", read("codex-question.txt"), false},
		{"omp idle", "omp", read("omp-18.18.0-idle.txt"), true},
		{"omp text", "omp", "╰─ wait                    ⇧⇥ to change thinking effort\n", false},
		{"opencode idle", "opencode", rail(""), true},
		{"opencode text", "opencode", rail("wait, also"), false},
		{"agy", "agy", box("❯"), false},
		{"unknown", "other", box("❯"), false},
	} {
		if got := harness.EmptyComposer(tc.harness, tc.screen); got != tc.want {
			t.Errorf("%s: EmptyComposer = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAnInterruptedTurnIsSeen(t *testing.T) {
	for _, tc := range []struct {
		harness, screen string
		want            bool
	}{
		{"claude", "  ⎿  Interrupted\u00a0· What should Claude do instead?\n", true},
		{"codex", "■ Conversation interrupted - tell the model what to do differently.\n", true},
		{"claude", "● Done\n", false},
		{"omp", "Conversation interrupted\n", false},
	} {
		if got := harness.Interrupted(tc.harness, tc.screen); got != tc.want {
			t.Errorf("%s: Interrupted(%q) = %v, want %v", tc.harness, tc.screen, got, tc.want)
		}
	}
}
