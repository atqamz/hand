package cli

import (
	"context"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/transcript"
)

type paneTurn struct {
	ref, harness, account, pane string
	session                     func() string
}

func (w *watcher) turnBegan(ref, born, status string) (from time.Time) {
	if w.begun == nil {
		w.begun = map[string]time.Time{}
	}
	switch status {
	case "working":
		if at, seen := w.begun[ref]; !seen {
			w.begun[ref], _ = time.Parse(time.RFC3339Nano, born)
		} else if at.IsZero() {
			w.begun[ref] = w.r.env.Now()
		}
	case "idle", "done":
		from = w.begun[ref]
		w.begun[ref] = time.Time{}
	}
	return from
}

func (w *watcher) attemptTurn(ctx context.Context, a state.Attempt) paneTurn {
	return paneTurn{state.AttemptRef(a.ID), a.Harness, a.Account, a.PaneID, func() string {
		if a.Harness == "codex" {
			return (&codexSource{transcriptSource{w, a.Harness}}).attemptSession(ctx, a)
		}
		return argvValue(a.Argv, "--session-id")
	}}
}

func (w *watcher) liftLimit(ctx context.Context, c luvus.Client, t paneTurn, from time.Time) error {
	if from.IsZero() {
		return nil
	}
	limit, ok, err := w.st.ActiveLimit(ctx, t.harness, t.account)
	if err != nil || !ok || !from.After(limit.Since) {
		return err
	}
	s, err := c.Read(ctx, t.pane, luvus.ScreenLines)
	if err != nil {
		return nil
	}
	if stands, _ := harness.LimitStands(t.harness, s.Text); stands {
		return nil
	}
	if _, failed := harness.APIError(t.harness, s.Text); failed {
		return nil
	}
	session := t.session()
	w.r.proofReader().Prefer(session, harness.AccountFolder(w.r.env.Getenv, t.harness, t.account))
	proofs, ok := w.r.proof(ctx, t.harness, session)
	if !ok {
		return nil
	}
	answered, model := proofs.Answered(t.harness, session)
	if at, err := time.Parse(time.RFC3339Nano, answered); err != nil || at.Before(from) {
		return nil
	}
	return w.st.LiftLimit(ctx, t.harness, harness.LimitProvider(t.harness), t.ref, harness.ClaudeFamily(model), from)
}

func (r *runner) proofReader() *transcript.Reader {
	if r.proofs == nil {
		r.proofs = &transcript.Reader{Paths: r.transcriptPaths()}
	}
	return r.proofs
}

func (r *runner) proof(ctx context.Context, name, session string) (*transcript.Reader, bool) {
	if session == "" {
		return nil, false
	}
	r.proofReader()
	return r.proofs, r.proofs.Refresh(ctx, name, session, r.home) == nil
}

func (r *runner) refusedAfter(ctx context.Context, name, session string, end time.Time) (answeredBy string, refused bool) {
	proofs, ok := r.proof(ctx, name, session)
	if !ok {
		return "", false
	}
	at, err := time.Parse(time.RFC3339Nano, proofs.Refused(name, session))
	if err != nil || !at.After(end) {
		return "", false
	}
	_, answeredBy = proofs.Answered(name, session)
	return answeredBy, true
}

func (r *runner) refusedOneModel(ctx context.Context, name, session, line string, end time.Time) bool {
	limited := state.LimitModel(line)
	if limited == "" {
		return false
	}
	answeredBy, refused := r.refusedAfter(ctx, name, session, end)
	return refused && harness.ClaudeFamily(answeredBy) != limited
}
