package state

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type SupervisorSpec struct {
	Harness    string
	Model      string
	Effort     string
	Account    string
	Argv       []string
	Session    string
	WakeCursor int64
}

type Supervisor struct {
	ID      int64
	Harness string
	Model   string
	Effort  string
	Account string
	Argv    []string
	Session string
	Status  string
	Terminal
	WakeCursor   int64
	Reason       string
	CreatedAt    string
	EndedAt      string
	SwitchModel  string
	SwitchEffort string
	ResumeHold   string
}

func (s Supervisor) Interrupted() bool {
	return s.Status == AttemptInterrupted || s.Status == AttemptExited
}

func (s Supervisor) Live() bool { return s.Status == AttemptLaunching || s.Status == AttemptRunning }

func (s Supervisor) Switching() bool { return s.SwitchModel != "" }

func (s Supervisor) SwitchText() string {
	return strings.Join(strings.Fields(s.SwitchModel+" "+s.SwitchEffort), " ")
}

func (s Supervisor) Managed(generation string) bool {
	return s.Status == AttemptRunning && s.ServerGeneration == generation
}

type SupervisorInput struct {
	ID           int64
	Body         string
	CreatedAt    string
	DeliveredAt  string
	AnsweredAt   string
	Reason       string
	ReasonDetail string
	Typed        bool
}

const (
	ReasonBlocked      = "blocked"
	ReasonLimited      = "limited"
	ReasonLost         = "lost"
	ReasonSwitching    = "switching"
	ReasonTurn         = "turn"
	ReasonNoSupervisor = "no_supervisor"
	ReasonHeld         = "held"
)

const (
	ReasonWaited      = "waited"
	ReasonInterrupted = "interrupted"

	WaitOff     = "off"
	WaitUnknown = "unknown"
	WaitNotWait = "not_wait"
	WaitTyped   = "typed"
	WaitFailed  = "failed"
)

var InputReasons = []string{ReasonBlocked, ReasonLimited, ReasonLost, ReasonSwitching, ReasonTurn, ReasonNoSupervisor, ReasonHeld}

func (in SupervisorInput) Status() string {
	switch {
	case in.AnsweredAt != "":
		return "answered"
	case in.DeliveredAt != "":
		return "delivered"
	}
	return "queued"
}

func ReasonText(code, detail string) string {
	switch code {
	case ReasonNoSupervisor:
		return "no supervisor"
	case ReasonSwitching:
		return "switching to " + detail
	case ReasonTurn:
		if at, err := time.Parse(time.RFC3339Nano, detail); err == nil {
			return "working since last delivery " + at.UTC().Format("15:04") + " UTC"
		}
		return "turn"
	case ReasonBlocked, ReasonLimited, ReasonLost:
		return strings.TrimSpace(code + ": " + detail)
	case ReasonWaited:
		return "waited: " + map[string]string{
			WaitOff:     "interrupt is off",
			WaitUnknown: "Hand cannot tell what the supervisor runs",
			WaitNotWait: "the supervisor is not in a known wait",
			WaitTyped:   "someone typed in the pane",
			WaitFailed:  "the interrupt key was not accepted",
		}[cmp.Or(detail, WaitUnknown)]
	case ReasonInterrupted:
		if detail == "" {
			return "interrupted, sent again"
		}
		return "interrupted: " + detail
	}
	return detail
}

func (in SupervisorInput) Keys() []string {
	if in.DeliveredAt == "" && in.Reason == ReasonBlocked {
		return SupervisorKeys
	}
	return nil
}

func SupervisorRef(id int64) string { return "s" + strconv.FormatInt(id, 10) }

func inputRef(id int64) string { return "i" + strconv.FormatInt(id, 10) }

const supervisorSelect = `SELECT id, harness, model, effort, account, argv, session, status, server_generation, terminal_id, pane_id, pid, start_marker, socket, wake_cursor, reason, created_at, ended_at, switch_model, switch_effort, resume_hold FROM supervisor`

func scanSupervisor(row scanner) (Supervisor, error) {
	var s Supervisor
	var argv string
	err := row.Scan(&s.ID, &s.Harness, &s.Model, &s.Effort, &s.Account, &argv, &s.Session, &s.Status, &s.ServerGeneration, &s.TerminalID, &s.PaneID, &s.PID, &s.StartMarker, &s.Socket, &s.WakeCursor, &s.Reason, &s.CreatedAt, &s.EndedAt, &s.SwitchModel, &s.SwitchEffort, &s.ResumeHold)
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal([]byte(argv), &s.Argv)
}

