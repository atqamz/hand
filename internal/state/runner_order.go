package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	MaxOrderBody   = 64 << 10
	MaxOrderAnswer = 64 << 10
	MaxRunnerBatch = 500
	maxItemDetail  = 500
	maxLimitReset  = 40 * 24 * time.Hour
)

var OrderKinds = []string{"attempt.start", "attempt.send", "attempt.keys", "attempt.read", "attempt.stop", "attempt.clean", "accounts.list", "accounts.add", "accounts.remove", "roster", "ping"}

var ErrGap = errors.New("a runner batch starts after the host's watermark")

var sentDetail = regexp.MustCompile(`^(` + reminderSent + `)?[0-9]{1,9} bytes$`)

var itemName = regexp.MustCompile(`^[a-z][a-z0-9_.]{0,31}$`)

type Order struct {
	ID         int64
	Runner     int64
	Kind       string
	Body       string
	CreatedAt  string
	AnsweredAt string
	Answer     string
}

func (o Order) Answered() bool { return o.AnsweredAt != "" }

func OrderRef(id int64) string { return "o" + strconv.FormatInt(id, 10) }

const orderSelect = `SELECT id, runner, kind, body, created_at, answered_at, answer FROM runner_order`

func scanOrder(row scanner) (Order, error) {
	var o Order
	return o, row.Scan(&o.ID, &o.Runner, &o.Kind, &o.Body, &o.CreatedAt, &o.AnsweredAt, &o.Answer)
}

func (s *Store) EnqueueOrder(ctx context.Context, runnerID int64, kind, body string) (Order, error) {
	if !slices.Contains(OrderKinds, kind) {
		return Order{}, fmt.Errorf("%w: an order is one of %s", ErrInvalid, strings.Join(OrderKinds, ", "))
	}
	if body == "" {
		body = "{}"
	}
	if err := checkOrderBody(body); err != nil {
		return Order{}, err
	}
	var o Order
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		o, err = s.orderTx(tx, runnerID, kind, body)
		return err
	})
	if err != nil {
		return Order{}, err
	}
	return o, nil
}

func (s *Store) orderTx(tx *sql.Tx, runnerID int64, kind, body string) (Order, error) {
	r, err := getRunner(tx, "id", runnerID)
	if err != nil {
		return Order{}, err
	}
	o := Order{Runner: runnerID, Kind: kind, Body: body, CreatedAt: s.stamp()}
	if err := tx.QueryRow(`INSERT INTO runner_order(runner, kind, body, created_at) VALUES (?, ?, ?, ?) RETURNING id`, o.Runner, o.Kind, o.Body, o.CreatedAt).Scan(&o.ID); err != nil {
		return Order{}, err
	}
	return o, emit(tx, o.CreatedAt, "runner.ordered", 0, r.detail()+" "+OrderRef(o.ID)+" "+kind)
}

func checkOrderBody(body string) error {
	var obj map[string]json.RawMessage
	if len(body) > MaxOrderBody || json.Unmarshal([]byte(body), &obj) != nil || obj == nil {
		return fmt.Errorf("%w: an order body is one JSON object under %d bytes", ErrInvalid, MaxOrderBody)
	}
	return nil
}

