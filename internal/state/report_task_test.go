package state

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTaskReportLifecycle(t *testing.T) {
	s, _ := openTest(t)
	task := activeTask(t, s)
	ctx := context.Background()
	for _, bad := range [][2]string{{"finished", "x"}, {ReportDone, "  "}, {ReportDone, strings.Repeat("x", MaxReportBytes+1)}} {
		if _, err := s.AddTaskReport(ctx, task.ID, bad[0], bad[1]); !errors.Is(err, ErrInvalid) {
			t.Fatalf("AddTaskReport(%q) err = %v, want ErrInvalid", bad[0], err)
		}
	}
	if _, err := s.AddTaskReport(ctx, 99, ReportDone, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown task err = %v", err)
	}
	if n, _ := s.UnackedReportCount(ctx); n != 0 {
		t.Fatalf("a refused report left %d rows", n)
	}
	r, err := s.AddTaskReport(ctx, task.ID, ReportDone, "Drafted the brief\nsee doc")
	if err != nil || r.ID != 1 || r.TaskID != task.ID || r.AttemptID != 0 || r.Summary() != "Drafted the brief" {
		t.Fatalf("report = %+v, %v", r, err)
	}
	events, _ := s.RecentEvents(ctx, 1)
	if events[0].Kind != "task.reported" || events[0].Detail != "r1 done" || events[0].TaskID != task.ID {
		t.Fatalf("event = %+v", events[0])
	}
	got, err := s.Report(ctx, r.ID)
	if err != nil || got.AttemptID != 0 || got.TaskID != task.ID || got.Body != r.Body {
		t.Fatalf("Report = %+v, %v", got, err)
	}
	if list, _ := s.Reports(ctx, ReportFilter{TaskID: task.ID}, 10); len(list) != 1 || list[0].ID != r.ID {
		t.Fatalf("task reports = %+v", list)
	}
	if list, _ := s.Reports(ctx, ReportFilter{AttemptID: 1}, 10); len(list) != 0 {
		t.Fatalf("attempt reports = %+v", list)
	}
	if list, _ := s.Reports(ctx, ReportFilter{Unacked: true}, 10); len(list) != 1 {
		t.Fatalf("unacked = %+v", list)
	}
	if latest, ok, err := s.LatestReport(ctx, ReportFilter{TaskID: task.ID}); err != nil || !ok || latest.ID != r.ID {
		t.Fatalf("latest = %+v, %v, %v", latest, ok, err)
	}
	if m, err := s.UnackedReportTasks(ctx); err != nil || !m[task.ID] {
		t.Fatalf("unacked tasks = %v, %v", m, err)
	}
	if m, err := s.DoneReportAttempts(ctx, []int64{0, 1}); err != nil || len(m) != 0 {
		t.Fatalf("done attempts = %v, %v", m, err)
	}
	if _, err := s.Transition(ctx, task.ID, StatusDone); !errors.Is(err, ErrConflict) {
		t.Fatalf("done with an unread report err = %v", err)
	}
	acked, err := s.AckReport(ctx, r.ID, "supervisor")
	if err != nil || acked.AttemptID != 0 || acked.AckedBy != "supervisor" {
		t.Fatalf("ack = %+v, %v", acked, err)
	}
	if _, err := s.AckReport(ctx, r.ID, "supervisor"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second ack err = %v", err)
	}
	if _, err := s.Transition(ctx, task.ID, StatusDone); err != nil {
		t.Fatalf("done after ack: %v", err)
	}
	h := &historyDB{t: s}
	if got := refs(h.search(t, HistoryQuery{Q: "brief", Who: "report"})); !slices.Equal(got, []string{"r1"}) {
		t.Fatalf("history finds %v", got)
	}
}

func TestTaskReportIsRefusedOnATaskWithAnAttempt(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	a := runningAttempt(t, s)
	if _, err := s.AddTaskReport(ctx, a.TaskID, ReportDone, "x"); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "a1") {
		t.Fatalf("running attempt err = %v", err)
	}
	if _, err := s.EndAttempt(ctx, a.ID, AttemptExited, "done"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTaskReport(ctx, a.TaskID, ReportDone, "x"); !errors.Is(err, ErrConflict) {
		t.Fatalf("ended attempt err = %v", err)
	}
	if n, _ := s.UnackedReportCount(ctx); n != 0 {
		t.Fatalf("a refused report left %d rows", n)
	}
}

func TestTaskReportIsRefusedOnAClosedTask(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, to string }{{"done", StatusDone}, {"abandoned", StatusAbandoned}} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := openTest(t)
			task := activeTask(t, s)
			if _, err := s.Transition(ctx, task.ID, tc.to); err != nil {
				t.Fatal(err)
			}
			before, err := s.RecentEvents(ctx, 100)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.AddTaskReport(ctx, task.ID, ReportDone, "x"); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "task t1 is "+tc.to) {
				t.Fatalf("AddTaskReport on %s task err = %v", tc.to, err)
			}
			after, err := s.RecentEvents(ctx, 100)
			if err != nil {
				t.Fatal(err)
			}
			if len(after) != len(before) {
				t.Fatalf("a refused report appended %d events", len(after)-len(before))
			}
			if n, _ := s.UnackedReportCount(ctx); n != 0 {
				t.Fatalf("a refused report left %d rows", n)
			}
		})
	}
	s, _ := openTest(t)
	seedProject(t, s)
	inbox, err := s.AddTask(ctx, "hand", "Inbox", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTaskReport(ctx, inbox.ID, ReportProgress, "x"); err != nil {
		t.Fatalf("inbox task err = %v", err)
	}
	if _, err := s.Transition(ctx, inbox.ID, StatusActive); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTaskReport(ctx, inbox.ID, ReportProgress, "x"); err != nil {
		t.Fatalf("active task err = %v", err)
	}
}

