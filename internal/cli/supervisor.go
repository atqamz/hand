package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
	"github.com/atqamz/hand/internal/transcript"
)

const (
	supervisorLabel  = "hand-supervisor"
	supervisorMarker = "You are supervisor "
	wakeHeader       = "[hand v1 wake]"
)

var supervisorCommands = map[string]handler{
	"start":     cmdSupervisorStart,
	"resume":    cmdSupervisorResume,
	"stop":      cmdSupervisorStop,
	"show":      cmdSupervisorShow,
	"keys":      cmdSupervisorKeys,
	"send":      cmdSupervisorSend,
	"interrupt": cmdSupervisorInterrupt,
	"switch":    cmdSupervisorSwitch,
	"force":     cmdSupervisorForce,
}

func init() {
	commands["supervisor"] = func(r *runner, args []string) error { return sub(r, args, "supervisor", supervisorCommands) }
}

func launchMarker(ref string) string { return supervisorMarker + ref + " of the Hand fleet " }

func (r *runner) supervisorLock(wait bool) (func(), bool, error) { return r.lock("supervisor", wait) }

func (r *runner) preferAccount(rd *transcript.Reader, sup state.Supervisor) {
	rd.Prefer(sup.Session, harness.AccountFolder(r.env.Getenv, sup.Harness, sup.Account))
}

func cmdSupervisorStart(r *runner, args []string) error {
	fs := flags("supervisor start")
	name := fs.String("harness", "", "claude, codex, opencode, agy, omp or commandcode")
	model := fs.String("model", "", "model alias or name")
	effort := fs.String("effort", "", "reasoning effort")
	account := fs.String("account", "", "claude and codex only: the account of accounts.json to start on, or default (without it: the fleet's `hand account default`)")
	anyway := fs.Bool("anyway", false, "start even when the account is not signed in")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "account" })
	if given && *account == "" {
		return usageError{"supervisor start: --account needs a name"}
	}
	spec := harness.Spec{Harness: *name, Model: *model, Effort: *effort}
	if err := harness.CheckSupervisor(spec); err != nil {
		return err
	}
	r.supAgain = "hand supervisor start"
	reached := false
	err := r.withSupervisor(func(ctx context.Context, st *state.Store, c luvus.Client, _ luvus.Capabilities) error {
		unlock, _, err := r.supervisorLock(true)
		if err != nil {
			return err
		}
		defer unlock()
		last, ok, err := st.LatestSupervisor(ctx)
		if err != nil {
			return err
		}
		if ok && last.Live() {
			return liveSupervisorError(last)
		}
		if spec == (harness.Spec{}) {
			if !ok {
				return usageError{"supervisor start: there is no earlier supervisor to copy; give --harness, --model and --effort"}
			}
			spec = lastSpec(last)
		}
		chosen, err := r.chooseAccount(ctx, st, "supervisor start", "", spec.Harness, *account, state.Attempt{}, *anyway)
		if err != nil {
			return err
		}
		var cursor int64
		if ok {
			cursor = last.WakeCursor
		} else if cursor, err = st.LastEventSeq(ctx); err != nil {
			return err
		}
		reached = true
		sup, err := r.startSupervisor(ctx, st, c, spec, chosen, "", cursor)
		if err != nil {
			return err
		}
		return r.reportLaunch(ctx, st, c, sup, true, chosen.source)
	})
	if !reached {
		return startedNo("supervisor", r.supAgain, err)
	}
	return err
}

