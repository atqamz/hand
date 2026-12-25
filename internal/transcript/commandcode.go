package transcript

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
)

func (r *Reader) commandCode(ctx context.Context, s *session, id string) error {
	if r.Paths.CommandCode == "" {
		return errors.New("commandcode home unknown")
	}
	return r.globbed(ctx, s, []string{filepath.Join(r.Paths.CommandCode, "projects")}, id+".jsonl", s.commandCodeLine)
}

type commandCodeBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func (s *session) commandCodeLine(line []byte) {
	var rec struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		Timestamp string `json:"timestamp"`
		Model     string `json:"model"`
		Effort    string `json:"effort"`
		Usage     *struct {
			Input      int64 `json:"inputTokens"`
			CacheRead  int64 `json:"cacheReadTokens"`
			CacheWrite int64 `json:"cacheWriteTokens"`
			Output     int64 `json:"outputTokens"`
		} `json:"usage"`
		Message struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
			Meta    struct {
				Source string `json:"source"`
			} `json:"meta"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &rec) != nil || rec.Type == "" {
		return
	}
	s.known++
	switch rec.Type {
	case "model_change":
		if rec.Model != "" {
			s.status.Model, s.status.ModelAt = rec.Model, rec.Timestamp
		}
	case "effort_change":
		if rec.Effort != "" {
			s.status.Effort = rec.Effort
		}
	case "compaction":
		s.status.Compactions++
		s.add(Entry{Role: "hand", Text: "context compacted", At: rec.Timestamp})
	case "message":
		text, calls := commandCodeContent(rec.Message.Content)
		switch rec.Message.Role {
		case "user":
			if rec.Message.Meta.Source != "tool" && text != "" {
				s.user(text, rec.Timestamp)
			}
		case "assistant":
			if rec.Model != "" {
				s.status.Model, s.status.ModelAt = rec.Model, rec.Timestamp
			}
			if rec.Effort != "" {
				s.status.Effort = rec.Effort
			}
			if u := rec.Usage; u != nil && u.Input+u.CacheRead+u.CacheWrite > 0 {
				s.status.Context = u.Input + u.CacheRead + u.CacheWrite
			}
			if u := rec.Usage; u != nil && u.Input+u.CacheRead+u.CacheWrite+u.Output > 0 {
				s.addUsage(rec.ID, Usage{Input: u.Input, CacheWrite: u.CacheWrite, CacheRead: u.CacheRead, Output: u.Output})
			}
			s.reply(text, rec.Timestamp, len(calls) == 0)
			for _, b := range calls {
				s.add(Entry{Role: "tool", Text: toolLine(b.Name, b.Input), At: rec.Timestamp})
			}
		}
	}
}

func commandCodeContent(content json.RawMessage) (text string, calls []commandCodeBlock) {
	var plain string
	if json.Unmarshal(content, &plain) == nil {
		return plain, nil
	}
	var blocks []commandCodeBlock
	if json.Unmarshal(content, &blocks) != nil {
		return "", nil
	}
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case "text":
			parts = append(parts, b.Text)
		case "tool_use":
			calls = append(calls, b)
		}
	}
	return strings.Join(parts, "\n"), calls
}