func getSupervisor(tx *sql.Tx, id int64) (Supervisor, error) {
	s, err := scanSupervisor(tx.QueryRow(supervisorSelect+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Supervisor{}, fmt.Errorf("%w: supervisor %s", ErrNotFound, SupervisorRef(id))
	}
	return s, err
}

func (s *Store) AddSupervisor(ctx context.Context, spec SupervisorSpec) (Supervisor, error) {
	if !slices.Contains(Harnesses, spec.Harness) {
		return Supervisor{}, fmt.Errorf("%w: harness %q must be one of %s", ErrInvalid, spec.Harness, strings.Join(Harnesses, ", "))
	}
	if len(spec.Argv) == 0 {
		return Supervisor{}, fmt.Errorf("%w: supervisor needs a launch command", ErrInvalid)
	}
	argv, err := json.Marshal(spec.Argv)
	if err != nil {
		return Supervisor{}, err
	}
	out := Supervisor{Harness: spec.Harness, Model: spec.Model, Effort: spec.Effort, Account: spec.Account, Argv: spec.Argv, Session: spec.Session, Status: AttemptLaunching, WakeCursor: spec.WakeCursor, CreatedAt: s.stamp()}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var live int64
		err := tx.QueryRow(`SELECT id FROM supervisor WHERE status IN (?, ?)`, AttemptLaunching, AttemptRunning).Scan(&live)
		if err == nil {
			return fmt.Errorf("%w: supervisor %s is already live", ErrConflict, SupervisorRef(live))
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		res, err := tx.Exec(`INSERT INTO supervisor(harness, model, effort, account, argv, session, status, wake_cursor, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			out.Harness, out.Model, out.Effort, out.Account, string(argv), out.Session, out.Status, out.WakeCursor, out.CreatedAt)
		if err != nil {
			return err
		}
		if out.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		if err := emit(tx, out.CreatedAt, "supervisor.launching", 0, SupervisorRef(out.ID)+": "+out.Harness); err != nil {
			return err
		}
		if out.Harness == "opencode" && out.Model != "" {
			return emit(tx, out.CreatedAt, "model.requested", 0, SupervisorRef(out.ID)+": "+askedModel(out.Model, out.Effort))
		}
		return nil
	})
	return out, err
}

func (s *Store) SupervisorRunning(ctx context.Context, id int64, t Terminal) (Supervisor, error) {
	var out Supervisor
	err := s.tx(ctx, func(tx *sql.Tx) error {
		sup, err := getSupervisor(tx, id)
		if err != nil {
			return err
		}
		if sup.Status != AttemptLaunching {
			return fmt.Errorf("%w: supervisor %s is %s and cannot become %s", ErrConflict, SupervisorRef(id), sup.Status, AttemptRunning)
		}
		if _, err := tx.Exec(`UPDATE supervisor SET status = ?, server_generation = ?, terminal_id = ?, pane_id = ?, pid = ?, start_marker = ?, socket = ? WHERE id = ?`,
			AttemptRunning, t.ServerGeneration, t.TerminalID, t.PaneID, t.PID, t.StartMarker, t.Socket, id); err != nil {
			return err
		}
		sup.Status, sup.Terminal = AttemptRunning, t
		out = sup
		return emit(tx, s.stamp(), "supervisor.started", 0, SupervisorRef(id)+": pane "+t.PaneID)
	})
	return out, err
}

var supervisorEnds = map[string][]string{
	AttemptLaunching: {AttemptFailed},
	AttemptRunning:   {AttemptExited, AttemptInterrupted, AttemptStopped},
}

func (s *Store) EndSupervisor(ctx context.Context, id int64, to, reason string) (Supervisor, error) {
	var out Supervisor
	err := s.tx(ctx, func(tx *sql.Tx) error {
		sup, err := getSupervisor(tx, id)
		if err != nil {
			return err
		}
		if !slices.Contains(supervisorEnds[sup.Status], to) {
			return fmt.Errorf("%w: supervisor %s is %s and cannot become %s", ErrConflict, SupervisorRef(id), sup.Status, to)
		}
		now := s.stamp()
		if _, err := tx.Exec(`UPDATE supervisor SET status = ?, reason = ?, ended_at = ? WHERE id = ?`, to, reason, now, id); err != nil {
			return err
		}
		sup.Status, sup.Reason, sup.EndedAt = to, reason, now
		out = sup
		if err := emit(tx, now, "supervisor."+to, 0, SupervisorRef(id)+": "+reason); err != nil || !sup.Interrupted() {
			return err
		}
		held, err := resumeHold(tx, sup, s.now())
		if err != nil || held == "" {
			return err
		}
		if _, err := tx.Exec(`UPDATE supervisor SET resume_hold = ? WHERE id = ?`, held, id); err != nil {
			return err
		}
		out.ResumeHold = held
		return emit(tx, now, "supervisor.resume_held", 0, SupervisorRef(id)+": "+held)
	})
	return out, err
}

func (s *Store) SetSupervisorSwitch(ctx context.Context, id int64, model, effort string) (Supervisor, error) {
	if strings.TrimSpace(model) == "" {
		return Supervisor{}, fmt.Errorf("%w: a switch needs a model and an effort", ErrInvalid)
	}
	return s.setSwitch(ctx, id, model, effort)
}

func (s *Store) CancelSupervisorSwitch(ctx context.Context, id int64) (Supervisor, error) {
	return s.setSwitch(ctx, id, "", "")
}

func (s *Store) setSwitch(ctx context.Context, id int64, model, effort string) (Supervisor, error) {
	var out Supervisor
	err := s.tx(ctx, func(tx *sql.Tx) error {
		sup, err := getSupervisor(tx, id)
		if err != nil {
			return err
		}
		ref := SupervisorRef(id)
		detail := ref + ": to " + strings.Join(strings.Fields(model+" "+effort), " ")
		switch {
		case model != "" && strings.TrimSpace(effort) == "" && sup.Effort != "" && sup.Harness != "opencode":
			return fmt.Errorf("%w: a switch needs a model and an effort", ErrInvalid)
		case sup.Status != AttemptRunning && (model != "" || sup.Live()):
			return fmt.Errorf("%w: supervisor %s is %s; only a running one can switch", ErrConflict, ref, sup.Status)
		case model == "" && !sup.Switching():
			return fmt.Errorf("%w: supervisor %s has no pending switch", ErrConflict, ref)
		case model == "":
			detail = ref + ": canceled"
		case sup.Switching():
			return fmt.Errorf("%w: a switch to %s is already pending; cancel it with `hand supervisor switch --cancel`", ErrConflict, sup.SwitchText())
		}
		if _, err := tx.Exec(`UPDATE supervisor SET switch_model = ?, switch_effort = ? WHERE id = ?`, model, effort, id); err != nil {
			return err
		}
		sup.SwitchModel, sup.SwitchEffort = model, effort
		out = sup
		return emit(tx, s.stamp(), "supervisor.switch", 0, detail)
	})
	return out, err
}

func (s *Store) SetSupervisorSession(ctx context.Context, id int64, session string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		sup, err := getSupervisor(tx, id)
		if err != nil {
			return err
		}
		if sup.Session == session {
			return nil
		}
		if _, err := tx.Exec(`UPDATE supervisor SET session = ? WHERE id = ?`, session, id); err != nil {
			return err
		}
		return emit(tx, s.stamp(), "supervisor.session", 0, SupervisorRef(id)+": "+session)
	})
}

func (s *Store) StampSupervisorSocket(ctx context.Context, id int64, socket string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		sup, err := getSupervisor(tx, id)
		if err != nil || sup.Status != AttemptRunning || sup.Socket != "" {
			return err
		}
		if _, err := tx.Exec(`UPDATE supervisor SET socket = ? WHERE id = ?`, socket, id); err != nil {
			return err
		}
		return emit(tx, s.stamp(), "luvus.socket", 0, SupervisorRef(id)+": "+socket)
	})
}

func (s *Store) LiveSupervisor(ctx context.Context) (Supervisor, bool, error) {
	return s.oneSupervisor(ctx, supervisorSelect+` WHERE status IN (?, ?) ORDER BY id DESC LIMIT 1`, AttemptLaunching, AttemptRunning)
}

func (s *Store) LatestSupervisor(ctx context.Context) (Supervisor, bool, error) {
	return s.oneSupervisor(ctx, supervisorSelect+` ORDER BY id DESC LIMIT 1`)
}

func (s *Store) LastStartedSupervisor(ctx context.Context) (Supervisor, bool, error) {
	all, err := s.Supervisors(ctx)
	if err != nil {
		return Supervisor{}, false, err
	}
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Status != AttemptFailed || all[i].TerminalID != "" {
			return all[i], true, nil
		}
	}
	return Supervisor{}, false, nil
}

func (s *Store) SupervisorOrigin(ctx context.Context, sup Supervisor) (int64, error) {
	if sup.Session == "" {
		return sup.ID, nil
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT MIN(id) FROM supervisor WHERE session = ?`, sup.Session).Scan(&id)
	return id, err
}

func (s *Store) SessionStart(ctx context.Context, session string) (time.Time, bool, error) {
	if session == "" {
		return time.Time{}, false, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT created_at FROM supervisor WHERE session = ?`, session)
	if err != nil {
		return time.Time{}, false, err
	}
	defer rows.Close()
	var first time.Time
	for rows.Next() {
		var at string
		if err := rows.Scan(&at); err != nil {
			return time.Time{}, false, err
		}
		when, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return time.Time{}, false, err
		}
		if first.IsZero() || when.Before(first) {
			first = when
		}
	}
	if err := rows.Err(); err != nil {
		return time.Time{}, false, err
	}
	return first, !first.IsZero(), nil
}

func (s *Store) SupervisorFresh(ctx context.Context, sup Supervisor) (string, bool, error) {
	prefix := SupervisorRef(sup.ID) + ": "
	var detail string
	err := s.db.QueryRowContext(ctx, `SELECT detail FROM event WHERE kind = 'supervisor.fresh' AND detail LIKE ? ORDER BY seq DESC LIMIT 1`, prefix+"%").Scan(&detail)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return strings.TrimPrefix(detail, prefix), true, nil
}

func (s *Store) Supervisors(ctx context.Context) ([]Supervisor, error) {
	return s.supervisors(ctx, supervisorSelect+` ORDER BY id`)
}

func (s *Store) SessionSupervisors(ctx context.Context, session string) ([]Supervisor, error) {
	return s.supervisors(ctx, supervisorSelect+` WHERE session = ? ORDER BY id`, session)
}

func (s *Store) supervisors(ctx context.Context, q string, args ...any) ([]Supervisor, error) {
	rows, err := s.db.QueryContext(ctx, s.readCompat(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Supervisor
	for rows.Next() {
		sup, err := scanSupervisor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sup)
	}
	return out, rows.Err()
}

func (s *Store) SupervisorSessions(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT session FROM supervisor WHERE session != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var session string
		if err := rows.Scan(&session); err != nil {
			return nil, err
		}
		out = append(out, session)
	}
	return out, rows.Err()
}

func (s *Store) oneSupervisor(ctx context.Context, q string, args ...any) (Supervisor, bool, error) {
	sup, err := scanSupervisor(s.db.QueryRowContext(ctx, s.readCompat(q), args...))
	if errors.Is(err, sql.ErrNoRows) {
		return Supervisor{}, false, nil
	}
	return sup, err == nil, err
}

const (
	MaxMessageBytes = 16384
	envelopePrefix  = "[hand v1"
)

var SupervisorKeys = []string{"enter", "esc", "up", "down", "1", "2", "3"}

func CheckMessage(text string) error {
	switch {
	case strings.TrimSpace(text) == "":
		return fmt.Errorf("%w: message must not be empty", ErrInvalid)
	case len(text) > MaxMessageBytes:
		return fmt.Errorf("%w: message is %d bytes; the most is %d", ErrInvalid, len(text), MaxMessageBytes)
	case !utf8.ValidString(text):
		return fmt.Errorf("%w: message is not valid UTF-8", ErrInvalid)
	case strings.HasPrefix(strings.TrimLeftFunc(text, unicode.IsSpace), envelopePrefix):
		return fmt.Errorf("%w: message must not start with %q, which Hand keeps for its own envelopes", ErrInvalid, envelopePrefix)
	}
	for _, ch := range text {
		if unicode.IsControl(ch) && ch != '\n' && ch != '\t' {
			return fmt.Errorf("%w: message holds control character %U; only newlines and tabs are allowed", ErrInvalid, ch)
		}
	}
	return nil
}

func (s *Store) AddSupervisorInput(ctx context.Context, body string) (SupervisorInput, error) {
	if err := CheckMessage(body); err != nil {
		return SupervisorInput{}, err
	}
	in := SupervisorInput{Body: body, CreatedAt: s.stamp()}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO supervisor_input(body, created_at) VALUES (?, ?)`, body, in.CreatedAt)
		if err != nil {
			return err
		}
		if in.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		return emit(tx, in.CreatedAt, "supervisor.input", 0, inputRef(in.ID)+": "+strconv.Itoa(len(body))+" bytes")
	})
	return in, err
}

