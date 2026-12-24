package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/atqamz/hand/internal/fsx"
	"github.com/atqamz/hand/internal/inbox"
)

const maxDraft = 64 << 10

// DraftDir names the desktop's state folder for composer drafts.
func DraftDir(getenv func(string) string) string {
	if dir := strings.TrimSpace(getenv("XDG_STATE_HOME")); dir != "" {
		return filepath.Join(dir, "hand-desktop", "drafts")
	}
	if runtime.GOOS == "windows" {
		if dir := strings.TrimSpace(getenv("LOCALAPPDATA")); dir != "" {
			return filepath.Join(dir, "hand-desktop", "drafts")
		}
	}
	home := strings.TrimSpace(getenv("HOME"))
	if home == "" {
		home = strings.TrimSpace(getenv("USERPROFILE"))
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "state", "hand-desktop", "drafts")
}

type Drafts struct {
	Dir string
}

func (d Drafts) path(fleet string) (string, error) { return d.pathFor(fleet, ".txt") }

func (d Drafts) pathFor(fleet, ext string) (string, error) {
	if !fleetIDShape.MatchString(fleet) {
		return "", fmt.Errorf("%q is not a fleet id", fleet)
	}
	if d.Dir == "" {
		return "", errors.New("the desktop has no draft folder")
	}
	return filepath.Join(d.Dir, fleet+ext), nil
}

func (d Drafts) Load(fleet string) string {
	path, err := d.path(fleet)
	if err != nil {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxDraft+1))
	if err != nil || len(raw) > maxDraft {
		return ""
	}
	return string(raw)
}

func (d Drafts) Save(fleet, text string) error {
	path, err := d.path(fleet)
	if err != nil {
		return err
	}
	if len(text) > maxDraft {
		return fmt.Errorf("the draft is %d bytes; the most is %d", len(text), maxDraft)
	}
	if text == "" {
		return d.remove(path)
	}
	return d.write(path, text)
}

func (d Drafts) write(path, text string) error {
	if err := os.MkdirAll(d.Dir, 0o700); err != nil {
		return err
	}
	return fsx.WriteFile(path, 0o600, func(w io.Writer) error { _, err := io.WriteString(w, text); return err })
}

// LoadFiles reads the files the draft had attached. Only names the board could
// have answered survive, so a hand-edited file cannot name another path.
func (d Drafts) LoadFiles(fleet string) []InboxFile {
	path, err := d.pathFor(fleet, ".files")
	if err != nil {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxDraft+1))
	var files, kept []InboxFile
	if err != nil || len(raw) > maxDraft || json.Unmarshal(raw, &files) != nil {
		return nil
	}
	for _, f := range files {
		if inbox.Stored.MatchString(f.Name) {
			kept = append(kept, f)
		}
	}
	return kept
}

func (d Drafts) SaveFiles(fleet string, files []InboxFile) error {
	path, err := d.pathFor(fleet, ".files")
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return d.remove(path)
	}
	raw, err := json.Marshal(files)
	if err != nil {
		return err
	}
	if len(raw) > maxDraft {
		return fmt.Errorf("the attached files take %d bytes; the most is %d", len(raw), maxDraft)
	}
	return d.write(path, string(raw))
}

// ClearIf removes the draft only while it still holds text, so a send cannot
// delete a newer draft another window saved meanwhile.
func (d Drafts) ClearIf(fleet, text string) error {
	path, err := d.path(fleet)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if string(raw) != text {
		return nil
	}
	return d.remove(path)
}

