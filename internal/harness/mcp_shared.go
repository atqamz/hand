package harness

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/state"
)

const (
	MCPServiceIdle = 10 * time.Minute
	MCPServicePath = "/mcp"
	MCPServiceHost = "127.0.0.1"
)

type MCPService struct {
	Name    string
	Command string
	Args    []string
	Bridge  []string
	Env     []string
	Path    string
	Port    int
	Idle    time.Duration
}

type MCPFile struct {
	Raw      map[string]json.RawMessage
	Services []MCPService
	Secrets  []MCPSecretServer
	Hand     bool
}

func (s MCPService) Hash() string {
	b, _ := json.Marshal(s)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func (s MCPService) Argv(port int) (string, []string) {
	host, p := MCPServiceHost, strconv.Itoa(port)
	if s.Bridge == nil {
		r := strings.NewReplacer("{host}", host, "{port}", p)
		args := make([]string, len(s.Args))
		for i, a := range s.Args {
			args[i] = r.Replace(a)
		}
		return s.Command, args
	}
	quoted := make([]string, 0, len(s.Args)+1)
	for _, a := range append([]string{s.Command}, s.Args...) {
		quoted = append(quoted, "'"+strings.ReplaceAll(a, "'", `'\''`)+"'")
	}
	r := strings.NewReplacer("{host}", host, "{port}", p, "{cmd}", strings.Join(quoted, " "))
	args := make([]string, len(s.Bridge)-1)
	for i, a := range s.Bridge[1:] {
		args[i] = r.Replace(a)
	}
	return r.Replace(s.Bridge[0]), args
}

func (s MCPService) URL(port int) string {
	return "http://" + MCPServiceHost + ":" + strconv.Itoa(port) + s.Path
}

func ReadMCPFile(path string) (MCPFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return MCPFile{}, fmt.Errorf("%w: mcp set cannot be read", state.ErrInvalid)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, mcpSetLimit+1))
	if err != nil {
		return MCPFile{}, fmt.Errorf("%w: mcp set cannot be read", state.ErrInvalid)
	}
	unread := fmt.Errorf("%w: mcp set holds a secret reference and is larger than 1 MiB or is not a JSON object Hand can read", state.ErrInvalid)
	if len(data) > mcpSetLimit {
		if hasTopLevelKey(io.MultiReader(bytes.NewReader(data), f), "hand") {
			return MCPFile{}, fmt.Errorf("%w: mcp set with a hand key is larger than 1 MiB", state.ErrInvalid)
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil || mcpStreamHoldsRef(f) {
			return MCPFile{}, unread
		}
		return MCPFile{}, nil
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil {
		if mcpRawHoldsRef(data) {
			return MCPFile{}, unread
		}
		return MCPFile{}, nil
	}
	_, hand := raw["hand"]
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		if hand {
			return MCPFile{}, fmt.Errorf("%w: hand: the set holds a value Hand cannot read", state.ErrInvalid)
		}
		if mcpRawHoldsRef(data) {
			return MCPFile{}, unread
		}
		return MCPFile{Raw: raw}, nil
	}
	services, err := mcpServices(doc)
	if err != nil {
		return MCPFile{}, err
	}
	secrets, err := mcpSecretServers(doc, services)
	return MCPFile{Raw: raw, Services: services, Secrets: secrets, Hand: hand}, err
}

func hasTopLevelKey(r io.Reader, key string) bool {
	dec := json.NewDecoder(r)
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return false
		}
		if t == key {
			return true
		}
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return false
		}
	}
	return false
}

