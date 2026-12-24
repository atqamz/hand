package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/lazy"
	"github.com/atqamz/hand/internal/redact"
	"github.com/atqamz/hand/internal/state"
)

const mcpSetLimit = 1 << 20

type MCPSetInfo struct {
	File     string
	Name     string
	Servers  []string
	Shared   []string
	Error    string
	Findings []string
	Loose    bool
}

var (
	mcpEnvRef   = lazy.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`)
	mcpWholeRef = lazy.MustCompile(`^(?:\$\{[A-Za-z_][A-Za-z0-9_]*(?::-[^}]*)?\}|\$\{secret:[a-z0-9-]{1,64}\}|\$[A-Za-z_][A-Za-z0-9_]*)$`)
	mcpSafeName = lazy.MustCompile(`^[A-Za-z0-9_.@:/ -]{1,64}$`)
)

func MCPName(name, standIn string) string {
	if !mcpSafeName.MatchString(name) {
		return standIn
	}
	for i := 0; i < len(name); i++ {
		if i > 0 && !strings.ContainsRune("_", rune(name[i-1])) && !strings.ContainsRune("gsrnxAebB", rune(name[i])) {
			continue
		}
		if redact.Text(name[i:]) != name[i:] {
			return standIn
		}
	}
	return name
}

func MCPShown(sets []MCPSetInfo, value string) string {
	if value == "" {
		return ""
	}
	for _, s := range sets {
		if s.File == value {
			return s.Name
		}
	}
	return MCPName(value, "[hidden]")
}

func ReadMCPSets(home string) ([]MCPSetInfo, error) {
	dir := filepath.Join(home, "mcp")
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		realHome, err := filepath.EvalSymlinks(home)
		if err != nil {
			return nil, fmt.Errorf("%w: cannot read mcp/: %v", state.ErrInvalid, err)
		}
		if rel, err := filepath.Rel(realHome, real); err != nil || !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("%w: mcp/ resolves outside the fleet home; make it a folder inside it", state.ErrInvalid)
		}
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read mcp/: %v", state.ErrInvalid, err)
	}
	var sets []MCPSetInfo
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		sets = append(sets, MCPSetInfo{File: name})
	}
	slices.SortFunc(sets, func(a, b MCPSetInfo) int { return strings.Compare(a.File, b.File) })
	for i := range sets {
		set := &sets[i]
		set.Name = MCPName(set.File, fmt.Sprintf("set #%d", i+1))
		switch {
		case set.File == MCPNone || !state.ValidProjectName(set.File):
			set.Error = "not a set name (1-64 of a-z, 0-9 and -, not none); rename the file"
		default:
			readMCPSet(home, set)
		}
	}
	return sets, nil
}

func readMCPSet(home string, set *MCPSetInfo) {
	real, err := MCPPath(home, filepath.Join("mcp", set.File+".json"))
	if err != nil {
		set.Error = "not a regular file inside the fleet home, outside scratch/"
		return
	}
	f, err := os.Open(real)
	if err != nil {
		set.Error = "cannot be read"
		return
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && runtime.GOOS != "windows" {
		set.Loose = info.Mode().Perm()&0o077 != 0
	}
	data, err := io.ReadAll(io.LimitReader(f, mcpSetLimit+1))
	switch {
	case err != nil:
		set.Error = "cannot be read"
		return
	case len(data) > mcpSetLimit:
		set.Error = "larger than 1 MiB"
		return
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		var syn *json.SyntaxError
		set.Error = "not a JSON object"
		if errors.As(err, &syn) {
			set.Error = fmt.Sprintf("not valid JSON at byte %d", syn.Offset)
		}
		return
	}
	servers, ok := doc["mcpServers"].(map[string]any)
	if !ok {
		set.Error = "has no mcpServers object"
		return
	}
	names := sortedKeys(servers)
	for i, name := range names {
		shown := MCPName(name, fmt.Sprintf("server #%d", i+1))
		set.Servers = append(set.Servers, shown)
		server, _ := servers[name].(map[string]any)
		set.Findings = append(set.Findings, mcpServerFindings(set.Name+"."+shown, server)...)
	}
	services, err := mcpServices(doc)
	if err == nil {
		_, err = mcpSecretServers(doc, services)
	}
	if err != nil {
		set.Error = strings.TrimPrefix(err.Error(), state.ErrInvalid.Error()+": ")
		return
	}
	for _, svc := range services {
		set.Shared = append(set.Shared, set.Servers[slices.Index(names, svc.Name)])
	}
	slices.Sort(set.Findings)
}

func mcpServerFindings(prefix string, server map[string]any) []string {
	var out []string
	for _, field := range []string{"url", "command"} {
		if s, ok := server[field].(string); ok && mcpSecret(s) {
			out = append(out, prefix+"."+field)
		}
	}
	if args, ok := server["args"].([]any); ok {
		parts := make([]string, 0, len(args))
		for _, a := range args {
			if s, ok := a.(string); ok {
				parts = append(parts, s)
			}
		}
		if mcpSecret(strings.Join(parts, " ")) {
			out = append(out, prefix+".args")
		}
	}
	for _, field := range []string{"env", "headers"} {
		values, _ := server[field].(map[string]any)
		for i, key := range sortedKeys(values) {
			s, ok := values[key].(string)
			if !ok || mcpWholeRef.MatchString(s) {
				continue
			}
			authorization := field == "headers" && (strings.EqualFold(key, "authorization") || strings.EqualFold(key, "proxy-authorization"))
			if mcpSecret(key+"="+s) || mcpSecret(s) || authorization && len(strings.TrimSpace(mcpEnvRef.ReplaceAllString(s, ""))) >= 8 {
				out = append(out, prefix+"."+field+"."+MCPName(key, fmt.Sprintf("key #%d", i+1)))
			}
		}
	}
	return out
}

func mcpSecret(s string) bool {
	if mcpWholeRef.MatchString(s) {
		return false
	}
	s = strings.ReplaceAll(mcpEnvRef.ReplaceAllString(s, ""), "$", "S")
	return redact.Text(s) != s
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func MCPSecretsFix(sets []MCPSetInfo) string {
	var parts []string
	for _, s := range sets {
		if len(s.Findings) == 0 {
			continue
		}
		label, hint := s.Name, "chmod 600 the file"
		if s.Name == s.File {
			label = "mcp/" + s.File + ".json"
			hint = "chmod 600 " + label
		}
		part := label + ": " + strings.Join(s.Findings, ", ")
		if s.Loose {
			part += " (" + hint + ")"
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return ""
	}
	return "looks like a literal secret at " + strings.Join(parts, "; ") + "; every worker can read these files, so keep them out of git and share only what a worker may hold; a value that is only a variable reference (${VAR}, ${VAR:-default} or $VAR) is not flagged, and ${VAR} inside a value is ignored"
}
