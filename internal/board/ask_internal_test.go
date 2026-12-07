package board

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func askShape(c *askCard) (string, []string) {
	if c == nil {
		return "", nil
	}
	var out []string
	for _, o := range c.Options {
		out = append(out, o.Field+"="+o.Value+" "+o.Label)
	}
	return c.Question, out
}

func TestAskCards(t *testing.T) {
	askq, err := os.ReadFile(filepath.Join("..", "harness", "testdata", "claude-2.1.316-askq.txt"))
	if err != nil {
		t.Fatal(err)
	}
	const (
		omp      = "Which approach should I take?\n❯ ◉ Fast\n  ◯ Correct\nselect · n note · ↑/↓ move · esc cancel"
		numbered = "Which file should I change?\n1. main.go\n2. util.go\n3. test.go"
	)
	for _, c := range []struct {
		name, screen, status string
		question             string
		options              []string
	}{
		{"omp blocked", omp, "blocked", "Which approach should I take?", []string{"keys=enter Fast", "keys=down enter Correct"}},
		{"omp idle", omp, "idle", "Which approach should I take?", []string{"keys=enter Fast", "keys=down enter Correct"}},
		{"numbered", numbered, "blocked", "Which file should I change?", []string{"key=1 1 main.go", "key=2 2 util.go", "key=3 3 test.go"}},
		{"circle cursor on the second row blocked", "Which approach?\n  ◉ Fast\n❯ ◯ Correct\nselect · n note · ↑/↓ move · esc cancel", "blocked", "Which approach?", []string{"keys=up enter Fast", "keys=enter Correct"}},
		{"circle cursor on the second row idle", "Which approach?\n  ◉ Fast\n❯ ◯ Correct\nselect · n note · ↑/↓ move · esc cancel", "idle", "Which approach?", []string{"keys=up enter Fast", "keys=enter Correct"}},
		{"claude bullet", "● All done.", "idle", "", nil},
		{"claude bullet list", "● Fixed login\n● Checked the tests", "idle", "", nil},
		{"numbered transcript", "Here is the plan.\n1. reproduce\n2. fix\n3. test", "idle", "", nil},
		{"questioned transcript", "Which steps remain?\n1. reproduce\n2. fix\n3. test", "idle", "", nil},
		{"transcript bullet alone", "Trust this folder?\n● Fixed login", "blocked", "", nil},
		{"bullet without a cursor blocked", "Trust this folder?\n● Fixed login\nEnter to select · Esc to cancel", "blocked", "", nil},
		{"bullet without a cursor idle", "Trust this folder?\n● Fixed login\nEnter to select · Esc to cancel", "idle", "", nil},
		{"bullet with a cursor blocked", "Trust this folder?\n❯ ● Fixed login\nEnter to select · Esc to cancel", "blocked", "Trust this folder?", []string{"keys=enter Fixed login"}},
		{"bullet with a cursor idle", "Trust this folder?\n❯ ● Fixed login\nEnter to select · Esc to cancel", "idle", "Trust this folder?", []string{"keys=enter Fixed login"}},
		{"circle without a cursor blocked", "Which approach?\n◯ Fast\n◯ Correct\nselect · n note · ↑/↓ move · esc cancel", "blocked", "", nil},
		{"circle without a cursor idle", "Which approach?\n◯ Fast\n◯ Correct\nselect · n note · ↑/↓ move · esc cancel", "idle", "", nil},
		{"circle with a cursor blocked", "Which approach?\n❯ ◯ Fast\n  ◯ Correct\nselect · n note · ↑/↓ move · esc cancel", "blocked", "Which approach?", []string{"keys=enter Fast", "keys=down enter Correct"}},
		{"circle with a cursor idle", "Which approach?\n❯ ◯ Fast\n  ◯ Correct\nselect · n note · ↑/↓ move · esc cancel", "idle", "Which approach?", []string{"keys=enter Fast", "keys=down enter Correct"}},
		{"option that reads like a footer", "Which files should I upload?\n1. Select files\n2. Cancel\nEnter to select · Esc to cancel", "idle", "Which files should I upload?", []string{"key=1 Select files", "key=2 Cancel"}},
		{"question that reads like a footer", "Which files should I select?\n1. a.go\n2. b.go\nEnter to select · Esc to cancel", "idle", "Which files should I select?", []string{"key=1 a.go", "key=2 b.go"}},
		{"hint words in a label", "Which approach?\n❯ ◉ Fast ↑/↓\n  ◯ Correct\nselect · n note · ↑/↓ move · esc cancel", "blocked", "Which approach?", []string{"keys=enter Fast ↑/↓", "keys=down enter Correct"}},
		{"four options", "Which file?\n1. main.go\n2. util.go\n3. test.go\n4. other.go\nEnter to select · Esc to cancel", "idle", "", nil},
		{"four option block", "Delete the build folder?\n1. Yes\n2. No\n3. Type something.\n4. Chat about this\nEnter to select · ↑/↓ to navigate · Esc to cancel", "blocked", "", nil},
		{"four option fixture", string(askq), "blocked", "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			q, opts := askShape(ask(c.screen, c.status))
			if q != c.question || !slices.Equal(opts, c.options) {
				t.Fatalf("ask = %q %q, want %q %q", q, opts, c.question, c.options)
			}
		})
	}
}
