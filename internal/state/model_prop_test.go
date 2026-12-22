package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	modelTasks     = 3
	modelMaxOps    = 40
	modelKinds     = 8
	modelBody      = "work"
	modelPathBody  = "Delivered: /srv/reports/a.md"
	modelDelivered = "https://example.com/pr/1"
)

type modelAttempt struct {
	task   int
	status string
}

type modelReport struct {
	task        int
	acked, path bool
}

type stateModel struct {
	tasks    []string
	attempts []modelAttempt
	reports  []modelReport
}

func (m stateModel) String() string {
	var rows []string
	for i, status := range m.tasks {
		rows = append(rows, fmt.Sprintf("t%d %s", i+1, status))
	}
	for i, a := range m.attempts {
		rows = append(rows, fmt.Sprintf("a%d of t%d %s", i+1, a.task+1, a.status))
	}
	for i, r := range m.reports {
		rows = append(rows, fmt.Sprintf("r%d of t%d acked=%t path=%t", i+1, r.task+1, r.acked, r.path))
	}
	return "[" + strings.Join(rows, ", ") + "]"
}

func (m *stateModel) live(task int) int {
	n := 0
	for _, a := range m.attempts {
		if a.task == task && (a.status == AttemptLaunching || a.status == AttemptRunning) {
			n++
		}
	}
	return n
}

func (m *stateModel) unread(task int) bool {
	return slices.ContainsFunc(m.reports, func(r modelReport) bool { return r.task == task && !r.acked })
}

func (m *stateModel) newestNamesPath(task int) bool {
	for _, r := range slices.Backward(m.reports) {
		if r.task == task {
			return r.path
		}
	}
	return false
}

func (m *stateModel) move(ctx context.Context, s *Store, task, variant int) (string, error, error) {
	to := []string{StatusDone, StatusAbandoned, StatusInbox, StatusActive}[variant%4]
	option := variant / 4 % 3
	opts := []TransitionOpts{{}, {NoDelivery: true}, {Delivered: []string{modelDelivered}}}[option]
	var want error
	switch {
	case option == 2 && to != StatusDone:
		want = ErrInvalid
	case task >= len(m.tasks):
		want = ErrNotFound
	case !(m.tasks[task] == StatusInbox && (to == StatusActive || to == StatusAbandoned) || m.tasks[task] == StatusActive && to != StatusActive):
		want = ErrConflict
	case to != StatusActive && m.live(task) > 0:
		want = ErrConflict
	case to == StatusDone && (m.unread(task) || option == 0 && m.newestNamesPath(task)):
		want = ErrConflict
	}
	_, got := s.Transition(ctx, int64(task+1), to, opts)
	if want == nil {
		m.tasks[task] = to
	}
	return fmt.Sprintf("task t%d becomes %s %+v", task+1, to, opts), want, got
}

func (m *stateModel) start(ctx context.Context, s *Store, task int) (string, error, error) {
	var want error
	switch {
	case task >= len(m.tasks):
		want = ErrNotFound
	case m.tasks[task] != StatusActive || m.live(task) > 0:
		want = ErrConflict
	}
	_, got := s.AddAttempt(ctx, AttemptSpec{TaskID: int64(task + 1), Harness: "claude", Argv: []string{"claude"}}, "/w")
	if want == nil {
		m.attempts = append(m.attempts, modelAttempt{task, AttemptLaunching})
	}
	return fmt.Sprintf("start an attempt on t%d", task+1), want, got
}

func (m *stateModel) running(ctx context.Context, s *Store, at int) (string, error, error) {
	var want error
	switch {
	case at >= len(m.attempts):
		want = ErrNotFound
	case m.attempts[at].status != AttemptLaunching:
		want = ErrConflict
	}
	_, got := s.AttemptRunning(ctx, int64(at+1), Terminal{PaneID: "p"})
	if want == nil {
		m.attempts[at].status = AttemptRunning
	}
	return fmt.Sprintf("a%d is running", at+1), want, got
}

