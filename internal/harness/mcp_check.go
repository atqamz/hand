package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/redact"
	"github.com/atqamz/hand/internal/state"
)

const mcpSetLimit = 1 << 20

type MCPSetInfo struct {
	Name     string
	Servers  []string
	Error    string
	Findings []string
	Loose    bool
}

var mcpEnvRef = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*(?::-[^}]*)?\}|\$[A-Za-z_][A-Za-z0-9_]*`)

func ReadMCPSets(home string) ([]MCPSetInfo, error) {
	entries, err := os.ReadDir(filepath.Join(home, "mcp"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read mcp/: %v", state.ErrInvalid, err)
	}
	var sets []MCPSetInfo
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() {
			continue
		}
		set := MCPSetInfo{Name: name}
		switch {
		case name == MCPNone || !state.ValidProjectName(name):
			set.Error = "not a set name (1-64 of a-z, 0-9 and -, not none); rename the file"
		default:
			readMCPSet(home, &set)
		}
		sets = append(sets, set)
	}
	slices.SortFunc(sets, func(a, b MCPSetInfo) int { return strings.Compare(a.Name, b.Name) })
	return sets, nil
}

func readMCPSet(home string, set *MCPSetInfo) {
	real, err := MCPPath(home, filepath.Join("mcp", set.Name+".json"))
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
	for name, v := range servers {
		set.Servers = append(set.Servers, name)
		server, _ := v.(map[string]any)
		set.Findings = append(set.Findings, mcpServerFindings(set.Name+"."+name, server)...)
	}
	slices.Sort(set.Servers)
	slices.Sort(set.Findings)
}

func mcpServerFindings(prefix string, server map[string]any) []string {
	var out []string
	if s, ok := server["url"].(string); ok && mcpSecret(s) {
		out = append(out, prefix+".url")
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
		for key, v := range values {
			s, ok := v.(string)
			if !ok {
				continue
			}
			authorization := field == "headers" && (strings.EqualFold(key, "authorization") || strings.EqualFold(key, "proxy-authorization"))
			if mcpSecret(key+"="+s) || mcpSecret(s) || authorization && len(strings.TrimSpace(mcpEnvRef.ReplaceAllString(s, ""))) >= 8 {
				out = append(out, prefix+"."+field+"."+key)
			}
		}
	}
	return out
}

func mcpSecret(s string) bool {
	s = mcpEnvRef.ReplaceAllString(s, "")
	return redact.Text(s) != s
}

func MCPSecretsFix(sets []MCPSetInfo) string {
	var parts []string
	for _, s := range sets {
		if len(s.Findings) == 0 {
			continue
		}
		part := "mcp/" + s.Name + ".json: " + strings.Join(s.Findings, ", ")
		if s.Loose {
			part += " (chmod 600 mcp/" + s.Name + ".json)"
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return ""
	}
	return "looks like a literal secret at " + strings.Join(parts, "; ") + "; every worker can read these files, so keep them out of git and share only what a worker may hold; a ${VAR} reference is not flagged"
}
