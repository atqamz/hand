package transcript

import (
	"cmp"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/harness"
)

var claudeInjected = regexp.MustCompile(`^<(task-notification|command-[a-z-]+|local-command-[a-z-]+|system-reminder|bash-[a-z-]+)>`)

var (
	globFiles = filepath.Glob
	globFirst = time.Second
	globCap   = time.Minute
)

func (r *Reader) claude(s *session, id string) error {
	return s.globbed(filepath.Join(r.Paths.Claude, "projects", "*", id+".jsonl"), s.claudeLine)
}

func (s *session) globbed(pattern string, line func([]byte)) error {
	if s.file != "" {
		err := s.follow(s.file, line)
		if !errors.Is(err, ErrNoSession) {
			return err
		}
		*s = session{offsets: map[string]int64{}}
	} else if time.Now().Before(s.retryAt) {
		return ErrNoSession
	}
	paths, err := globFiles(pattern)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		s.wait = min(max(s.wait*2, globFirst), globCap)
		s.retryAt = time.Now().Add(s.wait)
		return ErrNoSession
	}
	s.retryAt, s.wait = time.Time{}, 0
	s.file = paths[0]
	return s.follow(s.file, line)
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
	if json.Unmarshal(line, &rec) != nil || rec.Type == "" {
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
			s.status.AnsweredAt, s.status.AnsweredBy = rec.Timestamp, served
		}
		if rec.IsAPIError {
			s.status.AnsweredAt, s.status.AnsweredBy = "", ""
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
