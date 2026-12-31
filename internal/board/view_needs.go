package board

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/state"
)

type needsView struct {
	supervisorView
	Waits        []waiting
	Waiting      int
	More         int
	Worst        string
	WorstText    string
	WorstWord    string
	WorstCount   int
	Cleared      string
	Summary      string
	ClearedToday int
	workerSum    uint64
}

var clearedKinds = []string{"decision.answered", "report.acked", "supervisor.keys", "attempt.keys", "attempt.cleaned", "gc.removed"}

func (b *Board) buildNeeds(ctx context.Context, sv supervisorView) (needsView, error) {
	v := needsView{supervisorView: sv}
	counts, err := b.st.CountTasks(ctx)
	if err != nil {
		return v, err
	}
	var waits []waiting
	total := 0
	add := func(w waiting) {
		total++
		w.Title = clip(w.Title, titleRunes)
		waits = append(waits, w)
	}
	if sv.Blocked && sv.Sup != nil {
		title := sv.Hint
		if title == "" {
			title = blockedAsking
		}
		pressed, err := b.st.LastKeys(ctx, state.SupervisorRef(sv.Sup.ID))
		if err != nil {
			return v, err
		}
		w := waiting{Kind: "blocked", Ref: state.SupervisorRef(sv.Sup.ID), Title: title, Hint: sv.Hint, Screen: lastLines(sv.Screen, screenLines), Revision: sv.Revision, Digest: sv.Digest, Pressed: pressed, Sup: sv.Sup, Prompt: blockedPrompt(sv.Screen)}
		if w.Prompt.Headline != "" {
			w.Title = w.Prompt.Headline
		}
		add(w)
	}
	if sv.Limited != "" && sv.Sup != nil {
		add(waiting{Kind: "limited", Ref: state.SupervisorRef(sv.Sup.ID), Title: sv.Limited, Sup: sv.Sup})
	}
	supervised := sv.Sup != nil && sv.Sup.Status == state.AttemptRunning
	liveAttempts, err := b.st.LiveAttempts(ctx)
	if err != nil {
		return v, err
	}
	signals, err := b.signals(ctx, liveAttempts)
	if err != nil {
		return v, err
	}
	workers, err := b.workers(ctx, liveAttempts, signals, supervised, true)
	if err != nil {
		return v, err
	}
	v.workerSum = screenSum(workers)
	for _, w := range workers {
		add(w)
	}
	decisions, err := b.st.OpenDecisions(ctx, 0, maxWaits)
	if err != nil {
		return v, err
	}
	asked, err := b.st.OpenDecisionCount(ctx, 0)
	if err != nil {
		return v, err
	}
	tasks := map[int64]state.Task{}
	task := func(id int64) (state.Task, error) {
		if t, ok := tasks[id]; ok {
			return t, nil
		}
		t, err := b.st.Task(ctx, id)
		tasks[id] = t
		return t, err
	}
	for _, d := range decisions {
		t, err := task(d.TaskID)
		if err != nil {
			return v, err
		}
		add(waiting{Kind: "decision", Ref: state.DecisionRef(d.ID), Title: d.Headline(), Task: t, Decision: &d})
	}
	total += asked - len(decisions)
	failures, err := b.failures(ctx)
	if err != nil {
		return v, err
	}
	for _, w := range failures {
		if w.Next, err = b.failureNext(ctx, sv.Sup, w); err != nil {
			return v, err
		}
		add(w)
	}
	kept, err := b.st.KeptAttempts(ctx)
	if err != nil {
		return v, err
	}
	for _, a := range kept {
		t, err := task(a.TaskID)
		if err != nil {
			return v, err
		}
		add(waiting{Kind: "kept", Ref: state.AttemptRef(a.ID), Title: "Worktree kept: " + a.Kept, Task: t, Attempt: &a})
	}
	silent, err := b.st.SilentRunners(ctx)
	if err != nil {
		return v, err
	}
	for _, rn := range silent {
		w := waiting{Kind: "unreachable", Ref: rn.Runner.Name, Title: SilentRunnerText(rn, b.build(), b.zone(), b.now())}
		if len(rn.Live) > 0 {
			a := rn.Live[0]
			if w.Task, err = task(a.TaskID); err != nil {
				return v, err
			}
			w.Attempt = &a
		}
		add(w)
	}
	if text := b.artifactWarning(); text != "" {
		add(waiting{Kind: "artifacts", Title: text})
	}
	unread, err := b.st.Reports(ctx, state.ReportFilter{Unacked: true, Oldest: true}, maxWaits)
	if err != nil {
		return v, err
	}
	unacked, err := b.st.UnackedReportCount(ctx)
	if err != nil {
		return v, err
	}
	for _, r := range unread {
		t, err := task(r.TaskID)
		if err != nil {
			return v, err
		}
		_, rest, _ := strings.Cut(strings.TrimSpace(r.Body), "\n")
		excerpt, cut := excerptOf(rest)
		add(waiting{Kind: "report", Ref: state.ReportRef(r.ID), Title: markers.Replace(r.Summary()), Task: t, Report: &r, Excerpt: excerpt, Cut: cut})
	}
	total += unacked - len(unread)
	resume := sv.Sup != nil && (sv.Sup.Session != "" && (sv.Sup.Status == state.AttemptInterrupted || sv.Sup.Status == state.AttemptExited) || sv.Sup.Status == state.AttemptFailed && sv.Sup.ResumeHold != "" && sv.Resumable)
	if resume {
		title := "The supervisor stopped unexpectedly"
		if sv.Sup.ResumeHold != "" {
			title = "The supervisor is held: it " + sv.Sup.ResumeHold
		}
		add(waiting{Kind: "resume", Ref: state.SupervisorRef(sv.Sup.ID), Title: title, Sup: sv.Sup})
	}
	if !supervised && !resume {
		waitsOnOne := len(liveAttempts) > 0 || sv.Pending > 0
		if !waitsOnOne {
			cursor := int64(0)
			if sv.Sup != nil {
				cursor = sv.Sup.WakeCursor
			}
			answered, err := b.st.EventsAfter(ctx, cursor, []string{"decision.answered"}, 1)
			if err != nil {
				return v, err
			}
			waitsOnOne = len(answered) > 0
		}
		if waitsOnOne {
			add(waiting{Kind: "nosup", Title: "Work is waiting for a supervisor"})
		}
	}
	if supervised && !sv.Sup.Switching() && sv.Pending == 0 && (sv.Agent == "idle" || sv.Agent == "done") && sv.Limited == "" && sv.Stale == "" {
		u, err := b.st.Unwatched(ctx, true)
		if err != nil {
			return v, err
		}
		if u.Stalls > 0 {
			tasks := strconv.Itoa(len(u.Tasks)) + " active task"
			if len(u.Tasks) != 1 {
				tasks += "s"
			}
			add(waiting{Kind: "stalled", Ref: state.SupervisorRef(sv.Sup.ID), Title: "Supervisor idle for " + u.IdleFor() + " with " + tasks + " and no working attempt", Sup: sv.Sup})
		}
	}
	now := b.now()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if v.ClearedToday, err = b.st.CountEventsOf(ctx, clearedKinds, midnight); err != nil {
		return v, err
	}
	if len(waits) == 0 {
		cleared, err := b.st.RecentEventsOf(ctx, clearedKinds, 1)
		if err != nil {
			return v, err
		}
		if len(cleared) > 0 {
			v.Cleared = cleared[0].At
		}
		var parts []string
		if n := len(liveAttempts); n > 0 {
			parts = append(parts, strconv.Itoa(n)+" running")
		}
		if n := counts[state.StatusInbox]; n > 0 {
			parts = append(parts, strconv.Itoa(n)+" inbox")
		}
		v.Summary = strings.Join(parts, " · ")
	}
	slices.SortStableFunc(waits, func(x, y waiting) int { return x.Rank() - y.Rank() })
	v.WorstCount = total
	if len(waits) > 0 {
		v.Worst, v.WorstText, v.WorstWord = waits[0].Kind, strings.TrimSpace(waits[0].Ref+" "+waits[0].Title), "waiting"
		if waits[0].Tone() == "fail" {
			n := 0
			for _, w := range waits {
				if w.Word() == waits[0].Word() {
					n++
				}
			}
			v.WorstWord, v.WorstCount = strings.ToLower(waits[0].Word()), n
		}
	}
	if i := slices.IndexFunc(waits, func(w waiting) bool { return w.Kind == "nosup" }); i >= maxWaits {
		waits[maxWaits-1] = waits[i]
	}
	waits = waits[:min(len(waits), maxWaits)]
	v.Waits, v.More, v.Waiting = waits, total-len(waits), total
	return v, nil
}

