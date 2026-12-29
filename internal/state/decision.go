package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	DecisionOpen      = "open"
	DecisionAnswered  = "answered"
	DecisionWithdrawn = "withdrawn"
)

const (
	MaxHeadline = 120
	MaxQuestion = 8000
)

func (d Decision) Headline() string {
	line := []rune(d.firstLine())
	if len(line) > MaxHeadline {
		return strings.TrimSpace(string(line[:MaxHeadline-1])) + "…"
	}
	return string(line)
}

func (d Decision) Body() string {
	if utf8.RuneCountInString(d.firstLine()) > MaxHeadline {
		return strings.TrimSpace(d.Question)
	}
	_, rest, _ := strings.Cut(strings.TrimSpace(d.Question), "\n")
	return strings.TrimSpace(rest)
}

func (d Decision) firstLine() string {
	line, _, _ := strings.Cut(strings.TrimSpace(d.Question), "\n")
	return strings.TrimSpace(line)
}

type Decision struct {
	ID         int64
	TaskID     int64
	Question   string
	Status     string
	Answer     string
	AnsweredBy string
	CreatedAt  string
	ClosedAt   string
	PR         PRApproval
	Multi      bool
	FilesOnly  bool
}

type PRApproval struct {
	URL      string
	Head     string
	Checks   string
	Approve  string
	Override bool
}

const (
	ChecksGreen   = "green"
	ChecksRed     = "red"
	ChecksRunning = "running"
	ChecksNone    = "none"
)

var prHead = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

var prApprove = regexp.MustCompile(`^([0-9]+|[A-Z])$`)

func (p PRApproval) Set() bool { return p.URL != "" }

func (p PRApproval) Short() string { return ShortHead(p.Head) }

func ShortHead(head string) string {
	if len(head) > 7 {
		return head[:7]
	}
	return head
}

func (p PRApproval) validate() error {
	switch {
	case !p.Set():
		if p != (PRApproval{}) {
			return fmt.Errorf("%w: a pull request approval needs the URL", ErrInvalid)
		}
		return nil
	case strings.ContainsAny(p.URL, " \t\r\n") || strings.HasPrefix(p.URL, "-"):
		return fmt.Errorf("%w: pull request URL must be one address", ErrInvalid)
	case !prHead.MatchString(p.Head):
		return fmt.Errorf("%w: pull request head must be a full commit hash", ErrInvalid)
	case p.Checks != ChecksGreen && p.Checks != ChecksRed && p.Checks != ChecksRunning && p.Checks != ChecksNone:
		return fmt.Errorf("%w: pull request checks must be green, red, running or none", ErrInvalid)
	case !prApprove.MatchString(p.Approve):
		return fmt.Errorf("%w: approving option must be an option number or capital letter", ErrInvalid)
	case p.Override && p.Checks == ChecksGreen:
		return fmt.Errorf("%w: checks are green, so there is no hold to override", ErrInvalid)
	}
	return nil
}

const decisionSelect = `SELECT id, task_id, question, status, answer, answered_by, created_at, closed_at, pr_url, pr_head, pr_checks, pr_approve, pr_override, multi, answer_files_only FROM decision`

func scanDecision(row scanner) (Decision, error) {
	var d Decision
	err := row.Scan(&d.ID, &d.TaskID, &d.Question, &d.Status, &d.Answer, &d.AnsweredBy, &d.CreatedAt, &d.ClosedAt,
		&d.PR.URL, &d.PR.Head, &d.PR.Checks, &d.PR.Approve, &d.PR.Override, &d.Multi, &d.FilesOnly)
	return d, err
}

func (s *Store) Ask(ctx context.Context, taskID int64, question string) (Decision, error) {
	return s.ask(ctx, taskID, question, PRApproval{}, false, 0)
}

func (s *Store) AskPR(ctx context.Context, taskID int64, question string, pr PRApproval) (Decision, error) {
	return s.ask(ctx, taskID, question, pr, false, 0)
}

func (s *Store) AskMulti(ctx context.Context, taskID int64, question string) (Decision, error) {
	return s.ask(ctx, taskID, question, PRApproval{}, true, 0)
}

func (s *Store) AskTo(ctx context.Context, taskID int64, question string, multi bool, attemptID int64) (Decision, error) {
	return s.ask(ctx, taskID, question, PRApproval{}, multi, attemptID)
}

