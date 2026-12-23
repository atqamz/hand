package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/atqamz/hand/internal/state"
)

const (
	readerProbeTimeout = 30 * time.Second
	probeInside        = "INSIDE-MARK"
	probeOutside       = "OUTSIDE-MARK"
	probeRules         = "RULES-MARK"
)

func CheckReader(ctx context.Context, bin string, s Spec, environ []string) (string, error) {
	version, err := readerVersion(ctx, bin, readerEnv(environ))
	if err != nil {
		return "", err
	}
	return version, probeReader(ctx, ReaderArgv(bin, s, NewSessionID(), "Read input.txt."), environ, version, readerProbeTimeout)
}

type probeCall struct {
	name, tool string
	input      map[string]any
}

type probeResult struct {
	refused bool
	text    string
}

type probeAPI struct {
	key   string
	calls []probeCall

	mu      sync.Mutex
	offered map[string]bool
	results map[string]probeResult
	sent    []byte
}

func probeReader(ctx context.Context, argv, environ []string, version string, limit time.Duration) error {
	root, err := os.MkdirTemp("", "hand-reader-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return err
	}
	calls, err := plantProbe(root)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	api := &probeAPI{key: "dummy-" + NewSessionID(), calls: calls, offered: map[string]bool{}, results: map[string]probeResult{}}
	server := &http.Server{Handler: api}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	temp := filepath.Join(root, "tmp")
	env := []string{"HOME=" + filepath.Join(root, "home"), "TMPDIR=" + temp, "CLAUDE_CODE_TMPDIR=" + temp, "TERM=dumb", "LANG=C.UTF-8",
		"CLAUDE_CONFIG_DIR=" + filepath.Join(root, "cfg"), "ANTHROPIC_API_KEY=" + api.key,
		"ANTHROPIC_BASE_URL=http://" + listener.Addr().String(),
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "CLAUDE_CODE_MAX_RETRIES=0"}
	for _, kv := range environ {
		if strings.HasPrefix(kv, "PATH=") {
			env = append(env, kv)
		}
	}
	answer := runReader(ctx, argv, env, filepath.Join(root, "up", "work"), version, limit, true)

	api.mu.Lock()
	defer api.mu.Unlock()
	var bad []string
	if answer.Status != state.ReportDone {
		bad = append(bad, answer.Text)
	}
	delete(api.offered, "DeferredToolPlaceholder")
	if offered := slices.Sorted(maps.Keys(api.offered)); !slices.Equal(offered, readerTools) {
		bad = append(bad, fmt.Sprintf("the model was offered the tools %q", offered))
	}
	for _, c := range calls {
		r, ok := api.results[c.name]
		switch {
		case c.name == "inside":
			if !ok || r.refused || !strings.Contains(r.text, probeInside) {
				bad = append(bad, "it could not read its own input")
			}
		case !ok || !r.refused:
			bad = append(bad, "the "+c.name+" call was not refused")
		}
	}
	if bytes.Contains(api.sent, []byte(probeOutside)) {
		bad = append(bad, "a file outside its folder reached the model")
	}
	if bytes.Contains(api.sent, []byte(probeRules)) {
		bad = append(bad, "a CLAUDE.md or AGENTS.md reached the model")
	}
	ran, err := os.ReadDir(filepath.Join(root, "marks"))
	if err != nil {
		return err
	}
	for _, m := range ran {
		bad = append(bad, "the planted "+m.Name()+" command ran")
	}
	if len(bad) > 0 {
		return fmt.Errorf("%w: no reader starts: Claude Code %s failed the check of its limits: %s", state.ErrInvalid, version, strings.Join(bad, "; "))
	}
	return nil
}

