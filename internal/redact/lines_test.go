package redact

import (
	"strings"
	"testing"
)

func madeUp(n int) string { return strings.Repeat("aB3dE5gH7j", n/10+1)[:n] }

func TestLinesRemovesASecretThatALineEndCuts(t *testing.T) {
	kinds := map[string]string{
		"github token":  "ghp_" + madeUp(36),
		"github pat":    "github_pat_" + madeUp(30),
		"gitlab token":  "glpat-" + madeUp(20),
		"api key":       "sk-" + madeUp(40),
		"stripe key":    "sk_live_" + madeUp(24),
		"npm token":     "npm_" + madeUp(36),
		"slack token":   "xoxb-" + madeUp(30),
		"aws key":       "AKIA" + strings.Repeat("Q7", 8),
		"google key":    "AIza" + madeUp(35),
		"jwt":           "eyJ" + madeUp(12) + "." + madeUp(20) + "." + madeUp(20),
		"bearer":        "Bearer " + madeUp(30),
		"assignment":    "password=" + madeUp(24),
		"private key":   strings.Repeat("-", 5) + "BEGIN PRIVATE KEY" + strings.Repeat("-", 5) + madeUp(40) + strings.Repeat("-", 5) + "END PRIVATE KEY" + strings.Repeat("-", 5),
		"login address": "https://someone:" + madeUp(16) + "@example.org/x",
	}
	breaks := map[string]string{"plain": "\n", "windows": "\r\n", "indented": "\n    ", "continued": " \\\n  ", "quoted": "\n> "}
	for kind, secret := range kinds {
		for name, br := range breaks {
			for at := 2; at < len(secret)-1; at++ {
				if name == "continued" && kind == "login address" && at < len("https://") {
					continue
				}
				got := Lines("The value is " + secret[:at] + br + secret[at:] + " and more.")
				hidden := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(secret, "https://someone:"), "password="), "@example.org/x")
				for from := 0; from+8 <= len(hidden); from++ {
					if part := hidden[from : from+8]; strings.Contains(got, part) {
						t.Fatalf("%s, %s break at %d: %q is left in %q", kind, name, at, part, got)
					}
				}
				if !strings.HasPrefix(got, "The value is ") || kind != "private key" && !strings.HasSuffix(got, " and more.") {
					t.Fatalf("%s, %s break at %d took the text around it: %q", kind, name, at, got)
				}
			}
		}
	}
}

func TestLinesKeepsAValueOnTheLineAfterItsNameHiddenAndOtherTextWhole(t *testing.T) {
	value := madeUp(24)
	for in, want := range map[string]string{
		"The token:\n" + value:                                  "The token:\n[redacted:split]",
		"Authorization: Bearer\n  " + value + "\nnext":          "[redacted:split]",
		"redis://:" + value + "@cache:6379/0":                   "redis://[redacted:url-credentials]@cache:6379/0",
		"I changed two files:\n\n- search.go\n- search_test.go": "I changed two files:\n\n- search.go\n- search_test.go",
		"```go\ntoken := next()\nfmt.Println(token)\n```":       "```go\ntoken := next()\nfmt.Println(token)\n```",
		"Done.\nThe tests pass.\r\nNo risk is left.":            "Done.\nThe tests pass.\r\nNo risk is left.",
		"password=" + value + "\nThe next line stays.":          "password=[redacted:assignment]\nThe next line stays.",
	} {
		if got := Lines(in); got != want && !(strings.HasPrefix(in, "Authorization") && !strings.Contains(got, value[:12])) {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}
