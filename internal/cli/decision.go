package cli

import (
	"context"
	"fmt"

	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

var decisionCommands = map[string]handler{
	"ask":      cmdDecisionAsk,
	"answer":   cmdDecisionAnswer,
	"withdraw": cmdDecisionWithdraw,
	"list":     cmdDecisionList,
	"show":     cmdDecisionShow,
	"check":    cmdDecisionCheck,
}

func init() {
	commands["decision"] = func(r *runner, args []string) error { return sub(r, args, "decision", decisionCommands) }
}

func decisionDoc(d state.Decision) *toon.Doc {
	var doc toon.Doc
	doc.Field("decision", state.DecisionRef(d.ID))
	doc.Field("task", state.TaskRef(d.TaskID))
	doc.Field("status", d.Status)
	if d.Multi {
		doc.Field("multi", "yes")
	}
	return &doc
}

const maxQuestionBytes = 4 * state.MaxQuestion

func cmdDecisionAsk(r *runner, args []string) error {
	fs := flags("decision ask")
	file := fs.String("file", "", "file holding the question, or - for stdin")
	multi := fs.Bool("multi", false, "the operator may choose several options")
	prURL := fs.String("pr", "", "pull or merge request this decision approves a merge of")
	approve := fs.String("approve-option", "", "option that approves the merge of --pr")
	override := fs.Bool("override", false, "the question asks to override a red or running check of --pr")
	to := fs.String("to", "", "attempt that a plain choice from the listed options goes straight to")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 || (*file == "") != (len(pos) == 2) || len(pos) > 2 {
		return usageError{"usage: hand decision ask [--multi] [--file PATH|-] [--to aN | --pr URL --approve-option N [--override]] tN [QUESTION]; give exactly one of --file or QUESTION"}
	}
	if *multi && (*prURL != "" || *approve != "" || *override) {
		return usageError{"--multi cannot go with --pr, --approve-option or --override; a merge approval picks one option"}
	}
	id, err := parseID("t", pos[0])
	if err != nil {
		return err
	}
	var target int64
	if *to != "" {
		if *prURL != "" || *approve != "" || *override {
			return usageError{"--to cannot go with --pr, --approve-option or --override; a merge approval is for the supervisor"}
		}
		if target, err = parseID("a", *to); err != nil {
			return err
		}
	}
	question := ""
	if len(pos) == 2 {
		question = pos[1]
	}
	if *file != "" {
		if question, err = r.readText(*file, maxQuestionBytes+1); err != nil {
			return err
		}
		if len(question) > maxQuestionBytes {
			return fmt.Errorf("%w: question must be 1-%d characters", state.ErrInvalid, state.MaxQuestion)
		}
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	if err := r.checkPictures(question); err != nil {
		return err
	}
	var pr state.PRApproval
	if *prURL != "" || *approve != "" || *override {
		if pr, err = r.approval(context.Background(), st, *prURL, *approve, question, *override); err != nil {
			return err
		}
	}
	var d state.Decision
	switch {
	case target != 0:
		d, err = st.AskTo(context.Background(), id, question, *multi, target)
	case *multi:
		d, err = st.AskMulti(context.Background(), id, question)
	default:
		d, err = st.AskPR(context.Background(), id, question, pr)
	}
	if err != nil {
		return err
	}
	doc := decisionDoc(d)
	if target != 0 {
		doc.Field("to", state.AttemptRef(target))
	}
	return r.print(doc)
}

func cmdDecisionAnswer(r *runner, args []string) error {
	fs := flags("decision answer")
	by := fs.String("by", "operator", "who answered")
	pos, err := parse(fs, args, 2)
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
	card, isCard, err := st.SecretCard(context.Background(), id)
	if err != nil {
		return err
	}
	var d state.Decision
	var to int64
	why := ""
	if isCard {
		if err := r.needTerminal("decision answer "+state.DecisionRef(id), r.terminal()); err != nil {
			return err
		}
		d, err = st.AnswerSecret(context.Background(), id, pos[1], *by, state.ChosenGrant(card, pos[1]))
	} else {
		held, heldErr := r.watchHeld()
		d, to, why, err = st.AnswerRouted(context.Background(), id, pos[1], *by, heldErr == nil && held)
	}
	if err != nil {
		return err
	}
	doc := decisionDoc(d)
	if miss := d.ApprovalMiss(); miss != "" {
		doc.Field("warn", miss)
	}
	switch {
	case to == 0:
	case why == "":
		doc.Field("direct", "yes: Hand sends this answer to "+state.AttemptRef(to)+" and does not wake the supervisor for it")
	default:
		doc.Field("direct", "no: "+why+"; the supervisor is woken")
	}
	return r.print(doc)
}

func cmdDecisionWithdraw(r *runner, args []string) error {
	pos, err := parse(flags("decision withdraw"), args, 1)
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
	d, err := st.Withdraw(context.Background(), id)
	if err != nil {
		return err
	}
	return r.print(decisionDoc(d))
}

func cmdDecisionShow(r *runner, args []string) error {
	pos, err := parse(flags("decision show"), args, 1)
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
	doc := decisionDoc(d)
	prFields(doc, d.PR)
	doc.Field("question", d.Question)
	if d.Status == state.DecisionAnswered {
		doc.Field("answer", d.Answer)
		doc.Field("answered_by", d.AnsweredBy)
	}
	if d.ClosedAt != "" {
		doc.Field("closed_at", d.ClosedAt)
	}
	return r.print(doc)
}

func cmdDecisionList(r *runner, args []string) error {
	fs := flags("decision list")
	limit := fs.Int("limit", 50, "maximum rows")
	all := fs.Bool("all", false, "include answered and withdrawn decisions")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	st, err := r.store()
	if err != nil {
		return err
	}
	defer st.Close()
	var doc toon.Doc
	if *all {
		ds, err := st.Decisions(context.Background(), 0, *limit)
		if err != nil {
			return err
		}
		rows := make([][]string, 0, len(ds))
		for _, d := range ds {
			rows = append(rows, []string{state.DecisionRef(d.ID), state.TaskRef(d.TaskID), d.Status, d.Question})
		}
		doc.Rows("decisions", []string{"id", "task", "status", "question"}, rows)
		doc.Help(append(moreHint(len(rows), *limit), "Read an answer: `hand decision show dN`")...)
		return r.print(&doc)
	}
	ds, err := st.OpenDecisions(context.Background(), 0, *limit)
	if err != nil {
		return err
	}
	doc.Rows("decisions", []string{"id", "task", "question"}, decisionRows(ds))
	doc.Help(append(moreHint(len(ds), *limit), "Answered and withdrawn ones: `hand decision list --all`")...)
	return r.print(&doc)
}

func decisionRows(ds []state.Decision) [][]string {
	rows := make([][]string, 0, len(ds))
	for _, d := range ds {
		rows = append(rows, []string{state.DecisionRef(d.ID), state.TaskRef(d.TaskID), d.Question})
	}
	return rows
}
