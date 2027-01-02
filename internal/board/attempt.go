package board

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/redact"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
	"github.com/atqamz/hand/internal/vault"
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
	hide, err := b.hiding(ctx, a)
	if err != nil {
		return nil
	}
	text := clipDoing(hide(e.Text))
	if text == "" {
		return nil
	}
	return &workerDoing{Text: text, At: e.At}
}

const (
	turnHidden = 8 << 10
	turnText   = 4000
	turnSpare  = 1 << 10
	turnTool   = 200
	hiddenNote = "A stored secret of this fleet cannot be read, so Hand cannot hide it in this conversation and does not show it. Remove that secret or give it a new value."
)

func (b *Board) hiding(ctx context.Context, a state.Attempt) (func(string) string, error) {
	v, err := vault.On(ctx, b.st, b.o.Root)
	if err != nil {
		return nil, err
	}
	values, err := v.EveryValue(ctx)
	if err != nil {
		return nil, err
	}
	folders := []folder{{a.Worktree, "."}}
	if b.o.Harness.Getenv != nil {
		for _, name := range []string{"HOME", "USERPROFILE"} {
			home := b.o.Harness.Getenv(name)
			folders = append(folders, folder{home, "~"})
			if real, err := filepath.EvalSymlinks(home); err == nil {
				folders = append(folders, folder{real, "~"})
			}
		}
	}
	hide := func(text string) string {
		text = vault.Hide(text, values)
		long := len(text) > turnHidden
		if long {
			text = strings.ToValidUTF8(text[:turnHidden], "")
		}
		text = redact.Lines(text)
		if long && len(text) <= turnText+turnSpare {
			return "This message is too long to show."
		}
		for _, f := range folders {
			text = f.shorten(text)
		}
		return text
	}
	return b.hidden.of(a.ID, sha256.Sum256(fmt.Appendf(nil, "%q %q", values, folders)), hide), nil
}

type hiddenTexts struct {
	mu sync.Mutex
	by map[int64]hiddenOf
}

type hiddenOf struct {
	under [sha256.Size]byte
	texts map[string]string
}

const (
	hiddenAttempts = 16
	hiddenKept     = 4 * historyLimit
)

func (h *hiddenTexts) of(attempt int64, under [sha256.Size]byte, hide func(string) string) func(string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.by == nil || len(h.by) > hiddenAttempts {
		h.by = map[int64]hiddenOf{}
	}
	held := h.by[attempt]
	if held.under != under || len(held.texts) > hiddenKept {
		held = hiddenOf{under, map[string]string{}}
		h.by[attempt] = held
	}
	return func(text string) string {
		h.mu.Lock()
		out, ok := held.texts[text]
		h.mu.Unlock()
		if !ok {
			out = hide(text)
			h.mu.Lock()
			held.texts[text] = out
			h.mu.Unlock()
		}
		return out
	}
}

type folder struct{ path, short string }

func (f folder) shorten(text string) string {
	path := strings.TrimRight(f.path, `/\`)
	if len(path) < 2 {
		return text
	}
	for _, path := range slices.Compact([]string{path, filepath.ToSlash(path)}) {
		var out strings.Builder
		for {
			i := strings.Index(text, path)
			if i < 0 {
				break
			}
			end := i + len(path)
			out.WriteString(text[:i])
			if inName(text[:i], -1) || inName(text[end:], 0) {
				out.WriteString(path)
			} else {
				out.WriteString(f.short)
			}
			text = text[end:]
		}
		text = out.String() + text
	}
	return text
}

func inName(text string, at int) bool {
	if text == "" {
		return false
	}
	if at < 0 {
		at = len(text) - 1
	}
	c := text[at]
	return c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= 0x80
}

func cutTurn(text, role string) string {
	limit := turnText
	if role == "tool" {
		limit, text = turnTool, strings.Join(strings.Fields(text), " ")
	}
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "") + "…"
}

func (b *Board) workerTurns(ctx context.Context, a state.Attempt) workerView {
	switch {
	case a.RunnerID != 0:
		return workerView{Note: "This worker runs on a paired machine. Its conversation is not shown yet."}
	case a.Harness != "copilot" && a.Harness != "claude":
		return workerView{Note: "The conversation of a worker on " + a.Harness + " is not shown yet."}
	case b.o.Transcript == nil:
		return workerView{}
	}
	v := workerView{Shown: true}
	i := slices.Index(a.Argv, "--session-id")
	if i < 0 || i+1 >= len(a.Argv) {
		v.Note = "The launch line has no session id, so there is no transcript to read."
		return v
	}
	id := a.Argv[i+1]
	var entries []transcript.Entry
	var err error
	if a.Harness == "claude" {
		var said transcript.Conversation
		said, err = b.claudeWorker(ctx, a, id)
		entries, v.More = said.Entries, said.More
	} else {
		entries, err = b.o.Transcript.Read(ctx, a.Harness, id, b.o.Home)
	}
	if err != nil {
		v.Note = unread(err)
		return v
	}
	if n := len(entries) - historyLimit; n > 0 {
		entries, v.More = entries[n:], true
	}
	hide, err := b.hiding(ctx, a)
	if err != nil {
		v.Note, v.More = hiddenNote, false
		return v
	}
	for _, e := range entries {
		e.Text = cutTurn(hide(e.Text), e.Role)
		v.Turns = append(v.Turns, e)
	}
	if a.Harness == "claude" {
		return v
	}
	st := b.o.Transcript.Status(a.Harness, id)
	v.Answered = st.Model
	if st.Model != "" && st.Selected != "" && !strings.EqualFold(st.Selected, "auto") && st.Selected != st.Model {
		v.Model = "Asked for " + st.Selected + ", answered by " + st.Model + "."
	}
	return v
}

func (b *Board) claudeWorker(ctx context.Context, a state.Attempt, id string) (transcript.Conversation, error) {
	ctx, cancel := context.WithTimeout(ctx, doingWait)
	defer cancel()
	if b.o.Harness.Getenv != nil {
		b.o.Transcript.Prefer(id, harness.AccountFolder(b.o.Harness.Getenv, a.Harness, a.Account))
	}
	return b.o.Transcript.Worker(ctx, id)
}

func unread(err error) string {
	switch {
	case errors.Is(err, transcript.ErrNoSession):
		return "There is no session file: the worker has not written one yet, or the harness has deleted it."
	case errors.Is(err, context.DeadlineExceeded):
		return "Reading the session file took too long. Hand tries again when this page is read again."
	case errors.Is(err, transcript.ErrUnreadable), errors.Is(err, transcript.ErrTooLarge), errors.Is(err, transcript.ErrMoving):
		return "Hand cannot show the conversation: " + err.Error() + "."
	}
	return "Hand cannot read the session file: " + Scrub(err.Error())
}
