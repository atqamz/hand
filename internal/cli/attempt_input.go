package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/atqamz/hand/internal/luvus"
	runnerpkg "github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func init() {
	attemptCommands["send"] = cmdAttemptSend
	attemptCommands["read"] = cmdAttemptRead
	attemptCommands["keys"] = cmdAttemptKeys
}

func runningAttempt(ctx context.Context, st *state.Store, id int64) (state.Attempt, error) {
	a, err := st.Attempt(ctx, id)
	if err != nil {
		return a, err
	}
	if a.RunnerID != 0 {
		return a, fmt.Errorf("%w: attempt %s runs on a runner; only read, send, stop and clean reach it", state.ErrConflict, state.AttemptRef(id))
	}
	if a.Status != state.AttemptRunning {
		return a, fmt.Errorf("%w: attempt %s is %s", state.ErrConflict, state.AttemptRef(id), a.Status)
	}
	return a, nil
}

func writableAttempt(ctx context.Context, st *state.Store, id int64) (state.Attempt, error) {
	a, err := runningAttempt(ctx, st, id)
	if err == nil && a.Reader {
		return a, fmt.Errorf("%w: attempt %s is a reader and takes no input", state.ErrConflict, state.AttemptRef(id))
	}
	return a, err
}

func spareInput(ctx context.Context, st *state.Store, verb string, a state.Attempt) error {
	why, own, err := st.LeftSpare(ctx, a)
	if err != nil || why == "" {
		return err
	}
	return fmt.Errorf("%w: %s: %s, so nothing was sent. Stop it with `hand attempt stop %s` and start its work fresh on %s (%s). Pass --anyway only to have it commit its work first, or when the operator said so", state.ErrConflict, verb, why, state.AttemptRef(a.ID), a.Harness, own)
}

func cmdAttemptSend(r *runner, args []string) error {
	fs := flags("attempt send")
	text := fs.String("text", "", "message for the worker")
	file := fs.String("file", "", "file holding the message, or - for stdin")
	anyway := fs.Bool("anyway", false, "send even while the worker's account is at your own share of the week, or is a spare account that is off")
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	if (*text == "") == (*file == "") {
		return usageError{"attempt send: give exactly one of --text or --file"}
	}
	if *file != "" {
		var err error
		if *text, err = r.readText(*file, 2*state.MaxMessageBytes+1); err != nil {
			return err
		}
	}
	*text = strings.ReplaceAll(*text, "\r\n", "\n")
	if err := state.CheckMessage(*text); err != nil {
		return err
	}
	id, err := parseID("a", pos[0])
	if err != nil {
		return err
	}
	if done, err := r.onRunner("attempt.send", runnerpkg.AttemptOrder{Attempt: id, Text: *text}); done {
		return err
	}
	return r.withAttempts(func(ctx context.Context, st *state.Store, c luvus.Client) error {
		a, err := writableAttempt(ctx, st, id)
		if err != nil {
			return err
		}
		ref := state.AttemptRef(id)
		if !*anyway {
			c.BeforeSend = func() error { return spareInput(ctx, st, "attempt send", a) }
			if err := c.BeforeSend(); err != nil {
				return err
			}
		}
		if !*anyway && !r.fromHost {
			if share, held, _ := r.shareHold(a.Harness, a.Account); held {
				if err := st.NoteHeldSend(ctx, id); err != nil {
					return err
				}
				return fmt.Errorf("%w: attempt send: %s; nothing was sent, and a wake names %s when the share opens. Pass --anyway to go on now", state.ErrConflict, share.Refusal(), ref)
			}
		}
		if err := c.Prompt(ctx, a.PaneID, a.TerminalID, *text); err != nil {
			if luvus.Code(err) == "content_revision_conflict" {
				return fmt.Errorf("%w: attempt %s terminal changed; nothing was sent", state.ErrConflict, ref)
			}
			if luvus.Code(err) != "agent_not_ready" {
				return runtimeErr(err)
			}
			desc := "unknown"
			if ag, err := c.Explain(ctx, a.PaneID); err == nil {
				desc = ag.Status
				if ag.Hint != "" && !r.fromHost {
					desc += ": " + ag.Hint
				}
			}
			return fmt.Errorf("%w: attempt %s is not at a prompt (%s); nothing was sent; read it with `hand attempt read %s`", state.ErrConflict, ref, desc, ref)
		}
		n := strconv.Itoa(len(*text))
		if err := st.NoteAttempt(ctx, id, "sent", n+" bytes"); err != nil {
			r.warn(unrecorded("the message was sent to "+ref, "do not send it again", err))
		}
		var d toon.Doc
		d.Field("attempt", ref)
		d.Field("sent_bytes", n)
		r.fieldWarn(&d)
		return r.print(&d)
	})
}

