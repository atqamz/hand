package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestLimitMatchesTheLinesEachHarnessShows(t *testing.T) {
	for _, tc := range []struct{ name, screen, want string }{
		{"claude", "● Fixing the redirect\n  ⎿  You've hit your session limit · resets 6:10am (Asia/Jakarta)\n\n───────────\n> \n───────────", "You've hit your session limit · resets 6:10am (Asia/Jakarta)"},
		{"claude", "  ⎿  You've hit your weekly limit · resets Sep 27, 5pm (Asia/Jakarta)\n> ", "You've hit your weekly limit · resets Sep 27, 5pm (Asia/Jakarta)"},
		{"codex", "■ You've hit your usage limit. Upgrade to Pro (...) or try again at 6:58 PM.\n\n› ", "You've hit your usage limit. Upgrade to Pro (...) or try again at 6:58 PM."},
		{"codex", "■ You’ve hit your usage limit. Upgrade to Pro (...) or try again at 6:58 PM.\n\n› ", "You’ve hit your usage limit. Upgrade to Pro (...) or try again at 6:58 PM."},
		{"codex", "■ You've hit your usage limit. Upgrade to Pro (...) or try again at Sep 22nd, 2026 7:16 PM.", "You've hit your usage limit. Upgrade to Pro (...) or try again at Sep 22nd, 2026 7:16 PM."},
	} {
		got, ok := Limit(tc.name, tc.screen)
		got, _, _ = strings.Cut(got, resetMark)
		if !ok || got != tc.want {
			t.Errorf("Limit(%s, %q) = %q, %v; want %q", tc.name, tc.screen, got, ok, tc.want)
		}
	}
}

func TestLimitStandsUntilAnAnswerFollowsIt(t *testing.T) {
	const claude, codex = "  ⎿  You've hit your session limit\n", "■ You've hit your usage limit.\n"
	for _, tc := range []struct {
		name, screen  string
		stands, known bool
	}{
		{"claude", claude + "\n> ", true, true},
		{"claude", claude + "● Carried on\n> ", false, true},
		{"claude", claude + "⏺ Carried on\n> ", false, true},
		{"claude", claude + "● Carried on\n" + claude + "> ", true, true},
		{"codex", codex + "• Queued follow-up inputs\n› ", true, true},
		{"codex", codex + "• Carried on\n› ", false, true},
		{"codex", codex + "• Quick summary\n› ", false, true},
		{"copilot", "Session limit reached.\n", false, false},
	} {
		if stands, known := LimitStands(tc.name, tc.screen); known != tc.known || known && stands != tc.stands {
			t.Errorf("LimitStands(%s, %q) = %v, %v; want %v, %v", tc.name, tc.screen, stands, known, tc.stands, tc.known)
		}
	}
}

func TestLimitTakesTheNewestLine(t *testing.T) {
	screen := "  ⎿  You've hit your session limit · resets 6:10am (Asia/Jakarta)\n● Continuing\n  ⎿  You've hit your weekly limit · resets Sep 27, 5pm (Asia/Jakarta)\n> "
	got, ok := Limit("claude", screen)
	if got, _, _ = strings.Cut(got, resetMark); !ok || got != "You've hit your weekly limit · resets Sep 27, 5pm (Asia/Jakarta)" {
		t.Fatalf("Limit = %q, %v", got, ok)
	}
}

func TestLimitJoinsAgyWrappedQuotaLineAndAddsTheResetTime(t *testing.T) {
	before := time.Now()
	for _, screen := range []string{
		"⚠ Individual quota reached. Please upgrade your subscription to increase your\n  limits. Resets in 118h19m26s.\n\n> ",
		"⚠ Individual quota reached. Please upgrade your subscription to\n  increase your limits. Resets\n  in 118h19m26s.\n\n> ",
	} {
		got, ok := Limit("agy", screen)
		m := regexp.MustCompile(`^Individual quota reached\. Please upgrade your subscription to increase your limits\. Resets in 118h19m26s\. \(~(\S+)\)$`).FindStringSubmatch(got)
		if !ok || m == nil {
			t.Fatalf("Limit(agy, %q) = %q, %v", screen, got, ok)
		}
		at, err := time.Parse(time.RFC3339, m[1])
		if err != nil || !strings.HasSuffix(m[1], "Z") {
			t.Fatalf("reset time %q: %v", m[1], err)
		}
		if want := before.Add(118*time.Hour + 19*time.Minute + 26*time.Second); at.Before(want.Add(-time.Second)) || at.After(want.Add(time.Minute)) {
			t.Fatalf("reset time %s, want about %s", at, want.UTC())
		}
	}
}

