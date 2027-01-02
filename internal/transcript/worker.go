package transcript

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	workerKeep  = 50
	workerChunk = 256 << 10
	workerLimit = 32 << 20
	workerCache = 16
)

var (
	ErrTooLarge = errors.New("the newest part of the session file is too large to read")
	ErrMoving   = errors.New("the session file changed while it was read")

	toolName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
)

type Conversation struct {
	Entries []Entry
	More    bool
}

type workerFile struct {
	path string
	size int64
	at   time.Time
}

type workerRead struct {
	files []workerFile
	said  Conversation
	err   error
}

func (r *Reader) Worker(ctx context.Context, id string) (Conversation, error) {
	if !sessionID.MatchString(id) {
		return Conversation{}, ErrNoSession
	}
	files := r.workerFiles(id)
	if len(files) == 0 {
		return Conversation{}, ErrNoSession
	}
	r.mu.Lock()
	seen, ok := r.workers[id]
	r.mu.Unlock()
	if ok && slices.EqualFunc(seen.files, files, func(a, b workerFile) bool {
		return a.path == b.path && a.size == b.size && a.at.Equal(b.at)
	}) {
		return seen.said, seen.err
	}
	said, err := readWorker(ctx, r.opener(), files)
	if err != nil && !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrUnreadable) {
		return Conversation{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.workers == nil {
		r.workers = map[string]workerRead{}
	}
	for old := range r.workers {
		if len(r.workers) < workerCache {
			break
		}
		delete(r.workers, old)
	}
	r.workers[id] = workerRead{files, said, err}
	return said, err
}

func (r *Reader) workerFiles(id string) []workerFile {
	var out []workerFile
	for _, root := range r.homes(id, "claude", r.Paths.Claude, "projects") {
		folders, _ := os.ReadDir(root)
		for _, folder := range folders {
			path := filepath.Join(root, folder.Name(), id+".jsonl")
			fi, err := os.Lstat(path)
			if err != nil || !fi.Mode().IsRegular() || slices.ContainsFunc(out, func(f workerFile) bool { return f.path == path }) {
				continue
			}
			out = append(out, workerFile{path, fi.Size(), fi.ModTime()})
		}
	}
	slices.SortStableFunc(out, func(a, b workerFile) int { return b.at.Compare(a.at) })
	return out
}

type workerTail struct {
	newest       []Entry
	seen         map[string]bool
	lines, known int
	left         int64
}

func readWorker(ctx context.Context, open func(string) (OpenedFile, error), files []workerFile) (Conversation, error) {
	t := workerTail{seen: map[string]bool{}, left: workerLimit}
	whole := true
	for _, file := range files {
		end, err := t.file(ctx, open, file)
		if err != nil {
			return Conversation{}, err
		}
		if whole = whole && end; !whole || len(t.newest) > workerKeep {
			break
		}
	}
	switch {
	case len(t.newest) == 0 && !whole:
		return Conversation{}, ErrTooLarge
	case t.lines > 0 && t.known == 0:
		return Conversation{}, ErrUnreadable
	}
	more := !whole || len(t.newest) > workerKeep
	entries := slices.Clone(t.newest[:min(len(t.newest), workerKeep)])
	slices.Reverse(entries)
	return Conversation{entries, more}, nil
}

func (t *workerTail) file(ctx context.Context, open func(string) (OpenedFile, error), file workerFile) (bool, error) {
	f, err := open(file.path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, ErrNoSession
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	var pieces [][]byte
	last := true
	line := func(head []byte) {
		whole := head
		if len(pieces) > 0 {
			slices.Reverse(pieces)
			whole = slices.Concat(append([][]byte{head}, pieces...)...)
			pieces = nil
		}
		if !last || json.Valid(whole) {
			t.line(whole)
		}
		last = false
	}
	for at := file.size; at > 0; {
		n := min(at, workerChunk)
		if t.left < n {
			return false, nil
		}
		t.left -= n
		at -= n
		chunk := make([]byte, n)
		if _, err := f.Seek(at, io.SeekStart); err != nil {
			return false, err
		}
		if err := readWhole(ctx, f, chunk); err != nil {
			return false, err
		}
		for {
			i := bytes.LastIndexByte(chunk, '\n')
			if i < 0 {
				break
			}
			line(chunk[i+1:])
			if len(t.newest) > workerKeep {
				return true, nil
			}
			chunk = chunk[:i]
		}
		pieces = append(pieces, chunk)
	}
	line(nil)
	return true, nil
}

func readWhole(ctx context.Context, f io.Reader, into []byte) error {
	for len(into) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := f.Read(into)
		into = into[n:]
		if len(into) > 0 && errors.Is(err, io.EOF) {
			return ErrMoving
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
	}
	return nil
}

func (t *workerTail) line(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	t.lines++
	var rec struct {
		Type         string `json:"type"`
		UUID         string `json:"uuid"`
		Timestamp    string `json:"timestamp"`
		IsMeta       bool   `json:"isMeta"`
		IsSidechain  bool   `json:"isSidechain"`
		IsCompact    bool   `json:"isCompactSummary"`
		OnlyInRecord bool   `json:"isVisibleInTranscriptOnly"`
		IsAPIError   bool   `json:"isApiErrorMessage"`
		Message      struct {
			Model   string          `json:"model"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(claudeSlim(line), &rec) != nil || rec.Type == "" {
		return
	}
	t.known++
	if rec.UUID != "" {
		if t.seen[rec.UUID] {
			return
		}
		t.seen[rec.UUID] = true
	}
	switch {
	case rec.IsSidechain, rec.IsMeta:
		return
	case rec.IsCompact:
		t.newest = append(t.newest, Entry{Role: "hand", Text: "context compacted", At: rec.Timestamp})
		return
	case rec.Type != "assistant", rec.OnlyInRecord, rec.Message.Model == "<synthetic>" && !rec.IsAPIError:
		return
	}
	var blocks []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(rec.Message.Content, &blocks) != nil {
		return
	}
	for _, b := range slices.Backward(blocks) {
		e := Entry{Role: "worker", Text: strings.TrimSpace(b.Text), At: rec.Timestamp}
		if b.Type == "tool_use" {
			e.Role, e.Text = "tool", claudeTool(b.Name, b.Input)
		} else if b.Type != "text" {
			continue
		}
		if e.Text != "" {
			t.newest = append(t.newest, e)
		}
	}
}

func claudeTool(name string, raw json.RawMessage) string {
	var in struct {
		File     string `json:"file_path"`
		Notebook string `json:"notebook_path"`
		Command  string `json:"command"`
	}
	_ = json.Unmarshal(raw, &in)
	file := strings.TrimRight(cmp.Or(in.File, in.Notebook), `/\`)
	file = cmp.Or(file[strings.LastIndexAny(file, `/\`)+1:], "a file")
	switch name {
	case "Read", "NotebookRead":
		return "Read " + file
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		return "Changed " + file
	case "Bash", "PowerShell":
		return "Ran " + cmp.Or(safeCommand(in.Command), "a command")
	case "Grep", "Glob", "LS":
		return "Searched the files"
	case "Agent", "Task":
		return "Ran a subagent"
	case "WebFetch":
		return "Read a web page"
	case "WebSearch":
		return "Searched the web"
	}
	if !toolName.MatchString(name) {
		return "Used a tool"
	}
	return "Used " + name
}
