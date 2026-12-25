package transcript

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/harness"
)

var claudeInjected = regexp.MustCompile(`^<(task-notification|command-[a-z-]+|local-command-[a-z-]+|system-reminder|bash-[a-z-]+)>`)

var (
	clock     = time.Now
	globFiles = globUnder
	globFirst = time.Second
	globCap   = time.Minute
)

func globUnder(root, pattern string) ([]string, error) {
	rel, err := fs.Glob(os.DirFS(root), pattern)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(rel))
	for i, p := range rel {
		out[i] = filepath.Join(root, filepath.FromSlash(p))
	}
	return out, nil
}

func (r *Reader) claude(ctx context.Context, s *session, id string) error {
	return r.globbed(ctx, s, r.homes(id, "claude", r.Paths.Claude, "projects"), id+".jsonl", s.claudeLine)
}

type listing struct {
	mu    sync.Mutex
	at    time.Time
	turn  uint64
	files map[string]string
}

func (r *Reader) find(root, name string, since time.Time, after uint64) (string, time.Time, uint64, error) {
	r.mu.Lock()
	l := r.folders[root]
	if l == nil {
		if r.folders == nil {
			r.folders = map[string]*listing{}
		}
		l = &listing{}
		r.folders[root] = l
	}
	r.mu.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.turn <= after || l.at.Before(since) {
		at, turn := clock(), r.listings.Add(1)
		paths, err := globFiles(root, "*/*.jsonl")
		if err != nil {
			return "", at, turn, err
		}
		l.at, l.turn, l.files = at, turn, make(map[string]string, len(paths))
		for _, p := range paths {
			if base := filepath.Base(p); l.files[base] == "" {
				l.files[base] = p
			}
		}
		time.AfterFunc(globFirst, func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.at.Equal(at) {
				l.at, l.files = time.Time{}, nil
			}
		})
	}
	return l.files[name], l.at, l.turn, nil
}

func (r *Reader) globbed(ctx context.Context, s *session, roots []string, name string, line func([]byte)) error {
	mark := r.listings.Load()
	now := clock()
	var after uint64
	open := r.opener()
	if s.file != "" {
		err := s.follow(ctx, open, s.file, line)
		if !errors.Is(err, ErrNoSession) {
			return err
		}
		*s = session{offsets: map[string]int64{}}
		mark = r.listings.Load()
		after = mark
	} else if now.Before(s.retryAt) {
		return ErrNoSession
	}
	since := now.Add(-globFirst)
	var (
		path string
		at   time.Time
		turn uint64
		err  error
	)
	for _, root := range roots {
		path, at, turn, err = r.find(root, name, since, after)
		if err == nil && path == "" && turn <= mark {
			path, at, turn, err = r.find(root, name, since, mark)
		}
		if err != nil || path != "" {
			break
		}
	}
	if err != nil {
		return err
	}
	if path == "" {
		s.wait = min(max(s.wait*2, globFirst), globCap)
		s.retryAt = at.Add(s.wait)
		return ErrNoSession
	}
	s.retryAt, s.wait = time.Time{}, 0
	s.file = path
	err = s.follow(ctx, open, path, line)
	if errors.Is(err, ErrNoSession) && turn <= mark {
		return r.globbed(ctx, s, roots, name, line)
	}
	return err
}

func claudeSlim(line []byte) []byte {
	var out, key []byte
	depth, kept := 0, 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		case '"':
			start := i + 1
			for i = start; ; i++ {
				n := bytes.IndexByte(line[i:], '"')
				if n < 0 {
					return line
				}
				i += n
				slash := i
				for slash > start && line[slash-1] == '\\' {
					slash--
				}
				if (i-slash)%2 == 0 {
					break
				}
			}
			next := i + 1
			for next < len(line) && (line[next] == ' ' || line[next] == '\t' || line[next] == '\r') {
				next++
			}
			if next < len(line) && line[next] == ':' {
				key = line[start:i]
			} else if i-start > slimOver && !claudeNeeds(depth, string(key)) {
				out = append(out, line[kept:start]...)
				kept = i
			}
		}
	}
	if kept == 0 {
		return line
	}
	return append(out, line[kept:]...)
}

