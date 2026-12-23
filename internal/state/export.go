package state

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type ExportCounts struct {
	Tasks     int64 `json:"tasks"`
	Attempts  int64 `json:"attempts"`
	Decisions int64 `json:"decisions"`
	Reports   int64 `json:"reports"`
	Messages  int64 `json:"messages"`
	Replies   int64 `json:"replies"`
	Timers    int64 `json:"timers"`
	Events    int64 `json:"events"`
}

type ExportResult struct {
	FleetID   string
	FleetName string
	Counts    ExportCounts
}

type exportPlan struct {
	Revision  int    `json:"revision"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

type exportTask struct {
	Ref          string           `json:"ref"`
	Project      string           `json:"project"`
	Title        string           `json:"title"`
	Goal         string           `json:"goal"`
	Status       string           `json:"status"`
	Parent       string           `json:"parent"`
	CreatedAt    string           `json:"created_at"`
	UpdatedAt    string           `json:"updated_at"`
	FinishedAt   string           `json:"finished_at"`
	FormerTitles []string         `json:"former_titles"`
	Plans        []exportPlan     `json:"plans"`
	Files        []exportTaskFile `json:"files"`
}

type exportTaskFile struct {
	Name    string `json:"name"`
	AddedAt string `json:"added_at"`
}

type exportAttempt struct {
	Ref       string   `json:"ref"`
	Task      string   `json:"task"`
	Continues string   `json:"continues"`
	Harness   string   `json:"harness"`
	Model     string   `json:"model"`
	Effort    string   `json:"effort"`
	Argv      []string `json:"argv"`
	Worktree  string   `json:"worktree"`
	Branch    string   `json:"branch"`
	Reader    bool     `json:"reader"`
	Status    string   `json:"status"`
	Reason    string   `json:"reason"`
	CreatedAt string   `json:"created_at"`
	EndedAt   string   `json:"ended_at"`
	CleanedAt string   `json:"cleaned_at"`
	Kept      string   `json:"kept"`
}

type exportDecision struct {
	Ref        string `json:"ref"`
	Task       string `json:"task"`
	Question   string `json:"question"`
	Status     string `json:"status"`
	Answer     string `json:"answer"`
	AnsweredBy string `json:"answered_by"`
	CreatedAt  string `json:"created_at"`
	ClosedAt   string `json:"closed_at"`
	PRURL      string `json:"pr_url,omitempty"`
	PRHead     string `json:"pr_head,omitempty"`
	PRChecks   string `json:"pr_checks,omitempty"`
	PRApprove  string `json:"pr_approve,omitempty"`
	PROverride bool   `json:"pr_override,omitempty"`
	Multi      bool   `json:"multi,omitempty"`
}

type exportReport struct {
	Ref       string `json:"ref"`
	Task      string `json:"task"`
	Attempt   string `json:"attempt"`
	Status    string `json:"status"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	AckedAt   string `json:"acked_at"`
	AckedBy   string `json:"acked_by"`
}

type exportMessage struct {
	Ref          string `json:"ref"`
	Body         string `json:"body"`
	Status       string `json:"status"`
	CreatedAt    string `json:"created_at"`
	DeliveredAt  string `json:"delivered_at"`
	AnsweredAt   string `json:"answered_at"`
	Reason       string `json:"reason"`
	ReasonDetail string `json:"reason_detail"`
}

type exportReply struct {
	Ref     string `json:"ref"`
	Session string `json:"session"`
	At      string `json:"at"`
	N       int    `json:"n"`
	Body    string `json:"body"`
}

type exportTimer struct {
	Ref       string `json:"ref"`
	DueAt     string `json:"due_at"`
	Every     int64  `json:"every"`
	Task      string `json:"task"`
	Note      string `json:"note"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	EndedAt   string `json:"ended_at"`
	Waits     bool   `json:"waits"`
}

type exportEvent struct {
	Seq    int64  `json:"seq"`
	At     string `json:"at"`
	Kind   string `json:"kind"`
	Task   string `json:"task"`
	Detail string `json:"detail"`
}

func OpenExport(path string) (*Store, error) {
	mode := "mode=ro"
	_, werr := os.Stat(path + "-wal")
	_, serr := os.Stat(path + "-shm")
	if errors.Is(werr, fs.ErrNotExist) && errors.Is(serr, fs.ErrNotExist) {
		mode = "mode=ro&immutable=1"
	}
	s, err := openRead(path, mode)
	if err != nil {
		return nil, err
	}
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("%w: %s: %v", ErrInvalid, path, err)
	}
	if v != SchemaVersion {
		_ = s.Close()
		return nil, fmt.Errorf("%w: %s has schema %d, not the current %d; run a hand command that opens this fleet once to migrate it", ErrInvalid, path, v, SchemaVersion)
	}
	return s, nil
}

func (s *Store) ExportRecords(ctx context.Context, dir string) (ExportResult, error) {
	var res ExportResult
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT id, name FROM fleet`).Scan(&res.FleetID, &res.FleetName)
	if errors.Is(err, sql.ErrNoRows) {
		return res, errNoFleet
	}
	if err != nil {
		return res, err
	}
	if res.Counts.Tasks, err = exportTasks(ctx, tx, dir); err != nil {
		return res, err
	}
	if res.Counts.Attempts, err = exportAttempts(ctx, tx, dir); err != nil {
		return res, err
	}
	if res.Counts.Decisions, err = exportDecisions(ctx, tx, dir); err != nil {
		return res, err
	}
	if res.Counts.Reports, err = exportReports(ctx, tx, dir); err != nil {
		return res, err
	}
	if res.Counts.Messages, err = exportMessages(ctx, tx, dir); err != nil {
		return res, err
	}
	if res.Counts.Replies, err = exportReplies(ctx, tx, dir); err != nil {
		return res, err
	}
	if res.Counts.Timers, err = exportTimers(ctx, tx, dir); err != nil {
		return res, err
	}
	if res.Counts.Events, err = exportEvents(ctx, tx, dir); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}

