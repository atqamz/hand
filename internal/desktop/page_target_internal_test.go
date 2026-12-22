package desktop

import (
	"context"
	"errors"
	"testing"
)

type targetModel struct {
	ReadModel
	task        TaskDetail
	reportErr   bool
	screenErr   bool
	reportReads int
}

func (m *targetModel) Status(context.Context, string) (Status, error) { return Status{}, nil }

func (m *targetModel) Tasks(context.Context, string, bool) (Tasks, error) { return Tasks{}, nil }

func (m *targetModel) Task(context.Context, string, string) (TaskDetail, error) { return m.task, nil }

func (m *targetModel) Timeline(context.Context, string, int) (Timeline, error) {
	return Timeline{}, nil
}

func (m *targetModel) Models(context.Context, string) (Models, error) { return Models{}, nil }

func (m *targetModel) Report(context.Context, string, string) (ReportDetail, error) {
	m.reportReads++
	if m.reportErr {
		return ReportDetail{}, errors.New("the board did not answer")
	}
	return ReportDetail{
		Task:   Task{Ref: "t1"},
		Report: Report{Ref: "r1", Task: "t1", Attempt: "a1"},
	}, nil
}

func targetTask(withReport bool) TaskDetail {
	td := TaskDetail{Task: Task{Ref: "t1"}}
	if withReport {
		td.Unread = []Report{{Ref: "r1", Task: "t1", Attempt: "a1"}}
	}
	return td
}

func targetPoll(m *targetModel) Poll {
	if m.screenErr {
		return Poll{
			StatusRead:   true,
			TasksRead:    true,
			TimelineRead: true,
			ScreenErr:    errors.New("the board did not answer"),
		}
	}
	return Poll{
		StatusRead:   true,
		TasksRead:    true,
		TimelineRead: true,
		ScreenRead:   true,
	}
}

func TestAPageTargetNeverStaysOwedAfterALoad(t *testing.T) {
	ops := []struct {
		name string
		run  func(*App, *targetModel)
	}{
		{"openReport", func(a *App, _ *targetModel) { a.OpenRef("r1") }},
		{"openRef", func(a *App, _ *targetModel) { a.OpenRef("t1") }},
		{"back", func(a *App, _ *targetModel) { a.Back() }},
		{"close", func(a *App, _ *targetModel) { a.CloseViewer() }},
		{"taskPresent", func(a *App, m *targetModel) {
			m.task = targetTask(true)
			a.applyTask(m.task)
		}},
		{"taskAbsent", func(a *App, m *targetModel) {
			m.task = targetTask(false)
			a.applyTask(m.task)
		}},
		{"reportError", func(_ *App, m *targetModel) { m.reportErr = !m.reportErr }},
		{"screenError", func(_ *App, m *targetModel) { m.screenErr = !m.screenErr }},
		{"advance", func(a *App, m *targetModel) {
			a.polled(a.pollGen, a.loadID, a.Fleet.ID, a.Screen, a.Ref,
				pollScreenID(a.Screen, a.Ref), targetPoll(m), nil)
		}},
	}
	const depth = 6
	seqs := 1
	for range depth {
		seqs *= len(ops)
	}
	picked := make([]int, depth)
	for n := range seqs {
		x := n
		for i := depth - 1; i >= 0; i-- {
			picked[i] = x % len(ops)
			x /= len(ops)
		}
		m := &targetModel{task: targetTask(true)}
		a := &App{
			Model:   m,
			Context: context.Background(),
			Fleet:   Fleet{ID: "f1", Name: "golden"},
			Task:    targetTask(true),
		}
		for i, op := range picked {
			ops[op].run(a, m)
			if a.pageTargetNeed == pageTargetOwedAfterLoad {
				names := make([]string, i+1)
				for j, k := range picked[:i+1] {
					names[j] = ops[k].name
				}
				t.Fatalf("the target is stuck owed after a load at %s after %v", ops[op].name, names)
			}
		}
	}
}
