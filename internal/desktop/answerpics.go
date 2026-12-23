package desktop

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/atqamz/hand/internal/desktop/kit"
)

const (
	answerFeature   = "answer_attachments"
	answerUnchecked = "Could not check this board for pictures in an answer. Try again."
	answerTooOld    = "This board is too old to take a picture in an answer. Update hand on its host."
	answerPicsMax   = 10
	answerNotImage  = "Only a picture can be attached to an answer."
)

var pictureExt = []string{".png", ".jpg", ".jpeg", ".gif", ".webp"}

func isPicture(path string) bool {
	return slices.Contains(pictureExt, strings.ToLower(filepath.Ext(path)))
}

func (a *App) resetAnswer(ref string) {
	for _, ch := range a.answerPics {
		if ch.cancel != nil {
			ch.cancel()
		}
	}
	a.answerRef, a.AnswerChoice, a.AnswerNote = ref, "", ""
	a.AnswerChoices = nil
	a.answerPics, a.answerSay, a.answerWhy = nil, "", ""
	a.answerChecking = 0
	a.answerGen++
}

func (a *App) answerPicAt(id int) int {
	for i := range a.answerPics {
		if a.answerPics[i].id == id {
			return i
		}
	}
	return -1
}

func (a *App) answerPicNames() (names []string, busy, failed bool) {
	for _, ch := range a.answerPics {
		switch ch.state {
		case chipReady:
			names = append(names, ch.file.Name)
		case chipFailed:
			failed = true
		default:
			busy = true
		}
	}
	return names, busy, failed
}

func (a *App) PickAnswerPictures() {
	if a.Pick == nil || !a.canAttach() || a.locked() {
		return
	}
	pick := a.Pick
	a.checkedAnswerPictures(0, nil, func() func() {
		paths := pick()
		return func() { a.AttachAnswer(paths...) }
	})
}

type answerTake struct {
	title  string
	attach func()
}

func (a *App) takeAnswerPictures(takes ...answerTake) {
	if len(takes) == 0 || !a.canAttach() || a.locked() {
		return
	}
	lost := func() {
		for _, t := range takes {
			a.chipSeq++
			a.answerPics = append(a.answerPics, chip{id: a.chipSeq, state: chipFailed, title: t.title, err: answerUnchecked,
				retry: true, again: func() { a.takeAnswerPictures(t) }})
		}
	}
	a.checkedAnswerPictures(len(takes), lost, func() func() {
		return func() {
			for _, t := range takes {
				t.attach()
			}
		}
	})
}

func (a *App) checkedAnswerPictures(held int, lost func(), pick func() func()) {
	gen, fleet, ref, model := a.answerGen, a.Fleet.ID, a.answerRefOpen(), a.Model
	ctx, cancel := context.WithTimeout(a.Context, a.pollTimeout())
	a.answerChecking += held
	a.offload(func() func() {
		defer cancel()
		features, err := model.Features(ctx, fleet)
		if err != nil || !slices.Contains(features, answerFeature) {
			say := answerTooOld
			if err != nil {
				say = answerUnchecked
			}
			return func() {
				if gen == a.answerGen {
					a.answerChecking -= held
					a.answerSay = say
					if err != nil && lost != nil {
						lost()
					} else {
						a.answerWhy = say
					}
				}
			}
		}
		attach := pick()
		return func() {
			if gen != a.answerGen {
				return
			}
			a.answerChecking -= held
			if fleet == a.Fleet.ID && ref == a.answerRefOpen() {
				a.answerWhy = ""
				attach()
			}
		}
	})
}

func (a *App) pasteAnswerImage(clip ui.Services) bool {
	b := clipPicture(clip)
	if b == nil {
		return false
	}
	a.takeAnswerPictures(answerTake{pasteName, func() { a.AttachAnswerBytes(b) }})
	return true
}

func (a *App) answerTarget(c *ui.Context, el ui.Element, d DecisionDetail) (veil bool) {
	if d.Decision.Status != "open" || a.locked() || !a.canAttach() {
		return false
	}
	if keyAnswerPaste.pressed(c) {
		a.pasteAnswerImage(c.Services())
	}
	var dropped []answerTake
	for _, path := range slices.Clone(el.DroppedFiles()) {
		dropped = append(dropped, answerTake{shownText(filepath.Base(path)), func() { a.AttachAnswer(path) }})
	}
	a.takeAnswerPictures(dropped...)
	return el.FileDragOver()
}

func (a *App) answerRefOpen() string {
	if a.Screen == BoardScreen {
		return a.Decision.Decision.Ref
	}
	return a.Ref
}

func (a *App) answerFail(title string, r *refusal, src string) {
	a.chipSeq++
	a.answerPics = append(a.answerPics, chip{id: a.chipSeq, state: chipFailed, title: title, err: r.msg, retry: r.retry, src: src})
	a.answerSay = title + " was not attached: " + r.msg
}