func (s *Store) OpenOrders(ctx context.Context, runnerID int64) ([]Order, error) {
	rows, err := s.db.QueryContext(ctx, orderSelect+` WHERE runner = ? AND answered_at = '' ORDER BY id`, runnerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) Order(ctx context.Context, runnerID, id int64) (Order, error) {
	o, err := scanOrder(s.db.QueryRowContext(ctx, orderSelect+` WHERE id = ? AND runner = ?`, id, runnerID))
	if errors.Is(err, sql.ErrNoRows) {
		return Order{}, fmt.Errorf("%w: order %s", ErrNotFound, OrderRef(id))
	}
	return o, err
}

func (s *Store) AnswerOrder(ctx context.Context, runnerID, id int64, created, answer string) (Order, bool, error) {
	if len(answer) > MaxOrderAnswer {
		return Order{}, false, fmt.Errorf("%w: an order answer is under %d bytes", ErrInvalid, MaxOrderAnswer)
	}
	var o Order
	first := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		first = false
		var err error
		if o, err = scanOrder(tx.QueryRow(orderSelect+` WHERE id = ? AND runner = ? AND created_at = ?`, id, runnerID, created)); errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: order %s", ErrNotFound, OrderRef(id))
		} else if err != nil {
			return err
		}
		if o.Answered() {
			return nil
		}
		r, err := getRunner(tx, "id", runnerID)
		if err != nil {
			return err
		}
		o.AnsweredAt, o.Answer = s.stamp(), answer
		if _, err := tx.Exec(`UPDATE runner_order SET answered_at = ?, answer = ? WHERE id = ?`, o.AnsweredAt, o.Answer, o.ID); err != nil {
			return err
		}
		first = true
		return emitAnswer(tx, r, o)
	})
	if err != nil {
		return Order{}, false, err
	}
	return o, first, nil
}

func emitAnswer(tx *sql.Tx, r Runner, o Order) error {
	var answer struct {
		Error string `json:"error"`
	}
	var body struct {
		Attempt int64  `json:"attempt"`
		Text    string `json:"text"`
	}
	changes := o.Kind == "attempt.send" || o.Kind == "attempt.stop" || o.Kind == "attempt.clean"
	if !changes || json.Unmarshal([]byte(o.Answer), &answer) != nil || answer.Error == "" || json.Unmarshal([]byte(o.Body), &body) != nil {
		return emit(tx, o.AnsweredAt, "runner.answered", 0, r.detail()+" "+OrderRef(o.ID)+" "+o.Kind)
	}
	var task int64
	if err := tx.QueryRow(`SELECT task_id FROM attempt WHERE id = ?`, body.Attempt).Scan(&task); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	why := answer.Error
	if len(body.Text) >= 8 && strings.Contains(why, body.Text) {
		why = "the runner's reason quotes the message, so it is left out"
	}
	return emit(tx, o.AnsweredAt, "order.failed", task, AttemptRef(body.Attempt)+": "+strings.TrimPrefix(o.Kind, "attempt.")+" "+OrderRef(o.ID)+" on runner "+r.Name+": "+cleanDetail(why))
}

const startCreatedAt = `SELECT COALESCE((SELECT created_at FROM runner_order WHERE runner = ? AND kind = 'attempt.start' AND json_extract(body, '$.attempt') = ?), '')`

func (s *Store) StartCreatedAt(ctx context.Context, runnerID, attempt int64) (at string, err error) {
	return at, s.db.QueryRowContext(ctx, startCreatedAt, runnerID, attempt).Scan(&at)
}