func (r *runner) startSupervisor(ctx context.Context, st *state.Store, c luvus.Client, spec harness.Spec, account accountChoice, note string, cursor int64) (state.Supervisor, error) {
	bin, err := harnessBin(r, spec)
	if err != nil {
		return state.Supervisor{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return state.Supervisor{}, err
	}
	last, _, err := st.LatestSupervisor(ctx)
	if err != nil {
		return state.Supervisor{}, err
	}
	ref := state.SupervisorRef(last.ID + 1)
	cmd := r.env.command()
	prompt := launchMarker(ref) + r.fleet.Name + ". Follow AGENTS.md and load the `secondhand` skill: run `" + cmd + " orient` now, then work from the operator's messages and from messages that start with " + wakeHeader + ". `" + cmd + "` is `" + exe + "`: when `" + cmd + "` is not on your PATH, run that path, and never run another `hand`. Your fleet home is `" + r.home + "`: when `" + cmd + " orient` says you are not inside a fleet home, `cd` there or pass `--home`."
	if note != "" {
		prompt += " " + note
	}
	session := ""
	switch spec.Harness {
	case "claude":
		session = harness.NewSessionID()
	case "opencode":
		session = harness.NewOpencodeSessionID()
	}
	argv, err := harness.SupervisorArgv(bin, spec, session, prompt, r.home, false)
	if err != nil {
		return state.Supervisor{}, err
	}
	return r.launchSupervisor(ctx, st, c, state.SupervisorSpec{Harness: spec.Harness, Model: spec.Model, Effort: spec.Effort, Account: account.name, Argv: argv, Session: session, WakeCursor: cursor}, account.folder, ref)
}

func (r *runner) switchHarness(ctx context.Context, st *state.Store, c luvus.Client, spec harness.Spec, expect string, anyway bool) error {
	if _, err := harnessBin(r, spec); err != nil {
		return err
	}
	chosen, err := r.chooseAccount(ctx, st, switchVerb, "", spec.Harness, "", state.Attempt{}, anyway)
	if err != nil {
		return err
	}
	unlock, _, err := r.supervisorLock(true)
	if err != nil {
		return err
	}
	defer unlock()
	sup, err := runningSupervisor(ctx, st)
	if err != nil {
		return err
	}
	if err := supervisorOnScreen(sup, expect); err != nil {
		return err
	}
	ref := state.SupervisorRef(sup.ID)
	ag, err := c.Explain(ctx, sup.PaneID)
	if err != nil {
		return runtimeErr(err)
	}
	switch ag.Status {
	case "idle", "done":
	case "working":
		return fmt.Errorf("%w: %s is working; switch harness when its turn ends, or interrupt it first", state.ErrConflict, ref)
	default:
		return fmt.Errorf("%w: %s is %s; answer its screen or wait until it is idle, then switch harness", state.ErrConflict, ref, ag.Status)
	}
	unlockGeneration, ok, err := r.guardGeneration(ctx, st, sup)
	if err != nil {
		return err
	}
	defer unlockGeneration()
	if !ok {
		return r.staleGeneration(sup)
	}
	who := r.requester()
	if rootAlive(sup.PID, sup.StartMarker) {
		var note string
		if note, who, err = stopWorker(ctx, c, terminal(sup.Terminal), who); err != nil {
			return err
		}
		if note != "" {
			_, _ = fmt.Fprintln(r.env.Stderr, ref+": "+note)
		}
	}
	_ = r.findSession(ctx, st, &sup)
	ended, err := st.EndSupervisor(ctx, sup.ID, state.AttemptStopped, who.note("switched to "+spec.Harness))
	if err != nil {
		return err
	}
	r.warnUsageError(state.SupervisorRef(ended.ID), r.storeSupervisorUsage(ctx, st, ended))
	next, err := r.startSupervisor(ctx, st, c, spec, chosen, "You replace "+ref+", which ran on "+sup.Harness+"; `"+r.env.command()+" orient` has the fleet's state.", sup.WakeCursor)
	if errors.Is(err, errLaunchUnknown) {
		return fmt.Errorf("%w; once Hand has failed %s, continue %s with `%s supervisor resume`", err, state.SupervisorRef(next.ID), ref, r.env.command())
	}
	if err != nil {
		return fmt.Errorf("%w; %s stopped, continue it with `%s supervisor resume`", err, ref, r.env.command())
	}
	return r.reportLaunch(ctx, st, c, next, true, chosen.source)
}

func cmdSupervisorResume(r *runner, args []string) error {
	fs := flags("supervisor resume")
	anyway := fs.Bool("anyway", false, "resume even when the account is not signed in")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	return r.withSupervisor(func(ctx context.Context, st *state.Store, c luvus.Client, _ luvus.Capabilities) error {
		sup, err := r.resumeSupervisor(ctx, st, c, false, *anyway)
		if err != nil {
			return err
		}
		return r.reportLaunch(ctx, st, c, sup, false, "")
	})
}

func (r *runner) resumeSupervisor(ctx context.Context, st *state.Store, c luvus.Client, auto, anyway bool) (state.Supervisor, error) {
	unlock, _, err := r.supervisorLock(true)
	if err != nil {
		return state.Supervisor{}, err
	}
	defer unlock()
	last, ok, err := st.LastStartedSupervisor(ctx)
	switch {
	case err != nil:
		return state.Supervisor{}, err
	case auto && (!ok || (last.Status != state.AttemptInterrupted && last.Status != state.AttemptExited)):
		return state.Supervisor{}, nil
	case auto && (last.ResumeHold != "" || rootAlive(last.PID, last.StartMarker)):
		return state.Supervisor{}, nil
	case !ok:
		return state.Supervisor{}, fmt.Errorf("%w: there is no supervisor to resume; start one: `hand supervisor start --harness H --model M --effort E`", state.ErrNotFound)
	case last.Live():
		return state.Supervisor{}, fmt.Errorf("%w: supervisor %s is %s; only an ended one can be resumed", state.ErrConflict, state.SupervisorRef(last.ID), last.Status)
	}
	spec := lastSpec(last)
	if last.Switching() {
		spec.Model, spec.Effort = last.SwitchModel, last.SwitchEffort
	}
	if from, to, moved, err := r.movedSince(ctx, st, last); err != nil {
		return state.Supervisor{}, err
	} else if moved && last.Session == "" {
		return r.freshSupervisor(ctx, st, c, last, spec, from, to, anyway)
	}
	if err := r.findSession(ctx, st, &last); err != nil {
		return state.Supervisor{}, err
	}
	if last.Session == "" {
		if _, err := r.keptAccount(ctx, "supervisor resume", last.Harness, last.Account, "", anyway); err != nil {
			return state.Supervisor{}, err
		}
		if auto {
			return state.Supervisor{}, fmt.Errorf("%s has no known session; start a new one", state.SupervisorRef(last.ID))
		}
		return state.Supervisor{}, fmt.Errorf("%w: supervisor %s has no known session to resume; start a new one: `hand supervisor start`", state.ErrConflict, state.SupervisorRef(last.ID))
	}
	if from, to, moved, err := r.movedSince(ctx, st, last); err != nil {
		return state.Supervisor{}, err
	} else if moved {
		return r.freshSupervisor(ctx, st, c, last, spec, from, to, anyway)
	}
	sup, err := r.relaunch(ctx, st, c, last, spec, anyway)
	if err != nil && last.Switching() && !errors.Is(err, errLaunchUnknown) {
		err = fmt.Errorf("%w; retry with %s, or %s", err, r.resumeAction(), r.dropAction(last))
	}
	return sup, err
}

func (r *runner) movedSince(ctx context.Context, st *state.Store, sup state.Supervisor) (string, string, bool, error) {
	created, err := time.Parse(time.RFC3339Nano, sup.CreatedAt)
	if err != nil {
		return "", "", false, err
	}
	if started, ok, err := st.SessionStart(ctx, sup.Session); err != nil {
		return "", "", false, err
	} else if ok && started.Before(created) {
		created = started
	}
	return st.MovedSince(ctx, created)
}

func (r *runner) freshSupervisor(ctx context.Context, st *state.Store, c luvus.Client, last state.Supervisor, spec harness.Spec, from, to string, anyway bool) (state.Supervisor, error) {
	origin := state.SupervisorRef(last.ID)
	note := "You continue " + origin + ", whose session cannot resume after the fleet moved from " + from + " to " + to + "; `" + r.env.command() + " orient` has the fleet's state."
	if last.Interrupted() {
		note += " " + r.supervisorRecovery(ctx, st, last)
	}
	account, err := r.keptAccount(ctx, "supervisor resume", spec.Harness, last.Account, "", anyway)
	if err != nil {
		return state.Supervisor{}, err
	}
	sup, err := r.startSupervisor(ctx, st, c, spec, account, note, last.WakeCursor)
	if err != nil {
		return sup, err
	}
	why := "continues " + origin + "; the fleet moved from " + from + " to " + to + ", so a session recorded there cannot resume in the new home and Hand started a new one"
	if err := st.NoteSupervisor(ctx, sup.ID, "fresh", why); err != nil {
		r.warn("could not record why the supervisor started fresh: " + err.Error())
	}
	return sup, nil
}

func (r *runner) resumeAction() string {
	if r.env.Board {
		return "Resume"
	}
	return "`hand supervisor resume`"
}

func (r *runner) dropAction(sup state.Supervisor) string {
	if r.env.Board {
		return "press Drop switch to " + sup.SwitchText()
	}
	return "drop the switch to " + sup.SwitchText() + ": `hand supervisor switch --cancel`"
}

func lastSpec(last state.Supervisor) harness.Spec {
	return harness.Spec{Harness: last.Harness, Model: last.Model, Effort: last.Effort}
}

func (r *runner) relaunch(ctx context.Context, st *state.Store, c luvus.Client, last state.Supervisor, spec harness.Spec, anyway bool) (state.Supervisor, error) {
	bin, err := harnessBin(r, spec)
	if err != nil {
		return state.Supervisor{}, err
	}
	account, err := r.keptAccount(ctx, "supervisor resume", spec.Harness, last.Account, last.Session, anyway)
	if err != nil {
		return state.Supervisor{}, err
	}
	applied := false
	prev := lastSpec(last)
	revert := func(cause error) error {
		if !applied {
			return cause
		}
		if prev.Model == "" {
			clause := fmt.Sprintf("opencode session %s stays on %s; a resume after --cancel continues on it", last.Session, spec.Model)
			r.warn(clause)
			return fmt.Errorf("%w; %s", cause, clause)
		}
		rerr := detached(ctx, func(ctx context.Context) error {
			return harness.OpencodeSwitch(ctx, bin, r.home, last.Session, prev)
		})
		if rerr == nil {
			return cause
		}
		clause := fmt.Sprintf("could not put opencode session %s back on %s: %v; a resume after --cancel continues on %s", last.Session, prev.Model, rerr, spec.Model)
		r.warn(clause)
		return fmt.Errorf("%w; %s", cause, clause)
	}
	if last.Switching() && spec.Harness == "opencode" && spec.Model != "" {
		if prev.Model == "" {
			found, err := harness.OpencodeSessionModel(ctx, bin, r.home, last.Session)
			if err != nil {
				return state.Supervisor{}, err
			}
			prev = found
		}
		if err := harness.OpencodeSwitch(ctx, bin, r.home, last.Session, spec); err != nil {
			return state.Supervisor{}, err
		}
		applied = true
	}
	argv, err := harness.SupervisorArgv(bin, spec, last.Session, "", r.home, true)
	if err != nil {
		return state.Supervisor{}, revert(err)
	}
	row := spec
	if row.Harness == "opencode" && row.Effort == "default" {
		row.Effort = ""
	}
	r.setNoteLost("")
	sup, err := r.launchSupervisor(ctx, st, c, state.SupervisorSpec{Harness: row.Harness, Model: row.Model, Effort: row.Effort, Account: account.name, Argv: argv, Session: last.Session, WakeCursor: last.WakeCursor}, account.folder, "")
	if err != nil && !errors.Is(err, errLaunchUnknown) {
		err = revert(err)
	}
	if err == nil {
		waitSettled(ctx, c, sup.PaneID)
		r.trust = trustReport{}
		if trustOpen(ctx, c, sup) {
			fields, help, terr := r.settleLaunch(ctx, st, c, sup)
			if terr != nil {
				r.warn("could not record the trust screen: " + terr.Error())
			}
			r.trust = trustReport{sup.ID, fields, help}
			waitSettled(ctx, c, sup.PaneID)
		}
		if origin, oerr := st.SupervisorOrigin(ctx, sup); oerr == nil {
			note := "[hand v1 resume] you are now " + state.SupervisorRef(sup.ID) + " (resumes " + state.SupervisorRef(origin) + ")"
			held, herr := st.HeldResumeNote(ctx, last.ID)
			if herr != nil {
				r.warn("could not read the resume note of " + state.SupervisorRef(last.ID) + ": " + herr.Error())
			}
			if last.Interrupted() {
				note += " " + r.supervisorRecovery(ctx, st, last)
			} else if _, recovery, ok := strings.Cut(held, " Recovery note: "); ok {
				note += " Recovery note: " + recovery
			}
			if trustOpen(ctx, c, sup) {
				if err := st.NoteSupervisor(ctx, sup.ID, "note_held", note); err != nil {
					r.warn("could not keep the resume note: " + err.Error())
				}
				return sup, nil
			}
			sent := detached(ctx, func(ctx context.Context) error { return c.Prompt(ctx, sup.PaneID, sup.TerminalID, note) })
			if sent == nil {
				if err := st.NoteSupervisor(ctx, sup.ID, "resumed", "continues "+state.SupervisorRef(origin)); err != nil {
					r.warn("could not record the resume: " + err.Error())
				}
			}
			if spec.Harness == "opencode" {
				r.checkNote(ctx, st, sup, argv, note, sent, last, spec)
			}
		}
	}
	return sup, err
}

func (r *runner) sendHeldNote(ctx context.Context, st *state.Store, c luvus.Client, sup state.Supervisor, status, note string) (string, error) {
	if status != "working" {
		waitSettled(ctx, c, sup.PaneID)
		ag, _ := c.Explain(ctx, sup.PaneID)
		status = ag.Status
	}
	if status != "idle" && status != "done" || trustOpen(ctx, c, sup) {
		return hold(ctx, st, state.ReasonHeld, "", "the resume note waits until the supervisor is idle")
	}
	origin, err := st.SupervisorOrigin(ctx, sup)
	if err != nil {
		return "", err
	}
	_, sent := sendToSupervisor(ctx, c, sup, status, note)
	if !errors.Is(sent, errKeysUnknown) && (luvus.Code(sent) != "" || errors.Is(sent, luvus.ErrUnreachable)) {
		return hold(ctx, st, state.ReasonHeld, "", noteNotTyped+sent.Error())
	}
	kind, detail := "resumed", "continues "+state.SupervisorRef(origin)
	if sent != nil {
		kind, detail = "note_unknown", "luvus gave no answer, so the resume note may not have arrived; it is not sent again"
	}
	if err := detached(ctx, func(ctx context.Context) error { return st.NoteSupervisor(ctx, sup.ID, kind, detail) }); err != nil || sent != nil {
		return "", errors.Join(sent, err)
	}
	return hold(ctx, st, state.ReasonHeld, "", "the resume note went first")
}

func (r *runner) supervisorRecovery(ctx context.Context, st *state.Store, last state.Supervisor) string {
	e, found, err := st.SupervisorLastEvent(ctx, last)
	if err != nil {
		r.warn("could not read the last event of " + state.SupervisorRef(last.ID) + ": " + err.Error())
	}
	return recoveryNote("the supervisor "+state.SupervisorRef(last.ID), last.EndedAt, e, found && err == nil)
}

func (r *runner) checkNote(ctx context.Context, st *state.Store, sup state.Supervisor, argv []string, note string, sent error, last state.Supervisor, spec harness.Spec) {
	if sent != nil {
		r.warn("could not send the resume note: " + sent.Error())
		return
	}
	taken, read := noteTaken(ctx, opencodeLastUser(r.home, argv), note)
	switch {
	case !read:
		r.warn("could not check that opencode took the resume note")
	case !taken:
		lost := state.NoteLost + ": is " + cmp.Or(spec.Model, "the default model") + " available? " + r.lostNoteAction(last, spec)
		r.setNoteLost(lost)
		r.warn(lost)
		if err := detached(ctx, func(ctx context.Context) error { return st.NoteSupervisor(ctx, sup.ID, "blocked", lost) }); err != nil {
			r.warn("could not record the hold: " + err.Error())
		}
	}
}

func (r *runner) lostNoteAction(last state.Supervisor, spec harness.Spec) string {
	back := last.Switching() && (last.Model != "" || last.Model == spec.Model)
	if r.env.Board {
		if !back {
			return "Switch to another model from the model menu"
		}
		return "Switch back to " + cmp.Or(strings.Join(strings.Fields(last.Model+" "+last.Effort), " "), "the default") + " from the model menu"
	}
	switch {
	case !back:
		return "Switch to another model with `" + r.env.command() + " supervisor switch --model M`"
	case last.Model == spec.Model:
		return "Switch back with `" + r.env.command() + " supervisor switch --effort " + cmp.Or(last.Effort, "default") + "`"
	case last.Effort != "":
		return "Switch back with `" + r.env.command() + " supervisor switch --model " + last.Model + " --effort " + last.Effort + "`"
	}
	return "Switch back with `" + r.env.command() + " supervisor switch --model " + last.Model + "`"
}

func opencodeLastUser(home string, argv []string) func(context.Context) (string, bool) {
	session := argvSession(argv)
	return func(ctx context.Context) (string, bool) {
		if session == "" || len(argv) == 0 {
			return "", false
		}
		ctx, cancel := context.WithTimeout(ctx, apiCheckWait)
		defer cancel()
		text, _, err := transcript.OpencodeLastUser(ctx, argv[0], home, session)
		return text, err == nil
	}
}

func noteTaken(ctx context.Context, lastUser func(context.Context) (string, bool), note string) (taken, read bool) {
	deadline := time.Now().Add(noteWait)
	for {
		text, ok := lastUser(ctx)
		read = ok
		if ok && strings.TrimSpace(text) == note {
			return true, true
		}
		if !time.Now().Before(deadline) {
			return false, read
		}
		select {
		case <-ctx.Done():
			return false, read
		case <-time.After(2 * pollEvery):
		}
	}
}

func (r *runner) applySwitch(ctx context.Context, st *state.Store, c luvus.Client, sup state.Supervisor) (state.Supervisor, error) {
	spec := harness.Spec{Harness: sup.Harness, Model: sup.SwitchModel, Effort: sup.SwitchEffort}
	if _, err := harnessBin(r, spec); err != nil {
		return sup, err
	}
	if _, err := r.keptAccount(ctx, switchVerb, sup.Harness, sup.Account, sup.Session, true); err != nil {
		return sup, fmt.Errorf("%w; %s", err, r.dropAction(sup))
	}
	unlockGeneration, ok, err := r.guardGeneration(ctx, st, sup)
	if err != nil {
		return sup, err
	}
	defer unlockGeneration()
	if !ok {
		return sup, r.staleGeneration(sup)
	}
	to := state.AttemptExited
	who := r.requester()
	if rootAlive(sup.PID, sup.StartMarker) {
		if _, who, err = stopWorker(ctx, c, terminal(sup.Terminal), who); err != nil {
			return sup, err
		}
		to = state.AttemptStopped
	}
	ended, err := st.EndSupervisor(ctx, sup.ID, to, who.note("switched to "+sup.SwitchText()))
	if err != nil {
		return sup, err
	}
	r.warnUsageError(state.SupervisorRef(ended.ID), r.storeSupervisorUsage(ctx, st, ended))
	sup, err = r.relaunch(ctx, st, c, ended, spec, true)
	if err != nil && !errors.Is(err, errLaunchUnknown) {
		err = fmt.Errorf("%w; supervisor %s stopped for the switch to %s, continue it with %s, or %s", err, state.SupervisorRef(ended.ID), ended.SwitchText(), r.resumeAction(), r.dropAction(ended))
	}
	return sup, err
}

func cmdSupervisorSwitch(r *runner, args []string) error {
	fs := flags("supervisor switch")
	model := fs.String("model", "", "model alias or name")
	effort := fs.String("effort", "", "reasoning effort")
	cancel := fs.Bool("cancel", false, "cancel the pending switch")
	other := fs.String("harness", "", "switch to another harness between turns: claude, codex, opencode, agy, omp or commandcode")
	expect := fs.String("expect", "", "the supervisor the operator saw; refuse when another one is running")
	anyway := fs.Bool("anyway", false, "switch even when the account is not signed in")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if *cancel == (*model != "" || *effort != "" || *other != "") {
		return usageError{"supervisor switch: give --model and --effort (either may be left out), with --harness to change harness, or --cancel alone"}
	}
	routed := harness.Spec{Harness: *other, Model: *model, Effort: *effort}
	if err := harness.CheckSupervisor(routed); err != nil {
		return err
	}
	return r.withSupervisor(func(ctx context.Context, st *state.Store, c luvus.Client, caps luvus.Capabilities) error {
		var d toon.Doc
		if *cancel {
			unlock, _, err := r.supervisorLock(true)
			if err != nil {
				return err
			}
			defer unlock()
			sup, err := runningSupervisor(ctx, st)
			if err != nil {
				last, ok, lerr := st.LastStartedSupervisor(ctx)
				if lerr != nil {
					return errors.Join(err, lerr)
				}
				if !ok || last.Live() {
					return err
				}
				sup = last
			}
			if err := supervisorOnScreen(sup, *expect); err != nil {
				return err
			}
			if _, err := st.CancelSupervisorSwitch(ctx, sup.ID); err != nil {
				return err
			}
			d.Field("supervisor", state.SupervisorRef(sup.ID))
			d.Field("switch", "canceled")
			return r.print(&d)
		}
		sup, err := runningSupervisor(ctx, st)
		if err != nil {
			return err
		}
		if err := supervisorOnScreen(sup, *expect); err != nil {
			return err
		}
		ref := state.SupervisorRef(sup.ID)
		if routed.Harness != "" && routed.Harness != sup.Harness {
			return r.switchHarness(ctx, st, c, routed, *expect, *anyway)
		}
		spec := harness.Spec{Harness: sup.Harness, Model: sup.Model, Effort: sup.Effort}
		switch {
		case sup.Harness == "opencode" && *model != "" && *model != sup.Model:
			spec.Model, spec.Effort = *model, *effort
		default:
			spec.Model, spec.Effort = cmp.Or(*model, spec.Model), cmp.Or(*effort, spec.Effort)
		}
		checked, err := harness.Check(spec, r.harnessEnv())
		if err != nil {
			return err
		}
		if sup.Harness == "opencode" && spec.Model != sup.Model {
			if err := r.opencodeListed(spec.Model); err != nil {
				return err
			}
			checked, _ = harness.Check(spec, r.harnessEnv())
		}
		r.warn(checked.Text)
		if harness.Resolves(spec.Model, sup.Model) && (spec.Effort == sup.Effort || spec.Effort == "default" && sup.Effort == "") {
			return fmt.Errorf("%w: supervisor %s already runs %s", state.ErrConflict, ref, strings.Join(strings.Fields(sup.Model+" "+sup.Effort), " "))
		}
		if err := r.findSession(ctx, st, &sup); err != nil {
			return err
		}
		if sup.Session == "" {
			return fmt.Errorf("%w: supervisor %s has no known session yet; switch once it has one", state.ErrConflict, ref)
		}
		if _, err := r.keptAccount(ctx, switchVerb, sup.Harness, sup.Account, sup.Session, *anyway); err != nil {
			return err
		}
		if _, err := st.SetSupervisorSwitch(ctx, sup.ID, spec.Model, spec.Effort); err != nil {
			return err
		}
		why, err := r.deliver(ctx, st, c, caps, true, *expect)
		if err != nil {
			return err
		}
		now, _, err := st.LatestSupervisor(ctx)
		if err != nil {
			return err
		}
		d.Field("supervisor", state.SupervisorRef(now.ID))
		if now.ID != sup.ID {
			lost := r.lostNote()
			if lost == "" && strings.HasPrefix(why, state.NoteLost) {
				lost = why
			}
			if lost != "" {
				d.Field("switch", "applied, but "+lost)
				r.dropWarn(lost)
			} else {
				d.Field("switch", "applied")
			}
			d.Field("model", now.Model)
			if now.Effort != "" {
				d.Field("effort", now.Effort)
			}
			r.fieldWarn(&d)
			return r.print(&d)
		}
		d.Field("switch", "pending")
		d.Field("model", spec.Model)
		if spec.Effort != "" {
			d.Field("effort", spec.Effort)
		}
		r.fieldWarn(&d)
		if why != "" {
			d.Field("why", why)
		}
		d.Help("Cancel it: `hand supervisor switch --cancel`")
		return r.print(&d)
	})
}

var settleWait, settleQuiet = 30 * time.Second, time.Second

func (r *runner) opencodeListed(model string) error {
	env, opts := r.modelOptions()
	listed := func() (bool, bool) {
		models, err := harness.Detected("opencode", env)
		return slices.ContainsFunc(models, func(m harness.Model) bool { return m.Name == model }), err == nil
	}
	if ok, _ := listed(); ok {
		return nil
	}
	if err := r.refreshModels([]string{"opencode"}, env, opts); err != nil {
		return nil
	}
	if ok, known := listed(); known && !ok {
		return fmt.Errorf("%w: opencode model %s is not in `opencode models`: connect its provider, or pick another model", state.ErrInvalid, model)
	}
	return nil
}

type trustReport struct {
	id     int64
	fields [][2]string
	help   []string
}

func trustOpen(ctx context.Context, c luvus.Client, sup state.Supervisor) bool {
	screens, ok := trustScreens[sup.Harness]
	if !ok {
		return false
	}
	s, err := c.Read(ctx, sup.PaneID, 60)
	screen, asked := askedScreen(screens, s.Text)
	if err != nil || !asked {
		return false
	}
	rows := strings.Split(trimmedRows(s.Text), "\n")
	return screen.hasYesRow(strings.Join(rows[max(0, len(rows)-4):], "\n"))
}

func waitSettled(ctx context.Context, c luvus.Client, pane string) {
	ctx, cancel := context.WithTimeout(ctx, settleWait)
	defer cancel()
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	rev, since := int64(-1), time.Time{}
	for {
		s, err := c.Read(ctx, pane, 60)
		switch {
		case luvus.Code(err) != "":
			return
		case err == nil && strings.TrimSpace(s.Text) != "" && s.ContentRevision != rev:
			rev, since = s.ContentRevision, time.Now()
		case err == nil && strings.TrimSpace(s.Text) != "" && time.Since(since) >= settleQuiet:
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (r *runner) warn(w string) {
	r.warnMu.Lock()
	if w == "" || slices.Contains(r.warns, w) {
		r.warnMu.Unlock()
		return
	}
	r.warns = append(r.warns, w)
	r.warnMu.Unlock()
	if r.env.Warned != nil {
		r.env.Warned(w)
	}
}

func (r *runner) setNoteLost(w string) {
	r.warnMu.Lock()
	r.noteLost = w
	r.warnMu.Unlock()
}

func (r *runner) lostNote() string {
	r.warnMu.Lock()
	defer r.warnMu.Unlock()
	return r.noteLost
}

func (r *runner) dropWarn(w string) {
	r.warnMu.Lock()
	r.warns = slices.DeleteFunc(r.warns, func(x string) bool { return x == w })
	r.warnMu.Unlock()
}

func (r *runner) fieldWarn(d *toon.Doc) {
	if len(r.warns) > 0 {
		d.Field("warn", strings.Join(r.warns, "; "))
	}
}

func harnessBin(r *runner, spec harness.Spec) (string, error) {
	if err := r.accountsRefusal(); err != nil {
		return "", err
	}
	bin, warn, err := checkedBin(r, spec)
	r.warn(warn)
	return bin, err
}

func checkedBin(r *runner, spec harness.Spec) (string, string, error) {
	env := r.harnessEnv()
	checked, err := harness.Check(spec, env)
	if err != nil {
		return "", "", err
	}
	bin, err := harness.Find(spec.Harness, env)
	var batch *harness.BatchFileError
	switch {
	case errors.As(err, &batch) && r.env.Board:
		return "", "", fmt.Errorf("%w (searched the board's PATH, the one it started with); restart the board after the fix: `hand board stop`, then `hand board`, or restart its unit", err)
	case errors.As(err, &batch):
		return "", "", err
	case err != nil && r.env.Board:
		return "", "", fmt.Errorf("%w (searched the board's PATH, the one it started with); install %s or add its folder to PATH, then restart the board: `hand board stop`, then `hand board`, or restart its unit", err, installText(spec.Harness))
	case err != nil:
		return "", "", fmt.Errorf("%w; install %s, or add its folder to PATH", err, installText(spec.Harness))
	}
	return bin, checked.Text, nil
}

func installText(name string) string {
	if name == "copilot" {
		return "copilot (`npm install -g @github/copilot` or run `gh copilot` once, then `copilot login`)"
	}
	if name == "omp" {
		return "omp (`s=$(curl -fsSL https://omp.sh/install) && sh -c \"$s\"`)"
	}
	if name == "commandcode" {
		return "commandcode (`npm install -g command-code`, then `commandcode login`; Linux and macOS only)"
	}
	return name
}

func (r *runner) launchSupervisor(ctx context.Context, st *state.Store, c luvus.Client, spec state.SupervisorSpec, folder, want string) (state.Supervisor, error) {
	sup, err := st.AddSupervisor(ctx, spec)
	if err != nil {
		return sup, startedNo("supervisor", r.supAgain, err)
	}
	ref := state.SupervisorRef(sup.ID)
	who := r.requester()
	fail := func(err error) (state.Supervisor, error) {
		_, endErr := st.EndSupervisor(ctx, sup.ID, state.AttemptFailed, who.note(err.Error()))
		return sup, r.noneRuns("supervisor", ref, r.supAgain, err, endErr)
	}
	if err := r.dropMark(ref); err != nil {
		return fail(err)
	}
	if want != "" && ref != want {
		return fail(fmt.Errorf("%w: the launch prompt names %s but the supervisor was numbered %s", state.ErrConflict, want, ref))
	}
	if want != "" {
		if err := harness.OpencodeCreateFor(ctx, spec.Argv, r.home, harness.Spec{Harness: spec.Harness, Model: spec.Model, Effort: spec.Effort}); err != nil {
			return fail(err)
		}
	}
	argv := spec.Argv
	usage := r.usageAccount(spec.Harness, spec.Account)
	if folder != "" || usage != "" {
		exe, err := os.Executable()
		if err != nil {
			return fail(err)
		}
		if usage != "" {
			argv = harness.ClaudeSettings(ctx, argv, harness.AccountEnviron(r.environ(), spec.Harness, folder), 1, false, statusLineCommand(exe, r.root, usage))
		}
		if folder != "" {
			argv = append([]string{exe, "supervisor", "_exec", "--account-harness", spec.Harness, "--account-folder", folder, "--"}, argv...)
		}
	}
	term, err := c.Create(ctx, r.home, supervisorLabel, argv)
	if err != nil {
		if luvus.Code(err) == "" {
			err = fmt.Errorf("%w: %w; a supervisor may run as %s in the terminal %s, so do not start another: supervisor %s stays launching, and sync fails it %s after it started", errLaunchUnknown, err, ref, supervisorLabel, ref, launchGrace)
			return sup, errors.Join(err, closeErr(closeLabelled(ctx, c, supervisorLabel, "", who)))
		}
		return fail(fmt.Errorf("%w; launching %s", runtimeErr(err), strings.Join(strings.Fields(spec.Harness+" "+spec.Model), " ")))
	}
	running, err := st.SupervisorRunning(ctx, sup.ID, stateTerminal(term, r.ownSocket()))
	if err != nil {
		if stopped := stopErr(stopWorker(ctx, c, term, who)); stopped != nil {
			return sup, unstopped(ref, "hand supervisor show", term.Root.PID, err, stopped)
		}
		return fail(fmt.Errorf("%w: %w", errPaneUnrecorded, err))
	}
	return running, nil
}

func (r *runner) settleLaunch(ctx context.Context, st *state.Store, c luvus.Client, sup state.Supervisor) ([][2]string, []string, error) {
	return afterLaunch(ctx, c, launched{
		harness: sup.Harness, pane: sup.PaneID, terminalID: sup.TerminalID, worktree: r.home,
		marker: supervisorMarker, thing: "launch prompt", who: "supervisor", model: sup.Model,
		look: "hand attach supervisor", keys: "hand supervisor keys --revision N enter", screen: "hand attach supervisor",
		submitted: opencodeSubmitted(r.home, sup.Argv),
	}, func(kind, detail string) error {
		if err := st.NoteSupervisor(ctx, sup.ID, kind, detail); err != nil {
			r.warn(unrecorded(state.SupervisorRef(sup.ID)+" runs and its launch screen was checked", "do not start another, look with `hand supervisor show`", err))
		}
		return nil
	})
}

func (r *runner) reportLaunch(ctx context.Context, st *state.Store, c luvus.Client, running state.Supervisor, prompted bool, source string) error {
	var d toon.Doc
	d.Field("supervisor", state.SupervisorRef(running.ID))
	d.Field("harness", running.Harness)
	if account := r.rowAccount(running.Harness, running.Account, source); account != "" {
		d.Field("account", account)
	}
	d.Field("status", running.Status)
	d.Field("pane", running.PaneID)
	d.Field("session", running.Session)
	fresh, isFresh, err := st.SupervisorFresh(ctx, running)
	if err != nil {
		return err
	}
	if isFresh {
		d.Field("fresh", fresh)
	}
	help := []string{"Check it: `hand supervisor show`", "Watch it live: `hand attach supervisor`"}
	var trust trustReport
	if r.trust.id == running.ID {
		trust = r.trust
	}
	if prompted || isFresh {
		if trust.fields, trust.help, err = r.settleLaunch(r.ctx(), st, c, running); err != nil {
			return err
		}
	}
	for _, f := range trust.fields {
		d.Field(f[0], f[1])
	}
	r.fieldWarn(&d)
	help = append(help, trust.help...)
	if _, err := r.ensureWatcher(ctx); err != nil {
		help = append(help, "Start the watcher: `hand watch` (starting it failed: "+err.Error()+")")
	}
	d.Help(help...)
	return r.print(&d)
}

func runningSupervisor(ctx context.Context, st *state.Store) (state.Supervisor, error) {
	sup, ok, err := st.LiveSupervisor(ctx)
	switch {
	case err != nil:
		return sup, err
	case !ok:
		return sup, fmt.Errorf("%w: no supervisor is running; start one: `hand supervisor start`, or continue the last: `hand supervisor resume`", state.ErrConflict)
	case sup.Status != state.AttemptRunning:
		return sup, fmt.Errorf("%w: supervisor %s is %s", state.ErrConflict, state.SupervisorRef(sup.ID), sup.Status)
	}
	return sup, nil
}

func supervisorOnScreen(sup state.Supervisor, ref string) error {
	if ref == "" || state.SupervisorRef(sup.ID) == ref {
		return nil
	}
	return fmt.Errorf("%w: %s is on screen, but %s is running now; refresh and try again", state.ErrConflict, ref, state.SupervisorRef(sup.ID))
}

func cmdSupervisorStop(r *runner, args []string) error {
	fs := flags("supervisor stop")
	expect := fs.String("expect", "", "the supervisor the operator saw; refuse when another one is running")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	r.noAdopt = true
	return r.withSupervisor(func(ctx context.Context, st *state.Store, c luvus.Client, _ luvus.Capabilities) error {
		unlock, _, err := r.supervisorLock(true)
		if err != nil {
			return err
		}
		defer unlock()
		sup, err := runningSupervisor(ctx, st)
		if err != nil {
			return err
		}
		if err := supervisorOnScreen(sup, *expect); err != nil {
			return err
		}
		unlockGeneration, ok, err := r.guardGeneration(ctx, st, sup)
		if err != nil {
			return err
		}
		defer unlockGeneration()
		if !ok {
			return r.staleGeneration(sup)
		}
		reason, note := "root process already gone", ""
		who := r.requester()
		if rootAlive(sup.PID, sup.StartMarker) {
			if note, who, err = stopWorker(ctx, c, terminal(sup.Terminal), who); err != nil {
				return err
			}
			reason = "stopped by operator"
		}
		_ = r.findSession(ctx, st, &sup)
		ended, err := st.EndSupervisor(ctx, sup.ID, state.AttemptStopped, who.note(reason))
		if err != nil {
			return err
		}
		r.warnUsageError(state.SupervisorRef(ended.ID), r.storeSupervisorUsage(ctx, st, ended))
		var d toon.Doc
		d.Field("supervisor", state.SupervisorRef(ended.ID))
		d.Field("status", ended.Status)
		d.Field("reason", ended.Reason)
		r.fieldWarn(&d)
		d.Help(withNote(note, "Continue it later: `hand supervisor resume`")...)
		return r.print(&d)
	})
}

func cmdSupervisorShow(r *runner, args []string) error {
	if _, err := parse(flags("supervisor show"), args, 0); err != nil {
		return err
	}
	return r.withView(func(ctx context.Context, st *state.Store, c luvus.Client, unknown string) error {
		sup, ok, err := st.LatestSupervisor(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: there is no supervisor yet; start one: `hand supervisor start --harness H --model M --effort E`", state.ErrNotFound)
		}
		if sup.Session == "" && sup.Live() && sup.Harness == "omp" {
			if unlock, ok, err := r.supervisorLock(false); err != nil {
				return err
			} else if ok {
				_ = r.findSession(ctx, st, &sup)
				unlock()
			}
		}
		pending, err := st.PendingSupervisorInputs(ctx)
		if err != nil {
			return err
		}
		origin, err := st.SupervisorOrigin(ctx, sup)
		if err != nil {
			return err
		}
		var d toon.Doc
		d.Field("supervisor", state.SupervisorRef(sup.ID))
		if origin != sup.ID {
			d.Field("resumes", state.SupervisorRef(origin))
		}
		d.Field("harness", strings.Join(slices.DeleteFunc([]string{sup.Harness, sup.Model, sup.Effort}, func(v string) bool { return v == "" }), " "))
		if account := r.rowAccount(sup.Harness, sup.Account, ""); account != "" {
			d.Field("account", account)
		}
		if note, err := st.ModelNote(ctx, state.SupervisorRef(sup.ID), sup.Model, sup.Effort); err != nil {
			return err
		} else if note != "" {
			d.Field("model_note", note)
		}
		d.Field("status", sup.Status)
		if unknown != "" && sup.Live() {
			d.Field("live", unknown)
		}
		if sup.Reason != "" {
			d.Field("reason", sup.Reason)
		}
		d.Field("session", sup.Session)
		if fresh, ok, err := st.SupervisorFresh(ctx, sup); err != nil {
			return err
		} else if ok {
			d.Field("fresh", fresh)
		}
		if unknown == "" && sup.Status == state.AttemptRunning {
			ag, err := c.Explain(ctx, sup.PaneID)
			if err != nil {
				return runtimeErr(err)
			}
			s, err := c.Read(ctx, sup.PaneID, luvus.ScreenLines)
			if err != nil {
				return runtimeErr(err)
			}
			digest, guard := "", ""
			if s.TerminalID == sup.TerminalID && luvus.Answerable(s.Text) {
				digest = luvus.ScreenDigest(s.Text)
				guard = " --screen " + digest
			}
			d.Field("pane", sup.PaneID)
			d.Field("agent", ag.Status)
			if ompSessionLate(r, sup) {
				d.Field("note", ompSessionMismatch(r.env.Getenv, r.home, ag.Session))
			}
			if ag.Hint != "" {
				d.Field("blocked_on", ag.Hint)
				if digest == "" && luvus.Counting(s.Text) {
					d.Help("The whole question is not on the screen, so no key from here answers it: `hand attach supervisor`")
				} else {
					d.Help("Answer it: `hand supervisor keys --revision " + strconv.FormatInt(s.ContentRevision, 10) + guard + " KEY...` with " + strings.Join(state.SupervisorKeys, ", "))
				}
			}
			if s.TerminalID == sup.TerminalID {
				d.Field("revision", strconv.FormatInt(s.ContentRevision, 10))
			}
			if digest != "" {
				d.Field("screen_digest", digest)
			}
			if why, held, err := st.SupervisorHold(ctx, sup); err != nil {
				return err
			} else if held {
				d.Field("held", why)
			}
			if sup.Session == "" {
				never, err := st.SupervisorNeverStarted(ctx, sup)
				if err != nil {
					return err
				}
				if never {
					d.Field("first_turn", "never started")
					d.Help("Watch it live: `hand attach supervisor`")
				}
			}
		}
		d.Field("pending", strconv.Itoa(len(pending)))
		if at, err := waitingWake(ctx, st, sup.WakeCursor); err != nil {
			return err
		} else if at != "" {
			d.Field("wake_waiting_since", at)
		}
		recent, err := st.DeliveredSupervisorInputs(ctx, 3)
		if err != nil {
			return err
		}
		slices.Reverse(recent)
		if rows := inputRows(slices.Concat(recent, pending)); len(rows) > 0 {
			d.Rows("messages", []string{"input", "status", "at", "reason"}, rows)
		}
		if sup.Switching() {
			d.Field("switch", sup.SwitchText())
		}
		d.Field("wake_cursor", strconv.FormatInt(sup.WakeCursor, 10))
		if !sup.Live() {
			d.Help("Continue it: `hand supervisor resume`, or start fresh: `hand supervisor start`")
		}
		return r.print(&d)
	})
}

func cmdSupervisorKeys(r *runner, args []string) error {
	fs := flags("supervisor keys")
	revision := fs.Int64("revision", -1, "content revision printed by `hand supervisor show`")
	screen := fs.String("screen", "", "digest of the screen the keys answer; lets a press survive a countdown tick")
	after := fs.Int64("after", -1, "seq of the last key press the screen showed; refuses when someone pressed since")
	expect := fs.String("expect", "", "the supervisor the operator saw; refuse when another one is running")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 || *revision < 0 {
		return usageError{"usage: hand supervisor keys --revision N KEY..."}
	}
	keys := pos
	for _, k := range keys {
		if !slices.Contains(state.SupervisorKeys, k) {
			return fmt.Errorf("%w: key %q is not allowed; use %s", state.ErrInvalid, k, strings.Join(state.SupervisorKeys, ", "))
		}
	}
	return r.withSupervisor(func(ctx context.Context, st *state.Store, c luvus.Client, _ luvus.Capabilities) error {
		sup, err := runningSupervisor(ctx, st)
		if err != nil {
			return err
		}
		if err := supervisorOnScreen(sup, *expect); err != nil {
			return err
		}
		if err := pressedSince(ctx, st, state.SupervisorRef(sup.ID), *after); err != nil {
			return err
		}
		if err := pressKeys(ctx, c, sup.PaneID, sup.TerminalID, "supervisor", keys, *revision, *screen, func() error { return nil }); err != nil {
			if luvus.Code(err) == "content_revision_conflict" {
				return fmt.Errorf("%w: the screen changed since revision %d; nothing was sent; check it again", state.ErrConflict, *revision)
			}
			return runtimeErr(err)
		}
		if err := st.NoteSupervisor(ctx, sup.ID, "keys", strings.Join(keys, " ")); err != nil {
			return err
		}
		var d toon.Doc
		d.Field("supervisor", state.SupervisorRef(sup.ID))
		d.Field("keys", strings.Join(keys, " "))
		return r.print(&d)
	})
}

func (r *runner) settleSupervisor(ctx context.Context, st *state.Store, c luvus.Client, caps luvus.Capabilities) error {
	unlock, ok, err := r.supervisorLock(false)
	if err != nil || !ok {
		return err
	}
	defer unlock()
	sup, ok, err := st.LatestSupervisor(ctx)
	if err != nil || !ok {
		return err
	}
	if err := r.failUnrecordedSupervisor(ctx, st, &sup); err != nil {
		if r.supAgain == "" {
			return nil
		}
		return err
	}
	if sup.Live() {
		to, reason, err := r.observeTerminal(ctx, c, caps, sup.Status, sup.CreatedAt, sup.Terminal)
		switch {
		case err != nil && terminalFault(ctx, c, err):
			return nil
		case err != nil:
			return err
		case to != "":
			return r.endSupervisor(ctx, st, c, sup, to, reason)
		case sup.Status != state.AttemptRunning:
			return nil
		case sup.Socket == "":
			_ = st.StampSupervisorSocket(ctx, sup.ID, r.ownSocket())
		}
	}
	unlockGeneration, ok, err := r.guardGeneration(ctx, st, sup)
	if err != nil || !ok {
		return err
	}
	defer unlockGeneration()
	_, _ = r.closeSupervisorTerminals(ctx, st, c, sup, sup.Live(), r.requester())
	return nil
}

func (r *runner) closeSupervisorTerminals(ctx context.Context, st *state.Store, c luvus.Client, sup state.Supervisor, keep bool, who requester) (requester, error) {
	sessions, err := st.SupervisorSessions(ctx)
	if err != nil {
		return who, err
	}
	homes := []string{r.home}
	if real, err := filepath.EvalSymlinks(r.home); err == nil && real != r.home {
		homes = append(homes, real)
	}
	who, err = closeTerminals(ctx, c, who, func(t luvus.Terminal) bool {
		switch {
		case keep && t.TerminalID == sup.TerminalID:
			return false
		case t.Label == supervisorLabel || (sup.TerminalID != "" && t.TerminalID == sup.TerminalID):
			return true
		case len(sessions) == 0 || !slices.Contains(homes, t.CWD):
			return false
		}
		ag, err := c.Explain(ctx, t.PaneID)
		return err == nil && ag.Session != "" && slices.Contains(sessions, ag.Session)
	})
	return who, err
}

func (r *runner) endSupervisor(ctx context.Context, st *state.Store, c luvus.Client, sup state.Supervisor, to, reason string) error {
	unlockGeneration, ok, err := r.guardGeneration(ctx, st, sup)
	if err != nil {
		return err
	}
	defer unlockGeneration()
	if !ok {
		return nil
	}
	if sock := r.foreignSocket(sup.Terminal); sock != "" {
		note := r.requester().noteSettled(foreignNote(sock), false)
		ended, err := st.EndSupervisor(ctx, sup.ID, state.AttemptInterrupted, note)
		if err != nil && !errors.Is(err, state.ErrConflict) {
			return err
		}
		if err == nil {
			r.warnUsageError(state.SupervisorRef(ended.ID), r.storeSupervisorUsage(ctx, st, ended))
		}
		return nil
	}
	signalled := rootAlive(sup.PID, sup.StartMarker)
	if err := stopRoot(sup.PID, sup.StartMarker); err != nil {
		return err
	}
	who, err := r.closeSupervisorTerminals(ctx, st, c, sup, false, r.requester())
	if err != nil {
		if sup.Status == state.AttemptLaunching {
			return nil
		}
		reason += "; terminal cleanup failed: " + err.Error()
	}
	_ = r.findSession(ctx, st, &sup)
	ended, err := st.EndSupervisor(ctx, sup.ID, to, who.noteSettled(reason, signalled))
	if err != nil && !errors.Is(err, state.ErrConflict) {
		return err
	}
	if err == nil {
		r.warnUsageError(state.SupervisorRef(ended.ID), r.storeSupervisorUsage(ctx, st, ended))
	}
	return nil
}

func (r *runner) findSession(ctx context.Context, st *state.Store, sup *state.Supervisor) error {
	if sup.Session != "" || sup.Harness == "claude" || sup.Harness == "opencode" || sup.Status == state.AttemptLaunching {
		return nil
	}
	created, err := time.Parse(time.RFC3339Nano, sup.CreatedAt)
	if err != nil {
		return err
	}
	since := created.Truncate(time.Second)
	dir := r.home
	if real, err := filepath.EvalSymlinks(r.home); err == nil {
		dir = real
	}
	marker := launchMarker(state.SupervisorRef(sup.ID))
	var id string
	switch sup.Harness {
	case "codex":
		codex := harness.CodexHome(r.env.Getenv)
		if sup.Account != "" && sup.Account != state.DefaultAccount {
			if codex = harness.AccountFolder(r.env.Getenv, "codex", sup.Account); codex == "" {
				return nil
			}
		}
		id, err = harness.CodexSession(codex, dir, since, marker)
	case "agy":
		id, err = harness.AgySession(harness.AgyConversations(r.env.Getenv), dir, since, marker+r.fleet.Name+".")
	case "omp":
		id, err = harness.OmpSession(harness.OmpAgent(r.env.Getenv, r.home), dir, since, marker)
	case "commandcode":
		id, err = harness.CommandCodeSession(harness.CommandCodeHome(r.env.Getenv), dir, since, marker)
	}
	if err != nil || id == "" {
		return err
	}
	if err := st.SetSupervisorSession(ctx, sup.ID, id); err != nil {
		return err
	}
	sup.Session = id
	return nil
}

const ompSessionNote = "omp session mismatch: "

func ompSessionLate(r *runner, sup state.Supervisor) bool {
	if sup.Harness != "omp" || sup.Session != "" {
		return false
	}
	created, err := time.Parse(time.RFC3339Nano, sup.CreatedAt)
	return err == nil && r.env.Now().Sub(created) > launchGrace
}

func ompSessionMismatch(getenv func(string) string, home, session string) string {
	dir := filepath.Join(harness.OmpAgent(getenv, home), "sessions")
	if session == "" {
		return ompSessionNote + "no omp session under " + dir + " matches this supervisor; the Luvus server may have started with a different PI_CODING_AGENT_DIR: restart the server from this shell, or unset the variable"
	}
	return ompSessionNote + "Luvus sees omp session " + session + " in the pane, but " + dir + " has no session for it; the Luvus server may have started with a different PI_CODING_AGENT_DIR: restart the server from this shell, or unset the variable"
}

func inputRows(inputs []state.SupervisorInput) [][]string {
	rows := make([][]string, len(inputs))
	for i, in := range inputs {
		at := cmp.Or(in.AnsweredAt, in.DeliveredAt, in.CreatedAt)
		rows[i] = []string{"i" + strconv.FormatInt(in.ID, 10), in.Status(), at, state.ReasonText(in.Reason, in.ReasonDetail)}
	}
	return rows
}

func cmdSupervisorSend(r *runner, args []string) error {
	fs := flags("supervisor send")
	text := fs.String("text", "", "message for the supervisor")
	file := fs.String("file", "", "file holding the message, or - for stdin")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if (*text == "") == (*file == "") {
		return usageError{"supervisor send: give exactly one of --text or --file"}
	}
	if *file != "" {
		var err error
		if *text, err = r.readText(*file, state.MaxMessageBytes+1); err != nil {
			return err
		}
	}
	if err := state.CheckMessage(*text); err != nil {
		return err
	}
	return r.withSupervisor(func(ctx context.Context, st *state.Store, c luvus.Client, caps luvus.Capabilities) error {
		in, err := st.AddSupervisorInput(ctx, *text)
		if err != nil {
			return err
		}
		why, err := r.deliver(ctx, st, c, caps, true, "")
		if err != nil {
			return err
		}
		pending, err := st.PendingSupervisorInputs(ctx)
		if err != nil {
			return err
		}
		var d toon.Doc
		d.Field("input", "i"+strconv.FormatInt(in.ID, 10))
		if !slices.ContainsFunc(pending, func(p state.SupervisorInput) bool { return p.ID == in.ID }) {
			d.Field("delivered", "yes")
			return r.print(&d)
		}
		if why == "" {
			why = "queued behind earlier messages"
		}
		d.Field("delivered", "no")
		d.Field("why", why)
		if held, err := st.SupervisorInput(ctx, in.ID); err != nil {
			return err
		} else if held.Reason != "" {
			d.Field("reason", held.Reason)
		}
		d.Help("It is delivered once the supervisor can take it; check with `hand supervisor show`")
		return r.print(&d)
	})
}

const (
	deliveryTimeout   = time.Minute
	supervisorLimited = "supervisor limited: "
)

func detached(ctx context.Context, fn func(context.Context) error) error {
	ctx, done := context.WithTimeout(context.WithoutCancel(ctx), deliveryTimeout)
	defer done()
	return fn(ctx)
}

func hold(ctx context.Context, st *state.Store, code, detail, why string) (string, error) {
	if code == state.ReasonHeld || code == state.ReasonLost {
		detail = cmp.Or(detail, why)
	}
	return why, detached(ctx, func(ctx context.Context) error { return st.HoldSupervisorInputs(ctx, code, detail) })
}

func (r *runner) deliver(ctx context.Context, st *state.Store, c luvus.Client, caps luvus.Capabilities, wait bool, expect string) (string, error) {
	unlock, ok, err := r.supervisorLock(wait)
	if err != nil {
		return "", err
	}
	if !ok {
		return deliveryBusy, nil
	}
	defer unlock()
	sup, ok, err := st.LiveSupervisor(ctx)
	if err != nil {
		return "", err
	}
	if !ok || sup.Status != state.AttemptRunning {
		return hold(ctx, st, state.ReasonNoSupervisor, "", "no live supervisor")
	}
	if err := supervisorOnScreen(sup, expect); err != nil {
		return "", err
	}
	ref := state.SupervisorRef(sup.ID)
	if sup.ServerGeneration != caps.ServerGeneration {
		return hold(ctx, st, state.ReasonLost, "", "supervisor "+ref+" belongs to an earlier luvus server")
	}
	health, err := c.Validate(ctx, terminal(sup.Terminal))
	if err != nil {
		return hold(ctx, st, state.ReasonLost, "", "supervisor "+ref+terminalUnchecked+err.Error())
	}
	if health == "gone" {
		return hold(ctx, st, state.ReasonLost, "", "supervisor "+ref+" terminal is gone")
	}
	if sup.Session == "" && sup.Harness != "claude" && sup.Harness != "opencode" {
		if err := r.findSession(ctx, st, &sup); err != nil {
			return hold(ctx, st, state.ReasonHeld, "", "cannot find the "+sup.Harness+" session: "+err.Error())
		}
		if sup.Session == "" {
			if ompSessionLate(r, sup) {
				ag, _ := c.Explain(ctx, sup.PaneID)
				return hold(ctx, st, state.ReasonHeld, "", ompSessionMismatch(r.env.Getenv, r.home, ag.Session))
			}
			return hold(ctx, st, state.ReasonHeld, "", "waiting for "+sup.Harness+sessionAwaited+"; a trust or setup screen reads as idle")
		}
	}
	if trustOpen(ctx, c, sup) {
		return hold(ctx, st, state.ReasonHeld, "", sup.Harness+trustAsks+"; answer it in the pane: `"+r.env.command()+" attach supervisor`")
	}
	ag, err := c.Explain(ctx, sup.PaneID)
	if err != nil {
		return hold(ctx, st, state.ReasonHeld, "", "supervisor status unknown: "+err.Error())
	}
	switch ag.Status {
	case "idle", "done", "working":
	case "blocked":
		return hold(ctx, st, state.ReasonBlocked, ag.Hint, supervisorAsks+ag.Hint)
	default:
		return hold(ctx, st, state.ReasonHeld, "", "supervisor is "+ag.Status)
	}
	if note, err := st.HeldResumeNote(ctx, sup.ID); err != nil {
		return "", err
	} else if note != "" {
		return r.sendHeldNote(ctx, st, c, sup, ag.Status, note)
	}
	if sup.Switching() {
		if ag.Status == "working" {
			return hold(ctx, st, state.ReasonSwitching, sup.SwitchText(), "switching to "+sup.SwitchText()+" after this turn")
		}
		if sup, err = r.applySwitch(ctx, st, c, sup); err != nil {
			return "", err
		}
		if ag, err = c.Explain(ctx, sup.PaneID); err != nil {
			return hold(ctx, st, state.ReasonHeld, "", "supervisor status unknown: "+err.Error())
		}
		if ag.Status != "idle" && ag.Status != "done" && ag.Status != "working" {
			return hold(ctx, st, state.ReasonHeld, "", "supervisor "+state.SupervisorRef(sup.ID)+" is "+ag.Status+" after the switch")
		}
		if note, err := st.HeldResumeNote(ctx, sup.ID); err != nil {
			return "", err
		} else if note != "" || trustOpen(ctx, c, sup) {
			return hold(ctx, st, state.ReasonHeld, "", "supervisor "+state.SupervisorRef(sup.ID)+" waits at a trust screen or for its resume note after the switch")
		}
	}
	if why, held, err := st.SupervisorHold(ctx, sup); err != nil {
		return "", err
	} else if held {
		return hold(ctx, st, state.ReasonLost, why, why)
	}
	pending, err := st.PendingSupervisorInputs(ctx)
	if err != nil {
		return "", err
	}
	status := ag.Status
	if len(pending) > 0 && (status == "idle" || status == "done") {
		if line, _, lerr := r.supervisorLimit(ctx, st, c, sup); lerr == nil && line == "" {
			if err := st.NoteSupervisorLimitCleared(ctx, sup.ID, sup.Harness, harness.LimitProvider(sup.Harness)); err != nil {
				return "", err
			}
		}
	}
	for _, in := range pending {
		if ctx.Err() != nil {
			return "", nil
		}
		typed, err := sendToSupervisor(ctx, c, sup, status, in.Body)
		if err != nil {
			if luvus.Code(err) == "" {
				return "", runtimeErr(err)
			}
			why, busy := "luvus refused the message: "+err.Error(), false
			switch luvus.Code(err) {
			case "agent_not_ready":
				why, busy = notAtPrompt, true
			case "content_revision_conflict":
				why, busy = terminalChanged, true
			}
			if line, served, lerr := r.supervisorLimit(ctx, st, c, sup); lerr == nil && line != "" {
				held, err := r.supervisorLimited(ctx, st, sup, line)
				if err != nil {
					return "", err
				}
				if held && !served {
					return hold(ctx, st, state.ReasonLimited, shown(line), supervisorLimited+shown(line))
				}
			}
			if busy && status == "working" {
				since, err := st.TurnSince(ctx, sup)
				if err != nil {
					return "", err
				}
				return hold(ctx, st, state.ReasonTurn, since, why)
			}
			return hold(ctx, st, state.ReasonHeld, "", why)
		}
		if err := detached(ctx, func(ctx context.Context) error { return st.DeliverSupervisorInput(ctx, in.ID, typed) }); err != nil {
			return "", err
		}
		cur, err := c.Explain(ctx, sup.PaneID)
		if err != nil {
			return hold(ctx, st, state.ReasonHeld, "", "supervisor status unknown: "+err.Error())
		}
		status = cur.Status
	}
	if len(pending) > 0 || (ag.Status != "idle" && ag.Status != "done") {
		return "", nil
	}
	line, served, err := r.supervisorLimit(ctx, st, c, sup)
	if err != nil {
		return "cannot read the supervisor's screen: " + err.Error(), nil
	}
	if line != "" {
		held, err := r.supervisorLimited(ctx, st, sup, line)
		if err != nil {
			return "", err
		}
		if held && !served {
			return hold(ctx, st, state.ReasonLimited, shown(line), supervisorLimited+shown(line))
		}
	} else if err := st.NoteSupervisorLimitCleared(ctx, sup.ID, sup.Harness, harness.LimitProvider(sup.Harness)); err != nil {
		return "", err
	}
	events, err := wakeEvents(ctx, st, sup.WakeCursor)
	if err != nil || len(events) == 0 {
		return "", err
	}
	digest, last := wakeDigest(events, r.env.command(), taskTitles(ctx, st))
	if ctx.Err() != nil {
		return "", nil
	}
	if _, err := sendToSupervisor(ctx, c, sup, ag.Status, digest); err != nil {
		switch luvus.Code(err) {
		case "":
			return "", runtimeErr(err)
		case "agent_not_ready":
			return notAtPrompt, nil
		case "content_revision_conflict":
			return terminalChanged, nil
		}
		return "luvus refused the wake: " + err.Error(), nil
	}
	return "", detached(ctx, func(ctx context.Context) error { return st.AdvanceWakeCursor(ctx, sup.ID, last) })
}

var noteWait = 15 * time.Second

var errKeysUnknown = errors.New("the typed keys got no answer, so they may have arrived")

var submitCheck, submitPoll = 1500 * time.Millisecond, 100 * time.Millisecond

func sendToSupervisor(ctx context.Context, c luvus.Client, sup state.Supervisor, status, text string) (bool, error) {
	err := detached(ctx, func(ctx context.Context) error { return c.Prompt(ctx, sup.PaneID, sup.TerminalID, text) })
	quiet := status == "idle" || status == "done"
	switch {
	case err != nil && luvus.Code(err) == "agent_not_ready" && sup.Harness == "claude" && quiet:
		terr := detached(ctx, func(ctx context.Context) error { return typeIn(ctx, c, sup, text) })
		if terr == nil {
			return true, nil
		}
		if errors.Is(terr, errKeysUnknown) {
			err = fmt.Errorf("%w; %w", err, terr)
		}
	case err == nil && sup.Harness == "codex" && quiet:
		return false, detached(ctx, func(ctx context.Context) error { return submitIfIdle(ctx, c, sup) })
	}
	return false, err
}

func submitIfIdle(ctx context.Context, c luvus.Client, sup state.Supervisor) error {
	deadline := time.Now().Add(submitCheck)
	for {
		ag, err := c.Explain(ctx, sup.PaneID)
		if err != nil || (ag.Status != "idle" && ag.Status != "done") {
			return nil
		}
		if !time.Now().Before(deadline) {
			break
		}
		time.Sleep(submitPoll)
	}
	for range 2 {
		s, err := c.Read(ctx, sup.PaneID, 40)
		if err != nil || s.TerminalID != sup.TerminalID {
			return nil
		}
		if luvus.Code(c.Keys(ctx, sup.PaneID, []string{"enter"}, s.ContentRevision, sup.TerminalID)) != "content_revision_conflict" {
			return nil
		}
	}
	return nil
}

func (r *runner) supervisorLimit(ctx context.Context, st *state.Store, c luvus.Client, sup state.Supervisor) (line string, served bool, err error) {
	defer func() {
		if err == nil && (line == "" || served) {
			r.noLimit = sup.ID
		}
	}()
	s, err := c.Read(ctx, sup.PaneID, luvus.ScreenLines)
	if err != nil {
		return "", false, err
	}
	line, _ = harness.LimitAt(sup.Harness, s.Text, time.Local, time.Now())
	if stands, known := harness.LimitStands(sup.Harness, s.Text); line != "" && known && !stands {
		end, ended, err := st.EndedLimit(ctx, sup.Harness, sup.Account)
		r.preferAccount(r.proofReader(), sup)
		if err != nil || ended && !r.refusedOneModel(ctx, sup.Harness, sup.Session, line, end) {
			return "", false, err
		}
		if r.refusedOneModel(ctx, sup.Harness, sup.Session, line, time.Time{}) {
			_, model := r.proofs.Answered(sup.Harness, sup.Session)
			served = model != ""
		}
	}
	return line, served, nil
}

func (r *runner) supervisorLimited(ctx context.Context, st *state.Store, sup state.Supervisor, line string) (bool, error) {
	until, _ := harness.LimitUntil(sup.Harness, line, time.Local, r.env.Now())
	if err := fireLimitResets(ctx, st); err != nil {
		return false, err
	}
	end, ended, err := st.EndedLimit(ctx, sup.Harness, sup.Account)
	if err != nil {
		return false, err
	}
	if ended {
		r.preferAccount(r.proofReader(), sup)
		if _, refused := r.refusedAfter(ctx, sup.Harness, sup.Session, end); refused && (until.IsZero() || until.After(r.env.Now())) {
			if err := st.NoteSupervisorLimitCleared(ctx, sup.ID, sup.Harness, harness.LimitProvider(sup.Harness)); err != nil {
				return false, err
			}
		}
	}
	stale, err := st.NoteSupervisorLimited(ctx, sup.ID, sup.Harness, harness.LimitProvider(sup.Harness), line, until)
	return !stale, err
}

func wakeDigest(events []state.Event, command string, title func(taskID int64) string) (string, int64) {
	var b strings.Builder
	b.WriteString(wakeHeader)
	var last int64
	for _, e := range events {
		detail := e.Detail
		if e.Kind == "attempt.blocked" {
			ref, rest, _ := strings.Cut(detail, ": ")
			detail = ref + ": its screen waits for a key"
			if strings.HasPrefix(rest, harness.QuestionPrefix) {
				detail = ref + ": its screen shows a question for the operator"
			}
			if state.FirstTurnBlock(e.Detail) {
				detail = ref + ": " + state.FirstTurnNote(command+" attempt read "+ref)
			}
		}
		line := "\n" + e.Kind + " " + oneLine(detail)
		if t := strings.ReplaceAll(oneLine(title(e.TaskID)), `"`, "'"); e.TaskID != 0 && t != "" {
			if r := []rune(t); len(r) > wakeTitleRunes {
				t = string(r[:wakeTitleRunes]) + "…"
			}
			line += " (" + state.TaskRef(e.TaskID) + ` "` + t + `")`
		}
		if b.Len()+len(line) > harness.MaxPromptBytes {
			if last != 0 {
				break
			}
			line = strings.ToValidUTF8(line[:harness.MaxPromptBytes-b.Len()], "")
		}
		b.WriteString(line)
		last = e.Seq
	}
	return b.String(), last
}

var escGap = 300 * time.Millisecond

const wakeTitleRunes = 60

func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(ch rune) rune {
		if unicode.IsControl(ch) {
			return ' '
		}
		return ch
	}, s)), " ")
}

