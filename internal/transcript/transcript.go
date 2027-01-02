package transcript

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

type Status struct {
	Context, Window int64
	Compactions     int
	Selected        string
	Model, Effort   string
	ModelAt         string
}

type answer struct{ at, model string }
type Usage struct {
	Input      int64
	CacheWrite int64
	CacheRead  int64
	Output     int64
}

func (u Usage) Known() bool { return u.Input+u.CacheWrite+u.CacheRead+u.Output > 0 }

func (u Usage) Total() int64 { return u.Input + u.CacheWrite + u.CacheRead + u.Output }

func (u Usage) Add(v Usage) Usage {
	return Usage{
		Input:      u.Input + v.Input,
		CacheWrite: u.CacheWrite + v.CacheWrite,
		CacheRead:  u.CacheRead + v.CacheRead,
		Output:     u.Output + v.Output,
	}
}

type Entry struct {
	Role   string
	Text   string
	At     string
	Queued bool
}

type Call struct {
	ID, Tool, Command string
}

var (
	ErrNoSession  = errors.New("waiting for the session…")
	ErrUnreadable = errors.New("transcript not readable (format may have changed)")
	ErrNoCalls    = errors.New("the harness's record does not show which tool call is running")
)

type Paths struct {
	Claude       string
	Codex        string
	Opencode     string
	OpencodeData string
	Agy          string
	Copilot      string
	Omp          string
	CommandCode  string
	Accounts     func(harness string) []string
}

func (p Paths) homes(harness, first, sub string) []string {
	out := []string{filepath.Join(first, sub)}
	if p.Accounts != nil {
		for _, folder := range p.Accounts(harness) {
			out = append(out, filepath.Join(folder, sub))
		}
	}
	return out
}

func (r *Reader) Prefer(id, folder string) {
	if folder != "" {
		r.own.Store(id, folder)
	}
}

func (r *Reader) homes(id, harness, first, sub string) []string {
	out := r.Paths.homes(harness, first, sub)
	if own, ok := r.own.Load(id); ok {
		out = slices.Insert(out, 0, filepath.Join(own.(string), sub))
	}
	return out
}

type Reader struct {
	own      sync.Map
	Paths    Paths
	OpenFile func(string) (OpenedFile, error)
	mu       sync.Mutex
	logs     map[string]*log
	folders  map[string]*listing
	listings atomic.Uint64
	codexMu  sync.Mutex
	rollout  map[string]string
	workers  map[string]workerRead
}

type log struct {
	session
	gate    chan struct{}
	stands  Status
	spent   Usage
	proof   answer
	refusal string
}

type session struct {
	offsets   map[string]int64
	entries   []Entry
	lines     int
	known     int
	turn      *Entry
	shown     bool
	calls     []Call
	callMsg   string
	exported  time.Time
	stamp     time.Time
	file      string
	retryAt   time.Time
	wait      time.Duration
	final     bool
	failure   error
	failedAt  time.Time
	status    Status
	usage     Usage
	usageSeen map[string]bool
	answered  answer
	refused   string
	latest    Entry
}

func (s *session) addUsage(key string, u Usage) {
	if key != "" {
		if s.usageSeen == nil {
			s.usageSeen = map[string]bool{}
		}
		if s.usageSeen[key] {
			return
		}
		s.usageSeen[key] = true
	}
	s.usage = s.usage.Add(u)
}

const (
	wakeHeader     = "[hand v1 wake]"
	rolloverHeader = "[hand v1 rollover]"
	noteLimit      = 200
	substance      = 240
	readSize       = 64 << 10
	slimOver       = 512
)

var (
	sessionID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	pasteOpen = regexp.MustCompile(`^<pasted_content id="([A-Za-z0-9]{1,32})">$`)
	launch    = regexp.MustCompile(`^You are supervisor (s[0-9]+) of the Hand fleet `)
)

func (r *Reader) Read(ctx context.Context, harness, id, dir string) ([]Entry, error) {
	return r.read(ctx, harness, id, dir, false)
}