func (b *Board) failureNext(ctx context.Context, sup *state.Supervisor, w waiting) (string, error) {
	base := "No worker runs for " + state.TaskRef(w.Task.ID) + "."
	if sup == nil {
		return base + " No supervisor is running.", nil
	}
	ref := state.SupervisorRef(sup.ID)
	end, ok, err := b.st.AttemptEndEvent(ctx, w.Attempt.ID)
	if err != nil {
		return "", err
	}
	told, toldOK := "", false
	if ok {
		if told, toldOK, err = b.wakeTold(ctx, end.Seq, sup); err != nil {
			return "", err
		}
	}
	switch {
	case !sup.Live() && !toldOK:
		return base + " No supervisor is running.", nil
	case !sup.Live():
		return base + " " + ref + " was told at " + Since(told, b.zone(), b.now()) + " and is not running.", nil
	case !toldOK:
		return base + " " + ref + " has not been told yet.", nil
	}
	return base + " " + ref + " was told at " + Since(told, b.zone(), b.now()) + " and has not started another one.", nil
}

func (b *Board) wakeTold(ctx context.Context, seq int64, sup *state.Supervisor) (string, bool, error) {
	after := seq
	for {
		events, err := b.st.EventsAfter(ctx, after, []string{"supervisor.delivered"}, 100)
		if err != nil {
			return "", false, err
		}
		for _, e := range events {
			rest, ok := strings.CutPrefix(e.Detail, "wake to ")
			if !ok {
				continue
			}
			toText, fromText, ok := strings.Cut(rest, " after ")
			if !ok {
				continue
			}
			to, toErr := strconv.ParseInt(toText, 10, 64)
			from, fromErr := strconv.ParseInt(fromText, 10, 64)
			if toErr != nil || fromErr != nil || !(from < seq && seq <= to) {
				continue
			}
			if sup != nil && parse(e.At).Before(parse(sup.CreatedAt)) {
				continue
			}
			return e.At, true, nil
		}
		if len(events) < 100 {
			return "", false, nil
		}
		after = events[len(events)-1].Seq
	}
}

func Since(at string, z *time.Location, now time.Time) string {
	t := parse(at).In(z)
	if t.Format(time.DateOnly) == now.In(z).Format(time.DateOnly) {
		return t.Format("15:04")
	}
	return t.Format("2006-01-02 15:04")
}

func SilentRunnerText(r state.SilentRunner, build string, z *time.Location, now time.Time) string {
	what := " unreachable since "
	if r.Runner.OtherBuild(build) {
		what = " needs update, not heard since "
	}
	text := "Runner " + r.Runner.Name + what + Since(r.Runner.LastSeen, z, now)
	var refs []string
	for _, a := range r.Live {
		refs = append(refs, state.AttemptRef(a.ID))
	}
	switch len(refs) {
	case 0:
	case 1:
		text += "; " + refs[0] + " is not ended"
	default:
		text += "; " + strings.Join(refs, ", ") + " are not ended"
	}
	switch n := len(r.Orders); n {
	case 0:
	case 1:
		text += "; 1 order held"
	default:
		text += "; " + strconv.Itoa(n) + " orders held"
	}
	return text
}