func taskTitles(ctx context.Context, st *state.Store) func(int64) string {
	seen := map[int64]string{}
	return func(id int64) string {
		if id == 0 {
			return ""
		}
		if t, ok := seen[id]; ok {
			return t
		}
		t, err := st.Task(ctx, id)
		if err != nil {
			return ""
		}
		seen[id] = t.Title
		return t.Title
	}
}

func cmdSupervisorForce(r *runner, args []string) error {
	fs := flags("supervisor force")
	expect := fs.String("expect", "", "the supervisor the operator saw; refuse when another one is running")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	return r.withSupervisor(func(ctx context.Context, st *state.Store, c luvus.Client, caps luvus.Capabilities) error {
		n, why, err := r.force(ctx, st, c, caps, *expect)
		if err != nil {
			return err
		}
		var d toon.Doc
		d.Field("typed", strconv.Itoa(n))
		if why != "" {
			d.Field("why", why)
		}
		return r.print(&d)
	})
}

func (r *runner) force(ctx context.Context, st *state.Store, c luvus.Client, caps luvus.Capabilities, expect string) (int, string, error) {
	unlock, _, err := r.supervisorLock(true)
	if err != nil {
		return 0, "", err
	}
	locked := true
	defer func() {
		if locked {
			unlock()
		}
	}()
	sup, err := runningSupervisor(ctx, st)
	if err != nil {
		return 0, "", err
	}
	if err := supervisorOnScreen(sup, expect); err != nil {
		return 0, "", err
	}
	if sup.ServerGeneration != caps.ServerGeneration {
		return 0, "", fmt.Errorf("%w: supervisor %s belongs to an earlier luvus server", state.ErrConflict, state.SupervisorRef(sup.ID))
	}
	if sup.Harness != "claude" {
		return 0, "", fmt.Errorf("%w: force types into Claude Code only; a %s supervisor waits for Luvus to read it as ready", state.ErrInvalid, sup.Harness)
	}
	ag, err := c.Explain(ctx, sup.PaneID)
	if err != nil {
		return 0, "", runtimeErr(err)
	}
	if ag.Status != "blocked" {
		unlock()
		locked = false
		why, err := r.deliver(ctx, st, c, caps, true, expect)
		if why == "" {
			why = "the supervisor is " + ag.Status + ", so Hand delivered normally"
		}
		return 0, why, err
	}
	pending, err := st.PendingSupervisorInputs(ctx)
	if err != nil {
		return 0, "", err
	}
	for i, in := range pending {
		if err := typeIn(ctx, c, sup, in.Body); err != nil {
			if i > 0 {
				err = fmt.Errorf("%w (typed %d of %d queued messages first)", err, i, len(pending))
			}
			return i, "", err
		}
		if err := detached(ctx, func(ctx context.Context) error { return st.DeliverSupervisorInput(ctx, in.ID, true) }); err != nil {
			return i, "", err
		}
	}
	if len(pending) > 0 {
		return len(pending), "", nil
	}
	events, err := wakeEvents(ctx, st, sup.WakeCursor)
	if err != nil {
		return 0, "", err
	}
	if len(events) == 0 {
		return 0, "nothing waits for the supervisor", nil
	}
	digest, last := wakeDigest(events, r.env.command(), taskTitles(ctx, st))
	if err := typeIn(ctx, c, sup, digest); err != nil {
		return 0, "", err
	}
	return 1, "", detached(ctx, func(ctx context.Context) error { return st.AdvanceWakeCursor(ctx, sup.ID, last) })
}

