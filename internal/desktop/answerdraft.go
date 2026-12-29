package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/inbox"
)

const answerExt = ".answer"

var decisionRefShape = regexp.MustCompile(`^d[1-9][0-9]*$`)

var errAnswerTooLong = errors.New("the answer draft is too long")

type answerDraft struct {
	Asked   string      `json:"asked,omitempty"`
	Choice  string      `json:"choice,omitempty"`
	Choices []string    `json:"choices,omitempty"`
	Note    string      `json:"note,omitempty"`
	Files   []InboxFile `json:"files,omitempty"`
}

func (d Drafts) answerPath(fleet, ref string) (string, error) {
	if !decisionRefShape.MatchString(ref) {
		return "", errors.New("not a decision ref")
	}
	return d.pathFor(fleet, "."+ref+answerExt)
}

func (d Drafts) loadAnswer(fleet, ref string) (answerDraft, bool) {
	var out answerDraft
	path, err := d.answerPath(fleet, ref)
	if err != nil {
		return out, false
	}
	f, err := os.Open(path)
	if err != nil {
		return out, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxDraft+1))
	if err != nil || len(raw) > maxDraft || json.Unmarshal(raw, &out) != nil {
		return answerDraft{}, false
	}
	out.Files = slices.DeleteFunc(out.Files, func(f InboxFile) bool { return !inbox.Stored.MatchString(f.Name) })
	return out, true
}

func (d Drafts) saveAnswer(fleet, ref, raw string) error {
	path, err := d.answerPath(fleet, ref)
	if err != nil {
		return err
	}
	if raw == "" {
		return d.remove(path)
	}
	if len(raw) > maxDraft {
		return errAnswerTooLong
	}
	return d.write(path, raw)
}

