package transcript

import (
	"regexp"
	"slices"
	"strings"
)

const commandPaths = 3

var (
	commandParts = regexp.MustCompile(`&&|\|\||[;|&\n]`)
	commandSet   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	commandPath  = regexp.MustCompile(`^\.{1,2}(?:/[A-Za-z0-9_.-]{1,40})+/?$`)
	commandTime  = regexp.MustCompile(`^[0-9]+[smh]?$`)
	letters      = regexp.MustCompile(`[A-Za-z]`)
	digits       = regexp.MustCompile(`[0-9]`)

	commandSkipped = words("cd export set unset source . pushd popd")
	commandWraps   = words("time nohup command exec env sudo")
	commandFlags   = words("-v -race -short -l -a -r -n -la -R -w")

	commandWords = map[string][]string{
		"go":     words("build clean doc fix fmt generate get install list mod run test tool vet work download tidy"),
		"git":    words("add apply bisect blame branch checkout cherry-pick clean clone commit config diff fetch init log ls-files merge mv pull push rebase remote reset restore revert rev-parse rm show stash status switch tag worktree"),
		"gh":     words("api issue label pr release repo run search workflow checks close comment create edit list merge status view watch"),
		"hand":   words("report add task attempt list show run orient doctor"),
		"cargo":  words("bench build check clippy doc fmt run test update"),
		"npm":    words("audit build ci install lint run start test typecheck"),
		"pnpm":   words("audit build install lint run start test typecheck"),
		"yarn":   words("audit build install lint run start test typecheck"),
		"bun":    words("audit build install lint run start test typecheck"),
		"uv":     words("lock pip run sync install"),
		"pip":    words("install list"),
		"make":   words("build check clean install lint test"),
		"docker": words("build compose images logs ps pull run up down"),
		"nix":    words("build develop flake check run"),
	}
	commandNames = words("awk bash biome cat chmod cmake cp curl cut date df diff du echo eslint file find gofmt golangci-lint grep gunzip gzip head java jest jq kill kubectl ln ls mkdir mv mypy mysql ninja node npx openssl patch perl pgrep pkill playwright prettier printf ps psql pwd pytest python python3 redis-cli rg rm rmdir rsync ruby ruff rustc scp sed sh shellcheck shfmt sleep sort sqlite3 ssh stat tail tar tee terraform test touch tr tree tsc uniq unzip vitest wc wget which xargs yq zip")
)

func words(s string) []string { return strings.Fields(s) }

func harmlessPath(word string) bool {
	if !commandPath.MatchString(word) {
		return false
	}
	return !slices.ContainsFunc(strings.Split(word, "/"), func(part string) bool {
		return len(part) >= 20 && !strings.Contains(part, ".") && letters.MatchString(part) && digits.MatchString(part)
	})
}

func safeCommand(command string) string {
	command = strings.ReplaceAll(strings.ReplaceAll(command, "\\\r\n", " "), "\\\n", " ")
	for _, part := range commandParts.Split(command, 32) {
		said := strings.Fields(part)
		for len(said) > 0 {
			if said[0] == "timeout" && len(said) > 1 && commandTime.MatchString(said[1]) {
				said = said[2:]
			} else if commandSet.MatchString(said[0]) && !strings.ContainsAny(said[0], "\"'`$\\(") || slices.Contains(commandWraps, said[0]) {
				said = said[1:]
			} else {
				break
			}
		}
		if len(said) > 0 && !slices.Contains(commandSkipped, said[0]) && !strings.HasPrefix(said[0], "#") {
			return safeWords(said)
		}
		if strings.Count(part, `"`)%2+strings.Count(part, "'")%2+strings.Count(part, "`")%2 > 0 || strings.Contains(part, "$(") {
			return ""
		}
	}
	return ""
}

func safeWords(said []string) string {
	if harmlessPath(said[0]) {
		return said[0]
	}
	name := said[0][strings.LastIndex(said[0], "/")+1:]
	known, ok := commandWords[name]
	if !ok && !slices.Contains(commandNames, name) {
		return ""
	}
	out := []string{name}
	said = said[1:]
	for len(said) > 0 && len(out) < 3 && slices.Contains(known, said[0]) {
		out, said = append(out, said[0]), said[1:]
	}
	paths := 0
	for i, word := range said {
		if strings.ContainsAny(word, "\"'`$\\<>(){}") || paths == commandPaths {
			break
		}
		if i > 0 && strings.HasPrefix(said[i-1], "-") && !strings.Contains(said[i-1], "=") && !slices.Contains(commandFlags, said[i-1]) {
			continue
		}
		if harmlessPath(word) {
			out = append(out, word)
			paths++
		}
	}
	return strings.Join(out, " ")
}
