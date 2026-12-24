package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/atqamz/hand/internal/lazy"
	"github.com/atqamz/hand/internal/state"
)

type Spec struct {
	Harness string `json:"harness"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
}

type Env struct {
	CodexHome, Path, Dir, Cache string
	Getenv                      func(string) string
	Finds                       *FindCache
}

func EnvOf(getenv func(string) string) Env {
	return Env{CodexHome: CodexHome(getenv), Path: getenv("PATH"), Getenv: getenv}
}

func (e Env) get(key string) string {
	if e.Getenv == nil {
		return ""
	}
	return e.Getenv(key)
}

const MaxPromptBytes = 16384

const BriefHeadroom = 1200

func BriefBytes(footer, attached, scripts int) int {
	return MaxPromptBytes - footer - attached - scripts
}

const startingAnyway = "; starting anyway"

var (
	claudeModel   = lazy.MustCompile(`^(default|opus|sonnet|haiku|fable|claude-[a-z0-9.-]+)(\[1m\])?$`)
	modelToken    = lazy.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@\[\]#+-]{0,199}$`)
	opencodeName  = lazy.MustCompile(`^[^\s/#\p{Cc}][^/#\p{Cc}]*/[^\s#\p{Cc}][^#\p{Cc}]*$`)
	effortToken   = lazy.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	claudeEfforts = []string{"low", "medium", "high", "xhigh", "max"}
	ompEfforts    = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max", "auto"}

	commandCodeEfforts = []string{"off", "low", "medium", "high", "xhigh", "max"}
)

func validModel(harness, model string) bool {
	if harness == "opencode" {
		return opencodeName.MatchString(model) && utf8.RuneCountInString(model) <= 200
	}
	return modelToken.MatchString(model)
}

func ValidServed(model, effort string) bool {
	return modelToken.MatchString(model) && (effort == "" || effortToken.MatchString(effort))
}

type Warn struct {
	Text   string
	Unread bool
}

func Check(s Spec, env Env) (Warn, error) {
	switch s.Harness {
	case "claude", "codex", "agy", "copilot", "omp", "commandcode":
	case "opencode":
		return checkOpencode(s, env)
	default:
		return Warn{}, fmt.Errorf("%w: harness %q must be one of %s", state.ErrInvalid, s.Harness, strings.Join(state.Harnesses, ", "))
	}
	if !modelToken.MatchString(s.Model) {
		return Warn{}, fmt.Errorf("%w: %s model %q must be 1 to 200 characters of letters, digits and . _ : / @ [ ] # + -, starting with a letter or digit", state.ErrInvalid, s.Harness, s.Model)
	}
	switch {
	case s.Harness == "agy":
		if s.Effort != "" {
			return Warn{}, fmt.Errorf("%w: agy names the effort in its model id; leave effort empty", state.ErrInvalid)
		}
	case s.Effort == "":
	case !effortToken.MatchString(s.Effort):
		return Warn{}, fmt.Errorf("%w: %s effort %q must be 1 to 32 lowercase letters, digits, _ or -, starting with a letter", state.ErrInvalid, s.Harness, s.Effort)
	}
	switch s.Harness {
	case "claude":
		return joinWarns(checkClaude(s, env)), nil
	case "codex":
		return joinWarns(checkCodex(s, env)), nil
	case "copilot":
		return joinWarns(checkCopilot(s, env)), nil
	case "omp":
		return joinWarns(checkOmp(s, env)), nil
	case "commandcode":
		return joinWarns(checkCommandCode(s, env)), nil
	}
	return joinWarns(checkAgy(s, env)), nil
}

func joinWarns(warns []Warn) Warn {
	if len(warns) == 0 {
		return Warn{}
	}
	texts := make([]string, len(warns))
	out := Warn{Unread: true}
	for i, w := range warns {
		texts[i] = w.Text
		out.Unread = out.Unread && w.Unread
	}
	out.Text = strings.Join(texts, "; ") + startingAnyway
	return out
}

func checkClaude(s Spec, env Env) []Warn {
	l, unread := claudeList(env)
	m, listed := find(l.Models, s.Model)
	var warns []Warn
	switch {
	case slices.Contains(l.Gone, s.Model):
		warns = append(warns, Warn{Text: goneText(s)})
	case !listed && !claudeModel.MatchString(s.Model):
		warns = append(warns, Warn{Text: fmt.Sprintf("claude model %s is not an alias (opus, sonnet, haiku, fable), a claude-* name or in Claude Code's model list", s.Model), Unread: unread})
	}
	efforts := claudeEfforts
	if len(m.Efforts) > 0 {
		efforts = m.Efforts
	}
	if s.Effort != "" && !slices.Contains(efforts, s.Effort) {
		warns = append(warns, Warn{Text: fmt.Sprintf("claude model %s: effort %s is not one of %s", s.Model, s.Effort, strings.Join(efforts, ", "))})
	}
	return warns
}