func (d Drafts) answerRefs(fleet string) (refs []string) {
	if !fleetIDShape.MatchString(fleet) || d.Dir == "" {
		return nil
	}
	entries, err := os.ReadDir(d.Dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		rest, mine := strings.CutPrefix(e.Name(), fleet+".")
		ref, answer := strings.CutSuffix(rest, answerExt)
		if mine && answer && decisionRefShape.MatchString(ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}

func (k keptAnswer) draft() string {
	d := answerDraft{Choice: k.choice, Choices: k.choices, Note: k.note}
	for _, ch := range k.pics {
		if ch.state == chipReady || ch.state == chipChecking {
			d.Files = append(d.Files, ch.file)
		}
	}
	if d.Choice == "" && len(d.Choices) == 0 && d.Note == "" && len(d.Files) == 0 {
		return ""
	}
	d.Asked = k.asked
	raw, err := json.Marshal(d)
	if err != nil {
		return ""
	}
	return string(raw)
}

func (a *App) saveAnswer(key string, k keptAnswer) bool {
	fleet, ref, ok := strings.Cut(key, "\x00")
	if a.secretNotes[key] {
		k.note = ""
	}
	raw := k.draft()
	if !ok || raw == a.answersOnDisk[key] {
		return false
	}
	if a.answersOnDisk == nil {
		a.answersOnDisk = map[string]string{}
	}
	a.answersOnDisk[key] = raw
	a.draftWriter().SaveAnswer(fleet, ref, raw)
	return true
}

func (a *App) keepAnswer() {
	why := a.answerWhy
	unsaved := why == draftNotSaved || why == draftTooLong
	if unsaved {
		a.answerWhy = ""
	}
	if !a.saveAnswer(a.answerFor, a.liveAnswer()) && unsaved {
		a.answerWhy = why
	}
}

func (a *App) answerNotSaved(key, why string) {
	if key == a.answerFor {
		a.answerWhy = why
		return
	}
	if kept, ok := a.answers[key]; ok {
		kept.why = why
		a.answers[key] = kept
	}
}

func (a *App) storedAnswer(key string) (keptAnswer, bool) {
	fleet, ref, _ := strings.Cut(key, "\x00")
	d, ok := a.drafts().loadAnswer(fleet, ref)
	if !ok {
		return keptAnswer{}, false
	}
	k := keptAnswer{asked: d.Asked, choice: d.Choice, choices: d.Choices, note: d.Note}
	for _, f := range d.Files {
		a.chipSeq++
		k.pics = append(k.pics, chip{id: a.chipSeq, state: chipChecking, file: f, title: shownText(f.Label), size: f.Size})
	}
	if a.answersOnDisk == nil {
		a.answersOnDisk = map[string]string{}
	}
	a.answersOnDisk[key] = k.draft()
	if k.choice != "" || len(k.choices) > 0 {
		if a.unseenPick == nil {
			a.unseenPick = map[string]bool{}
		}
		a.unseenPick[key] = true
	}
	return k, true
}

func (a *App) checkStoredPictures(key string) {
	fleet, _, _ := strings.Cut(key, "\x00")
	var pics []chip
	for _, ch := range a.answerPics {
		if ch.state == chipChecking {
			pics = append(pics, ch)
		}
	}
	model := a.Model
	if len(pics) == 0 || model == nil {
		return
	}
	ctx, cancel := context.WithTimeout(a.Context, a.pollTimeout())
	a.offload(func() func() {
		defer cancel()
		sizes, gone := make([]int64, len(pics)), make([]bool, len(pics))
		for i, ch := range pics {
			n, err := model.InboxHead(ctx, fleet, ch.file.Name)
			sizes[i], gone[i] = n, notFound(err)
		}
		return func() {
			a.onAnswer(key, func() {
				for i, ch := range pics {
					at := a.answerPicAt(ch.id)
					switch {
					case at < 0:
					case gone[i]:
						a.answerPics = slices.Delete(a.answerPics, at, at+1)
						a.answerWhy = ch.title + " is no longer in inbox/"
						a.answerSay = a.answerWhy
					default:
						a.answerPics[at].state = chipReady
						if sizes[i] > 0 {
							a.answerPics[at].file.Size = sizes[i]
						}
					}
				}
			})
		}
	})
}

func notFound(err error) bool {
	var api *APIError
	return errors.As(err, &api) && api.Status == http.StatusNotFound
}

func askedPrint(d DecisionDetail) string {
	parts := []any{d.Decision.Question, d.Body, d.Decision.Multi}
	for _, o := range d.Options {
		parts = append(parts, o.Key, o.Value, o.Label, o.Note)
	}
	raw, err := json.Marshal(parts)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func (a *App) answerAsks(d DecisionDetail) {
	if d.Decision.Ref == "" || a.answerFor != answerKey(a.Fleet.ID, d.Decision.Ref) {
		return
	}
	asked := askedPrint(d)
	if a.answerAsked != "" && a.answerAsked != asked {
		a.AnswerChoice, a.AnswerChoices = "", nil
	}
	a.answerAsked = asked
	if d.Secret != nil {
		if a.secretNotes == nil {
			a.secretNotes = map[string]bool{}
		}
		a.secretNotes[a.answerFor] = true
	}
}

func (a *App) sweepAnswers() {
	fleet, model := a.Fleet.ID, a.Model
	if model == nil {
		return
	}
	for _, ref := range a.drafts().answerRefs(fleet) {
		key := answerKey(fleet, ref)
		if slices.ContainsFunc(a.Status.Needs.Items, func(n Need) bool { return n.Kind == "decision" && n.Decision == ref }) {
			delete(a.swept, key)
			continue
		}
		if a.swept[key] {
			continue
		}
		if a.swept == nil {
			a.swept = map[string]bool{}
		}
		a.swept[key] = true
		ctx, cancel := context.WithTimeout(a.Context, a.pollTimeout())
		a.offload(func() func() {
			defer cancel()
			d, err := model.Decision(ctx, fleet, ref)
			return func() {
				switch {
				case err != nil && !notFound(err):
					delete(a.swept, key)
				case err == nil && d.Decision.Status != "" && d.Decision.Status != "open":
					a.closeAnswer(fleet, ref, d.Decision.Answer)
				}
			}
		})
	}
}

func unsentNote(note, answer string) bool {
	note = strings.TrimSpace(note)
	return note != "" && !strings.Contains("\n"+answer+"\n", "\n"+note+"\n")
}

func (a *App) closeAnswer(fleet, ref, answer string) {
	key, kept := answerKey(fleet, ref), false
	a.onAnswer(key, func() {
		if kept = !a.secretNotes[key] && unsentNote(a.AnswerNote, answer); kept {
			a.setLiveAnswer(keptAnswer{note: a.AnswerNote})
		}
	})
	if !kept {
		a.dropAnswer(fleet, ref)
		return
	}
	a.keptNotes = append(a.keptNotes, key)
}

func (a *App) noteToMessage(ref string) {
	line := "Note on " + ref + ": " + strings.TrimSpace(a.AnswerNote)
	if !strings.Contains("\n"+a.Draft+"\n", "\n"+line+"\n") {
		if strings.TrimSpace(a.Draft) != "" {
			line = strings.TrimRight(a.Draft, " \n") + "\n" + line
		}
		a.Draft = line
	}
	a.saveDraft()
	a.flushDraft()
	a.draftWriter().Flush()
	a.focusMessage()
	if _, unsaved := a.draftWriter().unsaved(a.Fleet.ID); !unsaved {
		a.dropAnswer(a.Fleet.ID, ref)
	}
}