func mcpServices(doc map[string]any) ([]MCPService, error) {
	hand, present := doc["hand"]
	if !present {
		return nil, nil
	}
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: hand: "+format, append([]any{state.ErrInvalid}, args...)...)
	}
	h, ok := hand.(map[string]any)
	if !ok {
		return nil, bad("not an object")
	}
	for _, k := range sortedKeys(h) {
		if k != "shared" {
			return nil, bad("unknown field %s", MCPName(k, "field"))
		}
	}
	shared, ok := h["shared"].(map[string]any)
	if _, set := h["shared"]; set && !ok {
		return nil, bad("shared is not an object")
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	var out []MCPService
	for _, name := range sortedKeys(shared) {
		shown := MCPName(name, "server")
		if !state.ValidProjectName(name) {
			return nil, bad("shared.%s: a shared server name is 1-64 of a-z, 0-9 and -", shown)
		}
		server, ok := servers[name].(map[string]any)
		command, _ := server["command"].(string)
		if t, has := server["type"]; !ok || command == "" || has && t != "stdio" {
			return nil, bad("shared.%s: no stdio server of that name in mcpServers", shown)
		}
		svc := MCPService{Name: name, Command: command, Path: MCPServicePath, Idle: MCPServiceIdle}
		var err error
		if svc.Args, err = mcpStrings(server["args"]); err != nil {
			return nil, bad("shared.%s: args of the server must be strings", shown)
		}
		env, _ := server["env"].(map[string]any)
		if _, has := server["env"]; has && env == nil {
			return nil, bad("shared.%s: env of the server is not an object", shown)
		}
		for _, k := range sortedKeys(env) {
			v, ok := env[k].(string)
			if !ok {
				return nil, bad("shared.%s: env of the server must hold strings", shown)
			}
			svc.Env = append(svc.Env, k+"="+v)
		}
		spec, ok := shared[name].(map[string]any)
		if !ok {
			return nil, bad("shared.%s is not an object", shown)
		}
		for _, k := range sortedKeys(spec) {
			if !slices.Contains([]string{"args", "bridge", "path", "port", "idle"}, k) {
				return nil, bad("shared.%s: unknown field %s", shown, MCPName(k, "field"))
			}
		}
		extra, err := mcpStrings(spec["args"])
		if err != nil {
			return nil, bad("shared.%s.args must be a list of strings", shown)
		}
		if svc.Bridge, err = mcpStrings(spec["bridge"]); err != nil {
			return nil, bad("shared.%s.bridge must be a list of strings", shown)
		}
		switch _, has := spec["bridge"]; {
		case has && len(svc.Bridge) == 0:
			return nil, bad("shared.%s.bridge is empty", shown)
		case has && len(extra) > 0:
			return nil, bad("shared.%s: bridge and args are exclusive", shown)
		}
		svc.Args = append(svc.Args, extra...)
		if p, has := spec["path"]; has {
			if s, _ := p.(string); !strings.HasPrefix(s, "/") || strings.ContainsAny(s, " ?#") {
				return nil, bad("shared.%s.path must start with / and hold no space, ? or #", shown)
			}
			svc.Path = p.(string)
		}
		switch p := spec["port"].(type) {
		case nil, string:
			if _, has := spec["port"]; has && p != "auto" {
				return nil, bad("shared.%s.port must be a number or \"auto\"", shown)
			}
		case float64:
			if p != float64(int(p)) || p < 1 || p > 65535 {
				return nil, bad("shared.%s.port must be 1 to 65535 or \"auto\"", shown)
			}
			svc.Port = int(p)
		default:
			return nil, bad("shared.%s.port must be a number or \"auto\"", shown)
		}
		if i, has := spec["idle"]; has {
			s, _ := i.(string)
			d, err := time.ParseDuration(s)
			if err != nil || d < 0 {
				return nil, bad("shared.%s.idle must be a duration like 10m, or 0", shown)
			}
			svc.Idle = d
		}
		out = append(out, svc)
	}
	return out, nil
}

func mcpStrings(v any) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil, errors.New("not a list")
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, ok := e.(string)
		if !ok {
			return nil, errors.New("not a string")
		}
		out = append(out, s)
	}
	return out, nil
}

func MCPGenerate(f MCPFile, urls map[string]string, commands map[string][]string) ([]byte, error) {
	out := make(map[string]json.RawMessage, len(f.Raw))
	for k, v := range f.Raw {
		if k != "hand" {
			out[k] = v
		}
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(out["mcpServers"], &servers); err != nil {
		return nil, fmt.Errorf("%w: mcp set has no mcpServers object", state.ErrInvalid)
	}
	for name, url := range urls {
		b, _ := json.Marshal(map[string]string{"type": "http", "url": url})
		servers[name] = b
	}
	for name, argv := range commands {
		b, _ := json.Marshal(struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		}{argv[0], argv[1:]})
		servers[name] = b
	}
	out["mcpServers"], _ = json.Marshal(servers)
	return json.Marshal(out)
}

func MCPGeneratedFile(content []byte) string {
	sum := sha256.Sum256(content)
	return "mcp-run/gen/" + hex.EncodeToString(sum[:8]) + ".json"
}

func MCPUsesPort(content []byte, port int) bool {
	var doc struct {
		Servers map[string]struct {
			URL string `json:"url"`
		} `json:"mcpServers"`
	}
	if json.NewDecoder(bytes.NewReader(content)).Decode(&doc) != nil {
		return false
	}
	want := net.JoinHostPort(MCPServiceHost, strconv.Itoa(port))
	for _, s := range doc.Servers {
		if u, err := url.Parse(s.URL); err == nil && u.Scheme == "http" && u.Host == want {
			return true
		}
	}
	return false
}
