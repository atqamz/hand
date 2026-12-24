package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/proc"
)

var codexListWait, codexExitWait = 10 * time.Second, 2 * time.Second

const (
	codexListMax   = 1 << 20
	codexConfigMax = 16 << 20
	codexFileHint  = "; check the repository's .codex/config.toml and your Codex config.toml"
)

var codexMergedFields = []string{"env", "env_http_headers", "environment_id", "http_headers"}

type execFailure struct {
	code int
	why  startFailure
}

func (e execFailure) Error() string { return e.why.line() }

type codexListed struct {
	Name      string                     `json:"name"`
	Transport map[string]json.RawMessage `json:"transport"`
}

type capWriter struct {
	buf    bytes.Buffer
	over   bool
	cancel func()
}

func (w *capWriter) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > codexListMax {
		w.over = true
		w.cancel()
		return 0, errors.New("over the limit")
	}
	return w.buf.Write(p)
}

func codexMCPStep(argv, env []string, repo string) ([]string, error) {
	if len(argv) < 2 {
		return nil, usageError{"attempt _exec: --codex-mcp needs the codex command and its prompt"}
	}
	set := harness.ArgvMCP(argv)
	dir := ""
	if i := slices.Index(argv, "--cd"); i > 0 && i+2 < len(argv) {
		dir = argv[i+1]
	}
	config, err := codexReadConfig(argv[0], env, dir)
	if err != nil {
		return nil, err
	}
	if err := config.repoMerges(set.Servers); err != nil {
		return nil, err
	}
	trust := []string{"-c", harness.CodexProjects(config.trust(dir, repo))}
	remote := map[string]bool{}
	for name, isURL := range config.repoServers() {
		if _, ok := set.Keys[name]; !ok {
			remote[name] = isURL
		}
	}
	list, err := codexList(argv, env, dir, append(slices.Clone(trust), codexDisable(remote)...))
	if err != nil {
		return nil, err
	}
	for _, l := range list {
		if _, ok := set.Keys[l.Name]; !ok {
			remote[l.Name] = string(l.Transport["type"]) == `"streamable_http"`
		}
	}
	for _, name := range set.Servers {
		if err := codexCheckServer(name, set.Keys[name], list, env); err != nil {
			return nil, err
		}
	}
	return slices.Concat(argv[:1], trust, codexDisable(remote), argv[1:]), nil
}

func codexDisable(remote map[string]bool) []string {
	if len(remote) == 0 {
		return nil
	}
	return []string{"-c", harness.CodexDisabled(remote)}
}

type codexByName map[string]map[string]json.RawMessage

type codexTables struct {
	Projects   codexByName
	MCPServers codexByName
}

func (t *codexTables) UnmarshalJSON(raw []byte) error {
	return codexExact(raw, map[string]*codexByName{"projects": &t.Projects, "mcp_servers": &t.MCPServers})
}

type codexLayer struct {
	MCPServers codexByName
}

func (l *codexLayer) UnmarshalJSON(raw []byte) error {
	return codexExact(raw, map[string]*codexByName{"mcp_servers": &l.MCPServers})
}

func codexExact(raw []byte, tables map[string]*codexByName) error {
	var exact map[string]json.RawMessage
	if err := json.Unmarshal(raw, &exact); err != nil {
		return err
	}
	for name, into := range tables {
		if v, ok := exact[name]; ok {
			if err := json.Unmarshal(v, into); err != nil {
				return err
			}
		}
	}
	return nil
}

type codexConfig struct {
	Config codexTables `json:"config"`
	Layers []struct {
		Name struct {
			Type string `json:"type"`
		} `json:"name"`
		Config codexLayer `json:"config"`
	} `json:"layers"`
}

func (c *codexConfig) repoServers() map[string]bool {
	out := map[string]bool{}
	for _, layer := range c.Layers {
		if layer.Name.Type != "project" {
			continue
		}
		for name, server := range layer.Config.MCPServers {
			if loaded, ok := c.Config.MCPServers[name]; ok {
				server = loaded
			}
			out[name] = !codexEmpty(server["url"])
		}
	}
	return out
}

func (c *codexConfig) repoMerges(servers []string) error {
	for _, layer := range c.Layers {
		if layer.Name.Type != "project" {
			continue
		}
		for _, name := range servers {
			for _, field := range codexMergedFields {
				if !codexEmpty(layer.Config.MCPServers[name][field]) {
					return execFailure{2, startFailure{Why: "codex-merge", Name: name, Field: field}}
				}
			}
		}
	}
	return nil
}

func (c *codexConfig) trust(dir, repo string) []string {
	if !codexOwnWorktree(dir, repo) {
		return nil
	}
	spellings := func(p string) []string {
		if real, err := canonical(p); err == nil && real != p {
			return []string{p, real}
		}
		return []string{p}
	}
	worktree := spellings(dir)
	for _, p := range slices.Concat(worktree, spellings(repo)) {
		for marked, project := range c.Config.Projects {
			if string(project["trust_level"]) == `"untrusted"` && (samePath(marked, p) || envNamesFold && strings.EqualFold(marked, p)) {
				return nil
			}
		}
	}
	return worktree
}

func codexOwnWorktree(dir, repo string) bool {
	if dir == "" || repo == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".git"))
	gitDir, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir: ")
	if err != nil || !ok {
		return false
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	worktrees := filepath.Dir(filepath.Clean(gitDir))
	got, gotErr := canonical(filepath.Dir(worktrees))
	want, wantErr := canonical(filepath.Join(repo, ".git"))
	return filepath.Base(worktrees) == "worktrees" && gotErr == nil && wantErr == nil && samePath(got, want)
}