func (r *Reader) ReadEnded(ctx context.Context, harness, id, dir string) ([]Entry, error) {
	return r.read(ctx, harness, id, dir, true)
}

func (r *Reader) Latest(ctx context.Context, harness, id, dir string, ended bool) (Entry, error) {
	var out Entry
	err := r.with(ctx, harness, id, dir, ended, true, func(s *session) {
		out = s.latest
		if s.turn != nil && strings.TrimSpace(s.turn.Text) != "" && (strings.TrimSpace(out.Text) == "" || s.turn.At >= out.At) {
			out = *s.turn
		}
	})
	return out, err
}

func (r *Reader) read(ctx context.Context, harness, id, dir string, ended bool) ([]Entry, error) {
	var out []Entry
	err := r.with(ctx, harness, id, dir, ended, false, func(s *session) { out = slices.Clone(s.entries) })
	return out, err
}

func (r *Reader) with(ctx context.Context, harness, id, dir string, ended, live bool, use func(*session)) error {
	if !sessionID.MatchString(id) {
		return ErrNoSession
	}
	if harness != "opencode" && !live {
		ctx = context.WithoutCancel(ctx)
	}
	key := harness + ":" + id
	l := r.session(key)
	select {
	case l.gate <- struct{}{}:
		defer func() { <-l.gate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	defer r.show(key, l)
	if err := r.load(ctx, &l.session, harness, id, dir, ended); err != nil {
		return err
	}
	use(&l.session)
	return nil
}

func (r *Reader) show(key string, l *log) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.logs[key] == nil {
		r.logs[key] = l
	}
	l.stands, l.spent, l.proof, l.refusal = l.status, l.usage, l.answered, l.refused
}

func (r *Reader) Running(ctx context.Context, harness, id, dir string) ([]Call, error) {
	if harness != "claude" {
		return nil, ErrNoCalls
	}
	var out []Call
	err := r.with(ctx, harness, id, dir, false, false, func(s *session) { out = slices.Clone(s.calls) })
	return out, err
}

func commandOf(args json.RawMessage) string {
	var a struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(args, &a)
	return a.Command
}

func (s *session) startCall(c Call) { s.calls = append(s.calls, c) }

func (s *session) endCall(id string) {
	s.calls = slices.DeleteFunc(s.calls, func(c Call) bool { return c.ID == id })
}

func (r *Reader) Refresh(ctx context.Context, harness, id, dir string) error {
	return r.with(ctx, harness, id, dir, false, false, func(s *session) { s.entries = nil })
}

func (r *Reader) session(key string) *log {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.logs == nil {
		r.logs = map[string]*log{}
	}
	l := r.logs[key]
	if l == nil {
		l = &log{session: session{offsets: map[string]int64{}}, gate: make(chan struct{}, 1)}
		r.logs[key] = l
	}
	return l
}

func (r *Reader) load(ctx context.Context, s *session, harness, id, dir string, ended bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var err error
	switch harness {
	case "claude":
		err = r.claude(ctx, s, id)
	case "codex":
		err = r.codex(ctx, s, id)
	case "opencode":
		err = r.opencode(ctx, s, id, dir, ended)
	case "agy":
		err = r.agy(ctx, s, id)
	case "copilot":
		err = r.copilot(ctx, s, id)
	case "omp":
		err = r.omp(ctx, s, id, dir)
	case "commandcode":
		err = r.commandCode(ctx, s, id)
	default:
		err = fmt.Errorf("transcript: harness %q has no reader", harness)
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.lines > 0 && s.known == 0 {
		return ErrUnreadable
	}
	return nil
}

func (r *Reader) Forget(harness, id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.logs, harness+":"+id)
}

func (r *Reader) Status(harness, id string) Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.logs[harness+":"+id]; s != nil {
		return s.stands
	}
	return Status{}
}
func (r *Reader) Answered(harness, id string) (at, model string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.logs[harness+":"+id]; s != nil {
		return s.proof.at, s.proof.model
	}
	return "", ""
}

func (r *Reader) Refused(harness, id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.logs[harness+":"+id]; s != nil {
		return s.refusal
	}
	return ""
}