func claudeList(env Env) (Listing, bool) {
	if l, ok := load("claude", env); ok && len(l.Models) > 0 {
		return l, false
	}
	return Listing{Harness: "claude", Models: builtinClaude()}, true
}

func checkOpencode(s Spec, env Env) (Warn, error) {
	if s.Model == "" {
		if s.Effort != "" {
			return Warn{}, fmt.Errorf("%w: opencode effort %q is a variant of a model; give the model as provider/id, or leave effort empty", state.ErrInvalid, s.Effort)
		}
		return Warn{}, nil
	}
	if !validModel("opencode", s.Model) {
		return Warn{}, fmt.Errorf("%w: opencode model %q must be provider/id: 1 to 200 characters, no # and no control characters", state.ErrInvalid, s.Model)
	}
	if s.Effort != "" && !effortToken.MatchString(s.Effort) {
		return Warn{}, fmt.Errorf("%w: opencode variant %q must be 1 to 32 lowercase letters, digits, _ or -, starting with a letter", state.ErrInvalid, s.Effort)
	}
	l, err := catalog("opencode", env)
	if err != nil {
		return joinWarns(unreadWarn(fmt.Sprintf("opencode model %s could not be checked: %s", s.Model, plainReason(err)))), nil
	}
	m, ok := find(l.Models, s.Model)
	switch {
	case !ok:
		return joinWarns([]Warn{{Text: fmt.Sprintf("opencode model %s is not in `opencode models`", s.Model)}}), nil
	case s.Effort != "" && s.Effort != "default" && len(m.Efforts) > 0 && !slices.Contains(m.Efforts, s.Effort):
		return joinWarns([]Warn{{Text: fmt.Sprintf("opencode model %s lists variants %s, not %s; opencode resets an unknown variant to default", s.Model, strings.Join(m.Efforts, ", "), s.Effort)}}), nil
	}
	return Warn{}, nil
}

func checkAgy(s Spec, env Env) []Warn {
	l, err := catalog("agy", env)
	switch {
	case err != nil:
		return unreadWarn(fmt.Sprintf("agy model %s could not be checked: %s", s.Model, plainReason(err)))
	case slices.Contains(l.Gone, s.Model):
		return []Warn{{Text: goneText(s)}}
	}
	if _, ok := find(l.Models, s.Model); !ok {
		return []Warn{{Text: fmt.Sprintf("agy model %s is not in `agy models`", s.Model)}}
	}
	return nil
}

func checkCopilot(s Spec, env Env) []Warn {
	switch {
	case s.Effort != "" && !slices.Contains(copilotEfforts, s.Effort):
		return []Warn{{Text: fmt.Sprintf("copilot model %s: effort %s is not one of %s", s.Model, s.Effort, strings.Join(copilotEfforts, ", "))}}
	case s.Model == "auto" && s.Effort != "":
		return []Warn{{Text: "copilot model auto takes no effort"}}
	case s.Model == "auto":
		return nil
	}
	l, err := catalog("copilot", env)
	switch {
	case err != nil:
		return unreadWarn(fmt.Sprintf("copilot model %s could not be checked: %s", s.Model, plainReason(err)))
	case slices.Contains(l.Gone, s.Model):
		return []Warn{{Text: goneText(s)}}
	}
	if _, ok := find(l.Models, s.Model); !ok {
		return []Warn{{Text: fmt.Sprintf("copilot model %s is not in `copilot help config`", s.Model)}}
	}
	return nil
}

func checkOmp(s Spec, env Env) []Warn {
	l, err := catalog("omp", env)
	switch {
	case err != nil:
		return unreadWarn(fmt.Sprintf("omp model %s could not be checked: %s", s.Model, plainReason(err)))
	case slices.Contains(l.Gone, s.Model):
		return []Warn{{Text: goneText(s)}}
	}
	_, ok := find(l.Models, s.Model)
	switch {
	case !ok:
		return []Warn{{Text: fmt.Sprintf("omp model %s is not in `omp models --json`", s.Model)}}
	case s.Effort != "" && !slices.Contains(ompEfforts, s.Effort):
		return []Warn{{Text: fmt.Sprintf("omp model %s: thinking level %s is not one of %s", s.Model, s.Effort, strings.Join(ompEfforts, ", "))}}
	}
	return nil
}

