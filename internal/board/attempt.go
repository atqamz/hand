package board

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

func attemptState(a state.Attempt, done map[int64]bool) string {
	switch {
	case a.Live():
		return "running"
	case facts{done: done}.failing(a):
		return "failing"
	case done[a.ID]:
		return "passing"
	}
	return "idle"
}

type workerView struct {
	Turns       []transcript.Entry
	More        bool
	Note, Model string
	Answered    string
	Shown       bool
}

type workerDoing struct {
	Text, At string
}

const (
	doingMax  = 300
	doingWait = 1500 * time.Millisecond
)

func clipDoing(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8Runes(text) <= doingMax {
		return text
	}
	var b strings.Builder
	n := 0
	for _, r := range text {
		if n == doingMax {
			b.WriteString("…")
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

func utf8Runes(s string) int {
	n := 0
	for range s {
		n++
	}
	return n
}

func argvValue(argv []string, flag string) string {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == flag {
			return argv[i+1]
		}
	}
	return ""
}

func (b *Board) attemptSession(ctx context.Context, a state.Attempt) string {
	if id := argvValue(a.Argv, "--session-id"); id != "" {
		return id
	}
	if id := argvValue(a.Argv, "--session"); id != "" {
		return id
	}
	if err := ctx.Err(); err != nil {
		return ""
	}
	switch a.Harness {
	case "claude", "copilot", "opencode":
		return ""
	}
	created, err := time.Parse(time.RFC3339Nano, a.CreatedAt)
	if err != nil || len(a.Argv) == 0 || b.o.Harness.Getenv == nil {
		return ""
	}
	getenv := b.o.Harness.Getenv
	dir := a.Worktree
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	marker := a.Argv[len(a.Argv)-1]
	since := created.Truncate(time.Second)
	switch a.Harness {
	case "codex":
		home := cmp.Or(harness.AccountFolder(getenv, a.Harness, a.Account), b.o.Transcript.Paths.Codex, harness.CodexHome(getenv))
		id, _ := harness.CodexSessionContext(ctx, home, dir, since, marker)
		return id
	case "omp":
		folder := harness.OmpAgent(getenv, a.Worktree)
		id, _ := harness.OmpSessionContext(ctx, folder, dir, since, marker)
		return id
	case "commandcode":
		folder := b.o.Transcript.Paths.CommandCode
		if folder == "" {
			folder = harness.CommandCodeHome(getenv)
		}
		id, _ := harness.CommandCodeSessionContext(ctx, folder, dir, since, marker)
		return id
	case "agy":
		folder := b.o.Transcript.Paths.Agy
		if folder == "" {
			folder = harness.AgyConversations(getenv)
		}
		id, _ := harness.AgySessionContext(ctx, folder, dir, since, marker)
		return id
	}
	return ""
}

func (b *Board) workerDoing(ctx context.Context, a state.Attempt) *workerDoing {
	if b.o.Transcript == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, doingWait)
	defer cancel()
	id := b.attemptSession(ctx, a)
	if id == "" {
		return nil
	}
	dir := b.o.Home
	if a.Harness == "omp" && b.o.Harness.Getenv != nil {
		dir = harness.OmpAgent(b.o.Harness.Getenv, a.Worktree)
	}
	e, err := b.o.Transcript.Latest(ctx, a.Harness, id, dir, !a.Live())
	if err != nil {
		return nil
	}
	text := clipDoing(e.Text)
	if text == "" {
		return nil
	}
	return &workerDoing{Text: text, At: e.At}
}

func (b *Board) workerTurns(ctx context.Context, a state.Attempt) workerView {
	if a.Harness != "copilot" || b.o.Transcript == nil {
		return workerView{}
	}
	v := workerView{Shown: true}
	i := slices.Index(a.Argv, "--session-id")
	if i < 0 || i+1 >= len(a.Argv) {
		v.Note = "The launch line has no session id, so there is no transcript to read."
		return v
	}
	id := a.Argv[i+1]
	entries, err := b.o.Transcript.Read(ctx, a.Harness, id, b.o.Home)
	if err != nil {
		v.Note = Scrub(err.Error())
		return v
	}
	if n := len(entries) - historyLimit; n > 0 {
		entries, v.More = entries[n:], true
	}
	v.Turns = entries
	st := b.o.Transcript.Status(a.Harness, id)
	v.Answered = st.Model
	if st.Model != "" && st.Selected != "" && !strings.EqualFold(st.Selected, "auto") && st.Selected != st.Model {
		v.Model = "Asked for " + st.Selected + ", answered by " + st.Model + "."
	}
	return v
}