func (r *Reader) Usage(harness, id string) Usage {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.logs[harness+":"+id]; s != nil {
		return s.spent
	}
	return Usage{}
}

type OpenedFile interface {
	io.Reader
	io.Seeker
	io.Closer
	Stat() (fs.FileInfo, error)
}

type openedFile = OpenedFile

var openFile = func(name string) (OpenedFile, error) { return os.Open(name) }

func (r *Reader) opener() func(string) (OpenedFile, error) {
	if r.OpenFile != nil {
		return r.OpenFile
	}
	return openFile
}

func (s *session) follow(ctx context.Context, open func(string) (OpenedFile, error), path string, line func([]byte)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNoSession
	}
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	off := s.offsets[path]
	if fi.Size() < off {
		*s = session{offsets: map[string]int64{}}
		off = 0
	}
	if fi.Size() == off {
		return nil
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return err
	}
	br := bufio.NewReaderSize(f, int(min(fi.Size()-off, readSize)))
	var long []byte
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		l, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			long = append(long, l...)
			continue
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if len(long) > 0 {
			l = append(long, l...)
			long = l[:0]
		}
		off += int64(len(l))
		s.offsets[path] = off
		if len(bytes.TrimSpace(l)) == 0 {
			continue
		}
		s.lines++
		line(l[:len(l)-1])
	}
}

func (s *session) note(e Entry) {
	switch e.Role {
	case "supervisor", "worker", "tool":
	default:
		return
	}
	if strings.TrimSpace(e.Text) == "" {
		return
	}
	if s.latest.Text != "" && s.latest.At != "" && e.At != "" && e.At < s.latest.At {
		return
	}
	s.latest = e
}

func (s *session) add(e Entry) {
	s.entries = append(s.entries, e)
	s.note(e)
}

func (s *session) user(text, at string) {
	if e, ok := classify(text); ok {
		e.At = at
		s.add(e)
	}
}

func (s *session) afterOperator(text string) bool {
	n := len(s.entries)
	return n > 0 && s.entries[n-1].Role == "operator" && strings.TrimSpace(text) != ""
}

func (s *session) reply(text, at string, final bool) {
	t := strings.TrimSpace(text)
	if t == "" {
		return
	}
	e := Entry{Role: "supervisor", Text: t, At: at}
	s.note(e)
	if calm(text, final) || s.afterOperator(t) {
		s.add(e)
	}
}

func calm(text string, final bool) bool {
	t := strings.TrimSpace(text)
	switch {
	case t == "":
		return false
	case final:
		return true
	}
	return strings.Contains(t, "\n") || utf8.RuneCountInString(t) >= substance
}

func unwrap(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	start, closing := -1, ""
	for _, l := range lines {
		switch {
		case start < 0:
			if m := pasteOpen.FindStringSubmatch(l); m != nil {
				start, closing = len(out), `</pasted_content id="`+m[1]+`">`
			}
		case l == closing:
			out = append(out[:start], out[start+1:]...)
			start = -1
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func classify(text string) (Entry, bool) {
	t := strings.TrimSpace(unwrap(text))
	if t == "" {
		return Entry{}, false
	}
	lines := strings.Split(t, "\n")
	switch {
	case strings.TrimSpace(lines[0]) == wakeHeader:
		return Entry{Role: "hand", Text: clip("wake: " + strings.Join(lines[1:], "; "))}, true
	case strings.HasPrefix(t, rolloverHeader):
		return Entry{Role: "hand", Text: "asked for a handoff note"}, true
	case strings.HasPrefix(t, "[Request interrupted"):
		return Entry{Role: "hand", Text: "interrupted"}, true
	}
	if m := launch.FindStringSubmatch(t); m != nil {
		return Entry{Role: "hand", Text: "supervisor " + m[1] + " started"}, true
	}
	return Entry{Role: "operator", Text: t}, true
}

func clip(s string) string {
	if utf8.RuneCountInString(s) <= noteLimit {
		return s
	}
	return string([]rune(s)[:noteLimit]) + "…"
}
