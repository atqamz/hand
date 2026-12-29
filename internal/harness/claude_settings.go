package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func ClaudeStatusLine(getenv func(string) string) map[string]any {
	dir := getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home := getenv("HOME")
		if home == "" {
			return nil
		}
		dir = filepath.Join(home, ".claude")
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return nil
	}
	var settings struct {
		StatusLine map[string]any `json:"statusLine"`
	}
	if json.Unmarshal(bytes.TrimPrefix(b, []byte("\ufeff")), &settings) != nil {
		return nil
	}
	return settings.StatusLine
}

func LookupEnv(environ []string, name string) string {
	for _, kv := range slices.Backward(environ) {
		if n, value, _ := strings.Cut(kv, "="); sameVar(n, name) {
			return value
		}
	}
	return ""
}

func ClaudeSettings(ctx context.Context, argv, env []string, at int, skipWarning bool, statusCommand string) []string {
	if len(argv) < 2 {
		return argv
	}
	settings := map[string]any{}
	if skipWarning && versionAtLeast(ctx, argv[0], env, [3]int{2, 1, 53}) {
		settings["skipDangerousModePermissionPrompt"] = true
	}
	if statusCommand != "" {
		line := ClaudeStatusLine(func(name string) string { return LookupEnv(env, name) })
		if line == nil {
			line = map[string]any{}
		}
		line["type"], line["command"] = "command", statusCommand
		settings["statusLine"] = line
	}
	if len(settings) == 0 {
		return argv
	}
	b, err := json.Marshal(settings)
	if err != nil {
		return argv
	}
	return withSettings(argv, at, string(b))
}
