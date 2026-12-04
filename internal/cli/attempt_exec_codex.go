package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/proc"
)

var codexListWait = 10 * time.Second

const codexListMax = 1 << 20

var codexBareName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type execFailure struct {
	code int
	line string
}

func (e execFailure) Error() string { return e.line }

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

func codexMCPStep(argv, env []string) ([]string, error) {
	if len(argv) < 2 {
		return nil, usageError{"attempt _exec: --codex-mcp needs the codex command and its prompt"}
	}
	set := harness.ArgvMCP(argv)
	list, err := codexList(argv, env)
	if err != nil {
		return nil, err
	}
	var disable []string
	for i, l := range list {
		if _, ok := set.Keys[l.Name]; ok {
			continue
		}
		if !codexBareName.MatchString(l.Name) {
			return nil, execFailure{2, fmt.Sprintf("codex lists server #%d, whose name Hand cannot disable", i+1)}
		}
		disable = append(disable, l.Name)
	}
	for _, name := range set.Servers {
		if err := codexCheckServer(name, set.Keys[name], list, env); err != nil {
			return nil, err
		}
	}
	out := slices.Clone(argv[:len(argv)-1])
	for _, name := range disable {
		out = append(out, "-c", "mcp_servers."+name+".enabled=false")
	}
	return append(out, argv[len(argv)-1]), nil
}

func codexList(argv, env []string) ([]codexListed, error) {
	args := []string{"mcp", "list", "--json"}
	for i := 1; i+1 < len(argv)-1; i++ {
		if argv[i] == "-c" && strings.HasPrefix(argv[i+1], "mcp_servers.") {
			args = append(args, "-c", argv[i+1])
			i++
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), codexListWait)
	defer cancel()
	out := &capWriter{cancel: cancel}
	cmd := exec.CommandContext(ctx, argv[0], args...)
	proc.KillGroupOnCancel(cmd)
	cmd.Env = env
	cmd.Stdout = out
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	switch {
	case out.over:
		return nil, execFailure{1, "codex mcp list printed output Hand cannot read"}
	case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, execFailure{1, fmt.Sprintf("codex mcp list took more than %s", codexListWait)}
	case err != nil:
		code := -1
		if exited := (*exec.ExitError)(nil); errors.As(err, &exited) {
			code = exited.ExitCode()
		}
		return nil, execFailure{1, fmt.Sprintf("codex mcp list failed (exit %d)", code)}
	}
	var list []codexListed
	if json.Unmarshal(out.buf.Bytes(), &list) != nil || list == nil {
		return nil, execFailure{1, "codex mcp list printed output Hand cannot read"}
	}
	return list, nil
}

func codexCheckServer(name string, keys []string, list []codexListed, env []string) error {
	i := slices.IndexFunc(list, func(l codexListed) bool { return l.Name == name })
	if i < 0 {
		return execFailure{2, fmt.Sprintf("codex does not list server %s of the set", name)}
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
			return execFailure{2, fmt.Sprintf("codex lists server %s with %s that the set did not give: a global server of that name merges into it", name, f)}
		}
	}
	for _, k := range keys {
		if k != "enabled" && !slices.Contains(fields, k) {
			return execFailure{2, fmt.Sprintf("codex lists server %s without %s", name, k)}
		}
	}
	vars, ok := codexEnvVars(transport)
	if !ok {
		return execFailure{1, "codex mcp list printed output Hand cannot read"}
	}
	for _, v := range vars {
		if envValue(env, v) == "" {
			return execFailure{2, fmt.Sprintf("server %s needs environment variable %s, which is not set in this pane", name, v)}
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