func codexReadConfig(bin string, env []string, dir string) (*codexConfig, error) {
	wait := 3 * codexListWait
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	failed := execFailure{1, startFailure{Why: "codex-config"}}
	cmd := exec.Command(bin, "app-server")
	cmd.Env = env
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	ask, stdin := io.Pipe()
	read, write := io.Pipe()
	cmd.Stdin, cmd.Stdout = ask, write
	done := make(chan error, 1)
	go func() {
		err := proc.Patient(ctx, cmd)
		_ = ask.Close()
		_ = write.Close()
		done <- err
	}()
	send := json.NewEncoder(stdin)
	_ = send.Encode(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"clientInfo": map[string]string{"name": "hand", "version": "0"}}})
	_ = send.Encode(map[string]any{"method": "initialized"})
	_ = send.Encode(map[string]any{"id": 2, "method": "config/read", "params": map[string]any{"includeLayers": true, "cwd": dir}})
	var reply struct {
		ID     json.RawMessage `json:"id"`
		Result *codexConfig    `json:"result"`
	}
	dec := json.NewDecoder(io.LimitReader(read, codexConfigMax))
	var err error
	for err == nil && string(reply.ID) != "2" {
		reply.ID, reply.Result = nil, nil
		err = dec.Decode(&reply)
	}
	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	_ = stdin.Close()
	_ = read.Close()
	var ran error
	select {
	case ran = <-done:
	case <-time.After(codexExitWait):
		cancel()
		ran = <-done
	}
	var exit *exec.ExitError
	switch {
	case err != nil && !timedOut && ran != nil && !errors.As(ran, &exit) && !errors.Is(ran, context.Canceled):
		return nil, execFailure{1, replaceFailure(ran)}
	case err != nil && timedOut:
		return nil, execFailure{1, startFailure{Why: "codex-config-slow"}}
	case err != nil || reply.Result == nil || reply.Result.Layers == nil:
		return nil, failed
	}
	return reply.Result, nil
}

func codexList(argv, env []string, dir string, overrides []string) ([]codexListed, error) {
	args := append([]string{"mcp", "list", "--json"}, overrides...)
	for i := 1; i+1 < len(argv)-1; i++ {
		if argv[i] == "-c" && strings.HasPrefix(argv[i+1], "mcp_servers.") {
			args = append(args, "-c", argv[i+1])
			i++
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), codexListWait)
	defer cancel()
	out := &capWriter{cancel: cancel}
	cmd := exec.Command(argv[0], args...)
	cmd.Env = env
	cmd.Dir = dir
	cmd.Stdout = out
	cmd.WaitDelay = time.Second
	err := proc.Patient(ctx, cmd)
	switch {
	case out.over:
		return nil, execFailure{1, startFailure{Why: "codex-list-output"}}
	case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, execFailure{1, startFailure{Why: "codex-list-slow"}}
	case err != nil:
		code := -1
		if exited := (*exec.ExitError)(nil); errors.As(err, &exited) {
			code = exited.ExitCode()
		}
		return nil, execFailure{1, startFailure{Why: "codex-list", exit: code}}
	}
	var list []codexListed
	if json.Unmarshal(out.buf.Bytes(), &list) != nil || list == nil {
		return nil, execFailure{1, startFailure{Why: "codex-list-output"}}
	}
	return list, nil
}

func codexCheckServer(name string, keys []string, list []codexListed, env []string) error {
	i := slices.IndexFunc(list, func(l codexListed) bool { return l.Name == name })
	if i < 0 {
		return execFailure{2, startFailure{Why: "codex-unlisted", Name: name}}
	}
	transport := list[i].Transport
	fields := make([]string, 0, len(transport))
	for f, raw := range transport {
		if f != "type" && !codexEmpty(raw) {
			fields = append(fields, f)
		}
	}
	slices.Sort(fields)
	for _, f := range fields {
		if !slices.Contains(keys, f) {
			return execFailure{2, startFailure{Why: "codex-extra", Name: name, Field: f}}
		}
	}
	for _, k := range keys {
		if k != "enabled" && !slices.Contains(fields, k) {
			return execFailure{2, startFailure{Why: "codex-lacks", Name: name, Field: k}}
		}
	}
	vars, ok := codexEnvVars(transport)
	if !ok {
		return execFailure{1, startFailure{Why: "codex-list-output"}}
	}
	for _, v := range vars {
		if envValue(env, v) == "" {
			return execFailure{2, startFailure{Why: "codex-env", Name: name, variable: v}}
		}
	}
	return nil
}

func codexEmpty(raw json.RawMessage) bool {
	switch string(bytes.TrimSpace(raw)) {
	case "", "null", `""`, "[]", "{}":
		return true
	}
	return false
}

func codexEnvVars(transport map[string]json.RawMessage) ([]string, bool) {
	var vars []string
	if raw := transport["bearer_token_env_var"]; !codexEmpty(raw) {
		var v string
		if json.Unmarshal(raw, &v) != nil {
			return nil, false
		}
		vars = append(vars, v)
	}
	if raw := transport["env_http_headers"]; !codexEmpty(raw) {
		var m map[string]string
		if json.Unmarshal(raw, &m) != nil {
			return nil, false
		}
		for _, v := range m {
			vars = append(vars, v)
		}
	}
	if raw := transport["env_vars"]; !codexEmpty(raw) {
		var l []string
		if json.Unmarshal(raw, &l) != nil {
			return nil, false
		}
		vars = append(vars, l...)
	}
	slices.Sort(vars)
	return slices.Compact(vars), true
}

func envValue(env []string, name string) string {
	value := ""
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && sameEnvName(k, name) {
			value = v
		}
	}
	return value
}