func copilotScreen(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLimitMatchesACopilotSessionLimitOnItsCapturedAndWrappedScreens(t *testing.T) {
	const want = "Session limit reached. Increase or unset the session limit to continue."
	for name, screen := range map[string]string{
		"captured":  copilotScreen(t, "copilot-limit-idle.txt"),
		"dialog":    copilotScreen(t, "copilot-limit-dialog.txt"),
		"width 56":  "● Done\n● Session limit reached. Increase or unset the\n   session limit to continue.\n❯\n",
		"width 44":  "● Session limit reached. Increase or\n   unset the session limit to\n   continue.\n❯\n",
		"no bullet": "Session limit reached. Increase or unset the session limit to continue.\n❯\n",
	} {
		if got, ok := Limit("copilot", screen); !ok || got != want {
			t.Errorf("%s: Limit(copilot) = %q, %v; want %q", name, got, ok, want)
		}
	}
}

func TestLimitIgnoresCopilotWarningsTheBareDialogAndQuotedLines(t *testing.T) {
	dialog := copilotScreen(t, "copilot-limit-dialog.txt")
	for name, screen := range map[string]string{
		"50%":         "● Session limits: 16.31/30 AI credits used.\n❯\n",
		"final call":  "● Session limits: 27.23/30 AI credits used. If this session continues, the next model call is final; tools will be disabled.\n❯\n",
		"bare dialog": dialog[strings.Index(dialog, "╭"):],
		"quoted":      "● The banner reads \"Session limit reached. Increase or unset the session limit to continue.\"\n❯\n",
		"mid line":    "● Hit it: Session limit reached. Increase or unset the session limit to continue.\n❯\n",
		"prompt echo": "❯ Session limit reached. Increase or unset the session limit to continue.\n❯\n",
		"quote":       "\"Session limit reached. Increase or unset the session limit to continue.\"\n❯\n",
		"boxed":       "│ Session limit reached. Increase or unset the session limit to continue. │\n❯\n",
		"claude":      "  ⎿  You've hit your session limit · resets 6:10am (Asia/Jakarta)\n❯\n",
	} {
		if got, ok := Limit("copilot", screen); ok {
			t.Errorf("%s: Limit(copilot) = %q, want no match", name, got)
		}
	}
	line := "● Session limit reached. Increase or unset the session limit to continue.\n❯\n"
	for _, name := range []string{"claude", "codex", "agy", "opencode"} {
		if got, ok := Limit(name, line); ok {
			t.Errorf("Limit(%s) = %q, want no match", name, got)
		}
	}
}

func TestLimitIgnoresWarningsOtherHarnessesAndOpencode(t *testing.T) {
	claude := "  ⎿  You've hit your session limit · resets 6:10am (Asia/Jakarta)"
	for _, tc := range []struct{ name, screen string }{
		{"codex", "⚠ Heads up, you have less than 25% of your 5h limit left. Run /status for a breakdown."},
		{"claude", "⚠ Heads up, you have less than 25% of your 5h limit left. Run /status for a breakdown."},
		{"claude", "● I raised the rate limit in config.go.\n> "},
		{"claude", `● The test expects "You've hit your session limit" on the screen.`},
		{"agy", `● The banner reads "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 1h2m3s."`},
		{"agy", "⚠ Individual quota reached. Please upgrade your subscription to increase your limits.\n> retry\n● Retried the build.\n● It printed: Resets in 5m."},
		{"agy", claude},
		{"codex", claude},
		{"opencode", claude},
		{"opencode", "■ You've hit your usage limit. Upgrade to Pro (...) or try again at 6:58 PM."},
		{"opencode", "⚠ Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 118h19m26s."},
	} {
		if got, ok := Limit(tc.name, tc.screen); ok {
			t.Errorf("Limit(%s, %q) = %q, want no match", tc.name, tc.screen, got)
		}
	}
}

func TestAPIErrorMatchesOnlyALineStart(t *testing.T) {
	for screen, want := range map[string]string{
		"● API Error: Connection lost mid-response. The response above may be\n  incomplete.\n\n> ": "API Error: Connection lost mid-response. The response above may be",
		"● Retrying after an API Error: 500\n> ":                                                    "",
		"● Done\n> ": "",
		"● API Error: Connection lost\n● Continuing\n  ⎿  Edited a.go\n> ": "",
	} {
		got, ok := APIError("claude", screen)
		if got != want || ok != (want != "") {
			t.Errorf("APIError(%q) = %q, %v; want %q", screen, got, ok, want)
		}
	}
	if _, ok := APIError("codex", "● API Error: boom"); ok {
		t.Error("codex matched")
	}
}

func TestQuestionReadsWhatCodexAsksTheOperator(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "codex-question.txt"))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := Question("codex", string(b))
	if want := "question: I can finish this two ways. Should the migration keep the old column or drop it?"; !ok || got != want {
		t.Fatalf("Question = %q, %v; want %q", got, ok, want)
	}
	if got, ok := Question("codex", "• Queued follow-up inputs\n  ? 2 questions · 9s\n"); !ok || got != QuestionPrefix {
		t.Fatalf("Question without a text above = %q, %v", got, ok)
	}
	if _, ok := Question("claude", string(b)); ok {
		t.Fatal("claude has no question screen")
	}
	if _, ok := Question("codex", "• Working (3s • esc to interrupt)\n› "); ok {
		t.Fatal("a working screen is no question")
	}
}