func (a *App) AttachAnswer(paths ...string) {
	if !a.canAttach() {
		return
	}
	for _, path := range paths {
		var r *refusal
		if !isPicture(path) {
			r = &refusal{answerNotImage, false}
		}
		a.addAnswerPic(chip{title: shownText(filepath.Base(path)), src: path}, r)
	}
}

func (a *App) AttachAnswerBytes(data []byte) {
	if !a.canAttach() {
		return
	}
	var r *refusal
	if len(data) > uploadMax {
		r = overCap(int64(len(data)))
	}
	a.addAnswerPic(chip{title: pasteName, size: int64(len(data)), data: data}, r)
}

func (a *App) addAnswerPic(ch chip, r *refusal) {
	if len(a.answerPics) >= answerPicsMax {
		r = &refusal{"At most 10 pictures go in one answer.", false}
	}
	if r != nil {
		a.answerFail(ch.title, r, "")
		return
	}
	a.chipSeq++
	ch.id, ch.state = a.chipSeq, chipUploading
	a.answerPics = append(a.answerPics, ch)
	a.uploadAnswerPic(ch.id)
}

func (a *App) uploadAnswerPic(id int) {
	i := a.answerPicAt(id)
	if i < 0 {
		return
	}
	ctx, cancel := context.WithCancel(a.Context)
	ch := &a.answerPics[i]
	ch.state, ch.err, ch.retry, ch.cancel = chipUploading, "", false, cancel
	src, data, title, model, fleet, gen := ch.src, ch.data, ch.title, a.Model, a.Fleet.ID, a.answerGen
	a.offload(func() func() {
		var f InboxFile
		body, err := data, error(nil)
		if body == nil {
			body, err = readUpload(src)
		}
		if err == nil {
			f, err = model.UploadInbox(ctx, fleet, title, body)
		}
		cancel()
		return func() { a.answerPicUploaded(gen, id, f, err) }
	})
}

func (a *App) answerPicUploaded(gen, id int, f InboxFile, err error) {
	i := a.answerPicAt(id)
	if gen != a.answerGen || i < 0 {
		return
	}
	ch := &a.answerPics[i]
	ch.cancel = nil
	a.answerWhy = ""
	if err != nil {
		ch.state = chipFailed
		ch.err, ch.retry = uploadFailure(err)
		a.answerSay = ch.title + " was not attached: " + ch.err
		return
	}
	ch.state, ch.file, ch.data = chipReady, f, nil
	a.answerSay = "Attached " + shownText(f.Label)
}

func (a *App) RetryAnswerPicture(id int) {
	i := a.answerPicAt(id)
	if a.locked() || i < 0 || a.answerPics[i].state != chipFailed || !a.answerPics[i].retry {
		return
	}
	if again := a.answerPics[i].again; again != nil {
		a.RemoveAnswerPicture(id)
		again()
		return
	}
	a.uploadAnswerPic(id)
}

func (a *App) RemoveAnswerPicture(id int) {
	i := a.answerPicAt(id)
	if i < 0 {
		return
	}
	if a.answerPics[i].cancel != nil {
		a.answerPics[i].cancel()
	}
	a.answerPics = append(a.answerPics[:i], a.answerPics[i+1:]...)
	a.answerWhy = ""
}

func (a *App) answerPictures(c *ui.Context, k kit.Colors) {
	if a.answerSay != "" {
		c.Announce(a.answerSay)
		a.answerSay = ""
	}
	ui.Row(c).Gap(kit.Space8).AlignItems(ui.Center).Wrap().Children(func() {
		if kit.Button(c, k, "answer-picture", "Add picture", 0, a.locked() || a.Pick == nil) {
			a.PickAnswerPictures()
		}
		if a.answerWhy != "" {
			ui.Text(c, a.answerWhy).FontSize(kit.Meta.Size).TextColor(k.Fail)
		}
	})
	if len(a.answerPics) == 0 {
		return
	}
	removed, retried := 0, 0
	kit.ChipRow(c, func() {
		for _, ch := range a.answerPics {
			title := a.chipTitle(ch)
			tone, verb := kit.ChipReady, "Remove "
			switch ch.state {
			case chipUploading:
				tone = kit.ChipBusy
			case chipFailed:
				tone, verb = kit.ChipFail, "Dismiss "
			}
			remove, retry, _ := kit.AttachChip(c, k, kit.Chip{
				Key: "answer-pic:" + strconv.Itoa(ch.id), Badge: chipKind(title), Name: title, Meta: a.chipMeta(ch),
				Remove: verb + title, Tone: tone, Retry: ch.retry && ch.state == chipFailed,
			})
			if remove {
				removed = ch.id
			}
			if retry {
				retried = ch.id
			}
		}
	})
	if removed != 0 {
		a.RemoveAnswerPicture(removed)
	}
	if retried != 0 {
		a.RetryAnswerPicture(retried)
	}
}
