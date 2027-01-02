package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/board"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	runnerpkg "github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

var (
	orderWait = 2 * time.Minute
	orderPoll = 200 * time.Millisecond
)

func startOnRunner(r *runner, name string, taskID int64, spec harness.Spec, prompt []byte, account string, prev state.Attempt) error {
	if account != "" && (harness.AccountVar(spec.Harness) == "" || !state.ValidProjectName(account)) {
		return usageError{"attempt start: --account takes the name of a claude or codex account"}
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	rn, err := st.RunnerNamed(ctx, name)
	if err != nil {
		return err
	}
	switch {
	case rn.OtherBuild(buildID()):
		return fmt.Errorf("%w: runner %s needs update: it runs %s and this host %s; %s", state.ErrConflict, rn.Name, printable(rn.Version), buildID(), state.RunnerUpdate)
	case rn.State == state.RunnerUnreachable:
		return fmt.Errorf("%w: runner %s is unreachable since %s; run `hand runner run` on it, start the task here or on another runner, or `hand runner remove %s` if it is not coming back", state.ErrConflict, rn.Name, r.since(rn.LastSeen), rn.Name)
	case rn.State != state.RunnerConnected:
		return fmt.Errorf("%w: runner %s is %s; run `hand runner run` on it", state.ErrConflict, rn.Name, rn.State)
	}
	task, err := st.Task(ctx, taskID)
	if err != nil {
		return err
	}
	project, err := st.Project(ctx, task.Project)
	if err != nil {
		return err
	}
	var attached, recovery string
	var files []runnerpkg.AttachedFile
	if prev.ID != 0 {
		if recovery, err = r.attemptRecovery(prev.ID); err != nil {
			return err
		}
	}
	if attached, err = r.attachedBlock(taskID); err == nil {
		files, err = r.attachedFiles(ctx, st, taskID)
	}
	if err != nil {
		return err
	}
	rules, err := r.projectRules(taskID)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	footer := ReportFooter(exe)
	if room := harness.BriefBytes(len(footer), len(attached)+len(rules)+len(recovery), harness.BriefHeadroom); len(prompt) > room {
		return fmt.Errorf("%w: attempt start: the brief is %d bytes but only %d are left for it after the report footer, the attached-files block, the project rules and the recovery note", state.ErrInvalid, len(prompt), max(room, 0))
	}
	brief := recovery + string(prompt) + rules
	if err := harness.CheckPrompt(spec.Harness, brief+attached+footer); err != nil {
		return err
	}
	g, err := repoGit(ctx, st, project)
	if err != nil {
		return err
	}
	remote, err := g.Git(ctx, "remote", "get-url", "origin")
	origin := runnerpkg.Origin(remote)
	if err != nil || origin == "" {
		return fmt.Errorf("%w: project %s has no origin remote that a runner could check its checkout against", state.ErrInvalid, project.Name)
	}
	defaults, err := st.AccountDefaults(ctx)
	if err != nil {
		return err
	}
	if err := unknownChoice(defaults, "attempt start", project.Name, spec.Harness, prev); err != nil {
		return err
	}
	var chosen accountChoice
	chosen.name, chosen.source = pickAccount(defaults, project.Name, spec.Harness, account, prev)
	accounts, _ := harness.LoadAccounts(r.env.Getenv)
	chosen.listed = slices.ContainsFunc(accounts, func(a harness.Account) bool { return a.Harness == spec.Harness })
	sent := chosen.name
	if sent == state.DefaultAccount {
		sent = ""
	}
	onRunner, startedAt, err := runnersOwn(ctx, st, prev)
	if err != nil {
		return err
	}
	var order state.Order
	a, err := st.AddAttempt(ctx, state.AttemptSpec{
		TaskID: taskID, Harness: spec.Harness, Model: spec.Model, Effort: spec.Effort, Account: chosen.name, Argv: []string{spec.Harness, brief + attached}, RunnerID: rn.ID, Continues: prev.ID, Started: &order,
		StartBody: func(a state.Attempt) (string, error) {
			b, err := json.Marshal(runnerpkg.StartOrder{Attempt: a.ID, Task: taskID, Project: project.Name, Title: task.Title, Goal: task.Goal,
				Harness: spec.Harness, Model: spec.Model, Effort: spec.Effort, Origin: origin, Brief: brief, Files: files, Account: sent, Continues: onRunner, ContinuesCreatedAt: startedAt})
			return string(b), err
		},
	}, fleet.Worktrees(r.root, r.fleet.ID))
	if err != nil {
		return startedNothing(err)
	}
	fmt.Fprintf(r.env.Stdout, "attempt: %s\nrunner: %s\n", state.AttemptRef(a.ID), rn.Name)
	if a.Continues != 0 {
		fmt.Fprintf(r.env.Stdout, "continues: %s\n", state.AttemptRef(a.Continues))
	}
	if receipt := chosen.receipt(); receipt != "" {
		var d toon.Doc
		d.Field("account", receipt)
		if err := r.print(&d); err != nil {
			return err
		}
	}
	return r.awaitOrder(ctx, st, rn, order)
}

func (r *runner) continued(id int64, onName string) (state.Attempt, string, error) {
	st, err := r.store()
	if err != nil {
		return state.Attempt{}, "", err
	}
	defer st.Close()
	prev, err := st.Attempt(r.ctx(), id)
	if err != nil {
		return prev, "", err
	}
	ref := state.AttemptRef(id)
	if prev.RunnerID == 0 {
		if onName != "" {
			return prev, "", fmt.Errorf("%w: attempt %s ran on this machine and its branch is here; leave out --runner to continue it here", state.ErrInvalid, ref)
		}
		return prev, "", nil
	}
	rn, err := st.Runner(r.ctx(), prev.RunnerID)
	switch {
	case errors.Is(err, state.ErrNotFound):
		return prev, "", fmt.Errorf("%w: the runner of attempt %s was removed, and its branch %s stays on that machine; start a fresh attempt, with `--base origin/%s` if that branch was pushed", state.ErrConflict, ref, prev.Branch, prev.Branch)
	case err != nil:
		return prev, "", err
	case onName != "" && onName != rn.Name:
		return prev, "", fmt.Errorf("%w: attempt %s ran on runner %s and its branch is there; leave out --runner to continue it there", state.ErrInvalid, ref, rn.Name)
	}
	return prev, rn.Name, nil
}

func runnersOwn(ctx context.Context, st *state.Store, prev state.Attempt) (id int64, startedAt string, err error) {
	if prev.ID == 0 {
		return 0, "", nil
	}
	for prev.Status == state.AttemptFailed && prev.Continues != 0 {
		if prev, err = st.Attempt(ctx, prev.Continues); err != nil {
			return 0, "", err
		}
	}
	startedAt, err = st.StartCreatedAt(ctx, prev.RunnerID, prev.ID)
	return prev.ID, startedAt, err
}

func (r *runner) onRunner(kind string, body runnerpkg.AttemptOrder) (done bool, err error) {
	if err := r.needHome(); err != nil {
		return true, err
	}
	st, err := r.store()
	if err != nil {
		return true, err
	}
	defer st.Close()
	ctx := r.ctx()
	a, err := st.Attempt(ctx, body.Attempt)
	if errors.Is(err, state.ErrNotFound) || err == nil && a.RunnerID == 0 {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	ref := state.AttemptRef(a.ID)
	switch {
	case kind == "attempt.clean" && a.Live():
		return true, fmt.Errorf("%w: attempt %s is %s; stop it first", state.ErrConflict, ref, a.Status)
	case kind == "attempt.clean" && a.CleanedAt != "":
		return true, fmt.Errorf("%w: attempt %s is already cleaned", state.ErrConflict, ref)
	case kind == "attempt.stop" && !a.Live(), (kind == "attempt.read" || kind == "attempt.send") && a.Status != state.AttemptRunning:
		return true, fmt.Errorf("%w: attempt %s is %s", state.ErrConflict, ref, a.Status)
	}
	rn, err := st.Runner(ctx, a.RunnerID)
	if errors.Is(err, state.ErrNotFound) {
		return true, r.lostAttempt(ctx, st, kind, a)
	}
	if err != nil {
		return true, err
	}
	if rn.State == state.RunnerUnreachable && kind == "attempt.read" {
		return true, fmt.Errorf("%w: runner %s is unreachable since %s; a read is not queued, because its answer would come too late: try again once it is back", state.ErrConflict, rn.Name, r.since(rn.LastSeen))
	}
	if body.StartCreatedAt, err = st.StartCreatedAt(ctx, rn.ID, a.ID); err != nil {
		return true, err
	}
	b, err := json.Marshal(body)
	if err != nil {
		return true, err
	}
	o, err := st.EnqueueOrder(ctx, rn.ID, kind, string(b))
	if err != nil {
		return true, err
	}
	if now, err := st.Runner(ctx, rn.ID); err == nil && now.State == state.RunnerUnreachable {
		why := "is unreachable since " + r.since(now.LastSeen)
		if now.OtherBuild(buildID()) {
			why = "needs update (" + state.RunnerUpdate + ") and " + why
		}
		return true, fmt.Errorf("%w: held, not delivered: runner %s %s; order %s waits for it and runs once when it is back%s, so do not give it again; an order.failed event says if it then fails", state.ErrConflict, now.Name, why, state.OrderRef(o.ID), expiryNote(o))
	}
	return true, r.awaitOrder(ctx, st, rn, o)
}

func expiryNote(o state.Order) string {
	switch o.Kind {
	case "attempt.start", "attempt.read", "attempt.send":
	case "attempt.clean":
		var body runnerpkg.AttemptOrder
		if json.Unmarshal([]byte(o.Body), &body) != nil || !body.Discard {
			return ""
		}
	default:
		return ""
	}
	return fmt.Sprintf("; after %d hours it is refused instead", int(runnerpkg.OrderExpiry.Hours()))
}

func (r *runner) lostAttempt(ctx context.Context, st *state.Store, kind string, a state.Attempt) error {
	ref := state.AttemptRef(a.ID)
	if kind != "attempt.clean" {
		return fmt.Errorf("%w: the runner of attempt %s was removed; nothing can reach it", state.ErrConflict, ref)
	}
	if _, err := st.CleanLostAttempt(ctx, a.ID); err != nil {
		return err
	}
	var d toon.Doc
	d.Field("cleaned", ref)
	d.Help("its runner was removed, so only this record is cleaned: the worktree and branch " + a.Branch + " stay on that machine")
	return r.print(&d)
}

func (r *runner) since(at string) string {
	return board.Since(at, time.Local, r.env.Now())
}

func (r *runner) awaitOrder(ctx context.Context, st *state.Store, rn state.Runner, o state.Order) error {
	ctx, cancel := context.WithTimeout(ctx, orderWait)
	defer cancel()
	tick := time.NewTicker(orderPoll)
	defer tick.Stop()
	for {
		got, err := st.Order(context.WithoutCancel(ctx), rn.ID, o.ID)
		if errors.Is(err, state.ErrNotFound) {
			return fmt.Errorf("%w: runner %s was removed, and order %s went with it", state.ErrConflict, rn.Name, state.OrderRef(o.ID))
		}
		if err != nil {
			return err
		}
		if got.Answered() {
			var ans runnerpkg.Answer
			if err := json.Unmarshal([]byte(got.Answer), &ans); err != nil {
				return fmt.Errorf("%w: runner %s answered order %s with no readable answer", state.ErrConflict, rn.Name, state.OrderRef(o.ID))
			}
			if _, err := io.WriteString(r.env.Stdout, terminalSafe(ans.Output)); err != nil {
				return err
			}
			if ans.Error != "" {
				return fmt.Errorf("%w: runner %s: %s", state.ErrConflict, rn.Name, strings.TrimSpace(terminalSafe(ans.Error)))
			}
			return nil
		}
		select {
		case <-ctx.Done():
			if now, err := st.Runner(context.WithoutCancel(ctx), rn.ID); err == nil && now.State == state.RunnerUnreachable {
				return fmt.Errorf("%w: runner %s is unreachable since %s; order %s may or may not have arrived; it stays queued and runs once%s, so do not give it again", state.ErrConflict, rn.Name, r.since(now.LastSeen), state.OrderRef(o.ID), expiryNote(o))
			}
			return fmt.Errorf("%w: runner %s has not answered order %s in %s; the order stays queued and runs when the runner takes it%s", state.ErrConflict, rn.Name, state.OrderRef(o.ID), orderWait, expiryNote(o))
		case <-tick.C:
		}
	}
}

func terminalSafe(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = printable(lines[i])
	}
	return strings.Join(lines, "\n")
}