func TestTaskReportDoesNotChangeAnAttemptsReport(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	a := runningAttempt(t, s)
	paper, err := s.AddTask(ctx, "hand", "Paperwork", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTaskReport(ctx, paper.ID, ReportDone, "paper"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddReport(ctx, a.ID, ReportDone, "work"); err != nil {
		t.Fatal(err)
	}
	if m, err := s.DoneReportAttempts(ctx, []int64{a.ID}); err != nil || !m[a.ID] || len(m) != 1 {
		t.Fatalf("done attempts = %v, %v", m, err)
	}
	if list, _ := s.Reports(ctx, ReportFilter{AttemptID: a.ID}, 10); len(list) != 1 || list[0].Body != "work" {
		t.Fatalf("attempt reports = %+v", list)
	}
}

func TestAVersion29DatabaseMigratesToReportsWithoutAnAttempt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hand.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{schema}
	stmts = append(stmts, migrations[:1]...)
	stmts = append(stmts,
		`PRAGMA user_version = 29`,
		`INSERT INTO project(name, repo, created_at) VALUES ('hand', '/home/me/hand', '2026-09-26T00:00:00Z')`,
		`INSERT INTO task(id, project, title, goal, status, created_at, updated_at) VALUES (1, 'hand', 'worked', '', 'active', '2026-09-26T00:00:00Z', '2026-09-26T00:00:00Z'), (2, 'hand', 'paper', '', 'active', '2026-09-26T00:00:00Z', '2026-09-26T00:00:00Z')`,
		`INSERT INTO attempt(id, task_id, harness, model, effort, argv, worktree, branch, status, created_at) VALUES (1, 1, 'claude', 'sonnet', 'low', '[]', '/w', 'b', 'exited', '2026-09-26T00:00:00Z')`,
		`INSERT INTO report(id, attempt_id, task_id, status, body, created_at, acked_at, acked_by) VALUES (1, 1, 1, 'done', 'granite shipped', '2026-09-26T00:00:00Z', '2026-09-26T01:00:00Z', 'supervisor'), (2, 1, 1, 'progress', 'basalt halfway', '2026-09-26T00:00:00Z', '', '')`)
	for _, m := range stmts {
		if _, err := db.Exec(m); err != nil {
			t.Fatalf("%.60s: %v", m, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO report(task_id, status, body, created_at) VALUES (2, 'done', 'x', 'y')`); err == nil {
		t.Fatal("a v29 report without an attempt was accepted")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for round := range 2 {
		s, err := Open(path, clock)
		if err != nil {
			t.Fatal(err)
		}
		var v int
		if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != SchemaVersion {
			t.Fatalf("user_version = %d, %v", v, err)
		}
		got, err := s.Reports(ctx, ReportFilter{TaskID: 1}, 10)
		if err != nil || len(got) != 2 || got[0].AttemptID != 1 || got[0].AckedBy != "supervisor" || got[0].Body != "granite shipped" || got[1].AckedAt != "" {
			t.Fatalf("migrated reports = %+v, %v", got, err)
		}
		if round == 0 {
			if _, err := s.AddTaskReport(ctx, 2, ReportDone, "quartz paperwork"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.AddReport(ctx, 1, ReportDone, "late"); !errors.Is(err, ErrConflict) {
				t.Fatalf("exited attempt err = %v", err)
			}
		}
		h := &historyDB{t: s}
		for q, want := range map[string]string{"granite": "r1", "basalt": "r2", "quartz": "r3"} {
			if got := refs(h.search(t, HistoryQuery{Q: q, Who: "report"})); !slices.Equal(got, []string{want}) {
				t.Fatalf("round %d %s finds %v", round, q, got)
			}
		}
		if _, err := s.db.Exec(`INSERT INTO report_fts(report_fts, rank) VALUES ('integrity-check', 1)`); err != nil {
			t.Fatalf("report_fts does not match its rows: %v", err)
		}
		for typ, want := range map[string][]string{
			"index":   {"report_attempt", "report_task", "report_unacked"},
			"trigger": {"report_fts_delete", "report_fts_insert", "report_fts_update"},
		} {
			var names []string
			rows, err := s.db.Query(`SELECT name FROM sqlite_master WHERE type = ? AND tbl_name = 'report' AND name NOT LIKE 'sqlite_%' ORDER BY name`, typ)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var n string
				if err := rows.Scan(&n); err != nil {
					t.Fatal(err)
				}
				names = append(names, n)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
			if !slices.Equal(names, want) {
				t.Fatalf("round %d report %s names = %v, want %v", round, typ, names, want)
			}
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