const ompRefused = "402 Insufficient Balance (request_id: 00000000-0000-4000-8000-000000000002) (type=insufficient_balance_error param=invalid_request_error)"

func TestRefusalReadsAnOmpPaneThatEndedOnAnInsufficientBalance(t *testing.T) {
	screen := copilotScreen(t, "omp-402-refused.txt")
	got, ok := Refusal("omp", screen)
	if !ok || got != ompRefused {
		t.Fatalf("Refusal = %q, %v; want %q", got, ok, ompRefused)
	}
	if got, ok := APIError("omp", screen); !ok || !strings.HasPrefix(got, "402 Insufficient Balance (request_id: ") {
		t.Fatalf("APIError = %q, %v", got, ok)
	}
	wrapped := strings.Replace(screen, " (request_id", "\n  (request_id", 2)
	if got, ok := Refusal("omp", strings.ReplaceAll(wrapped, "\n", "\r\n")); !ok || got != ompRefused {
		t.Fatalf("wrapped Refusal = %q, %v", got, ok)
	}
}

func TestRefusalClassifiesTheOmpErrorLines(t *testing.T) {
	banner := func(line string) string {
		return "Error: " + line + "\n✘ Retry failed after 3 attempts: " + line + "\nDismissed when you send your next message.\nπ > ◒ m > ...\n"
	}
	for class, lines := range map[string]map[string]bool{
		"402": {
			"402 Insufficient Balance (request_id: x)": true,
			"402 Payment Required":                     true,
			"Provider error: 402 Insufficient Balance": true,
			"402 Upstream said no":                     true,
			"4020 retry later":                         false,
		},
		"insufficient balance": {
			"400 (type=insufficient_balance_error)": true,
			"400 insufficient funds":                true,
			"400 Insufficient credits":              true,
			"400 insufficient_quota":                true,
			"503 balance lookup failed, try again":  false,
		},
		"billing": {
			"400 Your credit balance is too low to access the Anthropic API":           true,
			"429 You exceeded your current quota, check your plan and billing details": true,
			"400 Payment method declined":                                              true,
			"400 billing_hard_limit_reached":                                           true,
			"400 Bad Request: messages.0.content is empty":                             false,
			"503 Service Unavailable: payment gateway timeout, retry":                  false,
			"500 billing service unavailable":                                          false,
			"400 Invalid schema for function 'process_payment': missing type":          false,
			"404 model not found: billing-v2":                                          false,
			"413 Payload Too Large: attachment billing.pdf is 40MB":                    false,
			"400 Bad Request. 500 billing issue":                                       false,
			"Connection error: payment.example.com unreachable":                        false,
			"Provider error: 502 billing backend down":                                 false,
		},
		"401": {
			"401 Unauthorized":                                            true,
			"Provider error: 401 Unauthorized":                            true,
			"400 invalid x-api-key":                                       true,
			"400 Invalid API key":                                         true,
			"400 the API key is expired":                                  true,
			"503 upstream said 402 on the way, request_id 4020-403-40300": false,
		},
		"403 and 429 that clear": {
			"403 Forbidden":                                          false,
			"403 Forbidden by edge, try again":                       false,
			"429 Too Many Requests":                                  false,
			"429 You exceeded your quota_exceeded plan":              false,
			"429 Quota exceeded for metric per minute, retry in 20s": false,
			"429 quota exhausted for this minute":                    false,
		},
		"retriable": {
			"529 Overloaded (request_id: x)": false,
			"500 Internal Server Error":      false,
			"Connection error.":              false,
		},
	} {
		for line, refused := range lines {
			screen := banner(line)
			if got, ok := Refusal("omp", screen); ok != refused || ok && got != line {
				t.Errorf("%s: Refusal(%q) = %q, %v; want refused %v", class, line, got, ok, refused)
			}
			if got, ok := APIError("omp", screen); !ok || got != line {
				t.Errorf("%s: APIError(%q) = %q, %v", class, line, got, ok)
			}
		}
	}
}