func writeExportJSONL(dir, name string, rows func(emit func(any) error) error) error {
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 64*1024)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	werr := rows(enc.Encode)
	ferr := w.Flush()
	cerr := f.Close()
	err = errors.Join(werr, ferr, cerr)
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

func exportTasks(ctx context.Context, tx *sql.Tx, dir string) (int64, error) {
	plans := map[int64][]exportPlan{}
	rows, err := tx.QueryContext(ctx, `SELECT task_id, revision, body, created_at FROM plan ORDER BY task_id, revision`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var taskID int64
		var p exportPlan
		if err := rows.Scan(&taskID, &p.Revision, &p.Body, &p.CreatedAt); err != nil {
			rows.Close()
			return 0, err
		}
		plans[taskID] = append(plans[taskID], p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	files := map[int64][]exportTaskFile{}
	rows, err = tx.QueryContext(ctx, `SELECT task_id, name, added_at FROM task_file ORDER BY task_id, name`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var taskID int64
		var f exportTaskFile
		if err := rows.Scan(&taskID, &f.Name, &f.AddedAt); err != nil {
			rows.Close()
			return 0, err
		}
		files[taskID] = append(files[taskID], f)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	n := int64(0)
	err = writeExportJSONL(dir, "tasks.jsonl", func(emit func(any) error) error {
		rows, err := tx.QueryContext(ctx, `SELECT t.id, t.project, t.title, t.goal, t.status, t.created_at, t.updated_at,
			CASE WHEN t.status IN ('done', 'abandoned') THEN COALESCE((SELECT max(e.at) FROM event e WHERE e.task_id = t.id AND e.kind IN ('task.done', 'task.abandoned')), t.updated_at) ELSE '' END,
			COALESCE(t.parent_id, 0), t.former_titles
			FROM task t ORDER BY t.id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, parent int64
			var rec exportTask
			var former string
			if err := rows.Scan(&id, &rec.Project, &rec.Title, &rec.Goal, &rec.Status, &rec.CreatedAt, &rec.UpdatedAt, &rec.FinishedAt, &parent, &former); err != nil {
				return err
			}
			rec.Ref = TaskRef(id)
			if parent != 0 {
				rec.Parent = TaskRef(parent)
			}
			rec.FormerTitles = []string{}
			if former != "" {
				rec.FormerTitles = strings.Split(former, "\n")
			}
			rec.Plans = plans[id]
			if rec.Plans == nil {
				rec.Plans = []exportPlan{}
			}
			rec.Files = files[id]
			if rec.Files == nil {
				rec.Files = []exportTaskFile{}
			}
			if err := emit(rec); err != nil {
				return err
			}
			n++
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func exportAttempts(ctx context.Context, tx *sql.Tx, dir string) (int64, error) {
	n := int64(0)
	err := writeExportJSONL(dir, "attempts.jsonl", func(emit func(any) error) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, task_id, harness, model, effort, argv, worktree, branch, status, reason, continues, created_at, ended_at, cleaned_at, kept, reader FROM attempt ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, taskID, continues int64
			var rec exportAttempt
			var argv string
			if err := rows.Scan(&id, &taskID, &rec.Harness, &rec.Model, &rec.Effort, &argv, &rec.Worktree, &rec.Branch, &rec.Status, &rec.Reason, &continues, &rec.CreatedAt, &rec.EndedAt, &rec.CleanedAt, &rec.Kept, &rec.Reader); err != nil {
				return err
			}
			rec.Ref = AttemptRef(id)
			rec.Task = TaskRef(taskID)
			if continues != 0 {
				rec.Continues = AttemptRef(continues)
			}
			rec.Argv = []string{}
			if argv != "" {
				if err := json.Unmarshal([]byte(argv), &rec.Argv); err != nil {
					return fmt.Errorf("attempt %s argv: %w", rec.Ref, err)
				}
				if rec.Argv == nil {
					rec.Argv = []string{}
				}
			}
			if err := emit(rec); err != nil {
				return err
			}
			n++
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func exportDecisions(ctx context.Context, tx *sql.Tx, dir string) (int64, error) {
	n := int64(0)
	err := writeExportJSONL(dir, "decisions.jsonl", func(emit func(any) error) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, task_id, question, status, answer, answered_by, created_at, closed_at, pr_url, pr_head, pr_checks, pr_approve, pr_override, multi FROM decision ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, taskID int64
			var rec exportDecision
			if err := rows.Scan(&id, &taskID, &rec.Question, &rec.Status, &rec.Answer, &rec.AnsweredBy, &rec.CreatedAt, &rec.ClosedAt,
				&rec.PRURL, &rec.PRHead, &rec.PRChecks, &rec.PRApprove, &rec.PROverride, &rec.Multi); err != nil {
				return err
			}
			rec.Ref = DecisionRef(id)
			rec.Task = TaskRef(taskID)
			if err := emit(rec); err != nil {
				return err
			}
			n++
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func exportReports(ctx context.Context, tx *sql.Tx, dir string) (int64, error) {
	n := int64(0)
	err := writeExportJSONL(dir, "reports.jsonl", func(emit func(any) error) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(attempt_id, 0), task_id, status, body, created_at, acked_at, acked_by FROM report ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, attemptID, taskID int64
			var rec exportReport
			if err := rows.Scan(&id, &attemptID, &taskID, &rec.Status, &rec.Body, &rec.CreatedAt, &rec.AckedAt, &rec.AckedBy); err != nil {
				return err
			}
			rec.Ref = ReportRef(id)
			rec.Task = TaskRef(taskID)
			if attemptID != 0 {
				rec.Attempt = AttemptRef(attemptID)
			}
			if err := emit(rec); err != nil {
				return err
			}
			n++
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func exportMessages(ctx context.Context, tx *sql.Tx, dir string) (int64, error) {
	n := int64(0)
	err := writeExportJSONL(dir, "messages.jsonl", func(emit func(any) error) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, body, created_at, delivered_at, answered_at, reason, reason_detail FROM supervisor_input ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var rec exportMessage
			if err := rows.Scan(&id, &rec.Body, &rec.CreatedAt, &rec.DeliveredAt, &rec.AnsweredAt, &rec.Reason, &rec.ReasonDetail); err != nil {
				return err
			}
			rec.Ref = inputRef(id)
			switch {
			case rec.AnsweredAt != "":
				rec.Status = "answered"
			case rec.DeliveredAt != "":
				rec.Status = "delivered"
			default:
				rec.Status = "queued"
			}
			if err := emit(rec); err != nil {
				return err
			}
			n++
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func exportReplies(ctx context.Context, tx *sql.Tx, dir string) (int64, error) {
	n := int64(0)
	err := writeExportJSONL(dir, "replies.jsonl", func(emit func(any) error) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, session, at, n, body FROM supervisor_reply ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var rec exportReply
			if err := rows.Scan(&id, &rec.Session, &rec.At, &rec.N, &rec.Body); err != nil {
				return err
			}
			rec.Ref = ReplyRef(id)
			if err := emit(rec); err != nil {
				return err
			}
			n++
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func exportTimers(ctx context.Context, tx *sql.Tx, dir string) (int64, error) {
	n := int64(0)
	err := writeExportJSONL(dir, "timers.jsonl", func(emit func(any) error) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, due_at, every, COALESCE(task_id, 0), note, status, created_at, ended_at, waits FROM timer ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, taskID int64
			var rec exportTimer
			if err := rows.Scan(&id, &rec.DueAt, &rec.Every, &taskID, &rec.Note, &rec.Status, &rec.CreatedAt, &rec.EndedAt, &rec.Waits); err != nil {
				return err
			}
			rec.Ref = TimerRef(id)
			if taskID != 0 {
				rec.Task = TaskRef(taskID)
			}
			if err := emit(rec); err != nil {
				return err
			}
			n++
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func exportEvents(ctx context.Context, tx *sql.Tx, dir string) (int64, error) {
	n := int64(0)
	err := writeExportJSONL(dir, "events.jsonl", func(emit func(any) error) error {
		rows, err := tx.QueryContext(ctx, `SELECT seq, at, kind, COALESCE(task_id, 0), detail FROM event ORDER BY seq`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var taskID int64
			var rec exportEvent
			if err := rows.Scan(&rec.Seq, &rec.At, &rec.Kind, &taskID, &rec.Detail); err != nil {
				return err
			}
			if taskID != 0 {
				rec.Task = TaskRef(taskID)
			}
			if err := emit(rec); err != nil {
				return err
			}
			n++
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