func (s *Store) ask(ctx context.Context, taskID int64, question string, pr PRApproval, multi bool, to int64) (Decision, error) {
	if multi && pr.Set() {
		return Decision{}, fmt.Errorf("%w: a pull request approval picks one option, not a multi-choice decision", ErrInvalid)
	}
	if err := pr.validate(); err != nil {
		return Decision{}, err
	}
	question = strings.TrimSpace(question)
	if question == "" || utf8.RuneCountInString(question) > MaxQuestion {
		return Decision{}, fmt.Errorf("%w: question must be 1-%d characters", ErrInvalid, MaxQuestion)
	}
	if utf8.RuneCountInString(Decision{Question: question}.firstLine()) > MaxHeadline {
		return Decision{}, fmt.Errorf("%w: the question's first line is its headline; keep it within %d characters and put the details below it", ErrInvalid, MaxHeadline)
	}
	d := Decision{TaskID: taskID, Question: question, Status: DecisionOpen, CreatedAt: s.stamp(), PR: pr, Multi: multi}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := insertDecision(tx, &d); err != nil || to == 0 {
			return err
		}
		a, err := getAttempt(tx, to)
		switch {
		case err != nil:
			return err
		case a.TaskID != d.TaskID:
			return fmt.Errorf("%w: attempt %s is not of task %s", ErrInvalid, AttemptRef(to), TaskRef(d.TaskID))
		case !a.Live():
			return fmt.Errorf("%w: attempt %s is %s", ErrConflict, AttemptRef(to), a.Status)
		case a.Reader:
			return fmt.Errorf("%w: attempt %s is a reader and takes no input", ErrInvalid, AttemptRef(to))
		}
		return emit(tx, d.CreatedAt, "decision.routed", d.TaskID, DecisionRef(d.ID)+" to "+AttemptRef(to))
	})
	return d, err
}

func insertDecision(tx *sql.Tx, d *Decision) error {
	if err := requireOpenTask(tx, d.TaskID); err != nil {
		return err
	}
	res, err := tx.Exec(`INSERT INTO decision(task_id, question, status, created_at, pr_url, pr_head, pr_checks, pr_approve, pr_override, multi) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.TaskID, d.Question, d.Status, d.CreatedAt, d.PR.URL, d.PR.Head, d.PR.Checks, d.PR.Approve, d.PR.Override, d.Multi)
	if err != nil {
		return err
	}
	if d.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	return emit(tx, d.CreatedAt, "decision.asked", d.TaskID, DecisionRef(d.ID))
}

func (s *Store) Answer(ctx context.Context, id int64, answer, by string) (Decision, error) {
	return s.answer(ctx, id, answer, by, false, false)
}

func (s *Store) AnswerFilesOnly(ctx context.Context, id int64, answer, by string) (Decision, error) {
	return s.answer(ctx, id, answer, by, true, false)
}

func (s *Store) AnswerRouted(ctx context.Context, id int64, answer, by string, watched bool) (Decision, int64, string, error) {
	asked, err := s.Decision(ctx, id)
	if err != nil {
		return Decision{}, 0, "", err
	}
	var to int64
	err = s.db.QueryRowContext(ctx, `SELECT CAST(substr(detail, instr(detail, ' to a') + 5) AS INTEGER) FROM event WHERE task_id = ? AND kind = 'decision.routed' AND detail LIKE ?`,
		asked.TaskID, DecisionRef(id)+" to a%").Scan(&to)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Decision{}, 0, "", err
	}
	why := ""
	if to != 0 {
		if _, why, err = s.HandTarget(ctx, asked.TaskID, to); err != nil {
			return Decision{}, 0, "", err
		}
		if why == "" && !watched {
			why = "no `hand watch` runs for this fleet, so nothing can send it"
		}
	}
	d, err := s.answer(ctx, id, answer, by, false, to != 0 && why == "")
	if err == nil && to != 0 && !d.plainChoice() {
		why = "the answer is not a plain choice from the listed options"
	}
	return d, to, why, err
}

func (s *Store) answer(ctx context.Context, id int64, answer, by string, filesOnly, direct bool) (Decision, error) {
	if strings.TrimSpace(answer) == "" {
		return Decision{}, fmt.Errorf("%w: answer must not be empty", ErrInvalid)
	}
	if strings.TrimSpace(by) == "" || strings.ContainsAny(by, "\r\n") {
		return Decision{}, fmt.Errorf("%w: answered-by must be one non-empty line", ErrInvalid)
	}
	return s.closeCard(ctx, id, DecisionAnswered, answer, by, filesOnly, direct, nil)
}

func (s *Store) Withdraw(ctx context.Context, id int64) (Decision, error) {
	return s.closeCard(ctx, id, DecisionWithdrawn, "", "", false, false, nil)
}

func (s *Store) closeCard(ctx context.Context, id int64, to, answer, by string, filesOnly, direct bool, secretCard func(*sql.Tx, string) error) (Decision, error) {
	var out Decision
	err := s.tx(ctx, func(tx *sql.Tx) error {
		d, err := scanDecision(tx.QueryRow(decisionSelect+` WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: decision %s", ErrNotFound, DecisionRef(id))
		}
		if err != nil {
			return err
		}
		if d.Status != DecisionOpen {
			return fmt.Errorf("%w: decision %s is %s", ErrConflict, DecisionRef(id), d.Status)
		}
		now := s.stamp()
		if secretCard != nil {
			if err := secretCard(tx, now); err != nil {
				return err
			}
		} else {
			var cards int
			if err := tx.QueryRow(`SELECT count(*) FROM secret_use WHERE decision_id = ?`, id).Scan(&cards); err != nil {
				return err
			}
			if cards > 0 {
				return fmt.Errorf("%w: decision %s is a secret card: only the operator answers it, and it is not withdrawn", ErrConflict, DecisionRef(id))
			}
			answer = d.spellOut(answer)
		}
		res, err := tx.Exec(`UPDATE decision SET status = ?, answer = ?, answered_by = ?, closed_at = ?, answer_files_only = ? WHERE id = ? AND status = ?`,
			to, answer, by, now, filesOnly, id, DecisionOpen)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("%w: decision %s changed concurrently", ErrConflict, DecisionRef(id))
		}
		d.Status, d.Answer, d.AnsweredBy, d.ClosedAt, d.FilesOnly = to, answer, by, now, filesOnly
		out = d
		rule := ""
		if direct && d.plainChoice() {
			rule = RuleHanded
		}
		return emitRule(tx, now, "decision."+to, d.TaskID, DecisionRef(id), rule)
	})
	return out, err
}

