package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
)

func codexMCPMain(args []string) int {
	p := fakebin.Params()
	if p["log"] != "" {
		b, _ := json.Marshal(args)
		fakebin.Append(p["log"], string(b))
	}
	if p["envlog"] != "" && len(args) > 0 {
		fakebin.Append(p["envlog"], args[0]+" "+os.Getenv("TMPDIR"))
	}
	if len(args) == 0 || args[0] != "mcp" {
		return 0
	}
	if p["child"] != "" && runtime.GOOS != "windows" {
		c := exec.Command("/bin/sleep", "120")
		if err := c.Start(); err != nil {
			return 3
		}
		fakebin.Append(p["child"], strconv.Itoa(c.Process.Pid))
	}
	if d, err := time.ParseDuration(p["delay"]); err == nil {
		time.Sleep(d)
	}
	fmt.Fprint(os.Stderr, p["stderr"])
	if code, _ := strconv.Atoi(p["exit"]); code != 0 {
		return code
	}
	if n, _ := strconv.Atoi(p["big"]); n > 0 {
		fmt.Print(strings.Repeat("x", n))
		return 0
	}
	if raw, ok := p["stdout"]; ok {
		fmt.Print(raw)
		return 0
	}
	var list []map[string]any
	if p["fixture"] != "" {
		if err := json.Unmarshal([]byte(p["fixture"]), &list); err != nil {
			fmt.Fprintln(os.Stderr, "fixture:", err)
			return 2
		}
	}
	for i := 0; i < len(args); i++ {
		if args[i] != "-c" || i+1 >= len(args) {
			continue
		}
		i++
		rest, ok := strings.CutPrefix(args[i], "mcp_servers.")
		if !ok {
			continue
		}
		name, kv, _ := strings.Cut(rest, ".")
		key, val, _ := strings.Cut(kv, "=")
		var v any
		if err := json.Unmarshal([]byte(tomlToJSON(val)), &v); err != nil {
			fmt.Fprintln(os.Stderr, "bad override")
			return 2
		}
		var entry map[string]any
		for _, e := range list {
			if e["name"] == name {
				entry = e
			}
		}
		if entry == nil {
			entry = map[string]any{"name": name, "enabled": true, "disabled_reason": nil, "transport": map[string]any{}}
			list = append(list, entry)
		}
		transport := entry["transport"].(map[string]any)
		if key == "enabled" {
			entry["enabled"] = v
			continue
		}
		kind := map[string]string{"url": "streamable_http", "command": "stdio"}[key]
		if kind != "" && transport["type"] != nil && transport["type"] != kind {
			fmt.Fprintln(os.Stderr, "Error: invalid transport in `mcp_servers."+name+"`")
			return 1
		}
		if transport["type"] == nil {
			fillTransport(transport, kind, key)
		}
		transport[key] = v
	}
	if list == nil {
		list = []map[string]any{}
	}
	b, _ := json.MarshalIndent(list, "", "  ")
	fmt.Println(string(b))
	return 0
}

func fillTransport(transport map[string]any, kind, key string) {
	if kind == "" {
		kind = "streamable_http"
		if key == "args" || key == "env" || key == "env_vars" {
			kind = "stdio"
		}
	}
	transport["type"] = kind
	if kind == "stdio" {
		transport["args"], transport["env"], transport["env_vars"], transport["cwd"] = []any{}, nil, []any{}, nil
		return
	}
	for _, k := range []string{"bearer_token_env_var", "http_headers", "env_http_headers", "http_headers_helper"} {
		transport[k] = nil
	}
}

func tomlToJSON(s string) string {
	var out strings.Builder
	inStr := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inStr:
			out.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				i++
				out.WriteByte(s[i])
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
			out.WriteByte(c)
		case c == '=':
			out.WriteByte(':')
		case c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			j := i
			for j < len(s) && strings.IndexByte("_-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ", s[j]) >= 0 {
				j++
			}
			word := s[i:j]
			if word == "true" || word == "false" || strings.Trim(word, "0123456789") == "" {
				out.WriteString(word)
			} else {
				out.WriteString(strconv.Quote(word))
			}
			i = j - 1
		default:
			out.WriteByte(c)
		}
	}
	return out.String()
}
