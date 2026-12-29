package cli

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

const (
	waitPoll  = 250 * time.Millisecond
	wakeBatch = 50
)

func wakeEvents(ctx context.Context, st *state.Store, after int64) ([]state.Event, error) {
	events, err := st.WakeEventsAfter(ctx, after, state.WakeKinds, wakeBatch)
	if err != nil || len(events) != wakeBatch && !slices.ContainsFunc(events, wakes) {
		return nil, err
	}
	for i, e := range events {
		if e.Rule != state.RuleHanded {
			continue
		}
		prefix, note := "r", st.HandNote
		ref := e.Detail
		switch e.Kind {
		case "attempt.reported":
			_, rest, _ := strings.Cut(e.Detail, ": ")
			ref, _, _ = strings.Cut(rest, " ")
		case "decision.answered":
			prefix, note = "d", st.AnswerNote
		default:
			continue
		}
		id, err := parseID(prefix, ref)
		if err != nil {
			return nil, err
		}
		added, err := note(ctx, id)
		if err != nil {
			return nil, err
		}
		events[i].Detail += added
	}
	return events, nil
}

func wakes(e state.Event) bool {
	return e.Rule != state.RuleReminded && (e.Kind != "attempt.reported" && e.Kind != "decision.answered" || e.Wakes())
}

func init() {
	commands["wait"] = cmdWait
}

func cmdWait(r *runner, args []string) error {
	fs := flags("wait")
	after := fs.Int64("after", -1, "event cursor printed by `hand orient` or the previous wait")
	timeout := fs.Duration("timeout", 0, "give up after this long; 0 waits until an event arrives")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if *timeout < 0 {
		return usageError{"wait: --timeout must not be negative"}
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := r.ctx()
	if *timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *timeout)
		defer cancel()
	}
	query := context.WithoutCancel(ctx)
	last, err := st.LastEventSeq(query)
	if err != nil {
		return err
	}
	cursor := *after
	if cursor > last {
		return fmt.Errorf("%w: --after %d is not a cursor of this fleet (last %d); run `hand orient`", state.ErrInvalid, cursor, last)
	}
	if cursor < 0 {
		cursor = last
	}
	for {
		events, err := wakeEvents(query, st, cursor)
		if err != nil {
			return err
		}
		if len(events) > 0 {
			return r.printWake(events, events[len(events)-1].Seq)
		}
		select {
		case <-ctx.Done():
			return r.printWake(nil, cursor)
		case <-time.After(waitPoll):
		}
	}
}

func (r *runner) printWake(events []state.Event, cursor int64) error {
	rows := make([][]string, 0, len(events))
	for _, e := range events {
		task := ""
		if e.TaskID != 0 {
			task = state.TaskRef(e.TaskID)
		}
		rows = append(rows, []string{strconv.FormatInt(e.Seq, 10), e.Kind, task, e.Detail})
	}
	c := strconv.FormatInt(cursor, 10)
	var d toon.Doc
	d.Rows("events", []string{"seq", "kind", "task", "detail"}, rows)
	d.Field("cursor", c)
	d.Help("Wait again: `hand wait --after " + c + "`")
	return r.print(&d)
}
