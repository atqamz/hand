package luvus

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScreenDigestIgnoresTheAutoDenyCountdown(t *testing.T) {
	early := "Bash command\n  rm -f $r/$f\n Claude Code will automatically deny this request in 1:59, to avoid blocking progress\n Do you want to proceed?\n❯ 1. Yes   \n  2. No"
	late := "Bash command\n  rm -f $r/$f\n Claude Code will automatically deny this request in 1:12, to avoid blocking progress\n Do you want to proceed?\n❯ 1. Yes\n  2. No"
	if ScreenDigest(early) != ScreenDigest(late) {
		t.Fatal("the countdown and trailing spaces changed the digest")
	}
	other := "Bash command\n  rm -f $r/$f\n Claude Code will automatically deny this request in 1:12, to avoid blocking progress\n Do you want to make this edit?\n❯ 1. Yes\n  2. No"
	if ScreenDigest(late) == ScreenDigest(other) {
		t.Fatal("a different question kept the digest")
	}
	if len(ScreenDigest(late)) != 32 {
		t.Fatalf("digest %q is not 16 hex bytes", ScreenDigest(late))
	}
}

func TestScreenDigestReadsOnlyTheQuestionBox(t *testing.T) {
	rule := strings.Repeat("─", 40)
	box := rule + "\n Bash command\n   rm -f $r/$f\n Claude Code will automatically deny this request in 1:31\n Do you want to proceed?\n❯ 1. Yes\n  2. No\n Esc to cancel · Tab to amend"
	blink := "  Removing the file\n  ⎿  $ export r=/tmp/x\n" + box
	lit := "● Removing the file\n  ⎿  $ rm -f $r/$f\n" + strings.Replace(box, "1:31", "1:29", 1)
	if ScreenDigest(blink) != ScreenDigest(lit) {
		t.Fatal("the running tool's blinking lines above the question changed the digest")
	}
	if ScreenDigest(blink) == ScreenDigest(strings.Replace(blink, "Do you want to proceed?", "Do you want to make this edit?", 1)) {
		t.Fatal("a different question kept the digest")
	}
}

func TestAnswerableOnlyWhenTheWholeQuestionShows(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "harness", "testdata", "claude-2.1.356-"+name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	plain, narrow, cut := read("countdown"), read("countdown-narrow"), read("countdown-cut")
	for _, c := range []struct {
		name, screen string
		want         bool
	}{
		{"plain", plain, true},
		{"wrapped countdown in a narrow pane", narrow, true},
		{"older wording", strings.Replace(plain, "block this request", "deny this request", 1), true},
		{"top off screen", cut, false},
		{"no top rule and no marker", strings.Replace(cut, " ↑ 39 more lines\n", "", 1), false},
		{"lines hidden under a visible top", strings.Replace(plain, " tab to amend", " ↑ 2 more\nlines\n tab to amend", 1), false},
		{"command withheld", read("countdown-withheld"), false},
		{"command withheld, wrapped", strings.Replace(plain, "\n rmdir /\n", "\n (value cannot be\n shown in full)\n", 1), false},
		{"cannot be reviewed", strings.Replace(plain, "\n rmdir /\n", "\n cannot be\n reviewed\n", 1), false},
		{"scrolled away from its end", read("countdown-scrolled"), false},
	} {
		if !Counting(c.screen) {
			t.Errorf("%s: the countdown is not seen", c.name)
		}
		if got := Answerable(c.screen); got != c.want {
			t.Errorf("%s: answerable = %v, want %v", c.name, got, c.want)
		}
	}
	if ScreenDigest(narrow) != ScreenDigest(strings.Replace(narrow, "in 1:28", "in 0:59", 1)) {
		t.Error("the wrapped countdown changed the digest")
	}
	if ScreenDigest(plain) == ScreenDigest(strings.Replace(plain, "block this request", "deny this request", 1)) {
		t.Error("the digest dropped more than the time")
	}
}