func claudeNeeds(depth int, key string) bool {
	switch {
	case strings.Contains(key, `\`):
		return true
	case depth == 2:
		return strings.EqualFold(key, "content") || strings.EqualFold(key, "prompt")
	case depth == 4:
		return strings.EqualFold(key, "text")
	case depth == 5:
		return strings.EqualFold(key, "command")
	}
	return false
}

func (s *session) claudeLine(line []byte) {
	var rec struct {
		Type         string          `json:"type"`
		Timestamp    string          `json:"timestamp"`
		IsMeta       bool            `json:"isMeta"`
		IsSidechain  bool            `json:"isSidechain"`
		IsCompact    bool            `json:"isCompactSummary"`
		OnlyInRecord bool            `json:"isVisibleInTranscriptOnly"`
		IsAPIError   bool            `json:"isApiErrorMessage"`
		Requested    string          `json:"requestedModel"`
		Effort       json.RawMessage `json:"effort"`
		PerTurn      json.RawMessage `json:"perTurnEffort"`
		Message      struct {
			ID         string          `json:"id"`
			Model      string          `json:"model"`
			StopReason string          `json:"stop_reason"`
			Content    json.RawMessage `json:"content"`
			Usage      *struct {
				Input         int64 `json:"input_tokens"`
				CacheCreation int64 `json:"cache_creation_input_tokens"`
				CacheRead     int64 `json:"cache_read_input_tokens"`
				Output        int64 `json:"output_tokens"`
			} `json:"usage"`
		} `json:"message"`
		Attachment struct {
			Type        string `json:"type"`
			CommandMode string `json:"commandMode"`
			Prompt      string `json:"prompt"`
		} `json:"attachment"`
	}
	if json.Unmarshal(claudeSlim(line), &rec) != nil || rec.Type == "" {
		return
	}
	s.known++
	if u := rec.Message.Usage; u != nil && u.Input+u.CacheCreation+u.CacheRead+u.Output > 0 {
		s.addUsage(rec.Message.ID, Usage{Input: u.Input, CacheWrite: u.CacheCreation, CacheRead: u.CacheRead, Output: u.Output})
	}
	switch {
	case rec.IsCompact:
		s.status.Compactions++
		s.add(Entry{Role: "hand", Text: "context compacted", At: rec.Timestamp})
		return
	case rec.IsMeta, rec.IsSidechain, rec.OnlyInRecord:
		return
	case rec.Message.Model == "<synthetic>" && !rec.IsAPIError:
		return
	}
	switch rec.Type {
	case "user":
		for _, id := range claudeResults(rec.Message.Content) {
			s.endCall(id)
		}
		if text, ok := claudeUserText(rec.Message.Content); ok {
			s.calls = nil
			s.user(text, rec.Timestamp)
		}
	case "attachment":
		if rec.Attachment.Type == "queued_command" && rec.Attachment.CommandMode == "prompt" {
			s.user(rec.Attachment.Prompt, rec.Timestamp)
		}
	case "assistant":
		if served := rec.Message.Model; served != "" && served != "<synthetic>" {
			model := cmp.Or(rec.Requested, served)
			effort := cmp.Or(jsonString(rec.PerTurn), jsonString(rec.Effort))
			if model != s.status.Model || effort != "" {
				s.status.Effort = effort
			}
			s.status.Model, s.status.ModelAt = model, rec.Timestamp
			s.answered = answer{rec.Timestamp, served}
		}
		if rec.IsAPIError {
			s.answered = answer{}
		}
		if u := rec.Message.Usage; u != nil && u.Input+u.CacheCreation+u.CacheRead > 0 {
			s.status.Context = u.Input + u.CacheCreation + u.CacheRead
			s.status.Window = harness.ClaudeWindow(rec.Message.Model)
		}
		var blocks []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		}
		if json.Unmarshal(rec.Message.Content, &blocks) != nil {
			return
		}
		if rec.Message.ID != s.callMsg {
			s.calls, s.callMsg = nil, rec.Message.ID
		}
		for _, b := range blocks {
			if b.Type == "tool_use" && b.ID != "" {
				s.startCall(Call{ID: b.ID, Tool: b.Name, Command: commandOf(b.Input)})
			}
		}
		final := rec.Message.StopReason == "end_turn" || rec.Message.StopReason == "stop_sequence"
		for _, b := range blocks {
			if b.Type == "text" {
				if _, limited := harness.Limit("claude", b.Text); limited && rec.IsAPIError {
					s.refused = rec.Timestamp
				}
				s.reply(b.Text, rec.Timestamp, final)
			}
		}
	}
}

func claudeResults(content json.RawMessage) []string {
	var blocks []struct {
		Type string `json:"type"`
		ID   string `json:"tool_use_id"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return nil
	}
	var ids []string
	for _, b := range blocks {
		if b.Type == "tool_result" {
			ids = append(ids, b.ID)
		}
	}
	return ids
}

func claudeUserText(content json.RawMessage) (string, bool) {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text, !claudeInjected.MatchString(strings.TrimSpace(text))
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return "", false
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && !claudeInjected.MatchString(strings.TrimSpace(b.Text)) {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n"), len(parts) > 0
}