func (m *stateModel) end(ctx context.Context, s *Store, at, variant int) (string, error, error) {
	to := []string{AttemptFailed, AttemptExited, AttemptStopped, AttemptInterrupted}[variant%4]
	var want error
	switch {
	case at >= len(m.attempts):
		want = ErrNotFound
	case !(m.attempts[at].status == AttemptLaunching && to == AttemptFailed || m.attempts[at].status == AttemptRunning && to != AttemptFailed):
		want = ErrConflict
	}
	_, got := s.EndAttempt(ctx, int64(at+1), to, "why")
	if want == nil {
		m.attempts[at].status = to
	}
	return fmt.Sprintf("a%d becomes %s", at+1, to), want, got
}

func modelReportInput(variant int) (status, body string, path bool) {
	status = []string{ReportProgress, ReportDone, ReportStuck}[variant%3]
	if path = variant/3%2 == 1; path {
		return status, modelPathBody, path
	}
	return status, modelBody, path
}

func (m *stateModel) report(ctx context.Context, s *Store, at, variant int) (string, error, error) {
	status, body, path := modelReportInput(variant)
	var want error
	switch {
	case at >= len(m.attempts):
		want = ErrNotFound
	case m.attempts[at].status != AttemptRunning:
		want = ErrConflict
	}
	_, got := s.AddReportNext(ctx, int64(at+1), status, body, "", time.Time{})
	if want == nil {
		m.reports = append(m.reports, modelReport{task: m.attempts[at].task, path: path})
	}
	return fmt.Sprintf("a%d reports %s %q", at+1, status, body), want, got
}

func (m *stateModel) taskReport(ctx context.Context, s *Store, task, variant int) (string, error, error) {
	status, body, path := modelReportInput(variant)
	var want error
	switch {
	case task >= len(m.tasks):
		want = ErrNotFound
	case m.tasks[task] == StatusDone || m.tasks[task] == StatusAbandoned || slices.ContainsFunc(m.attempts, func(a modelAttempt) bool { return a.task == task }):
		want = ErrConflict
	}
	_, got := s.AddTaskReport(ctx, int64(task+1), status, body)
	if want == nil {
		m.reports = append(m.reports, modelReport{task: task, path: path})
	}
	return fmt.Sprintf("t%d takes a task report %s %q", task+1, status, body), want, got
}

func (m *stateModel) ack(ctx context.Context, s *Store, rep int) (string, error, error) {
	var want error
	switch {
	case rep >= len(m.reports):
		want = ErrNotFound
	case m.reports[rep].acked:
		want = ErrConflict
	}
	_, got := s.AckReport(ctx, int64(rep+1), "supervisor")
	if want == nil {
		m.reports[rep].acked = true
	}
	return fmt.Sprintf("ack r%d", rep+1), want, got
}

func (m *stateModel) apply(ctx context.Context, s *Store, kind, target, variant int) (string, error, error) {
	switch kind {
	case 0:
		if len(m.tasks) == modelTasks {
			return "", nil, nil
		}
		_, got := s.AddTask(ctx, "hand", "a task", "")
		m.tasks = append(m.tasks, StatusInbox)
		return fmt.Sprintf("add t%d", len(m.tasks)), nil, got
	case 1:
		return m.move(ctx, s, target%(len(m.tasks)+1), variant)
	case 2:
		return m.start(ctx, s, target%(len(m.tasks)+1))
	case 3:
		return m.running(ctx, s, target%(len(m.attempts)+1))
	case 4:
		return m.end(ctx, s, target%(len(m.attempts)+1), variant)
	case 5:
		return m.report(ctx, s, target%(len(m.attempts)+1), variant)
	case 6:
		return m.taskReport(ctx, s, target%(len(m.tasks)+1), variant)
	case 7:
		return m.ack(ctx, s, target%(len(m.reports)+1))
	case modelKinds:
	}
	return fmt.Sprintf("operation kind %d", kind), nil, errors.New("no case handles it")
}

