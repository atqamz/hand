package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/lazy"
	"github.com/atqamz/hand/internal/state"
)

const (
	MCPModeFile      = "file"
	MCPModeOverrides = "overrides"
	MCPModeNone      = "none"
)

var (
	codexBareName = lazy.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	codexWholeVar = lazy.MustCompile(`^(?:\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*))$`)
	codexBearer   = lazy.MustCompile(`^Bearer \$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)
	codexEnvKey   = lazy.MustCompile(`^[A-Za-z0-9_-]+$`)
	codexVarStart = lazy.MustCompile(`\$[A-Za-z_{]`)
)

func MCPMode(harness string) string {
	switch harness {
	case "claude":
		return MCPModeFile
	case "codex":
		return MCPModeOverrides
	}
	return MCPModeNone
}

func CheckMCPSet(harness, file string) error {
	if MCPMode(harness) != MCPModeOverrides {
		return CheckMCP(harness, file)
	}
	if file == "" {
		return nil
	}
	_, err := codexServers(file, true)
	return err
}

func codexMCP(file string) ([]string, error) {
	return codexServers(file, false)
}

func codexServers(file string, source bool) ([]string, error) {
	doc, err := readCodexSet(file)
	if err != nil {
		return nil, err
	}
	skip := map[string]string{}
	wrapped := map[string]bool{}
	if source {
		services, err := mcpServices(doc)
		if err != nil {
			return nil, err
		}
		for _, svc := range services {
			skip[svc.Name] = svc.Path
		}
		secrets, err := mcpSecretServers(doc, services)
		if err != nil {
			return nil, err
		}
		for _, s := range secrets {
			wrapped[s.Name] = true
		}
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	set := MCPName(strings.TrimSuffix(filepath.Base(file), ".json"), "set")
	var argv []string
	for i, name := range sortedKeys(servers) {
		entry := servers[name]
		path, shared := skip[name]
		switch {
		case shared:
			entry = map[string]any{"url": "http://127.0.0.1:1" + path}
		case wrapped[name]:
			entry = map[string]any{"command": "hand"}
		}
		pairs, err := codexServer(set, name, fmt.Sprintf("#%d", i+1), entry)
		if err != nil {
			return nil, err
		}
		if shared {
			continue
		}
		for _, p := range pairs {
			argv = append(argv, "-c", "mcp_servers."+name+"."+p)
		}
	}
	return argv, nil
}

func readCodexSet(file string) (map[string]any, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("%w: mcp set cannot be read", state.ErrInvalid)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, mcpSetLimit+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w: mcp set cannot be read", state.ErrInvalid)
	case len(data) > mcpSetLimit:
		return nil, fmt.Errorf("%w: mcp set is larger than 1 MiB", state.ErrInvalid)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%w: mcp set is not valid JSON", state.ErrInvalid)
	}
	if _, ok := doc["mcpServers"].(map[string]any); !ok {
		return nil, fmt.Errorf("%w: mcp set has no mcpServers object", state.ErrInvalid)
	}
	return doc, nil
}

func codexRefuse(server, reason string) error {
	return fmt.Errorf("%w: codex server %s: %s", state.ErrInvalid, server, reason)
}

func codexUnsupported(server, key string) error {
	return codexRefuse(server, "type or key "+MCPName(key, "key")+" is not supported")
}

func codexBadValue(server string) error {
	return codexRefuse(server, "a value holds a variable or a control character")
}

func codexServer(set, name, standIn string, v any) ([]string, error) {
	if shown := MCPName(name, standIn); shown != name || !codexBareName.MatchString(name) {
		return nil, codexRefuse(shown, `its name must be letters, digits, "_" or "-"`)
	}
	server, ok := v.(map[string]any)
	if !ok {
		return nil, codexUnsupported(name, "type")
	}
	for i, k := range sortedKeys(server) {
		if !slices.Contains([]string{"type", "url", "command", "args", "env", "headers"}, k) {
			return nil, codexRefuse(name, "type or key "+MCPName(k, fmt.Sprintf("key #%d", i+1))+" is not supported")
		}
	}
	_, hasURL := server["url"]
	_, hasCommand := server["command"]
	kind, main, others := "http", "url", []string{"args", "env"}
	switch {
	case hasURL && hasCommand:
		return nil, codexUnsupported(name, "command")
	case hasCommand:
		kind, main, others = "stdio", "command", []string{"headers"}
	case !hasURL:
		return nil, codexUnsupported(name, "type")
	}
	if t, has := server["type"]; has && t != kind {
		return nil, codexUnsupported(name, "type")
	}
	for _, k := range others {
		if _, has := server[k]; has {
			return nil, codexUnsupported(name, k)
		}
	}
	if findings := mcpServerFindings(set+"."+name, server); len(findings) > 0 {
		if findings[0] == set+"."+name+".command" {
			return nil, codexRefuse(name, "looks like a literal secret at "+findings[0]+"; a command cannot hold a variable, put the secret in an env value")
		}
		return nil, codexRefuse(name, "looks like a literal secret at "+findings[0]+"; use ${VAR}")
	}
	value, ok := server[main].(string)
	if !ok || value == "" {
		return nil, codexUnsupported(name, main)
	}
	if !codexPlain(value) {
		return nil, codexBadValue(name)
	}
	pairs := []string{"enabled=true", main + "=" + tomlString(value)}
	if kind == "http" {
		more, err := codexHeaders(name, server["headers"])
		return append(pairs, more...), err
	}
	args, err := codexArgs(name, server["args"])
	if err != nil {
		return nil, err
	}
	pairs = append(pairs, args...)
	more, err := codexEnv(name, server["env"])
	return append(pairs, more...), err
}

func codexArgs(name string, v any) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil, codexUnsupported(name, "args")
	}
	if len(list) == 0 {
		return nil, nil
	}
	items := make([]string, len(list))
	for i, a := range list {
		s, ok := a.(string)
		switch {
		case !ok:
			return nil, codexUnsupported(name, "args")
		case !codexPlain(s):
			return nil, codexBadValue(name)
		}
		items[i] = tomlString(s)
	}
	return []string{"args=[" + strings.Join(items, ",") + "]"}, nil
}

func codexStrings(name, field string, v any) (map[string]string, error) {
	if v == nil {
		return nil, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, codexUnsupported(name, field)
	}
	out := make(map[string]string, len(m))
	for k, x := range m {
		s, ok := x.(string)
		switch {
		case !ok:
			return nil, codexUnsupported(name, field)
		case !codexPlain(k):
			return nil, codexBadValue(name)
		}
		out[k] = s
	}
	return out, nil
}

func codexHeaders(name string, v any) ([]string, error) {
	headers, err := codexStrings(name, "headers", v)
	if err != nil {
		return nil, err
	}
	var pairs, fromEnv, literal []string
	for _, key := range slices.Sorted(maps.Keys(headers)) {
		value := headers[key]
		if bearer := codexBearer.FindStringSubmatch(value); bearer != nil && strings.EqualFold(key, "authorization") {
			if slices.ContainsFunc(pairs, func(p string) bool { return strings.HasPrefix(p, "bearer_token_env_var=") }) {
				return nil, codexRefuse(name, "header "+MCPName(key, "key")+` must be wholly ${VAR} or Authorization: Bearer ${VAR}`)
			}
			pairs = append(pairs, "bearer_token_env_var="+tomlString(bearer[1]))
			continue
		}
		if ref := codexWholeVar.FindStringSubmatch(value); ref != nil {
			fromEnv = append(fromEnv, tomlString(key)+"="+tomlString(ref[1]+ref[2]))
			continue
		}
		switch {
		case codexVarStart.MatchString(value):
			return nil, codexRefuse(name, "header "+MCPName(key, "key")+` must be wholly ${VAR} or Authorization: Bearer ${VAR}`)
		case !codexPlain(value):
			return nil, codexBadValue(name)
		}
		literal = append(literal, tomlString(key)+"="+tomlString(value))
	}
	if len(fromEnv) > 0 {
		pairs = append(pairs, "env_http_headers={"+strings.Join(fromEnv, ",")+"}")
	}
	if len(literal) > 0 {
		pairs = append(pairs, "http_headers={"+strings.Join(literal, ",")+"}")
	}
	return pairs, nil
}

func codexEnv(name string, v any) ([]string, error) {
	env, err := codexStrings(name, "env", v)
	if err != nil {
		return nil, err
	}
	var pairs, forwarded, literal []string
	for _, key := range slices.Sorted(maps.Keys(env)) {
		value := env[key]
		if ref := codexWholeVar.FindStringSubmatch(value); ref != nil {
			if ref[1]+ref[2] != key {
				return nil, codexRefuse(name, "env "+MCPName(key, "key")+" must be ${"+MCPName(key, "KEY")+"}: codex forwards a variable by its own name")
			}
			forwarded = append(forwarded, tomlString(key))
			continue
		}
		if !codexPlain(value) {
			return nil, codexBadValue(name)
		}
		k := key
		if !codexEnvKey.MatchString(k) {
			k = tomlString(k)
		}
		literal = append(literal, k+"="+tomlString(value))
	}
	if len(forwarded) > 0 {
		pairs = append(pairs, "env_vars=["+strings.Join(forwarded, ",")+"]")
	}
	if len(literal) > 0 {
		pairs = append(pairs, "env={"+strings.Join(literal, ",")+"}")
	}
	return pairs, nil
}

func codexPlain(s string) bool {
	return !codexVarStart.MatchString(s) && !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

func CodexProjects(trusted []string) string {
	entries := make([]string, len(trusted))
	for i, path := range trusted {
		entries[i] = tomlString(path) + `={trust_level="trusted"}`
	}
	return "projects={" + strings.Join(entries, ",") + "}"
}

func CodexDisabled(remote map[string]bool) string {
	var entries []string
	for _, name := range slices.Sorted(maps.Keys(remote)) {
		transport := `command="true"`
		if remote[name] {
			transport = `url="http://127.0.0.1:9"`
		}
		entries = append(entries, tomlString(name)+"={"+transport+",enabled=false}")
	}
	return "mcp_servers={" + strings.Join(entries, ",") + "}"
}

func tomlString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}