func pressedSince(ctx context.Context, st *state.Store, ref string, after int64) error {
	if after < 0 {
		return nil
	}
	seq, err := st.LastKeys(ctx, ref)
	if err != nil {
		return err
	}
	if seq > after {
		return fmt.Errorf("%w: a key was pressed on %s after this screen was read; nothing was sent; read it again", state.ErrConflict, ref)
	}
	return nil
}

func pressKeys(ctx context.Context, c luvus.Client, pane, terminal, target string, keys []string, revision int64, digest string, again func() error) error {
	err := c.Keys(ctx, pane, keys, revision, terminal)
	if digest == "" || luvus.Code(err) != "content_revision_conflict" {
		return err
	}
	s, rerr := c.Read(ctx, pane, luvus.ScreenLines)
	if rerr != nil || s.TerminalID != terminal || !luvus.Counting(s.Text) {
		return err
	}
	if !luvus.Answerable(s.Text) {
		return fmt.Errorf("%w: the whole question is not on the screen, so --screen cannot answer it and nothing was sent; answer it with `hand attach %s`", state.ErrConflict, target)
	}
	if luvus.ScreenDigest(s.Text) != digest {
		return err
	}
	if err := again(); err != nil {
		return err
	}
	return c.Keys(ctx, pane, keys, s.ContentRevision, terminal)
}

