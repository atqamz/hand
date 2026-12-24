package cli

import (
	"context"
	"fmt"

	"github.com/atqamz/hand/internal/state"
)

func (w *watcher) noteCapped(ctx context.Context, a state.Attempt, group string) {
	if e, ok := readMemoryEvents(group); ok && e.own > 0 {
		if limit, ok := readValue(group, "memory.max"); ok {
			w.tellCapped(ctx, a, group, state.CappedMemory, " of "+gib(limit)+"; the system ends processes of this worker")
		}
	}
	if refused, limit, ok := readRefusals(group); ok && refused > 0 {
		w.tellCapped(ctx, a, group, state.CappedTasks, fmt.Sprintf(" of %d processes and threads; new ones are refused", limit))
	}
}

func (w *watcher) tellCapped(ctx context.Context, a state.Attempt, group, limit, rest string) {
	key := group + " " + limit
	if w.r.slice.told[key] {
		return
	}
	if err := w.st.NoteAttemptCapped(ctx, a.ID, a.PID, limit, rest); err != nil {
		w.say(state.AttemptRef(a.ID) + " capped: " + err.Error())
		return
	}
	if w.r.slice.told == nil {
		w.r.slice.told = map[string]bool{}
	}
	w.r.slice.told[key] = true
}
