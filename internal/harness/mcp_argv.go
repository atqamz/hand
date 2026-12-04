package harness

import (
	"slices"
	"strconv"
	"strings"
)

type MCPArgv struct {
	File    string
	Servers []string
	URLs    []string
	Keys    map[string][]string
}

func ArgvMCP(argv []string) MCPArgv {
	var out MCPArgv
	if len(argv) == 0 {
		return out
	}
	args := argv[:len(argv)-1]
	for i := 0; i < len(args); i++ {
		if p, ok := strings.CutPrefix(args[i], "--mcp-config="); ok {
			out.File = p
			continue
		}
		if args[i] != "-c" || i+1 >= len(args) {
			continue
		}
		i++
		name, key, val, ok := mcpOverride(args[i])
		if !ok {
			continue
		}
		if out.Keys == nil {
			out.Keys = map[string][]string{}
		}
		if !slices.Contains(out.Servers, name) {
			out.Servers = append(out.Servers, name)
		}
		if !slices.Contains(out.Keys[name], key) {
			out.Keys[name] = append(out.Keys[name], key)
		}
		if key == "url" {
			if u, err := strconv.Unquote(val); err == nil {
				out.URLs = append(out.URLs, u)
			}
		}
	}
	return out
}

func mcpOverride(s string) (name, key, val string, ok bool) {
	rest, ok := strings.CutPrefix(s, "mcp_servers.")
	if !ok {
		return
	}
	if strings.HasPrefix(rest, `"`) {
		end := 1
		for end < len(rest) && rest[end] != '"' {
			if rest[end] == '\\' {
				end++
			}
			end++
		}
		if end >= len(rest) {
			return "", "", "", false
		}
		n, err := strconv.Unquote(rest[:end+1])
		if err != nil || n == "" || !strings.HasPrefix(rest[end+1:], ".") {
			return "", "", "", false
		}
		name, rest = n, rest[end+2:]
	} else {
		i := strings.IndexByte(rest, '.')
		if i <= 0 {
			return "", "", "", false
		}
		name, rest = rest[:i], rest[i+1:]
	}
	key, val, ok = strings.Cut(rest, "=")
	return name, key, val, ok && key != ""
}

func MCPURLUsesPort(u string, port int) bool {
	p, ok := strings.CutPrefix(u, "http://"+MCPServiceHost+":"+strconv.Itoa(port))
	return ok && (p == "" || p[0] == '/')
}