func readModel(ctx context.Context, s *Store) (stateModel, error) {
	var m stateModel
	tasks, err := s.Tasks(ctx, nil, modelMaxOps)
	if err != nil {
		return m, err
	}
	attempts, err := s.AllAttempts(ctx)
	if err != nil {
		return m, err
	}
	reports, err := s.Reports(ctx, ReportFilter{}, modelMaxOps)
	if err != nil {
		return m, err
	}
	for _, t := range tasks {
		m.tasks = append(m.tasks, t.Status)
	}
	for _, a := range attempts {
		m.attempts = append(m.attempts, modelAttempt{int(a.TaskID - 1), a.Status})
	}
	for _, r := range reports {
		m.reports = append(m.reports, modelReport{int(r.TaskID - 1), r.AckedAt != "", r.Body == modelPathBody})
	}
	return m, nil
}

func (m *stateModel) check(got stateModel) error {
	for task, status := range got.tasks {
		switch live := got.live(task); {
		case live > 1:
			return fmt.Errorf("t%d has %d live attempts", task+1, live)
		case status == StatusDone && live > 0:
			return fmt.Errorf("t%d is done with a live attempt", task+1)
		case status == StatusDone && got.unread(task):
			return fmt.Errorf("t%d is done with an unread report", task+1)
		}
	}
	if !slices.Equal(got.tasks, m.tasks) || !slices.Equal(got.attempts, m.attempts) || !slices.Equal(got.reports, m.reports) {
		return fmt.Errorf("the store holds %s, the model %s", got, *m)
	}
	return nil
}

func rowCountQuery(ctx context.Context, s *Store) (string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var counts []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return "", err
		}
		counts = append(counts, fmt.Sprintf(`'%[1]s', (SELECT count(*) FROM "%[1]s")`, name))
	}
	return `SELECT json_object(` + strings.Join(counts, ", ") + `)`, rows.Err()
}

func modelTemplate(f *testing.F) []byte {
	f.Helper()
	ctx := context.Background()
	dir := f.TempDir()
	path := filepath.Join(dir, "hand.db")
	s, err := Open(path, clock)
	if err != nil {
		f.Fatal(err)
	}
	if _, err := s.CreateFleet(ctx, "fleet"); err != nil {
		f.Fatal(err)
	}
	if _, err := s.AddProject(ctx, "hand", dir, ""); err != nil {
		f.Fatal(err)
	}
	if err := s.Close(); err != nil {
		f.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		f.Fatal(err)
	}
	return data
}

func FuzzStateModel(f *testing.F) {
	template := modelTemplate(f)
	f.Fuzz(func(t *testing.T, ops []byte) {
		ctx := context.Background()
		path := filepath.Join(t.TempDir(), "hand.db")
		if err := os.WriteFile(path, template, 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := Open(path, clock)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		s.db.SetMaxOpenConns(1)
		if _, err := s.db.ExecContext(ctx, `PRAGMA synchronous = OFF`); err != nil {
			t.Fatal(err)
		}
		query, err := rowCountQuery(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		counts, err := s.db.PrepareContext(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		defer counts.Close()
		snapshot := func() (seq int64, rows string) {
			seq, err := s.LastEventSeq(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := counts.QueryRowContext(ctx).Scan(&rows); err != nil {
				t.Fatal(err)
			}
			return seq, rows
		}
		var m stateModel
		seq, rows := snapshot()
		for i := 0; i < modelMaxOps && len(ops) >= 3; i, ops = i+1, ops[3:] {
			what, want, got := m.apply(ctx, s, int(ops[0]-'0')%modelKinds, int(ops[1]-'0'), int(ops[2]-'0'))
			if what == "" {
				continue
			}
			t.Logf("%d: %s: %v", i+1, what, got)
			if !errors.Is(got, want) {
				t.Fatalf("got %v, the model wants %v", got, want)
			}
			nextSeq, nextRows := snapshot()
			switch {
			case want == nil && nextSeq <= seq:
				t.Fatalf("an accepted change moved the event cursor from %d to %d", seq, nextSeq)
			case want != nil && (nextSeq != seq || nextRows != rows):
				t.Fatalf("a refused change moved the cursor from %d to %d, rows %s to %s", seq, nextSeq, rows, nextRows)
			}
			seq, rows = nextSeq, nextRows
			held, err := readModel(ctx, s)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.check(held); err != nil {
				t.Fatal(err)
			}
		}
	})
}