func (s *Store) NoteSupervisor(ctx context.Context, id int64, kind, detail string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM supervisor WHERE id = ?`, id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: supervisor %s", ErrNotFound, SupervisorRef(id))
		}
		return emit(tx, s.stamp(), "supervisor."+kind, 0, SupervisorRef(id)+": "+detail)
	})
}

const inputColumns = `id, body, created_at, delivered_at, answered_at, reason, reason_detail`

const watchedInputs = `SELECT ` + inputColumns + `, 0 FROM supervisor_input WHERE delivered_at != '' ORDER BY id DESC LIMIT ?`

const deliveredInputs = `SELECT ` + inputColumns + `, ('i' || id || ': typed') IN (SELECT detail FROM event WHERE kind = 'supervisor.delivered') FROM supervisor_input WHERE delivered_at != '' ORDER BY id DESC LIMIT ?`

func (s *Store) DeliveredSupervisorInputs(ctx context.Context, limit int) ([]SupervisorInput, error) {
	return s.inputs(ctx, deliveredInputs, limit)
}

func (s *Store) WatchedSupervisorInputs(ctx context.Context, limit int) ([]SupervisorInput, error) {
	return s.inputs(ctx, watchedInputs, limit)
}

func (s *Store) PendingSupervisorInputs(ctx context.Context) ([]SupervisorInput, error) {
	return s.inputs(ctx, `SELECT `+inputColumns+`, 0 FROM supervisor_input WHERE delivered_at = '' ORDER BY id`)
}

func (s *Store) inputs(ctx context.Context, q string, args ...any) ([]SupervisorInput, error) {
	rows, err := s.db.QueryContext(ctx, s.readCompat(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SupervisorInput
	for rows.Next() {
		var in SupervisorInput
		if err := rows.Scan(&in.ID, &in.Body, &in.CreatedAt, &in.DeliveredAt, &in.AnsweredAt, &in.Reason, &in.ReasonDetail, &in.Typed); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

func (s *Store) SupervisorInput(ctx context.Context, id int64) (SupervisorInput, error) {
	var in SupervisorInput
	err := s.db.QueryRowContext(ctx, `SELECT `+inputColumns+` FROM supervisor_input WHERE id = ?`, id).Scan(&in.ID, &in.Body, &in.CreatedAt, &in.DeliveredAt, &in.AnsweredAt, &in.Reason, &in.ReasonDetail)
	if errors.Is(err, sql.ErrNoRows) {
		return SupervisorInput{}, fmt.Errorf("%w: input %s", ErrNotFound, inputRef(id))
	}
	return in, err
}

func (s *Store) DeliverSupervisorInput(ctx context.Context, inputID int64, typed bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := s.stamp()
		res, err := tx.Exec(`UPDATE supervisor_input SET delivered_at = ?, reason = '', reason_detail = '' WHERE id = ? AND delivered_at = ''`, now, inputID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return fmt.Errorf("%w: input %s is already delivered or does not exist", ErrConflict, inputRef(inputID))
		}
		detail := inputRef(inputID)
		if typed {
			detail += ": typed"
		}
		return emit(tx, now, "supervisor.delivered", 0, detail)
	})
}

func (s *Store) HoldSupervisorInputs(ctx context.Context, reason, detail string) error {
	if !slices.Contains(InputReasons, reason) {
		return fmt.Errorf("%w: input reason %q must be one of %s", ErrInvalid, reason, strings.Join(InputReasons, ", "))
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id FROM supervisor_input WHERE delivered_at = '' AND (reason != ? OR reason_detail != ?) ORDER BY id`, reason, detail)
		if err != nil {
			return err
		}
		var refs []string
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return err
			}
			refs = append(refs, inputRef(id))
		}
		if err := rows.Close(); err != nil || len(refs) == 0 {
			return err
		}
		if _, err := tx.Exec(`UPDATE supervisor_input SET reason = ?, reason_detail = ? WHERE delivered_at = ''`, reason, detail); err != nil {
			return err
		}
		return emit(tx, s.stamp(), "supervisor.held", 0, strings.Join(refs, ", ")+": "+strings.TrimSuffix(reason+": "+detail, ": "))
	})
}