func checkCommandCode(s Spec, env Env) []Warn {
	l, err := catalog("commandcode", env)
	switch {
	case err != nil:
		return unreadWarn(fmt.Sprintf("commandcode model %s could not be checked: %s", s.Model, plainReason(err)))
	case slices.Contains(l.Gone, s.Model):
		return []Warn{{Text: goneText(s)}}
	}
	_, ok := find(l.Models, s.Model)
	switch {
	case !ok:
		return []Warn{{Text: fmt.Sprintf("commandcode model %s is not in `cmd --list-models`; commandcode exits on an unknown model", s.Model)}}
	case s.Effort != "" && !slices.Contains(commandCodeEfforts, s.Effort):
		return []Warn{{Text: fmt.Sprintf("commandcode model %s: effort %s is not one of %s; commandcode exits on an effort its model does not take", s.Model, s.Effort, strings.Join(commandCodeEfforts, ", "))}}
	}
	return nil
}

func unreadWarn(text string) []Warn {
	return []Warn{{Text: text, Unread: true}}
}

func plainReason(err error) string {
	return strings.Join(strings.Fields(strings.TrimPrefix(err.Error(), state.ErrInvalid.Error()+": ")), " ")
}

func Prefills(name string) bool { return name == "opencode" }

func CheckSupervisor(s Spec) error {
	if s.Harness == "copilot" {
		return fmt.Errorf("%w: copilot starts workers only; run the supervisor on claude, codex, opencode, agy, omp or commandcode", state.ErrInvalid)
	}
	return nil
}

var (
	claudeAliases = []string{"opus", "sonnet", "haiku", "fable"}
	claudeLegacy  = lazy.MustCompile(`^claude-3(?:-[0-9]+)?-([a-z]+)-`)
	claudeDated   = lazy.MustCompile(`^-[0-9]{8}$`)
)

func Resolves(requested, served string) bool {
	base := strings.TrimSuffix(requested, "[1m]")
	if base == requested && strings.HasSuffix(served, "[1m]") {
		return false
	}
	served = strings.TrimSuffix(served, "[1m]")
	switch {
	case base == served:
		return true
	case base == "opusplan":
		return servedAs("opus", served) || servedAs("sonnet", served)
	case slices.Contains(claudeAliases, base):
		return servedAs(base, served)
	}
	rest, ok := strings.CutPrefix(served, base)
	return ok && strings.HasPrefix(base, "claude-") && claudeDated.MatchString(rest)
}

func ClaudeFamily(served string) string {
	for _, alias := range claudeAliases {
		if servedAs(alias, served) {
			return alias
		}
	}
	return ""
}

func servedAs(alias, served string) bool {
	if strings.HasPrefix(served, "claude-"+alias+"-") {
		return true
	}
	m := claudeLegacy.FindStringSubmatch(served)
	return m != nil && m[1] == alias
}

func checkCodex(s Spec, env Env) []Warn {
	l, err := catalog("codex", env)
	if err != nil {
		return unreadWarn(fmt.Sprintf("codex model %s could not be checked: %s", s.Model, plainReason(err)))
	}
	m, ok := find(l.Models, s.Model)
	switch {
	case slices.Contains(l.Gone, s.Model):
		return []Warn{{Text: goneText(s)}}
	case !ok:
		return []Warn{{Text: fmt.Sprintf("codex model %s is not in codex's model list", s.Model)}}
	case s.Effort != "" && !slices.Contains(m.Efforts, s.Effort):
		return []Warn{{Text: fmt.Sprintf("codex model %s lists efforts %s, not %s", s.Model, strings.Join(m.Efforts, ", "), s.Effort)}}
	}
	return nil
}

func CodexHome(getenv func(string) string) string {
	if h := getenv("CODEX_HOME"); h != "" {
		return h
	}
	return filepath.Join(getenv("HOME"), ".codex")
}

func CommandCodeHome(getenv func(string) string) string {
	return filepath.Join(getenv("HOME"), ".commandcode")
}

func CopilotHome(getenv func(string) string) string {
	if h := getenv("COPILOT_HOME"); h != "" {
		return h
	}
	return filepath.Join(getenv("HOME"), ".copilot")
}

func CheckPrompt(harness, prompt string) error {
	switch {
	case strings.TrimSpace(prompt) == "":
		return fmt.Errorf("%w: prompt must not be empty", state.ErrInvalid)
	case len(prompt) > MaxPromptBytes:
		return fmt.Errorf("%w: prompt is %d bytes; luvus accepts at most %d per argument; shorten it, or write the long text to a file and make the prompt say to read that file", state.ErrInvalid, len(prompt), MaxPromptBytes)
	case strings.HasPrefix(prompt, "-") && harness != "omp":
		return fmt.Errorf("%w: prompt must not start with '-', or the harness reads it as a flag", state.ErrInvalid)
	case strings.ContainsRune(prompt, 0):
		return fmt.Errorf("%w: prompt must not contain NUL", state.ErrInvalid)
	}
	return nil
}