func withdrawOpen(tx *sql.Tx, taskID int64, now string, withdrawn *[]int64) error {
	ref := func(id int64) string {
		if withdrawn != nil {
			*withdrawn = append(*withdrawn, id)
		}
		return DecisionRef(id)
	}
	return closeAll(tx, taskID, now, "decision."+DecisionWithdrawn, ref, `UPDATE decision SET status = ?, closed_at = ? WHERE task_id = ? AND status = ?
		AND id NOT IN (SELECT decision_id FROM secret_use WHERE state = 'waiting' AND decision_id IS NOT NULL) RETURNING id`,
		DecisionWithdrawn, now, taskID, DecisionOpen)
}

func (s *Store) OpenDecisions(ctx context.Context, taskID int64, limit int) ([]Decision, error) {
	if limit < 1 {
		return nil, fmt.Errorf("%w: limit must be at least 1", ErrInvalid)
	}
	q, args := decisionSelect+` WHERE status = ?`, []any{DecisionOpen}
	if taskID != 0 {
		q += ` AND task_id = ?`
		args = append(args, taskID)
	}
	q += ` ORDER BY id LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Decision
	for rows.Next() {
		d, err := scanDecision(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) Decisions(ctx context.Context, taskID int64, limit int) ([]Decision, error) {
	if limit < 1 {
		return nil, fmt.Errorf("%w: limit must be at least 1", ErrInvalid)
	}
	q, args := decisionSelect, []any{}
	if taskID != 0 {
		q += ` WHERE task_id = ?`
		args = append(args, taskID)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT * FROM (`+q+` ORDER BY id DESC LIMIT ?) ORDER BY id`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Decision
	for rows.Next() {
		d, err := scanDecision(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) OpenDecisionCounts(ctx context.Context) (map[int64]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, count(*) FROM decision WHERE status = ? GROUP BY task_id`, DecisionOpen)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

func (s *Store) OpenDecisionCount(ctx context.Context, taskID int64) (int, error) {
	q, args := `SELECT count(*) FROM decision WHERE status = ?`, []any{DecisionOpen}
	if taskID != 0 {
		q += ` AND task_id = ?`
		args = append(args, taskID)
	}
	var n int
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

func (s *Store) Decision(ctx context.Context, id int64) (Decision, error) {
	d, err := scanDecision(s.db.QueryRowContext(ctx, decisionSelect+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Decision{}, fmt.Errorf("%w: decision %s", ErrNotFound, DecisionRef(id))
	}
	return d, err
}