func (s *Store) WaitInputs(ctx context.Context, ids []int64, why string) error {
	return s.decideInputs(ctx, ids, ReasonWaited, why)
}

func (s *Store) InterruptInputs(ctx context.Context, ids []int64, detail string) error {
	return s.decideInputs(ctx, ids, ReasonInterrupted, detail)
}

func (s *Store) decideInputs(ctx context.Context, ids []int64, reason, detail string) error {
	flap := reason == ReasonWaited && (detail == WaitUnknown || detail == WaitNotWait)
	return s.tx(ctx, func(tx *sql.Tx) error {
		var refs []string
		for _, id := range ids {
			res, err := tx.Exec(`UPDATE supervisor_input SET reason = ?, reason_detail = ? WHERE id = ? AND delivered_at != '' AND answered_at = '' AND reason != ? AND (reason != ? OR reason_detail != ?) AND NOT (? AND reason = ? AND reason_detail IN (?, ?))`, reason, detail, id, ReasonInterrupted, reason, detail, flap, ReasonWaited, WaitUnknown, WaitNotWait)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n > 0 {
				refs = append(refs, inputRef(id))
			}
		}
		if len(refs) == 0 {
			return nil
		}
		return emit(tx, s.stamp(), "input."+reason, 0, strings.Join(refs, ", ")+strings.TrimSuffix(": "+detail, ": "))
	})
}

