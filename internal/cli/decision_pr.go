package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/atqamz/hand/internal/forge"
	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

type holdError struct{ msg string }

func (e holdError) Error() string { return e.msg }

func (r *runner) approval(ctx context.Context, st *state.Store, rawURL, approve, question string, override bool) (state.PRApproval, error) {
	if rawURL == "" || approve == "" {
		return state.PRApproval{}, usageError{"--pr and --approve-option go together"}
	}
	asked := state.Decision{Question: strings.TrimSpace(question), PR: state.PRApproval{Approve: approve}}
	switch o, one := asked.ApprovingOption(); {
	case o.Key == "":
		return state.PRApproval{}, fmt.Errorf("%w: the question has no option %s to approve with", state.ErrInvalid, approve)
	case !one:
		return state.PRApproval{}, fmt.Errorf("%w: more than one line of the question is numbered %s; number only the choices, each once", state.ErrInvalid, approve)
	case o.Other():
		return state.PRApproval{}, fmt.Errorf("%w: option %s starts with `Other`, which the Board, Desktop and the phone answer only with a note, and a note approves no merge; give it another label", state.ErrInvalid, approve)
	}
	ref, err := forge.Parse(rawURL)
	if err != nil {
		return state.PRApproval{}, fmt.Errorf("%w: %s", state.ErrInvalid, err)
	}
	info, err := forge.Read(ctx, ref, r.env.Getenv("PATH"))
	if err != nil {
		return state.PRApproval{}, fmt.Errorf("%w: cannot read the pull request: %s", state.ErrInvalid, err)
	}
	if !info.Open {
		return state.PRApproval{}, fmt.Errorf("%w: the pull request is not open", state.ErrInvalid)
	}
	if info.Checks == state.ChecksNone && !override {
		if _, err := r.gateList(ctx, st, ref); err != nil {
			return state.PRApproval{}, fmt.Errorf("%w: no check is reported for %s and the gate list gives none (%s), so `hand decision check` would refuse the yes; when the checks only have not started, ask again once they are reported; when the repository has none, ask with `--override` and say so in the question", state.ErrInvalid, state.ShortHead(info.Head), err)
		}
	}
	return state.PRApproval{URL: ref.URL, Head: info.Head, Checks: info.Checks, Approve: approve, Override: override}, nil
}

func cmdDecisionCheck(r *runner, args []string) error {
	pos, err := parse(flags("decision check"), args, 1)
	if err != nil {
		return err
	}
	id, err := parseID("d", pos[0])
	if err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	d, err := st.Decision(context.Background(), id)
	if err != nil {
		return err
	}
	ref, info, err := r.holds(context.Background(), d)
	if err != nil {
		return err
	}
	doc := decisionDoc(d)
	doc.Field("approved", d.PR.Short())
	doc.Field("head", info.Head)
	doc.Field("checks", info.Checks)
	if d.PR.Override {
		doc.Field("override", "yes")
	}
	doc.Field("merge", ref.MergeCommand(info.Head))
	doc.Help("Hand does not merge; run the merge line above")
	return r.print(doc)
}

func (r *runner) holds(ctx context.Context, d state.Decision) (forge.Ref, forge.Info, error) {
	id := state.DecisionRef(d.ID)
	hold := func(format string, a ...any) (forge.Ref, forge.Info, error) {
		return forge.Ref{}, forge.Info{}, holdError{fmt.Sprintf(format, a...)}
	}
	if err := approves(d); err != nil {
		return forge.Ref{}, forge.Info{}, err
	}
	ref, err := forge.Parse(d.PR.URL)
	if err != nil {
		return forge.Ref{}, forge.Info{}, holdError{id + ": " + err.Error()}
	}
	info, err := forge.Read(ctx, ref, r.env.Getenv("PATH"))
	if err != nil {
		return hold("cannot read %s: %s", d.PR.URL, strings.TrimPrefix(err.Error(), "invalid: "))
	}
	switch {
	case !info.Open:
		return hold("approved %s, the pull request is no longer open", d.PR.Short())
	case info.Head != d.PR.Head:
		return hold("approved %s, head is now %s", d.PR.Short(), state.ShortHead(info.Head))
	case info.Checks != state.ChecksGreen && !d.PR.Override:
		return hold("approved %s, checks are %s", d.PR.Short(), checksWord(info.Checks))
	}
	return ref, info, nil
}

func approves(d state.Decision) error {
	id := state.DecisionRef(d.ID)
	hold := func(format string, a ...any) error { return holdError{fmt.Sprintf(format, a...)} }
	switch {
	case !d.PR.Set():
		return hold("%s has no pull request; ask with `hand decision ask --pr URL --approve-option N tN`", id)
	case d.Status == state.DecisionOpen:
		return hold("%s is still open, not answered", id)
	case d.Status != state.DecisionAnswered:
		return hold("%s was %s, not answered", id, d.Status)
	}
	if d.Approves() {
		return nil
	}
	switch key := d.ChosenKey(); {
	case key == "":
		return hold("%s answer does not choose option %s", id, d.PR.Approve)
	case key != d.PR.Approve:
		return hold("%s chose option %s, the approving option is %s", id, key, d.PR.Approve)
	}
	o, ok := d.ApprovingOption()
	if !ok {
		return hold("%s approves no merge: its question does not have exactly one option %s; ask the question again with each choice numbered once", id, d.PR.Approve)
	}
	if d.NoteBelow() {
		return hold(`%s answer has text below option %s, and a note there approves no merge: only "%s" with nothing typed below it approves; ask the question again`, id, d.PR.Approve, o.Value())
	}
	return hold(`%s answer starts with option %s but its first line is not that option's line: only "%s" approves; ask the question again`, id, d.PR.Approve, o.Value())
}

func checksWord(checks string) string {
	if checks == state.ChecksNone {
		return "not reported"
	}
	return checks
}

func prFields(doc *toon.Doc, p state.PRApproval) {
	if !p.Set() {
		return
	}
	doc.Field("pr", p.URL)
	doc.Field("commit", p.Short())
	doc.Field("checks", p.Checks)
	doc.Field("approve", p.Approve)
	if p.Override {
		doc.Field("override", "yes")
	}
}
