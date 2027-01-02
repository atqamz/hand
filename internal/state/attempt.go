package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const screenMax = 2048

var terminalEscape = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?|\x1b[ -/]*[0-~]?`)

func screenTail(s string) string {
	s = terminalEscape.ReplaceAllString(strings.ToValidUTF8(s, ""), "")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if cut := len(s) - screenMax; cut > 0 {
		for !utf8.RuneStart(s[cut]) {
			cut++
		}
		s = strings.TrimSpace(s[cut:])
	}
	return s
}

const (
	AttemptLaunching   = "launching"
	AttemptRunning     = "running"
	AttemptExited      = "exited"
	AttemptStopped     = "stopped"
	AttemptInterrupted = "interrupted"
	AttemptFailed      = "failed"
)

var Harnesses = []string{"claude", "codex", "opencode", "agy", "copilot", "omp", "commandcode"}

var attemptEnds = map[string][]string{
	AttemptLaunching: {AttemptFailed},
	AttemptRunning:   {AttemptExited, AttemptStopped, AttemptInterrupted},
}

type Terminal struct {
	ServerGeneration string
	TerminalID       string
	PaneID           string
	PID              int
	StartMarker      string
	Socket           string
}

type AttemptSpec struct {
	TaskID    int64
	Harness   string
	Model     string
	Effort    string
	Account   string
	Spare     bool
	Argv      []string
	ArgvFor   func(worktree string) ([]string, error)
	Continues int64
	RunnerID  int64
	Reader    bool
	ID        int64
	StartBody func(Attempt) (string, error)
	Started   *Order
	Repo      string
}

type Attempt struct {
	ID       int64
	TaskID   int64
	Harness  string
	Model    string
	Effort   string
	Account  string
	Spare    bool
	Argv     []string
	Worktree string
	Branch   string
	Status   string
	Terminal
	Reason    string
	Continues int64
	CreatedAt string
	EndedAt   string
	CleanedAt string
	Kept      string
	RunnerID  int64
	Reader    bool
}

func (a Attempt) Live() bool { return a.Status == AttemptLaunching || a.Status == AttemptRunning }

const attemptColumns = `id, task_id, harness, model, effort, account, spare, %sworktree, branch, status, server_generation, terminal_id, pane_id, pid, start_marker, socket, reason, continues, created_at, ended_at, cleaned_at, reader, kept, runner_id FROM attempt`

var (
	attemptSelect    = `SELECT ` + fmt.Sprintf(attemptColumns, "argv, ")
	attemptBriefless = `SELECT ` + fmt.Sprintf(attemptColumns, "")
)

func scanAttempt(row scanner) (Attempt, error) {
	var argv string
	a, err := scanAttemptFields(row, &argv)
	if err != nil {
		return a, err
	}
	return a, json.Unmarshal([]byte(argv), &a.Argv)
}

func scanAttemptFields(row scanner, argv *string) (Attempt, error) {
	var a Attempt
	dest := []any{&a.ID, &a.TaskID, &a.Harness, &a.Model, &a.Effort, &a.Account, &a.Spare}
	if argv != nil {
		dest = append(dest, argv)
	}
	dest = append(dest, &a.Worktree, &a.Branch, &a.Status,
		&a.ServerGeneration, &a.TerminalID, &a.PaneID, &a.PID, &a.StartMarker, &a.Socket, &a.Reason, &a.Continues, &a.CreatedAt, &a.EndedAt, &a.CleanedAt, &a.Reader, &a.Kept, &a.RunnerID)
	return a, row.Scan(dest...)
}

func getAttempt(tx interface {
	QueryRow(string, ...any) *sql.Row
}, id int64) (Attempt, error) {
	a, err := scanAttempt(tx.QueryRow(attemptSelect+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Attempt{}, fmt.Errorf("%w: attempt %s", ErrNotFound, AttemptRef(id))
	}
	return a, err
}

func liveAttempt(tx *sql.Tx, taskID int64) (int64, error) {
	var id int64
	err := tx.QueryRow(`SELECT id FROM attempt WHERE task_id = ? AND status IN (?, ?)`, taskID, AttemptLaunching, AttemptRunning).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func (s *Store) AddAttempt(ctx context.Context, spec AttemptSpec, worktreeRoot string) (Attempt, error) {
	if !slices.Contains(Harnesses, spec.Harness) {
		return Attempt{}, fmt.Errorf("%w: harness %q must be one of %s", ErrInvalid, spec.Harness, strings.Join(Harnesses, ", "))
	}
	a := Attempt{TaskID: spec.TaskID, Harness: spec.Harness, Model: spec.Model, Effort: spec.Effort, Account: spec.Account, Spare: spec.Spare, Argv: spec.Argv, Status: AttemptLaunching, CreatedAt: s.stamp(), RunnerID: spec.RunnerID, Reader: spec.Reader}
	if spec.RunnerID < 0 {
		return Attempt{}, fmt.Errorf("%w: runner id %d", ErrInvalid, spec.RunnerID)
	}
	if spec.Reader && spec.RunnerID != 0 {
		return Attempt{}, fmt.Errorf("%w: a reader runs on this machine only, not on a runner", ErrInvalid)
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var status, project, repo, retired string
		err := tx.QueryRow(`SELECT t.status, p.name, p.repo, p.retired_at FROM task t JOIN project p ON p.name = t.project WHERE t.id = ?`, spec.TaskID).Scan(&status, &project, &repo, &retired)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: task %s", ErrNotFound, TaskRef(spec.TaskID))
		}
		if err != nil {
			return err
		}
		if retired != "" {
			return retiredRefusal(project)
		}
		if spec.Repo != "" && filepath.Clean(spec.Repo) != filepath.Clean(s.resolved(repo)) {
			return fmt.Errorf("%w: project %s changed its folder during this start; run the command again", ErrConflict, project)
		}
		if status != StatusActive {
			return fmt.Errorf("%w: task %s is %s; start it first", ErrConflict, TaskRef(spec.TaskID), status)
		}
		if spec.RunnerID != 0 {
			var one int
			if err := tx.QueryRow(`SELECT 1 FROM runner WHERE id = ?`, spec.RunnerID).Scan(&one); errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: runner %d", ErrNotFound, spec.RunnerID)
			} else if err != nil {
				return err
			}
		}
		var branch string
		if spec.Continues != 0 {
			prev, err := getAttempt(tx, spec.Continues)
			if err != nil {
				return err
			}
			switch {
			case prev.TaskID != spec.TaskID:
				return fmt.Errorf("%w: attempt %s belongs to task %s, not %s; continue one of %s's own attempts", ErrInvalid, AttemptRef(prev.ID), TaskRef(prev.TaskID), TaskRef(spec.TaskID), TaskRef(spec.TaskID))
			case prev.Reader:
				return fmt.Errorf("%w: attempt %s is a reader and has no branch to continue; start a fresh attempt", ErrInvalid, AttemptRef(prev.ID))
			case prev.Live():
				return fmt.Errorf("%w: attempt %s is %s; stop it first with `hand attempt stop %s`", ErrConflict, AttemptRef(prev.ID), prev.Status, AttemptRef(prev.ID))
			case prev.CleanedAt == "":
				return fmt.Errorf("%w: attempt %s is not cleaned; run `hand attempt clean %s` first", ErrConflict, AttemptRef(prev.ID), AttemptRef(prev.ID))
			}
			branch = prev.Branch
			a.Continues = prev.ID
		}
		live, err := liveAttempt(tx, spec.TaskID)
		if err != nil {
			return err
		}
		if live != 0 {
			return fmt.Errorf("%w: task %s already has live attempt %s", ErrConflict, TaskRef(spec.TaskID), AttemptRef(live))
		}
		if why, _, err := leftSpare(tx, a); err != nil {
			return err
		} else if why != "" {
			return fmt.Errorf("%w: %s is no longer the spare account of this fleet: it was turned off or changed during this start; run the command again", ErrConflict, shareLabel(a.Harness, a.Account))
		}
		var fleet string
		if err := tx.QueryRow(`SELECT id FROM fleet`).Scan(&fleet); errors.Is(err, sql.ErrNoRows) {
			return ErrNoFleet
		} else if err != nil {
			return err
		}
		if a.ID = spec.ID; a.ID == 0 {
			if err := tx.QueryRow(`SELECT COALESCE(MAX(id), 0) + 1 FROM attempt`).Scan(&a.ID); err != nil {
				return err
			}
		}
		name := TaskRef(spec.TaskID) + "-" + AttemptRef(a.ID)
		if branch == "" && !a.Reader {
			branch = "hand/" + fleet + "/" + name
		}
		a.Worktree, a.Branch = filepath.Join(worktreeRoot, name), branch
		if spec.ArgvFor != nil {
			if a.Argv, err = spec.ArgvFor(a.Worktree); err != nil {
				return err
			}
		}
		if len(a.Argv) == 0 {
			return fmt.Errorf("%w: attempt needs a launch command", ErrInvalid)
		}
		argv, err := json.Marshal(a.Argv)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO attempt(id, task_id, harness, model, effort, account, spare, argv, worktree, branch, status, continues, created_at, runner_id, reader) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			a.ID, a.TaskID, a.Harness, a.Model, a.Effort, a.Account, a.Spare, string(argv), a.Worktree, a.Branch, a.Status, a.Continues, a.CreatedAt, a.RunnerID, a.Reader); err != nil {
			return err
		}
		if err := cancelWaits(tx, a.TaskID, a.CreatedAt); err != nil {
			return err
		}
		if err := emit(tx, a.CreatedAt, "attempt."+AttemptLaunching, a.TaskID, AttemptRef(a.ID)); err != nil {
			return err
		}
		if spec.StartBody != nil {
			body, err := spec.StartBody(a)
			if err != nil {
				return err
			}
			if err := checkOrderBody(body); err != nil {
				return err
			}
			o, err := s.orderTx(tx, a.RunnerID, "attempt.start", body)
			if err != nil {
				return err
			}
			*spec.Started = o
		}
		if a.Harness == "opencode" && a.Model != "" {
			return emit(tx, a.CreatedAt, "model.requested", a.TaskID, AttemptRef(a.ID)+": "+askedModel(a.Model, a.Effort))
		}
		return nil
	})
	return a, err
}

func (s *Store) AttemptRunning(ctx context.Context, id int64, t Terminal) (Attempt, error) {
	var out Attempt
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.runningTx(tx, id, t, "pane "+t.PaneID)
		return err
	})
	return out, err
}

func (s *Store) runningTx(tx *sql.Tx, id int64, t Terminal, where string) (Attempt, error) {
	a, err := getAttempt(tx, id)
	if err != nil {
		return Attempt{}, err
	}
	if a.Status != AttemptLaunching {
		return Attempt{}, fmt.Errorf("%w: attempt %s is %s and cannot become %s", ErrConflict, AttemptRef(id), a.Status, AttemptRunning)
	}
	if _, err := tx.Exec(`UPDATE attempt SET status = ?, server_generation = ?, terminal_id = ?, pane_id = ?, pid = ?, start_marker = ?, socket = ? WHERE id = ?`,
		AttemptRunning, t.ServerGeneration, t.TerminalID, t.PaneID, t.PID, t.StartMarker, t.Socket, id); err != nil {
		return Attempt{}, err
	}
	a.Status, a.Terminal = AttemptRunning, t
	return a, emit(tx, s.stamp(), "attempt."+AttemptRunning, a.TaskID, AttemptRef(id)+": "+where)
}

func (s *Store) StampAttemptSocket(ctx context.Context, id int64, socket string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, id)
		if err != nil || a.Status != AttemptRunning || a.Socket != "" {
			return err
		}
		if _, err := tx.Exec(`UPDATE attempt SET socket = ? WHERE id = ?`, socket, id); err != nil {
			return err
		}
		return emit(tx, s.stamp(), "luvus.socket", a.TaskID, AttemptRef(id)+": "+socket)
	})
}

func (s *Store) AttemptSwitched(ctx context.Context, id int64, t Terminal, to, model, effort string, requested bool) (Attempt, error) {
	var out Attempt
	err := s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, id)
		if err != nil {
			return err
		}
		if a.Status != AttemptRunning {
			return fmt.Errorf("%w: attempt %s is %s and cannot be switched", ErrConflict, AttemptRef(id), a.Status)
		}
		if _, err := tx.Exec(`UPDATE attempt SET server_generation = ?, terminal_id = ?, pane_id = ?, pid = ?, start_marker = ?, socket = ? WHERE id = ?`,
			t.ServerGeneration, t.TerminalID, t.PaneID, t.PID, t.StartMarker, t.Socket, id); err != nil {
			return err
		}
		a.Terminal = t
		out = a
		now := s.stamp()
		if err := emit(tx, now, "attempt.switched", a.TaskID, AttemptRef(id)+": "+to+", pane "+t.PaneID); err != nil {
			return err
		}
		if err := setAttemptModel(tx, now, a, model, effort); err != nil {
			return err
		}
		out.Model, out.Effort = model, effort
		if requested && a.Harness == "opencode" && model != "" {
			return emit(tx, now, "model.requested", a.TaskID, AttemptRef(id)+": "+askedModel(model, effort))
		}
		return nil
	})
	return out, err
}

func (s *Store) EndAttempt(ctx context.Context, id int64, to, reason string) (Attempt, error) {
	return s.EndAttemptWithScreen(ctx, id, to, reason, "")
}

func (s *Store) EndAttemptWithScreen(ctx context.Context, id int64, to, reason, screen string) (Attempt, error) {
	var out Attempt
	var tail any
	if t := screenTail(screen); t != "" {
		tail = t
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.endTx(tx, id, to, reason, tail)
		return err
	})
	return out, err
}

func (s *Store) endTx(tx *sql.Tx, id int64, to, reason string, tail any) (Attempt, error) {
	a, err := getAttempt(tx, id)
	if err != nil {
		return Attempt{}, err
	}
	if !slices.Contains(attemptEnds[a.Status], to) {
		return Attempt{}, fmt.Errorf("%w: attempt %s is %s and cannot become %s", ErrConflict, AttemptRef(id), a.Status, to)
	}
	now := s.stamp()
	if _, err := tx.Exec(`UPDATE attempt SET status = ?, reason = ?, ended_at = ?, screen = ? WHERE id = ?`, to, reason, now, tail, id); err != nil {
		return Attempt{}, err
	}
	a.Status, a.Reason, a.EndedAt = to, reason, now
	if to == AttemptInterrupted {
		twice, err := endedTwice(tx, a)
		if err != nil {
			return Attempt{}, err
		}
		if twice {
			reason += "; " + EndedTwice
		}
	}
	return a, emit(tx, now, "attempt."+to, a.TaskID, AttemptRef(id)+": "+reason)
}

func (s *Store) FinishReader(ctx context.Context, id int64, status, body string) (Report, error) {
	var out Report
	err := s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, id)
		if err != nil {
			return err
		}
		if !a.Reader {
			return fmt.Errorf("%w: attempt %s is not a reader", ErrConflict, AttemptRef(id))
		}
		if out, err = s.addReportTx(tx, id, status, body, NextSupervisor, time.Time{}, false, ""); err != nil {
			return err
		}
		out.Reader = true
		if _, err := s.endTx(tx, id, AttemptStopped, "the reader reported", nil); err != nil {
			return err
		}
		_, err = s.cleanTx(tx, id, "a reader is cleaned when it has reported")
		return err
	})
	return out, err
}

func (s *Store) CleanAttempt(ctx context.Context, id int64) (Attempt, error) {
	return s.cleanAttempt(ctx, id, "")
}

func (s *Store) CleanLostAttempt(ctx context.Context, id int64) (Attempt, error) {
	return s.cleanAttempt(ctx, id, "its runner was removed")
}

func (s *Store) CleanAttemptAfter(ctx context.Context, id int64, window string) (Attempt, error) {
	return s.cleanAttempt(ctx, id, "removed by retention after "+window)
}

func (s *Store) KeepAttempt(ctx context.Context, id int64, reason string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, id)
		if err != nil {
			return err
		}
		if a.Kept == reason || a.CleanedAt != "" {
			return nil
		}
		if _, err := tx.Exec(`UPDATE attempt SET kept = ? WHERE id = ?`, reason, id); err != nil {
			return err
		}
		return emit(tx, s.stamp(), "attempt.kept", a.TaskID, AttemptRef(id)+": "+reason)
	})
}

func (s *Store) KeptAttempts(ctx context.Context) ([]Attempt, error) {
	return s.queryAttempts(ctx, attemptSelect+` WHERE kept != '' AND cleaned_at = '' ORDER BY id`)
}

func (s *Store) cleanAttempt(ctx context.Context, id int64, why string) (Attempt, error) {
	var out Attempt
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.cleanTx(tx, id, why)
		return err
	})
	return out, err
}

func (s *Store) cleanTx(tx *sql.Tx, id int64, why string) (Attempt, error) {
	a, err := getAttempt(tx, id)
	if err != nil {
		return Attempt{}, err
	}
	switch {
	case a.Live():
		return Attempt{}, fmt.Errorf("%w: attempt %s is %s; stop it first", ErrConflict, AttemptRef(id), a.Status)
	case a.CleanedAt != "":
		return Attempt{}, fmt.Errorf("%w: attempt %s is already cleaned", ErrConflict, AttemptRef(id))
	}
	now := s.stamp()
	if _, err := tx.Exec(`UPDATE attempt SET cleaned_at = ? WHERE id = ?`, now, id); err != nil {
		return Attempt{}, err
	}
	a.CleanedAt = now
	detail := AttemptRef(id)
	if why != "" {
		detail += ": " + why
	}
	return a, emit(tx, now, "attempt.cleaned", a.TaskID, detail)
}

func (s *Store) NoteAttempt(ctx context.Context, id int64, kind, detail string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, id)
		if err != nil {
			return err
		}
		if !a.Live() && slices.Contains([]string{"blocked", "working", "limited", "long", "context", "context_unknown"}, kind) {
			return fmt.Errorf("%w: attempt %s is %s", ErrConflict, AttemptRef(id), a.Status)
		}
		if err := emit(tx, s.stamp(), "attempt."+kind, a.TaskID, AttemptRef(id)+": "+detail); err != nil || !slices.Contains(toldKinds, kind) {
			return err
		}
		return s.tell(tx, RunnerItem{Name: kind, Attempt: id, Detail: detail})
	})
}

const unreadableAfter = 5 * time.Minute

func (s *Store) attemptCheck(ctx context.Context, id int64) (kind, at, said string, err error) {
	ref := AttemptRef(id)
	err = s.db.QueryRowContext(ctx, checkNotedQuery, len(ref)+3, id, ref+": %").Scan(&kind, &at, &said)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", nil
	}
	return kind, at, said, err
}

func (s *Store) AttemptCheck(ctx context.Context, id int64) (string, error) {
	kind, _, said, err := s.attemptCheck(ctx, id)
	if kind == "attempt.checked" {
		said = ""
	}
	return said, err
}

func (s *Store) NoteAttemptCheck(ctx context.Context, a Attempt, failure string) error {
	noted, at, _, err := s.attemptCheck(ctx, a.ID)
	if err != nil {
		return err
	}
	failing := noted == "attempt.unchecked" || noted == "attempt.unreadable"
	kind, detail := "", failure
	switch {
	case failure == "" && failing:
		kind, detail = "attempt.checked", "its terminal check answers again"
	case failure != "" && !failing:
		kind = "attempt.unchecked"
	case failure != "" && noted == "attempt.unchecked":
		since, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return err
		}
		if s.now().Sub(since) >= unreadableAfter {
			kind = "attempt.unreadable"
		}
	}
	if kind == "" {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := emit(tx, s.stamp(), kind, a.TaskID, AttemptRef(a.ID)+": "+detail); err != nil || kind != "attempt.unreadable" && noted != "attempt.unreadable" {
			return err
		}
		return s.tell(tx, RunnerItem{Name: strings.TrimPrefix(kind, "attempt."), Attempt: a.ID, Detail: detail})
	})
}

func (s *Store) RestartAttemptChecks(ctx context.Context, attempts []Attempt, gap time.Duration) error {
	for _, a := range attempts {
		kind, at, said, err := s.attemptCheck(ctx, a.ID)
		if err != nil {
			return err
		}
		if kind != "attempt.unchecked" {
			continue
		}
		since, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return err
		}
		if s.now().Sub(since) <= gap {
			continue
		}
		if err := s.tx(ctx, func(tx *sql.Tx) error {
			return emit(tx, s.stamp(), kind, a.TaskID, AttemptRef(a.ID)+": "+said)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) NoteAttemptMemory(ctx context.Context, id int64, pid int, kills int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, id)
		if err != nil || !a.Live() || a.PID != pid {
			return err
		}
		ref := AttemptRef(id)
		var kind, said string
		if err := tx.QueryRow(memoryNotedQuery, len(ref)+3, id, ref+": %").Scan(&kind, &said); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if kind == "attempt.memory" {
			count, _, _ := strings.Cut(said, " ")
			if n, err := strconv.ParseInt(count, 10, 64); err == nil && kills <= n {
				return nil
			}
		}
		return emit(tx, s.stamp(), "attempt.memory", a.TaskID, ref+": "+strconv.FormatInt(kills, 10)+" ended for memory in this worker so far")
	})
}

func (s *Store) Attempt(ctx context.Context, id int64) (Attempt, error) {
	a, err := scanAttempt(s.db.QueryRowContext(ctx, s.readCompat(attemptSelect+` WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return Attempt{}, fmt.Errorf("%w: attempt %s", ErrNotFound, AttemptRef(id))
	}
	return a, err
}