func emptyPrompt(screen string) bool {
	for _, line := range strings.Split(screen, "\n") {
		if strings.TrimSpace(strings.ReplaceAll(line, "\u00a0", " ")) == "❯" {
			return true
		}
	}
	return false
}

func typeIn(ctx context.Context, c luvus.Client, sup state.Supervisor, text string) error {
	keys := make([]string, 0, len(text)+1)
	for _, ch := range text {
		switch ch {
		case '\n':
			keys = append(keys, `\`, "enter")
		case '\t':
			keys = append(keys, " ")
		default:
			keys = append(keys, string(ch))
		}
	}
	keys = append(keys, "enter")
	for range 3 {
		s, err := c.Read(ctx, sup.PaneID, 40)
		if err != nil {
			return runtimeErr(err)
		}
		if s.TerminalID != sup.TerminalID {
			return fmt.Errorf("%w: pane %s no longer holds supervisor %s; nothing was typed", state.ErrConflict, sup.PaneID, state.SupervisorRef(sup.ID))
		}
		if !emptyPrompt(s.Text) {
			return fmt.Errorf("%w: the supervisor's screen shows no empty prompt, so it may really be asking something; answer it with its keys", state.ErrConflict)
		}
		err = c.Keys(ctx, sup.PaneID, keys, s.ContentRevision, sup.TerminalID)
		if luvus.Code(err) != "content_revision_conflict" {
			if err != nil && luvus.Code(err) == "" && !errors.Is(err, luvus.ErrUnreachable) {
				return fmt.Errorf("%w: %w", errKeysUnknown, err)
			}
			if err != nil {
				return runtimeErr(err)
			}
			return nil
		}
	}
	return fmt.Errorf("%w: the supervisor's screen kept changing; nothing was typed; try again", state.ErrConflict)
}

func cmdSupervisorInterrupt(r *runner, args []string) error {
	fs := flags("supervisor interrupt")
	expect := fs.String("expect", "", "the supervisor the operator saw; refuse when another one is running")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	r.noAdopt = true
	return r.withSupervisor(func(ctx context.Context, st *state.Store, c luvus.Client, _ luvus.Capabilities) error {
		// A delivery may hold the lock; Escape must not wait behind it.
		unlock, locked, err := r.supervisorLock(false)
		if err != nil {
			return err
		}
		if locked {
			defer unlock()
		}
		sup, err := runningSupervisor(ctx, st)
		if err != nil {
			return err
		}
		if err := supervisorOnScreen(sup, *expect); err != nil {
			return err
		}
		presses, err := interruptSupervisor(ctx, c, sup, nil)
		if err != nil {
			return err
		}
		var d toon.Doc
		d.Field("supervisor", state.SupervisorRef(sup.ID))
		d.Field("keys", strings.TrimSpace(strings.Repeat("esc ", presses)))
		return r.print(&d)
	})
}

func interruptSupervisor(ctx context.Context, c luvus.Client, sup state.Supervisor, recheck func() error) (int, error) {
	presses := 1
	if sup.Harness == "opencode" {
		presses = 2
	}
	for i := range presses {
		if i > 0 {
			time.Sleep(escGap)
		}
		if err := pressEsc(ctx, c, sup, recheck); err != nil {
			return i, err
		}
	}
	return presses, nil
}

func pressEsc(ctx context.Context, c luvus.Client, sup state.Supervisor, recheck func() error) error {
	for range 3 {
		s, err := c.Read(ctx, sup.PaneID, 1)
		if err != nil {
			return runtimeErr(err)
		}
		if s.TerminalID != sup.TerminalID {
			return fmt.Errorf("%w: pane %s now shows another terminal; nothing more was sent", state.ErrConflict, sup.PaneID)
		}
		if recheck != nil {
			if err := recheck(); err != nil {
				return err
			}
		}
		err = c.Keys(ctx, sup.PaneID, []string{"esc"}, s.ContentRevision, sup.TerminalID)
		if err == nil {
			return nil
		}
		if luvus.Code(err) != "content_revision_conflict" {
			return runtimeErr(err)
		}
	}
	return fmt.Errorf("%w: the screen kept changing; nothing was sent; try again", state.ErrConflict)
}