func TestRefusalReadsABannerAboveTheFooterAndBlankRows(t *testing.T) {
	screen := copilotScreen(t, "omp-402-refused.txt") + "─────\n DeepSeek > ompscreen 0.8%\n  ⇧⇥ to change thinking effort\n" + strings.Repeat("\n", 12)
	if got, ok := Refusal("omp", screen); !ok || got != ompRefused {
		t.Fatalf("Refusal = %q, %v", got, ok)
	}
}

func TestRefusalReadsABannerAbovePromptBoxAndFooterRows(t *testing.T) {
	banner := "Error: " + ompRefused + "\nDismissed when you send your next message.\n"
	box := "╭──────╮\n│ > \n╰──────╯\n"
	footer := " DeepSeek > ompscreen 0.8%\n  ⇧⇥ to change thinking effort\n  esc to interrupt\n  ctrl+c to clear\n"
	if got, ok := Refusal("omp", banner+box+footer); !ok || got != ompRefused {
		t.Fatalf("seven rows: Refusal = %q, %v", got, ok)
	}
	if got, ok := Refusal("omp", banner+box+footer+"  one more\n"); ok {
		t.Fatalf("eight rows: Refusal = %q", got)
	}
}

func TestOmpFailureNeedsTheBannerAtTheBottomOfTheScreen(t *testing.T) {
	for name, screen := range map[string]string{
		"finished pane":                    copilotScreen(t, "omp-18.18.0-idle.txt"),
		"quoted":                           "I saw `Error: 402 Insufficient Balance` in the log.\nπ > ◒ m > ...\n",
		"no dismissal":                     "Error: 402 Insufficient Balance\n\nπ > ◒ m > ...\n",
		"banner above later output":        copilotScreen(t, "omp-402-refused.txt") + "● Fixed login\n\nI changed auth.go.\nTests pass.\nNothing else left.\nDone.\nShipped.\nπ > ◒ m > ...\n",
		"banner above a bullet and a line": copilotScreen(t, "omp-402-refused.txt") + "● Fixed login\nTests pass.\nπ > ◒ m > ...\n",
		"banner above a plain line":        copilotScreen(t, "omp-402-refused.txt") + "Tests pass.\nπ > ◒ m > ...\n",
		"indented error":                   "  Error: 402 Insufficient Balance\nDismissed when you send your next message.\nπ > ◒ m > ...\n",
		"indented dismissal":               "Error: 402 Insufficient Balance\n  Dismissed when you send your next message.\nπ > ◒ m > ...\n",
		"indented copy":                    "  Error: 402 Insufficient Balance\n  Dismissed when you send your next message.\nπ > ◒ m > ...\n",
	} {
		if got, ok := Refusal("omp", screen); ok {
			t.Errorf("%s: Refusal = %q", name, got)
		}
		if got, ok := APIError("omp", screen); ok {
			t.Errorf("%s: APIError = %q", name, got)
		}
	}
	for _, name := range []string{"claude", "codex", "opencode", "agy", "copilot"} {
		if got, ok := Refusal(name, copilotScreen(t, "omp-402-refused.txt")); ok {
			t.Errorf("Refusal(%s) = %q", name, got)
		}
	}
}