func (s *Store) AttemptScreen(ctx context.Context, id int64) (string, error) {
	var screen sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT screen FROM attempt WHERE id = ?`, id).Scan(&screen)
	return screen.String, err
}

func (s *Store) Attempts(ctx context.Context, taskID int64, limit int) ([]Attempt, error) {
	return s.attempts(ctx, taskID, nil, limit)
}

func (s *Store) AttemptsByStatus(ctx context.Context, taskID int64, statuses []string, limit int) ([]Attempt, error) {
	if taskID != 0 {
		if err := s.NamedTask(ctx, taskID); err != nil {
			return nil, err
		}
	}
	return s.attempts(ctx, taskID, statuses, limit)
}

func (s *Store) attempts(ctx context.Context, taskID int64, statuses []string, limit int) ([]Attempt, error) {
	if limit < 1 {
		return nil, fmt.Errorf("%w: limit must be at least 1", ErrInvalid)
	}
	q, args := attemptSelect, []any{}
	var where []string
	if taskID != 0 {
		where = append(where, `task_id = ?`)
		args = append(args, taskID)
	}
	if len(statuses) > 0 {
		parts := make([]string, 0, len(statuses))
		for _, word := range statuses {
			switch word {
			case "live":
				parts = append(parts, `(status IN (?, ?))`)
				args = append(args, AttemptLaunching, AttemptRunning)
			case "stopped":
				parts = append(parts, `(status NOT IN (?, ?) AND cleaned_at = '')`)
				args = append(args, AttemptLaunching, AttemptRunning)
			case "cleaned":
				parts = append(parts, `cleaned_at != ''`)
			default:
				return nil, fmt.Errorf("%w: unknown attempt status %q; want one of live, stopped, cleaned", ErrInvalid, word)
			}
		}
		where = append(where, `(`+strings.Join(parts, " OR ")+`)`)
	}
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	args = append(args, limit)
	return s.queryAttempts(ctx, `SELECT * FROM (`+q+` ORDER BY id DESC LIMIT ?) ORDER BY id`, args...)
}

func (s *Store) LatestAttemptsBriefless(ctx context.Context, taskIDs []int64) (latest, worker map[int64]Attempt, err error) {
	list, err := json.Marshal(taskIDs)
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.db.QueryContext(ctx, attemptBriefless+` WHERE id IN (SELECT MAX(id) FROM attempt WHERE task_id IN (SELECT value FROM json_each(?)) GROUP BY task_id, reader) ORDER BY id`, string(list))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	latest, worker = map[int64]Attempt{}, map[int64]Attempt{}
	for rows.Next() {
		a, err := scanAttemptFields(rows, nil)
		if err != nil {
			return nil, nil, err
		}
		latest[a.TaskID] = a
		if !a.Reader {
			worker[a.TaskID] = a
		}
	}
	return latest, worker, rows.Err()
}

func (s *Store) UncleanedAttempts(ctx context.Context) ([]Attempt, error) {
	return s.queryAttempts(ctx, attemptSelect+` WHERE cleaned_at = '' ORDER BY id`)
}

func (s *Store) AllAttempts(ctx context.Context) ([]Attempt, error) {
	return s.queryAttempts(ctx, attemptSelect+` ORDER BY id`)
}

func (s *Store) LiveAttempts(ctx context.Context) ([]Attempt, error) {
	return s.queryAttempts(ctx, attemptSelect+` WHERE status IN (?, ?) ORDER BY id`, AttemptLaunching, AttemptRunning)
}

func (s *Store) LatestAttempt(ctx context.Context, taskID int64) (Attempt, bool, error) {
	a, err := scanAttempt(s.db.QueryRowContext(ctx, s.readCompat(attemptSelect+` WHERE task_id = ? ORDER BY id DESC LIMIT 1`), taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return Attempt{}, false, nil
	}
	return a, err == nil, err
}

func (s *Store) queryAttempts(ctx context.Context, q string, args ...any) ([]Attempt, error) {
	rows, err := s.db.QueryContext(ctx, s.readCompat(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Attempt
	for rows.Next() {
		a, err := scanAttempt(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) SetAttemptModel(ctx context.Context, id int64, model, effort string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		a, err := getAttempt(tx, id)
		if err != nil || !a.Live() {
			return err
		}
		return setAttemptModel(tx, s.stamp(), a, model, effort)
	})
}

func setAttemptModel(tx *sql.Tx, now string, a Attempt, model, effort string) error {
	if a.Model == model && a.Effort == effort {
		return nil
	}
	if _, err := tx.Exec(`UPDATE attempt SET model = ?, effort = ? WHERE id = ?`, model, effort, a.ID); err != nil {
		return err
	}
	return emit(tx, now, "model.changed", a.TaskID, strings.Join(strings.Fields(AttemptRef(a.ID)+": "+model+" "+effort), " "))
}