type RunnerItem struct {
	Seq     int64  `json:"seq"`
	Kind    string `json:"kind"`
	Name    string `json:"name,omitempty"`
	Task    int64  `json:"task,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Attempt int64  `json:"attempt,omitempty"`
	Status  string `json:"status,omitempty"`
	Body    string `json:"body,omitempty"`
	Next    string `json:"next,omitempty"`
	Until   string `json:"until,omitempty"`

	Files []ItemFile `json:"files,omitempty"`

	StartCreatedAt string `json:"start_created_at,omitempty"`
}

type ItemRejected struct {
	Seq    int64
	Reason string
}

type BatchResult struct {
	Through  int64
	Kept     int64
	Applied  int
	Rejected []ItemRejected
}

func cleanDetail(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, s)), " ")
	if rs := []rune(s); len(rs) > maxItemDetail {
		s = string(rs[:maxItemDetail])
	}
	return s
}

func rejectedDetail(r Runner, it RunnerItem, why error) string {
	what := "#" + strconv.FormatInt(it.Seq, 10) + " " + it.Kind
	if it.Attempt > 0 {
		what += " " + AttemptRef(it.Attempt)
	}
	return r.detail() + " " + cleanDetail(what+": "+why.Error())
}

func rejectable(err error) bool {
	return errors.Is(err, ErrInvalid) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict)
}

func (s *Store) applyItem(ctx context.Context, tx *sql.Tx, r Runner, it RunnerItem) error {
	switch it.Kind {
	case "event":
		if !itemName.MatchString(it.Name) {
			return fmt.Errorf("%w: an event name is a lowercase word of letters, digits, _ and .", ErrInvalid)
		}
		if it.Task < 0 {
			return fmt.Errorf("%w: task %d", ErrInvalid, it.Task)
		}
		if it.Task != 0 {
			var one int
			if err := tx.QueryRow(`SELECT 1 FROM task WHERE id = ?`, it.Task).Scan(&one); errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: task %s", ErrNotFound, TaskRef(it.Task))
			} else if err != nil {
				return err
			}
		}
		return emit(tx, s.stamp(), "runner.event", it.Task, r.detail()+" "+it.Name+": "+cleanDetail(it.Detail))
	case "running", "report", "noted", "ended", "cleaned":
		return s.applyAttemptItem(ctx, tx, r, it)
	}
	return fmt.Errorf("%w: an item is an event, a report, running, noted, ended or cleaned", ErrInvalid)
}

func (s *Store) applyAttemptItem(ctx context.Context, tx *sql.Tx, r Runner, it RunnerItem) error {
	a, err := getAttempt(tx, it.Attempt)
	if err != nil {
		return err
	}
	if a.RunnerID != r.ID {
		return fmt.Errorf("%w: attempt %s does not run on runner %s", ErrConflict, AttemptRef(it.Attempt), r.Name)
	}
	var started string
	if err := tx.QueryRow(startCreatedAt, r.ID, a.ID).Scan(&started); err != nil {
		return err
	}
	if it.StartCreatedAt != started {
		return fmt.Errorf("%w: the item is not from the start order of attempt %s", ErrConflict, AttemptRef(a.ID))
	}
	running := func() error {
		_, err := s.runningTx(tx, a.ID, Terminal{}, "on runner "+r.Name)
		return err
	}
	switch it.Kind {
	case "running":
		if a.Status != AttemptLaunching {
			return nil
		}
		return running()
	case "report":
		var until time.Time
		if it.Until != "" {
			if until, err = time.Parse(time.RFC3339, it.Until); err != nil {
				return fmt.Errorf("%w: until %q is not an RFC 3339 time", ErrInvalid, it.Until)
			}
			if soonest := s.now().Add(2 * time.Minute); until.Before(soonest) {
				until = soonest
			}
		}
		if a.Status == AttemptLaunching {
			if err := running(); err != nil {
				return err
			}
		}
		rep, err := s.addReportTx(tx, a.ID, it.Status, it.Body, it.Next, until, false, "")
		if err != nil {
			return err
		}
		return s.takeFiles(tx, r, rep, it.Files)
	case "noted":
		return s.applyNoted(ctx, tx, r, a, it)
	case "ended":
		if !a.Live() {
			return nil
		}
		if a.Status == AttemptLaunching && it.Status != AttemptFailed {
			if err := running(); err != nil {
				return err
			}
		}
		_, err = s.endTx(tx, a.ID, it.Status, cleanDetail(it.Detail), nil)
		return err
	}
	if a.CleanedAt != "" {
		return nil
	}
	_, err = s.cleanTx(tx, a.ID, "on runner "+r.Name)
	return err
}

func (s *Store) applyNoted(ctx context.Context, tx *sql.Tx, r Runner, a Attempt, it RunnerItem) error {
	var until time.Time
	if it.Until != "" {
		var err error
		if until, err = time.Parse(time.RFC3339, it.Until); err != nil {
			return fmt.Errorf("%w: until %q is not an RFC 3339 time", ErrInvalid, it.Until)
		}
		if until.Sub(s.now()) > maxLimitReset {
			if it.Name != "limited" {
				return fmt.Errorf("%w: until %q is more than %d days ahead", ErrInvalid, it.Until, int(maxLimitReset.Hours())/24)
			}
			until = time.Time{}
		}
	}
	kind, detail := "attempt."+it.Name, cleanDetail(it.Detail)
	switch it.Name {
	case "blocked", "long", "keys", "unreadable", "checked", "quiet":
	case "working", "turn_started":
		detail = ""
	case "sent":
		if !sentDetail.MatchString(detail) {
			return fmt.Errorf("%w: a sent item says how many bytes were sent", ErrInvalid)
		}
	case "unsent":
		kind, detail = "order.failed", "send reminder: "+detail
	case "limited":
		if detail = strings.TrimSpace(cutStamp(" " + detail)); !until.IsZero() {
			detail += " (~" + until.UTC().Format(time.RFC3339) + ")"
		}
	case "reset":
		if until.IsZero() {
			return fmt.Errorf("%w: a reset item needs its time", ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: a noted item is %s, unsent, unreadable, checked, quiet or reset", ErrInvalid, strings.Join(toldKinds, ", "))
	}
	if !a.Live() {
		return nil
	}
	ref := AttemptRef(a.ID)
	switch it.Name {
	case "quiet":
		_, _, _, err := s.turnEndTx(ctx, tx, a.ID, detail, it.Status == RuleReminded)
		return err
	case "reset":
		last, _, err := lastAttemptEvent(ctx, tx, a.ID)
		if err != nil || last.Kind != "attempt.limited" {
			return err
		}
		if it.Status == "continues" {
			ref += continuesNote
		}
		return emit(tx, s.stamp(), "limit.reset", 0, AccountLabel(a.Harness, a.Account)+" on runner "+r.Name+" reset at "+until.UTC().Format(time.RFC3339)+": waiting "+ref)
	}
	return emit(tx, s.stamp(), kind, a.TaskID, ref+": "+detail)
}

func (s *Store) ApplyRunnerBatch(ctx context.Context, runnerID int64, items []RunnerItem) (BatchResult, error) {
	if len(items) > MaxRunnerBatch {
		return BatchResult{}, fmt.Errorf("%w: a batch holds at most %d items", ErrInvalid, MaxRunnerBatch)
	}
	var res BatchResult
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res = BatchResult{}
		r, err := getRunner(tx, "id", runnerID)
		if err != nil {
			return err
		}
		res.Through = r.Through
		next := r.Through + 1
		for _, it := range items {
			if it.Seq <= r.Through {
				continue
			}
			if it.Seq != next {
				res = BatchResult{Through: r.Through, Kept: r.Through}
				return fmt.Errorf("%w: item %d follows watermark %d", ErrGap, it.Seq, next-1)
			}
			if _, err := tx.Exec(`SAVEPOINT item`); err != nil {
				return err
			}
			err := s.applyItem(ctx, tx, r, it)
			switch {
			case err == nil:
				res.Applied++
				_, err = tx.Exec(`RELEASE item`)
			case rejectable(err):
				if _, rerr := tx.Exec(`ROLLBACK TO item`); rerr != nil {
					return rerr
				}
				if _, rerr := tx.Exec(`RELEASE item`); rerr != nil {
					return rerr
				}
				res.Rejected = append(res.Rejected, ItemRejected{Seq: it.Seq, Reason: cleanDetail(err.Error())})
				err = emit(tx, s.stamp(), "runner.rejected", 0, rejectedDetail(r, it, err))
			}
			if err != nil {
				return err
			}
			res.Through, next = it.Seq, it.Seq+1
		}
		res.Kept = res.Through
		if res.Through != r.Through {
			_, err = tx.Exec(`UPDATE runner SET through = ? WHERE id = ?`, res.Through, runnerID)
		}
		return err
	})
	if err != nil {
		if errors.Is(err, ErrGap) {
			return res, err
		}
		return BatchResult{}, err
	}
	return res, nil
}