func checkDir(s Spec, dir string) error {
	if s.Harness == "codex" && !filepath.IsAbs(dir) {
		return fmt.Errorf("%w: codex needs an absolute directory for --cd, not %q", state.ErrInvalid, dir)
	}
	return nil
}

func Argv(bin string, s Spec, prompt, dir, mcp string) ([]string, error) {
	return launchArgv(bin, s, prompt, dir, mcp)
}

func CheckMCP(harness, mcp string) error {
	switch {
	case mcp == "":
		return nil
	case MCPMode(harness) == MCPModeNone:
		return fmt.Errorf("%w: mcp is only available for claude and codex, not %s: Hand knows no strict MCP mode for it", state.ErrInvalid, harness)
	}
	return nil
}

func claudeMCP(mcp string) []string {
	if mcp == "" {
		return []string{"--strict-mcp-config"}
	}
	return []string{"--strict-mcp-config", "--mcp-config=" + mcp}
}

func ClaudeSkipBypassWarning(ctx context.Context, argv, env []string) []string {
	if len(argv) < 2 || !versionAtLeast(ctx, argv[0], env, [3]int{2, 1, 53}) {
		return argv
	}
	return withSettings(argv, len(argv)-1, `{"skipDangerousModePermissionPrompt":true}`)
}

func AgyTrustWorktree(ctx context.Context, argv, env []string, worktree string) []string {
	if len(argv) < 2 || !versionAtLeast(ctx, argv[0], env, [3]int{1, 4, 10}) {
		return argv
	}
	settings, _ := json.Marshal(map[string][]string{"trustedWorkspaces": {worktree}})
	return withSettings(argv, 1, string(settings))
}

func versionAtLeast(ctx context.Context, bin string, env []string, least [3]int) bool {
	var v [3]int
	_, err := fmt.Sscanf(runner{bin: bin, environ: env, sharesGroup: true}.version(ctx), "%d.%d.%d", &v[0], &v[1], &v[2])
	return err == nil && slices.Compare(v[:], least[:]) >= 0
}

func withSettings(argv []string, at int, settings string) []string {
	amended := slices.Insert(slices.Clone(argv), at, "--settings", settings)
	if checkCommandLine(runtime.GOOS, amended) != nil {
		return argv
	}
	return amended
}

func launchArgv(bin string, s Spec, prompt, dir, mcp string) ([]string, error) {
	argv, err := workerArgv(bin, s, prompt, dir, mcp)
	if err != nil {
		return nil, err
	}
	if err := checkCommandLine(runtime.GOOS, argv); err != nil {
		return nil, err
	}
	return argv, nil
}

func workerArgv(bin string, s Spec, prompt, dir, mcp string) ([]string, error) {
	if err := CheckPrompt(s.Harness, prompt); err != nil {
		return nil, err
	}
	if err := CheckMCP(s.Harness, mcp); err != nil {
		return nil, err
	}
	if err := checkDir(s, dir); err != nil {
		return nil, err
	}
	switch s.Harness {
	case "opencode":
		return []string{bin, "--standalone", "--auto", "--session", NewOpencodeSessionID(), "--prompt", prompt}, nil
	case "claude":
		argv := []string{bin, "--dangerously-skip-permissions", "--session-id", NewSessionID(), "--model", s.Model}
		if s.Effort != "" {
			argv = append(argv, "--effort", s.Effort)
		}
		return append(append(argv, claudeMCP(mcp)...), prompt), nil
	case "agy":
		return []string{bin, "--model", s.Model, "--dangerously-skip-permissions", "-i", prompt}, nil
	case "copilot":
		argv := []string{bin, "--no-auto-update", "--model", s.Model}
		if s.Effort != "" {
			argv = append(argv, "--reasoning-effort", s.Effort)
		}
		return append(argv, "--allow-all-tools", "--allow-all-paths", "--session-id", NewSessionID(), "-i", prompt), nil
	case "codex":
		argv := []string{bin, "--dangerously-bypass-approvals-and-sandbox", "--disable", "hooks", "--cd", dir, "-m", s.Model}
		if s.Effort != "" {
			argv = append(argv, "-c", "model_reasoning_effort="+s.Effort)
		}
		if mcp != "" {
			pairs, err := codexMCP(mcp)
			if err != nil {
				return nil, err
			}
			argv = append(argv, pairs...)
		}
		return append(argv, prompt), nil
	case "omp":
		argv := []string{bin, "--auto-approve", "--no-title"}
		if s.Model != "" {
			argv = append(argv, "--model", s.Model)
		}
		if s.Effort != "" {
			argv = append(argv, "--thinking", s.Effort)
		}
		return append(argv, "--", prompt), nil
	case "commandcode":
		return append(commandCodeArgv(bin, s), prompt), nil
	}
	return nil, fmt.Errorf("%w: harness %q has no launch command", state.ErrInvalid, s.Harness)
}
