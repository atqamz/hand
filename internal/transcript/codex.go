package transcript

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
)

var codexInjected = regexp.MustCompile(`^(<[a-z_]+[ >]|# AGENTS\.md instructions)`)

func (r *Reader) codex(ctx context.Context, s *session, id string) error {
	files, err := r.codexFiles(id)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return ErrNoSession
	}
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil && fi.Size() < s.offsets[f] {
			*s = session{offsets: map[string]int64{}}
			break
		}
	}
	open := r.opener()
	for _, f := range files {
		if err := s.follow(ctx, open, f, s.codexLine); err != nil {
			return err
		}
	}
	return nil
}

func (r *Reader) codexFiles(id string) ([]string, error) {
	r.codexMu.Lock()
	defer r.codexMu.Unlock()
	if r.rollout == nil {
		r.rollout = map[string]string{}
	}
	var out []string
	for _, root := range r.homes(id, "codex", r.Paths.Codex, "sessions") {
		paths, err := globFiles(root, "*/*/*/rollout-*.jsonl")
		if err != nil {
			return nil, err
		}
		for _, p := range paths {
			got, ok := r.rollout[p]
			if !ok {
				if got = rolloutID(p); got != "" {
					r.rollout[p] = got
				}
			}
			if got == id {
				out = append(out, p)
			}
		}
		if len(out) > 0 {
			break
		}
	}
	return out, nil
}

func rolloutID(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var rec struct {
		Type    string `json:"type"`
		Payload struct {
			ID string `json:"id"`
		} `json:"payload"`
	}
	if json.NewDecoder(f).Decode(&rec) != nil || rec.Type != "session_meta" {
		return ""
	}
	return rec.Payload.ID
}

func (s *session) codexLine(line []byte) {
	var rec struct {
		Type      string `json:"type"`
		Timestamp string `json:"timestamp"`
		Payload   struct {
			Type    string          `json:"type"`
			Role    string          `json:"role"`
			Model   json.RawMessage `json:"model"`
			Effort  json.RawMessage `json:"effort"`
			Error   json.RawMessage `json:"error"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Info *struct {
				Last struct {
					Input int64 `json:"input_tokens"`
				} `json:"last_token_usage"`
				Window int64 `json:"model_context_window"`
			} `json:"info"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &rec) != nil || rec.Type == "" {
		return
	}
	s.known++
	p := rec.Payload
	switch {
	case rec.Type == "response_item" && p.Type == "message" && p.Role == "user":
		for _, c := range p.Content {
			if c.Type == "input_text" && !codexInjected.MatchString(strings.TrimSpace(c.Text)) {
				s.user(c.Text, rec.Timestamp)
			}
		}
	case rec.Type == "response_item" && p.Type == "message" && p.Role == "assistant":
		s.answered = answer{at: rec.Timestamp}
		for _, c := range p.Content {
			if c.Type == "output_text" {
				s.turn, s.shown = &Entry{Role: "supervisor", Text: strings.TrimSpace(c.Text), At: rec.Timestamp}, calm(c.Text, false) || s.afterOperator(c.Text)
				if s.shown {
					s.add(*s.turn)
				}
			}
		}
	case rec.Type == "turn_context" && jsonString(p.Model) != "":
		model, effort := jsonString(p.Model), jsonString(p.Effort)
		if model != s.status.Model || effort != "" {
			s.status.Effort = effort
		}
		s.status.Model, s.status.ModelAt = model, rec.Timestamp
	case rec.Type == "compacted":
		s.status.Compactions++
	case rec.Type == "event_msg" && p.Type == "token_count" && p.Info != nil:
		s.status.Context = p.Info.Last.Input
		if p.Info.Window > 0 {
			s.status.Window = p.Info.Window
		}
	case rec.Type == "event_msg" && p.Type == "task_complete":
		var failed struct {
			Info json.RawMessage `json:"codex_error_info"`
		}
		if json.Unmarshal(p.Error, &failed) == nil && jsonString(failed.Info) == "usage_limit_exceeded" {
			s.refused = rec.Timestamp
		}
		if s.turn != nil && !s.shown && calm(s.turn.Text, true) {
			s.add(*s.turn)
		}
		s.turn, s.shown = nil, false
	}
}

func jsonString(raw json.RawMessage) string {
	var v string
	_ = json.Unmarshal(raw, &v)
	return v
}
