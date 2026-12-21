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
)

var OrderKinds = []string{"attempt.start", "attempt.send", "attempt.keys", "attempt.read", "attempt.stop", "attempt.clean", "roster", "ping"}

var ErrGap = errors.New("a runner batch starts after the host's watermark")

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
	var obj map[string]json.RawMessage
	if len(body) > MaxOrderBody || json.Unmarshal([]byte(body), &obj) != nil || obj == nil {
		return Order{}, fmt.Errorf("%w: an order body is one JSON object under %d bytes", ErrInvalid, MaxOrderBody)
	}
	o := Order{Runner: runnerID, Kind: kind, Body: body}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		r, err := getRunner(tx, "id", runnerID)
		if err != nil {
			return err
		}
		o.CreatedAt = s.stamp()
		if err := tx.QueryRow(`INSERT INTO runner_order(runner, kind, body, created_at) VALUES (?, ?, ?, ?) RETURNING id`, o.Runner, o.Kind, o.Body, o.CreatedAt).Scan(&o.ID); err != nil {
			return err
		}
		return emit(tx, o.CreatedAt, "runner.ordered", 0, r.detail()+" "+OrderRef(o.ID)+" "+kind)
	})
	if err != nil {
		return Order{}, err
	}
	return o, nil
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

func (s *Store) AnswerOrder(ctx context.Context, runnerID, id int64, answer string) (Order, bool, error) {
	if len(answer) > MaxOrderAnswer {
		return Order{}, false, fmt.Errorf("%w: an order answer is under %d bytes", ErrInvalid, MaxOrderAnswer)
	}
	var o Order
	first := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		first = false
		var err error
		if o, err = scanOrder(tx.QueryRow(orderSelect+` WHERE id = ? AND runner = ?`, id, runnerID)); errors.Is(err, sql.ErrNoRows) {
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
		return emit(tx, o.AnsweredAt, "runner.answered", 0, r.detail()+" "+OrderRef(o.ID)+" "+o.Kind)
	})
	if err != nil {
		return Order{}, false, err
	}
	return o, first, nil
}

type RunnerItem struct {
	Seq     int64
	Kind    string
	Name    string
	Task    int64
	Detail  string
	Attempt int64
	Status  string
	Body    string
	Next    string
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

func rejectable(err error) bool {
	return errors.Is(err, ErrInvalid) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict)
}

func (s *Store) applyItem(tx *sql.Tx, r Runner, it RunnerItem) error {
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
	case "report":
		a, err := getAttempt(tx, it.Attempt)
		if err != nil {
			return err
		}
		if a.RunnerID != r.ID {
			return fmt.Errorf("%w: attempt %s does not run on runner %s", ErrConflict, AttemptRef(it.Attempt), r.Name)
		}
		_, err = s.addReportTx(tx, it.Attempt, it.Status, it.Body, it.Next, time.Time{})
		return err
	}
	return fmt.Errorf("%w: an item is an event or a report", ErrInvalid)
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
		for i, it := range items {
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
			err := s.applyItem(tx, r, it)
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
				err = emit(tx, s.stamp(), "runner.rejected", 0, r.detail()+" #"+strconv.FormatInt(it.Seq, 10)+" "+items[i].Kind)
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
