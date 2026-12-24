package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/atqamz/hand/internal/lazy"
	"github.com/atqamz/hand/internal/state"
)

var (
	mcpRefLike   = lazy.MustCompile(`\$\{secret:(?:[^-?+=0-9]|[0-9]+(?:[^0-9:]|$)|$)`)
	mcpRefOther  = lazy.MustCompile(`(?i)^\$\{?secret:[a-z0-9][a-z0-9-]*\}?$`)
	mcpSecretRef = lazy.MustCompile(`^\$\{secret:([a-z0-9-]+)\}$`)
	mcpEnvName   = lazy.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

type MCPSecretServer struct {
	Name    string
	Command string
	Args    []string
	Env     []string
	Secrets []state.SecretRef
	Shared  *MCPService
}

func (s MCPSecretServer) Entry() string {
	b, _ := json.Marshal(s)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s MCPSecretServer) Literal() []string {
	return slices.DeleteFunc(slices.Clone(s.Env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.ContainsFunc(s.Secrets, func(r state.SecretRef) bool { return r.Env == name })
	})
}

func mcpRefName(v string) string {
	if m := mcpSecretRef.FindStringSubmatch(v); m != nil && state.ValidProjectName(m[1]) {
		return m[1]
	}
	return ""
}

func mcpRefPlaces(v any, path []string) error {
	shown := func() string {
		out := make([]string, len(path))
		for i, p := range path {
			out[i] = MCPName(p, "[hidden]")
		}
		return strings.Join(out, ".")
	}
	misplaced := func() error {
		return fmt.Errorf("%w: mcp set: %s holds a secret reference; only a value in env of a server may hold one, as `${secret:NAME}`", state.ErrInvalid, shown())
	}
	env := len(path) == 4 && path[0] == "mcpServers" && path[2] == "env"
	switch v := v.(type) {
	case string:
		switch {
		case !mcpRefLike.MatchString(v) && !(env && mcpRefOther.MatchString(v)):
		case !env:
			return misplaced()
		case mcpRefName(v) == "":
			return fmt.Errorf("%w: mcp set: %s: a secret reference is `${secret:NAME}` as the whole value, with a NAME of 1-64 of a-z, 0-9 and -", state.ErrInvalid, shown())
		}
	case []any:
		for i, e := range v {
			if err := mcpRefPlaces(e, append(path, strconv.Itoa(i))); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, k := range sortedKeys(v) {
			if mcpRefLike.MatchString(k) {
				return misplaced()
			}
			if err := mcpRefPlaces(v[k], append(path, k)); err != nil {
				return err
			}
		}
	}
	return nil
}

func mcpSecretServers(doc map[string]any, services []MCPService) ([]MCPSecretServer, error) {
	if err := mcpRefPlaces(doc, nil); err != nil {
		return nil, err
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	var out []MCPSecretServer
	for _, name := range sortedKeys(servers) {
		server, _ := servers[name].(map[string]any)
		env, _ := server["env"].(map[string]any)
		s := MCPSecretServer{Name: name}
		for _, k := range sortedKeys(env) {
			if v, ok := env[k].(string); ok && mcpRefName(v) != "" {
				s.Secrets = append(s.Secrets, state.SecretRef{Env: k, Name: mcpRefName(v)})
			}
		}
		if len(s.Secrets) == 0 {
			continue
		}
		shown := MCPName(name, "[hidden]")
		bad := func(why string) error {
			return fmt.Errorf("%w: mcp set: server %s names a secret, so %s", state.ErrInvalid, shown, why)
		}
		if shown != name || !codexBareName.MatchString(name) || strings.HasPrefix(name, "-") {
			return nil, bad(`its name is letters, digits, "_" and "-", and does not start with "-"`)
		}
		for k := range server {
			if !slices.Contains([]string{"type", "command", "args", "env"}, k) {
				return nil, bad("it holds only type, command, args and env")
			}
		}
		s.Command, _ = server["command"].(string)
		if t, has := server["type"]; s.Command == "" || has && t != "stdio" {
			return nil, bad("it is a stdio server with a command")
		}
		var err error
		if s.Args, err = mcpStrings(server["args"]); err != nil {
			return nil, bad("its args are strings")
		}
		plain := append([]string{s.Command}, s.Args...)
		for _, k := range sortedKeys(env) {
			v, ok := env[k].(string)
			if !ok || !mcpEnvName.MatchString(k) {
				return nil, bad("its env holds strings under variable names")
			}
			s.Env = append(s.Env, k+"="+v)
			if mcpRefName(v) == "" {
				plain = append(plain, v)
			}
		}
		if i := slices.IndexFunc(services, func(svc MCPService) bool { return svc.Name == name }); i >= 0 {
			svc := services[i]
			s.Shared = &svc
			plain = append(append(plain, svc.Args...), svc.Bridge...)
		}
		if slices.ContainsFunc(plain, codexVarStart.MatchString) {
			return nil, bad("it takes no `${VAR}`: the operator allows the exact entry")
		}
		out = append(out, s)
	}
	return out, nil
}

func mcpStreamHoldsRef(r io.Reader) bool {
	dec := json.NewDecoder(r)
	for {
		t, err := dec.Token()
		if err != nil {
			return false
		}
		if s, ok := t.(string); ok && mcpRefLike.MatchString(s) {
			return true
		}
	}
}

func mcpRawHoldsRef(data []byte) bool { return mcpRefLike.MatchString(string(data)) }
