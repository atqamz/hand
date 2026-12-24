package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

const (
	startNoteName = "hand-start-failure.json"
	startNoteMax  = 256
)

var (
	startServerName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	startFields     = []string{"args", "bearer_token_env_var", "command", "cwd", "enabled", "env", "env_http_headers", "env_vars", "environment_id", "http_headers", "http_headers_helper", "url"}
)

type startFailure struct {
	Why      string `json:"why"`
	Name     string `json:"name,omitempty"`
	Field    string `json:"field,omitempty"`
	exit     int
	variable string
}

func (f startFailure) line() string {
	server := "a server"
	if f.Name != "" {
		server = "server " + f.Name
	}
	field := cmp.Or(f.Field, "a field")
	switch f.Why {
	case "accounts":
		return "accounts.json is faulty while CLAUDE_CONFIG_DIR or CODEX_HOME is set in the worker's pane"
	case "account":
		return "the folder of " + cmp.Or(f.Name, "the account") + " is gone"
	case "exec-missing":
		return "the harness program, or the interpreter it names, is missing"
	case "exec-denied":
		return "permission to run the harness program was denied"
	case "exec":
		return "the harness program could not be started"
	case "codex-config":
		return "codex app-server config/read failed" + codexFileHint
	case "codex-config-slow":
		return fmt.Sprintf("codex app-server config/read took more than %s", 3*codexListWait)
	case "codex-merge":
		return fmt.Sprintf("the repository's .codex/config.toml gives %s to %s of the set: remove it there, or give the set's server another name", field, server)
	case "codex-list":
		if f.exit == 0 {
			return "codex mcp list failed" + codexFileHint
		}
		return fmt.Sprintf("codex mcp list failed (exit %d)%s", f.exit, codexFileHint)
	case "codex-list-slow":
		return fmt.Sprintf("codex mcp list took more than %s", codexListWait)
	case "codex-list-output":
		return "codex mcp list printed output Hand cannot read"
	case "codex-unlisted":
		return fmt.Sprintf("codex does not list %s of the set", server)
	case "codex-extra":
		return fmt.Sprintf("codex lists %s with %s that the set did not give: a server of that name in Codex's config or the repository's merges into it", server, field)
	case "codex-lacks":
		return fmt.Sprintf("codex lists %s without %s", server, field)
	case "codex-env":
		if f.variable != "" {
			return fmt.Sprintf("%s needs environment variable %s, which is not set in this pane", server, f.variable)
		}
		return server + " needs an environment variable that is not set in the worker's pane"
	}
	return ""
}

func (f startFailure) recorded() startFailure {
	if !startServerName.MatchString(f.Name) {
		f.Name = ""
	}
	if !slices.Contains(startFields, f.Field) {
		f.Field = ""
	}
	return f
}

func replaceFailure(err error) startFailure {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return startFailure{Why: "exec-missing"}
	case errors.Is(err, fs.ErrPermission):
		return startFailure{Why: "exec-denied"}
	}
	return startFailure{Why: "exec"}
}

func writeStartFailure(scratch string, f startFailure) {
	file, err := os.OpenFile(filepath.Join(scratch, startNoteName), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	_ = json.NewEncoder(file).Encode(f.recorded())
}

func (r *runner) startFailureNote(a state.Attempt) string {
	dir := r.scratchDir(a)
	if dir == "" {
		return ""
	}
	path := filepath.Join(dir, startNoteName)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	file, err := os.OpenFile(path, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return ""
	}
	defer file.Close()
	var f startFailure
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() || json.NewDecoder(io.LimitReader(file, startNoteMax)).Decode(&f) != nil {
		return ""
	}
	if strings.HasPrefix(f.Why, "codex-") && a.Harness != "codex" {
		return ""
	}
	if !slices.Contains(harness.ArgvMCP(a.Argv).Servers, f.Name) {
		f.Name = ""
	}
	f = f.recorded()
	if f.Why == "account" {
		f.Name = state.AccountLabel(a.Harness, a.Account)
	}
	if line := f.line(); line != "" {
		return "; start step: " + line
	}
	return ""
}