func (s *Store) AnswerSupervisorInput(ctx context.Context, inputID int64, at string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE supervisor_input SET answered_at = ? WHERE id = ? AND delivered_at != '' AND answered_at = ''`, at, inputID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return fmt.Errorf("%w: input %s is not delivered, is already answered or does not exist", ErrConflict, inputRef(inputID))
		}
		return emit(tx, s.stamp(), "supervisor.answered", 0, inputRef(inputID))
	})
}

func (s *Store) TurnSince(ctx context.Context, sup Supervisor) (string, error) {
	e, ok, err := s.LatestEvent(ctx, "supervisor.delivered")
	if err != nil || !ok {
		return sup.CreatedAt, err
	}
	at, e1 := time.Parse(time.RFC3339Nano, e.At)
	born, e2 := time.Parse(time.RFC3339Nano, sup.CreatedAt)
	if e1 != nil || e2 != nil || at.Before(born) {
		return sup.CreatedAt, nil
	}
	return e.At, nil
}

func (s *Store) AdvanceWakeCursor(ctx context.Context, supervisorID, seq int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		sup, err := getSupervisor(tx, supervisorID)
		if err != nil {
			return err
		}
		if seq <= sup.WakeCursor {
			return fmt.Errorf("%w: wake cursor of %s is %d, not before %d", ErrConflict, SupervisorRef(supervisorID), sup.WakeCursor, seq)
		}
		if _, err := tx.Exec(`UPDATE supervisor SET wake_cursor = ? WHERE id = ?`, seq, supervisorID); err != nil {
			return err
		}
		return emit(tx, s.stamp(), "supervisor.delivered", 0, "wake to "+strconv.FormatInt(seq, 10)+" after "+strconv.FormatInt(sup.WakeCursor, 10))
	})
}

func (s *Store) SetSupervisorModel(ctx context.Context, id int64, model, effort string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		sup, err := getSupervisor(tx, id)
		if err != nil || !sup.Live() || (sup.Model == model && sup.Effort == effort) {
			return err
		}
		if _, err := tx.Exec(`UPDATE supervisor SET model = ?, effort = ? WHERE id = ?`, model, effort, id); err != nil {
			return err
		}
		return emit(tx, s.stamp(), "model.changed", 0, strings.Join(strings.Fields(SupervisorRef(id)+": "+model+" "+effort), " "))
	})
}