func cmdAttemptRead(r *runner, args []string) error {
	fs := flags("attempt read")
	lines := fs.Int("lines", 40, "screen lines, at most 500")
	pos, err := parse(fs, args, 1)
	if err != nil {
		return err
	}
	if *lines < 1 {
		return usageError{"attempt read: --lines must be at least 1"}
	}
	capped := *lines > maxReadLines
	*lines = min(*lines, maxReadLines)
	id, err := parseID("a", pos[0])
	if err != nil {
		return err
	}
	if done, err := r.onRunner("attempt.read", runnerpkg.AttemptOrder{Attempt: id, Lines: *lines}); done {
		return err
	}
	return r.withView(func(ctx context.Context, st *state.Store, c luvus.Client, unknown string) error {
		if unknown != "" {
			a, err := st.Attempt(ctx, id)
			if err != nil {
				return err
			}
			var d toon.Doc
			d.Field("attempt", state.AttemptRef(id))
			d.Field("status", a.Status)
			if liveHere(a) {
				d.Field("live", unknown)
			}
			if screen, err := st.AttemptScreen(ctx, id); err == nil && screen != "" {
				d.Text("last_screen", screen)
			}
			return r.print(&d)
		}
		a, err := runningAttempt(ctx, st, id)
		if err != nil {
			return err
		}
		s, err := c.Read(ctx, a.PaneID, *lines)
		if err != nil {
			return runtimeErr(err)
		}
		if s.TerminalID != a.TerminalID {
			return fmt.Errorf("%w: pane %s now shows another terminal", state.ErrConflict, a.PaneID)
		}
		ref, rev := state.AttemptRef(id), strconv.FormatInt(s.ContentRevision, 10)
		var d toon.Doc
		d.Field("attempt", ref)
		d.Field("revision", rev)
		keys := !r.fromHost && !a.Reader
		guard := ""
		if keys && luvus.Answerable(s.Text) {
			digest := luvus.ScreenDigest(s.Text)
			d.Field("screen_digest", digest)
			guard = " --screen " + digest
		}
		if capped {
			d.Field("lines", fmt.Sprintf("capped at %d", maxReadLines))
		}
		d.Text("screen", s.Text)
		switch {
		case keys && guard == "" && luvus.Counting(s.Text):
			d.Help("The whole question is not on the screen, so no key from here answers it: `hand attach " + ref + "`")
		case keys:
			d.Help("Answer exactly what the screen asks: `hand attempt keys --revision " + rev + guard + " " + ref + " KEY...`")
		}
		return r.print(&d)
	})
}

func cmdAttemptKeys(r *runner, args []string) error {
	fs := flags("attempt keys")
	revision := fs.Int64("revision", -1, "content revision printed by `hand attempt read`")
	screen := fs.String("screen", "", "digest of the screen the keys answer; lets a press survive a countdown tick")
	after := fs.Int64("after", -1, "seq of the last key press the screen showed; refuses when someone pressed since")
	anyway := fs.Bool("anyway", false, "press even while the worker's account is a spare account that is off")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 2 || *revision < 0 {
		return usageError{"usage: hand attempt keys --revision N ATTEMPT KEY..."}
	}
	id, err := parseID("a", pos[0])
	if err != nil {
		return err
	}
	keys := pos[1:]
	return r.withAttempts(func(ctx context.Context, st *state.Store, c luvus.Client) error {
		unlock, err := r.waitAttempt(st, id)
		if err != nil {
			return err
		}
		defer unlock()
		a, err := writableAttempt(ctx, st, id)
		if err != nil {
			return err
		}
		if !*anyway {
			c.BeforeSend = func() error { return spareInput(ctx, st, "attempt keys", a) }
			if err := c.BeforeSend(); err != nil {
				return err
			}
		}
		if err := pressedSince(ctx, st, state.AttemptRef(id), *after); err != nil {
			return err
		}
		if err := pressKeys(ctx, c, a.PaneID, a.TerminalID, state.AttemptRef(id), keys, *revision, *screen); err != nil {
			if luvus.Code(err) == "content_revision_conflict" {
				return fmt.Errorf("%w: the screen changed since revision %d; nothing was sent; read it again", state.ErrConflict, *revision)
			}
			return runtimeErr(err)
		}
		joined := strings.Join(keys, " ")
		if err := st.NoteAttempt(ctx, id, "keys", joined); err != nil {
			r.warn(unrecorded("the keys were pressed in "+state.AttemptRef(id), "do not press them again", err))
		}
		var d toon.Doc
		d.Field("attempt", state.AttemptRef(id))
		d.Field("keys", joined)
		r.fieldWarn(&d)
		return r.print(&d)
	})
}
