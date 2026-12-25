package board

import (
	"context"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/state"
)

type taskView struct {
	Card        card
	Pill        string
	Attempts    []check
	Children    []check
	Decisions   []state.Decision
	Unread      []state.Report
	Reports     []state.Report
	MoreReports bool
	Events      []state.Event
	MoreEvents  bool
}

func (b *Board) buildTask(ctx context.Context, t state.Task) (taskView, error) {
	c, err := b.card(ctx, t, 50)
	if err != nil {
		return taskView{}, err
	}
	reports, err := b.st.Reports(ctx, state.ReportFilter{TaskID: t.ID}, historyLimit+1)
	if err != nil {
		return taskView{}, err
	}
	unread, err := b.st.Reports(ctx, state.ReportFilter{TaskID: t.ID, Unacked: true}, maxCards)
	if err != nil {
		return taskView{}, err
	}
	v := taskView{Card: c, Pill: taskPill[t.Status], Unread: unread}
	v.MoreReports = len(reports) > historyLimit
	if v.MoreReports {
		reports = reports[1:]
	}
	slices.Reverse(reports)
	v.Reports = reports
	events, err := b.st.TaskEvents(ctx, t.ID, historyLimit+1)
	if err != nil {
		return taskView{}, err
	}
	v.MoreEvents = len(events) > historyLimit
	if v.MoreEvents {
		events = events[1:]
	}
	slices.Reverse(events)
	v.Events = events
	ids := make([]int64, 0, len(c.Attempts))
	for _, a := range c.Attempts {
		ids = append(ids, a.ID)
	}
	done, err := b.st.DoneReportAttempts(ctx, ids)
	if err != nil {
		return taskView{}, err
	}
	rows := make([]check, 0, len(c.Attempts))
	for _, a := range c.Attempts {
		rows = append(rows, check{Task: t, Attempt: &a, State: attemptState(a, done)})
	}
	v.Attempts = rows
	v.Decisions, err = b.st.Decisions(ctx, t.ID, historyLimit)
	if err != nil {
		return taskView{}, err
	}
	kids, err := b.st.Children(ctx, t.ID)
	if err != nil || len(kids) == 0 {
		return v, err
	}
	f, err := b.facts(ctx, kids)
	if err != nil {
		return taskView{}, err
	}
	subs, err := b.st.ChildCounts(ctx)
	if err != nil {
		return taskView{}, err
	}
	for _, k := range kids {
		c := f.check(k)
		c.Subs = subs[k.ID]
		v.Children = append(v.Children, c)
	}
	return v, nil
}

type attemptView struct {
	Attempt     state.Attempt
	ModelNote   string
	Task        state.Task
	State       string
	Brief       string
	Reports     []state.Report
	MoreReports bool
	Events      []state.Event
	MoreEvents  bool
	Delivered   []Deliverable
	Duration    string
	Transcript  workerView
	Doing       *workerDoing
}

type attemptLive struct {
	Reports     []state.Report
	MoreReports bool
	Delivered   []Deliverable
	Duration    string
	Transcript  workerView
	Doing       *workerDoing
	Dirty       *APIDirty
}

func (b *Board) attemptLive(ctx context.Context, a state.Attempt) (attemptLive, error) {
	reports, err := b.st.Reports(ctx, state.ReportFilter{AttemptID: a.ID}, historyLimit+1)
	if err != nil {
		return attemptLive{}, err
	}
	moreReports := len(reports) > historyLimit
	if moreReports {
		reports = reports[1:]
	}
	slices.Reverse(reports)
	end := b.now()
	if a.EndedAt != "" {
		end = parse(a.EndedAt)
	}
	live := attemptLive{
		Reports: reports, MoreReports: moreReports, Delivered: b.linked(Newest(reports, nil)),
		Duration: elapsed(end.Sub(parse(a.CreatedAt))), Transcript: b.workerTurns(ctx, a), Doing: b.workerDoing(ctx, a),
	}
	if b.o.Dirty != nil && a.Kept != "" && a.CleanedAt == "" && !a.Live() {
		if lines, err := b.o.Dirty(ctx, a.ID); err == nil {
			live.Dirty = apiDirty(lines)
		}
	}
	return live, nil
}

func (b *Board) buildAttempt(ctx context.Context, a state.Attempt, live attemptLive) (attemptView, error) {
	t, err := b.st.Task(ctx, a.TaskID)
	if err != nil {
		return attemptView{}, err
	}
	events, moreEvents, err := b.st.AttemptEvents(ctx, a.TaskID, a.ID, historyLimit)
	if err != nil {
		return attemptView{}, err
	}
	self := state.AttemptRef(a.ID)
	for i := range events {
		if events[i].Detail == self {
			events[i].Detail = ""
		}
		events[i].Detail = strings.TrimPrefix(events[i].Detail, self+": ")
	}
	done, err := b.st.DoneReportAttempts(ctx, []int64{a.ID})
	if err != nil {
		return attemptView{}, err
	}
	var brief string
	if n := len(a.Argv); n > 1 {
		brief = a.Argv[n-1]
	}
	note, err := b.st.ModelNote(ctx, state.AttemptRef(a.ID), a.Model, a.Effort)
	if err != nil {
		return attemptView{}, err
	}
	return attemptView{
		Attempt: a, ModelNote: note, Task: t, State: attemptState(a, done),
		Brief: brief, Reports: live.Reports, MoreReports: live.MoreReports, Events: events, MoreEvents: moreEvents,
		Delivered: live.Delivered, Duration: live.Duration,
		Transcript: live.Transcript, Doing: live.Doing,
	}, nil
}

type decisionView struct {
	Decision state.Decision
	Task     state.Task
	Pill     string
}

func (b *Board) buildDecision(ctx context.Context, id int64) (decisionView, error) {
	d, err := b.st.Decision(ctx, id)
	if err != nil {
		return decisionView{}, err
	}
	t, err := b.st.Task(ctx, d.TaskID)
	if err != nil {
		return decisionView{}, err
	}
	return decisionView{Decision: d, Task: t, Pill: decisionPill[d.Status]}, nil
}
