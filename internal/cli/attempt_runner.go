package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/harness"
	runnerpkg "github.com/atqamz/hand/internal/runner"
	"github.com/atqamz/hand/internal/state"
)

var (
	orderWait = 2 * time.Minute
	orderPoll = 200 * time.Millisecond
)

func startOnRunner(r *runner, name string, taskID int64, spec harness.Spec, prompt []byte) error {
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
	case rn.State != state.RunnerConnected:
		return fmt.Errorf("%w: runner %s is %s; run `hand runner run` on it", state.ErrConflict, rn.Name, rn.State)
	case rn.Version != buildID():
		return fmt.Errorf("%w: runner %s needs update: it runs %s and this host %s; run `hand update` on the older of the two", state.ErrConflict, rn.Name, rn.Version, buildID())
	}
	task, err := st.Task(ctx, taskID)
	if err != nil {
		return err
	}
	project, err := st.Project(ctx, task.Project)
	if err != nil {
		return err
	}
	attached, err := r.attachedBlock(taskID)
	if err != nil {
		return err
	}
	if attached != "" {
		return fmt.Errorf("%w: task %s has attached files, which a runner cannot read; start it here, or put what the worker needs in the brief", state.ErrInvalid, state.TaskRef(taskID))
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
	if room := harness.BriefBytes(len(footer), len(rules), harness.BriefHeadroom); len(prompt) > room {
		return fmt.Errorf("%w: attempt start: the brief is %d bytes but only %d are left for it after the report footer and the project rules", state.ErrInvalid, len(prompt), max(room, 0))
	}
	brief := string(prompt) + rules
	if err := harness.CheckPrompt(spec.Harness, brief+footer); err != nil {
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
	var order state.Order
	a, err := st.AddAttempt(ctx, state.AttemptSpec{
		TaskID: taskID, Harness: spec.Harness, Model: spec.Model, Effort: spec.Effort, Argv: []string{spec.Harness, brief}, RunnerID: rn.ID, Started: &order,
		StartBody: func(a state.Attempt) (string, error) {
			b, err := json.Marshal(runnerpkg.StartOrder{Attempt: a.ID, Task: taskID, Project: project.Name, Title: task.Title, Goal: task.Goal,
				Harness: spec.Harness, Model: spec.Model, Effort: spec.Effort, Origin: origin, Brief: brief})
			return string(b), err
		},
	}, fleet.Worktrees(r.root, r.fleet.ID))
	if err != nil {
		return err
	}
	fmt.Fprintf(r.env.Stdout, "attempt: %s\nrunner: %s\n", state.AttemptRef(a.ID), rn.Name)
	return r.awaitOrder(ctx, st, rn, order)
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
	if err != nil {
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
	return true, r.awaitOrder(ctx, st, rn, o)
}

func (r *runner) awaitOrder(ctx context.Context, st *state.Store, rn state.Runner, o state.Order) error {
	ctx, cancel := context.WithTimeout(ctx, orderWait)
	defer cancel()
	tick := time.NewTicker(orderPoll)
	defer tick.Stop()
	for {
		got, err := st.Order(context.WithoutCancel(ctx), rn.ID, o.ID)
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
			return fmt.Errorf("%w: runner %s has not answered order %s in %s; the order stays queued and runs when the runner takes it", state.ErrConflict, rn.Name, state.OrderRef(o.ID), orderWait)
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