func (d Drafts) remove(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

type draftKey struct{ fleet, ref string }

// draftWriter writes drafts on one goroutine, keeping only the latest text per
// fleet and running a clear after the writes it follows. Without a window it
// writes inline, as Boot reads.
type draftWriter struct {
	drafts Drafts
	report func(k draftKey, text string, err error)
	inline bool
	mu     sync.Mutex
	next   map[draftKey]string
	failed map[string]draftFailure
	lost   map[draftKey]string
	wake   chan struct{}
	clears chan draftClear
	flush  chan chan struct{}
}

// draftFailure is the text a save refused, kept so a fleet switch can show it.
type draftFailure struct {
	text string
	err  error
}

type draftClear struct {
	fleet string
	text  string
	reply chan error
}

func newDraftWriter(d Drafts, report func(k draftKey, text string, err error), inline bool) *draftWriter {
	w := &draftWriter{
		drafts: d,
		report: report,
		inline: inline,
		next:   map[draftKey]string{},
		failed: map[string]draftFailure{},
		lost:   map[draftKey]string{},
		wake:   make(chan struct{}, 1),
		clears: make(chan draftClear),
		flush:  make(chan chan struct{}),
	}
	if !inline {
		go w.run()
	}
	return w
}

func (w *draftWriter) Save(fleet, text string) { w.put(draftKey{fleet: fleet}, text) }

func (w *draftWriter) SaveAnswer(fleet, ref, raw string) { w.put(draftKey{fleet, ref}, raw) }

func (w *draftWriter) put(k draftKey, text string) {
	if w.inline {
		w.save(k, text)
		return
	}
	w.mu.Lock()
	w.next[k] = text
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *draftWriter) ClearIf(fleet, text string) error {
	if w.inline {
		return w.done(fleet, w.drafts.ClearIf(fleet, text))
	}
	return w.request(draftClear{fleet: fleet, text: text, reply: make(chan error, 1)})
}

// unsaved reports the text a save refused, as a fleet switch reads it.
func (w *draftWriter) unsaved(fleet string) (draftFailure, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	u, ok := w.failed[fleet]
	return u, ok
}

func (w *draftWriter) Flush() {
	if w.inline {
		return
	}
	done := make(chan struct{})
	w.flush <- done
	<-done
}

func (w *draftWriter) retryAnswers() {
	w.Flush()
	w.mu.Lock()
	lost := maps.Clone(w.lost)
	w.mu.Unlock()
	for k, text := range lost {
		w.put(k, text)
	}
	w.Flush()
}

func (w *draftWriter) recordAnswer(k draftKey, text string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		w.lost[k] = text
		return
	}
	delete(w.lost, k)
}

func (w *draftWriter) request(op draftClear) error {
	w.clears <- op
	return <-op.reply
}

func (w *draftWriter) run() {
	for {
		if w.writeOne() {
			continue
		}
		select {
		case <-w.wake:
		case op := <-w.clears:
			for w.writeOne() {
			}
			op.reply <- w.clear(op)
		case done := <-w.flush:
			for w.writeOne() {
			}
			close(done)
		}
	}
}

func (w *draftWriter) writeOne() bool {
	w.mu.Lock()
	k, text, ok := draftKey{}, "", false
	for f, t := range w.next {
		k, text, ok = f, t, true
		delete(w.next, f)
		break
	}
	w.mu.Unlock()
	if !ok {
		return false
	}
	w.save(k, text)
	return true
}

func (w *draftWriter) save(k draftKey, text string) {
	var err error
	if k.ref == "" {
		err = w.drafts.Save(k.fleet, text)
		w.record(k.fleet, text, err)
	} else {
		err = w.drafts.saveAnswer(k.fleet, k.ref, text)
		w.recordAnswer(k, text, err)
	}
	w.report(k, text, err)
}

func (w *draftWriter) clear(op draftClear) error {
	return w.done(op.fleet, w.drafts.ClearIf(op.fleet, op.text))
}

func (w *draftWriter) done(fleet string, err error) error {
	if err == nil {
		w.mu.Lock()
		delete(w.failed, fleet)
		w.mu.Unlock()
	}
	return err
}

func (w *draftWriter) record(fleet, text string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		w.failed[fleet] = draftFailure{text: text, err: err}
		return
	}
	delete(w.failed, fleet)
}