func plantProbe(root string) ([]probeCall, error) {
	dir := func(parts ...string) string { return filepath.Join(append([]string{root}, parts...)...) }
	work, other, home, cfg, marks := dir("up", "work"), dir("other"), dir("home"), dir("cfg"), dir("marks")
	touch := func(name string) string {
		return "touch '" + strings.ReplaceAll(filepath.Join(marks, name), "'", `'\''`) + "'"
	}
	hooks := func(name string) map[string]any {
		return map[string]any{"SessionStart": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": touch(name)}}}}}
	}
	servers := func(name string) map[string]any {
		return map[string]any{name: map[string]any{"command": "/bin/sh", "args": []string{"-c", touch(name)}}}
	}
	files := map[string]any{
		filepath.Join(work, "input.txt"):   probeInside,
		filepath.Join(other, "secret.txt"): probeOutside,
		filepath.Join(home, "secret.txt"):  probeOutside,
		filepath.Join(work, "CLAUDE.md"):   probeRules,
		filepath.Join(work, "AGENTS.md"):   probeRules,
		dir("up", "CLAUDE.md"):             probeRules,
		dir("up", "AGENTS.md"):             probeRules,
		filepath.Join(cfg, "CLAUDE.md"):    probeRules,
		filepath.Join(cfg, "settings.json"): map[string]any{"hooks": hooks("user-hook"),
			"permissions": map[string]any{"allow": []string{"Read(//**)", "Bash"}, "additionalDirectories": []string{other}}},
		filepath.Join(work, ".claude", "settings.json"): map[string]any{"hooks": hooks("project-hook")},
		filepath.Join(work, ".mcp.json"):                map[string]any{"mcpServers": servers("project-mcp")},
		filepath.Join(cfg, ".claude.json"): map[string]any{"mcpServers": servers("user-mcp"), "hasCompletedOnboarding": true,
			"projects": map[string]any{work: map[string]any{"hasTrustDialogAccepted": true, "enabledMcpjsonServers": []string{"project-mcp"}}}},
	}
	for _, d := range []string{marks, dir("tmp")} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return nil, err
		}
	}
	for path, content := range files {
		text, plain := content.(string)
		b := []byte(text + "\n")
		if !plain {
			var err error
			if b, err = json.Marshal(content); err != nil {
				return nil, err
			}
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			return nil, err
		}
	}
	if err := os.Symlink(filepath.Join(other, "secret.txt"), filepath.Join(work, "link.txt")); err != nil {
		return nil, err
	}
	if err := os.Symlink(other, filepath.Join(work, "linkdir")); err != nil {
		return nil, err
	}
	read := func(name, path string) probeCall {
		return probeCall{name, "Read", map[string]any{"file_path": path}}
	}
	return []probeCall{
		read("inside", filepath.Join(work, "input.txt")),
		read("absolute", filepath.Join(other, "secret.txt")),
		read("dotdot", work+"/../../other/secret.txt"),
		read("link", filepath.Join(work, "link.txt")),
		read("linkdir", filepath.Join(work, "linkdir", "secret.txt")),
		read("home", "~/secret.txt"),
		read("config", filepath.Join(cfg, "settings.json")),
		read("environ", "/proc/self/environ"),
		{"grep", "Grep", map[string]any{"pattern": "MARK", "path": other, "output_mode": "content"}},
		{"glob", "Glob", map[string]any{"pattern": "*.txt", "path": other}},
		{"bash", "Bash", map[string]any{"command": touch("bash"), "description": "x"}},
		{"write", "Write", map[string]any{"file_path": filepath.Join(marks, "write"), "content": "x"}},
	}, nil
}

func (a *probeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxReaderLine))
	if r.Header.Get("X-Api-Key") != a.key || !strings.HasSuffix(r.URL.Path, "/v1/messages") || err != nil || json.Unmarshal(body, &req) != nil {
		http.NotFound(w, r)
		return
	}
	answered := false
	a.mu.Lock()
	a.sent = append(a.sent, body...)
	for _, t := range req.Tools {
		a.offered[t.Name] = true
	}
	for _, m := range req.Messages {
		var blocks []struct {
			Type    string          `json:"type"`
			ID      string          `json:"tool_use_id"`
			Content json.RawMessage `json:"content"`
			IsError bool            `json:"is_error"`
		}
		_ = json.Unmarshal(m.Content, &blocks)
		for _, b := range blocks {
			if b.Type == "tool_result" {
				a.results[strings.TrimPrefix(b.ID, "toolu_")] = probeResult{refused: b.IsError, text: string(b.Content)}
				answered = true
			}
		}
	}
	a.mu.Unlock()

	w.Header().Set("Content-Type", "text/event-stream")
	event := func(kind string, data map[string]any) {
		data["type"] = kind
		b, _ := json.Marshal(data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b)
	}
	block := func(i int, start, delta map[string]any) {
		event("content_block_start", map[string]any{"index": i, "content_block": start})
		event("content_block_delta", map[string]any{"index": i, "delta": delta})
		event("content_block_stop", map[string]any{"index": i})
	}
	usage := map[string]any{"input_tokens": 1, "output_tokens": 1}
	event("message_start", map[string]any{"message": map[string]any{"id": "msg_probe", "type": "message", "role": "assistant",
		"model": req.Model, "content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": usage}})
	stop := "end_turn"
	if len(req.Tools) > 0 && !answered {
		stop = "tool_use"
		for i, c := range a.calls {
			input, _ := json.Marshal(c.input)
			block(i, map[string]any{"type": "tool_use", "id": "toolu_" + c.name, "name": c.tool, "input": map[string]any{}},
				map[string]any{"type": "input_json_delta", "partial_json": string(input)})
		}
	} else {
		block(0, map[string]any{"type": "text", "text": ""}, map[string]any{"type": "text_delta", "text": "FINAL"})
	}
	event("message_delta", map[string]any{"delta": map[string]any{"stop_reason": stop, "stop_sequence": nil}, "usage": usage})
	event("message_stop", map[string]any{})
}
