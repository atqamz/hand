package cifilter

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const (
	root     = "../.."
	workflow = ".github/workflows/check.yaml"
	filter   = ".github/scripts/detect-changes.sh"
	publish  = ".github/workflows/publish.yaml"
)

var (
	jobStart     = regexp.MustCompile(`(?m)^  [\w-]+:\n`)
	jobOutput    = regexp.MustCompile(`needs\.ci-detect-changes\.outputs\.(\w+) == 'true'`)
	declared     = regexp.MustCompile(`steps\.diff\.outputs\.(\w+)`)
	localUses    = regexp.MustCompile(`uses:\s+\./(\S+)`)
	workingDir   = regexp.MustCompile(`working-directory:\s+(\S+)`)
	goTest       = regexp.MustCompile(`\bgo (?:test|list)\b([^\n]*)`)
	runFlag      = regexp.MustCompile(`\s-run[ =]('[^']*'|"[^"]*"|\S+)`)
	pathToken    = regexp.MustCompile(`[\w./-]+\*?`)
	quoted       = regexp.MustCompile(`"([^"\n]*\.\./[^"\n]*)"`)
	yamlComment  = regexp.MustCompile(`(?m)^\s*#.*$`)
	slashComment = regexp.MustCompile(`(?m)^\s*//.*$`)
	jobIf        = regexp.MustCompile(`(?m)^    if: needs\.ci-detect-changes\.outputs\.(\w+) == 'true'$`)
	jobNeeds     = regexp.MustCompile(`(?m)^    needs: \[([^\]]*)\]$`)
	jobName      = regexp.MustCompile(`(?m)^  ([\w-]+):$`)
	jobCondition = regexp.MustCompile(`(?m)^    if: (github\.event_name != 'push' && )?needs\.ci-detect-changes\.outputs\.(\w+) == 'true'$`)
	gateCheck    = regexp.MustCompile(`(?m)^            (.+):\$\{\{ needs\.([\w-]+)\.result \}\}$`)
)

type need struct{ output, file string }

type repo struct {
	t      *testing.T
	files  map[string]bool
	needs  map[need]string
	parsed map[string]*ast.File
	cached map[string][]string
}

func (r repo) read(name string) string {
	b, err := os.ReadFile(path.Join(root, name))
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

func (r repo) need(output, file, why string) {
	if _, ok := r.needs[need{output, file}]; !ok {
		r.needs[need{output, file}] = why
	}
}

func (r repo) under(dir string) []string {
	var out []string
	for f := range r.files {
		if strings.HasPrefix(f, dir+"/") {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out
}

func (r repo) named(token string, bases []string) string {
	token = strings.TrimRight(token, "./")
	for {
		for _, base := range bases {
			if p := path.Join(base, token); r.files[p] {
				return p
			}
		}
		_, rest, ok := strings.Cut(token, "/")
		if !ok || !strings.Contains(rest, "/") {
			return ""
		}
		token = rest
	}
}

func (r repo) commands(output, from, text string, bases []string, seen map[string]bool) {
	script := path.Ext(from) == ".mjs" || path.Ext(from) == ".js"
	for _, token := range pathToken.FindAllString(text, -1) {
		if script && !strings.Contains(token, "/") {
			continue
		}
		if dir, ok := strings.CutSuffix(token, "/*"); ok && strings.Trim(dir, "./") != "" {
			for _, base := range bases {
				for _, file := range r.under(path.Join(base, dir)) {
					r.need(output, file, "in a folder "+from+" globs")
				}
			}
		}
		file := r.named(strings.TrimSuffix(token, "*"), bases)
		if file == "" || seen[file] {
			continue
		}
		seen[file] = true
		r.need(output, file, "named in "+from)
		switch path.Ext(file) {
		case ".ps1":
			text := strings.ReplaceAll(r.read(file), `\`, "/")
			r.commands(output, file, yamlComment.ReplaceAllString(text, ""), append([]string{path.Dir(file)}, bases...), seen)
		case ".sh", ".py":
			r.commands(output, file, yamlComment.ReplaceAllString(r.read(file), ""), append([]string{path.Dir(file)}, bases...), seen)
		case ".mjs", ".js":
			r.commands(output, file, slashComment.ReplaceAllString(r.read(file), ""), append([]string{path.Dir(file)}, bases...), seen)
		}
	}
}

func (r repo) parse(file string) *ast.File {
	f, ok := r.parsed[file]
	if !ok {
		var err error
		if f, err = parser.ParseFile(token.NewFileSet(), path.Join(root, file), nil, 0); err != nil {
			r.t.Fatal(err)
		}
		r.parsed[file] = f
	}
	return f
}

func literal(e ast.Node) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

func (r repo) literals(dir string) []string {
	out, ok := r.cached[dir]
	if ok {
		return out
	}
	for _, file := range r.under(dir) {
		if path.Dir(file) != dir || path.Ext(file) != ".go" {
			continue
		}
		ast.Inspect(r.parse(file), func(n ast.Node) bool {
			if s, ok := literal(n); ok {
				out = append(out, s)
			}
			return true
		})
	}
	r.cached[dir] = out
	return out
}

func (r repo) goReads(output, file string) {
	dir := path.Dir(file)
	use := func(p string) {
		if r.files[p] {
			r.need(output, p, "read by "+file)
		}
	}
	ast.Inspect(r.parse(file), func(n ast.Node) bool {
		if s, ok := literal(n); ok {
			use(path.Join(dir, s))
			fromRoot := s
			for strings.HasPrefix(fromRoot, "../") {
				fromRoot = fromRoot[3:]
			}
			if strings.Contains(fromRoot, "/") {
				use(fromRoot)
			}
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Join" {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "filepath" && pkg.Name != "path" {
			return true
		}
		var parts []string
		for _, arg := range call.Args {
			s, ok := literal(arg)
			if !ok {
				break
			}
			parts = append(parts, s)
		}
		if len(parts) == 0 {
			return true
		}
		p := path.Join(dir, path.Join(parts...))
		if len(parts) == len(call.Args) {
			use(p)
		} else if p != "." && p != dir && !strings.HasPrefix(dir, p+"/") {
			var named []string
			for _, s := range r.literals(dir) {
				if r.files[path.Join(p, s)] {
					named = append(named, path.Join(p, s))
				}
			}
			if named == nil {
				named = r.under(p)
			}
			for _, under := range named {
				r.need(output, under, "in a folder "+file+" builds a path into")
			}
		}
		return true
	})
}

func (r repo) goTests(output, args string) {
	var match *regexp.Regexp
	if m := runFlag.FindStringSubmatch(args); m != nil && !strings.Contains(m[1], "${{") {
		match = regexp.MustCompile(strings.Trim(m[1], `'"`))
	}
	for _, arg := range strings.Fields(args) {
		if !strings.HasPrefix(arg, "./") {
			continue
		}
		pkg, all := strings.CutSuffix(path.Clean(arg), "...")
		pkg = path.Clean(pkg)
		for file := range r.files {
			if path.Ext(file) != ".go" || !all && path.Dir(file) != pkg {
				continue
			}
			test := strings.HasSuffix(file, "_test.go")
			if match != nil && !(test && r.declaresTest(file, match)) {
				continue
			}
			r.need(output, file, "part of go test "+arg)
			r.goReads(output, file)
		}
	}
}

func (r repo) declaresTest(file string, match *regexp.Regexp) bool {
	return slices.ContainsFunc(r.parse(file).Decls, func(d ast.Decl) bool {
		fn, ok := d.(*ast.FuncDecl)
		return ok && fn.Recv == nil && (strings.HasPrefix(fn.Name.Name, "Test") || strings.HasPrefix(fn.Name.Name, "Fuzz")) && match.MatchString(fn.Name.Name)
	})
}

func (r repo) sourceReads(output, file string) {
	if !slices.Contains([]string{".rs", ".toml", ".kt", ".kts", ".gradle", ".java"}, path.Ext(file)) {
		return
	}
	crate := path.Dir(file)
	for crate != "." && !r.files[path.Join(crate, "Cargo.toml")] {
		crate = path.Dir(crate)
	}
	module := path.Dir(file)
	for module != "." && !r.files[path.Join(module, "build.gradle.kts")] {
		module = path.Dir(module)
	}
	for _, m := range quoted.FindAllStringSubmatch(r.read(file), -1) {
		for _, base := range []string{path.Dir(file), crate, module} {
			if p := path.Join(base, m[1]); r.files[p] {
				r.need(output, p, "read by "+file)
			}
		}
	}
}

func (r repo) job(output, body string) {
	seen := map[string]bool{}
	for _, m := range localUses.FindAllStringSubmatch(body, -1) {
		used := []string{m[1]}
		if !r.files[m[1]] {
			used = r.under(m[1])
		}
		for _, file := range used {
			seen[file] = true
			r.need(output, file, "used by "+workflow)
			body += "\n" + yamlComment.ReplaceAllString(r.read(file), "")
		}
	}
	bases := []string{""}
	for _, m := range workingDir.FindAllStringSubmatch(body, -1) {
		if dir := path.Clean(m[1]); dir != "." && !slices.Contains(bases, dir) {
			bases = append(bases, dir)
			for _, file := range r.under(dir) {
				r.need(output, file, "under the working-directory "+dir)
				r.sourceReads(output, file)
			}
		}
	}
	r.commands(output, "a "+output+" job", body, bases, seen)
	if output == "system" {
		return
	}
	for _, m := range goTest.FindAllStringSubmatch(body, -1) {
		r.goTests(output, m[1])
	}
}

func (r repo) triggers(files []string, env ...string) map[need]bool {
	script := `kept=$(command mktemp); trap 'command rm -f "$kept"' EXIT
mktemp() { echo "$kept"; }; rm() { :; }
git() { case $1 in ls-files) printf '%s\0' "$file" ;; show) case $2 in */gone_constraint.go) echo '//go:build windows' ;; *) return 1 ;; esac ;; *) return 1 ;; esac; }
for file; do echo "file=$file"; ( . ` + filter + ` ); done`
	r.read(filter)
	chunks := slices.Collect(slices.Chunk(files, len(files)/runtime.NumCPU()+1))
	outs := make([][]byte, len(chunks))
	errs := make([]error, len(chunks))
	var wg sync.WaitGroup
	for i, chunk := range chunks {
		wg.Go(func() {
			cmd := exec.Command("bash", append([]string{"-c", script, "filter"}, chunk...)...)
			cmd.Dir = root
			cmd.Env = append(append(os.Environ(), "EVENT=", "AREA=", "BEFORE=", "BASE_REF=", "GITHUB_OUTPUT="), env...)
			outs[i], errs[i] = cmd.Output()
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		r.t.Fatalf("%s: %v", filter, err)
	}
	set := map[need]bool{}
	for _, out := range outs {
		file := ""
		for _, line := range strings.Split(string(out), "\n") {
			key, value, _ := strings.Cut(line, "=")
			if key == "file" {
				file = value
			} else if value == "true" {
				set[need{key, file}] = true
			}
		}
	}
	return set
}

func (r repo) workflowJobs(file string) string {
	_, jobs, ok := strings.Cut(yamlComment.ReplaceAllString(r.read(file), ""), "\njobs:\n")
	if !ok {
		r.t.Fatalf("%s has no jobs", file)
	}
	return "\n" + jobs
}

func (r repo) jobBody(file, name string) string {
	_, body, ok := strings.Cut(r.workflowJobs(file), "\n  "+name+":\n")
	if !ok {
		r.t.Fatalf("%s has no job %s", file, name)
	}
	if next := jobStart.FindStringIndex(body); next != nil {
		body = body[:next[0]]
	}
	return body
}

func TestOnlySystemSpecificChangesRunTheWindowsAndMacOSTests(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the filter is a bash script; the Linux and macOS jobs run this")
	}
	r := repo{t: t}
	for job, output := range map[string]string{"macos-test": "macos", "macos-split-test": "macos", "windows-test": "system"} {
		if m := jobIf.FindStringSubmatch(r.jobBody(workflow, job)); m == nil || m[1] != output {
			t.Errorf("%s does not run on the %s output alone: %q", job, output, m)
		}
	}
	for _, name := range []string{"desktop", "iroh", "e2e-install", "e2e-harness"} {
		if !strings.Contains(r.jobBody(workflow, "ci-"+name), "      macos: ${{ needs.ci-detect-changes.outputs.macos == 'true' }}\n") {
			t.Errorf("ci-%s does not tell %s.yaml whether to run its macOS jobs", name, name)
		}
		for _, line := range strings.Split(r.workflowJobs(".github/workflows/"+name+".yaml"), "\n") {
			if strings.Contains(line, "macos-latest") && !strings.Contains(line, "inputs.macos") && !strings.Contains(line, "matrix.os") {
				t.Errorf("%s.yaml starts a macOS runner when macos is false: %q", name, strings.TrimSpace(line))
			}
		}
	}
	for file, jobs := range map[string][]string{workflow: {"macos-test", "macos-split-test"}, ".github/workflows/desktop.yaml": {"desktop-smoke", "desktop-window"}} {
		group := "'main-macos-"
		if file != workflow {
			group = "matrix.name == 'macos' && " + group
		}
		for _, job := range jobs {
			body := r.jobBody(file, job)
			if !strings.Contains(body, "github.event_name == 'push' && github.run_attempt == 1 && ") || !strings.Contains(body, group) || !strings.Contains(body, "\n      cancel-in-progress: true\n") {
				t.Errorf("%s: a newer push to main does not end the older macOS job of %s", file, job)
			}
		}
	}
	if !strings.Contains(r.jobBody(workflow, "edge-publish"), "needs.macos-test.result != 'failure' && needs.macos-split-test.result != 'failure' }}") {
		t.Error("edge-publish does not run when a newer push ended its macOS tests")
	}
	for _, split := range []struct {
		first, second string
		packages      []string
	}{
		{"macos-test", "macos-split-test", []string{"go list ./... | grep -v '/internal/cli$' > \"$RUNNER_TEMP/packages\"\n", "xargs go test -timeout 30m < \"$RUNNER_TEMP/packages\"\n"}},
		{"windows-test", "windows-split-test", []string{"$packages = go list ./... | Where-Object { $_ -notmatch '/internal/cli$' }\n", "go test -count=1 -timeout 40m $packages\n"}},
	} {
		first, second := r.jobBody(workflow, split.first), r.jobBody(workflow, split.second)
		for _, want := range split.packages {
			if !strings.Contains(first, want) {
				t.Errorf("%s leaves out more than internal/cli, or this test no longer understands it: no %q", split.first, want)
			}
		}
		skipped := regexp.MustCompile(`-skip '([^'\n]+)' \./internal/cli\n`).FindStringSubmatch(first)
		if skipped == nil || !strings.Contains(second, "-run '"+skipped[1]+"' ./internal/cli\n") {
			t.Errorf("%s and %s do not split internal/cli by one pattern, so a test runs in neither or both", split.first, split.second)
		}
	}
	edge := r.jobBody(workflow, "edge-publish")
	if m := jobNeeds.FindStringSubmatch(edge); m == nil {
		t.Error("edge-publish has no needs list")
	} else {
		for _, job := range strings.Split(m[1], ", ") {
			if job != "ci-detect-changes" && !strings.HasPrefix(job, "macos-") && !strings.Contains(edge, "needs."+job+".result == 'success'") {
				t.Errorf("edge-publish does not wait for %s to succeed", job)
			}
		}
	}
	for _, vet := range []string{"GOOS=windows GOARCH=amd64 go vet ./...", "GOOS=darwin GOARCH=arm64 go vet ./..."} {
		if !strings.Contains(r.jobBody(workflow, "linux-test"), vet) {
			t.Errorf("linux-test does not run %q, so a change that skips that system's job is not even compiled for it", vet)
		}
	}
	changes := map[string]bool{
		"x/y_windows.go":                                true,
		"x/y_windows_test.go":                           true,
		"x/y_darwin.go":                                 true,
		"x/y_darwin_test.go":                            true,
		"x/y_unix.go":                                   true,
		"x/y_unix_test.go":                              true,
		"x/y_linux.go":                                  true,
		"x/y_linux_test.go":                             true,
		"internal/fsx/x.go":                             true,
		"internal/proc/x.go":                            true,
		"internal/luvus/x.go":                           true,
		"internal/update/x.go":                          true,
		"internal/harness/x.go":                         true,
		"internal/launcher/x.go":                        true,
		"internal/uninstall/x.go":                       true,
		"install.sh":                                    true,
		"install.ps1":                                   true,
		"install_test.go":                               true,
		"packaging/windows/x.iss":                       true,
		".github/windows/x.ps1":                         true,
		".github/workflows/x.yaml":                      true,
		".github/scripts/detect-changes.sh":             true,
		".github/scripts/windows-stack-reserve.sh":      true,
		".github/e2e/install-luvus.sh":                  true,
		".github/e2e/versions.env":                      true,
		"go.mod":                                        true,
		"go.sum":                                        true,
		"internal/cifilter/testdata/constrained.go":     true,
		"internal/cifilter/testdata/gone_constraint.go": true,
		"internal/cifilter/filter_test.go":              false,
		"internal/cli/x.go":                             false,
		"internal/state/x.go":                           false,
		"internal/desktop/x.go":                         false,
		"internal/board/x.go":                           false,
		"docs/x.md":                                     false,
		"android/x.kt":                                  false,
	}
	set := r.triggers(slices.Sorted(maps.Keys(changes)))
	for file, want := range changes {
		if got := set[need{"system", file}]; got != want {
			t.Errorf("a pull request that changes %s: system=%t, want %t", file, got, want)
		}
	}
	mac := map[string]bool{
		"x/y_darwin.go":                             true,
		"x/y_darwin_arm64_test.go":                  true,
		"x/bundle_e2e_test.go":                      true,
		"install.sh":                                true,
		"internal/launcher/x.go":                    true,
		"internal/desktopasset/x.go":                true,
		".github/desktop/smoke.sh":                  true,
		".github/scripts/build-desktop.sh":          true,
		".github/workflows/check.yaml":              true,
		".github/workflows/desktop.yaml":            true,
		".github/scripts/detect-changes.sh":         true,
		"x/y_windows.go":                            false,
		"x/y_unix.go":                               false,
		"internal/state/x.go":                       false,
		".github/workflows/labeler.yaml":            false,
		"internal/cifilter/testdata/constrained.go": false,
		"docs/x.md":                                 false,
	}
	set = r.triggers(slices.Sorted(maps.Keys(mac)))
	for file, want := range mac {
		if got := set[need{"macos", file}]; got != want {
			t.Errorf("a pull request that changes %s: macos=%t, want %t", file, got, want)
		}
	}
	for _, output := range []string{"go", "desktop", "macos"} {
		if !r.triggers([]string{"android/x.md"}, "EVENT=push")[need{output, "android/x.md"}] {
			t.Errorf("a push to main: %s=false, so a macOS test that this push ended is never run", output)
		}
	}
	for _, c := range []struct {
		env  []string
		want bool
	}{
		{[]string{"EVENT=push"}, true},
		{[]string{"EVENT=workflow_dispatch", "AREA=all"}, true},
		{[]string{"EVENT=workflow_dispatch", "AREA=go"}, true},
		{[]string{"EVENT=workflow_dispatch", "AREA=desktop"}, false},
	} {
		out := r.triggers([]string{"docs/x.md"}, c.env...)
		got := false
		for n := range out {
			got = got || n.output == "system"
		}
		if got != c.want {
			t.Errorf("%v: system=%t, want %t", c.env, got, c.want)
		}
	}
}

func TestASharedFileRunsTheMacOSJobsOnlyWhenTheChangeIsAboutMacOS(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the filter is a bash script; the Linux and macOS jobs run this")
	}
	script, err := filepath.Abs(path.Join(root, filter))
	if err != nil {
		t.Fatal(err)
	}
	app := "package x\n\nfunc New() bool {\n\treturn runtime.GOOS == \"darwin\"\n}\n\nfunc Draw() {\n\tprintln(1)\n}\n"
	table := "package x\n\nvar triples = map[string]string{\n\t\"linux/amd64\": \"l\",\n\n\t\"darwin/arm64\": \"d\",\n}\n"
	test := "package x\n\nfunc TestCycle(t *testing.T) {\n\tfiles[\"hand-darwin-arm64.tar.gz\"] = archive\n\trun(1)\n}\n"
	assets := "set -eu\n\nassets='hand-linux-amd64 hand-darwin-arm64'\n\ncase \"$1\" in\n  upload) echo ;;\nesac\n"
	dist := "set -eu\n\nfor target in linux/amd64 darwin/arm64; do\n\techo \"$target\"\ndone\n"
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	broken := t.TempDir()
	shim := "#!/bin/sh\nfor a; do [ \"$a\" = --function-context ] && exit 128; done\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(broken, "git"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, file, before, old, new string
		want                         bool
	}{
		{"another function", "app.go", app, "println(1)", "println(2)", false},
		{"the line that names darwin", "app.go", app, `== "darwin"`, `!= "darwin"`, true},
		{"the function that names darwin", "new.go", app, "return ", "return !", true},
		{"a table of targets", "fetch.go", table, `"d"`, `"e"`, true},
		{"a test that feeds a macOS archive", "run_test.go", test, "run(1)", "run(2)", true},
		{"a list of assets", "release-assets.sh", assets, "hand-darwin-arm64'", "hand-darwin-arm64 x'", true},
		{"another command of that script", "keep.sh", assets, "upload) echo", "upload) true", false},
		{"a loop over targets", "e2e-dist.sh", dist, `echo "$target"`, `printf "$target"`, true},
		{"a build tag for darwin", "tag.go", "//go:build linux || darwin\n\npackage x\n\nvar a = 1\n", "a = 1", "a = 2", true},
		{"a build tag against darwin", "not.go", "//go:build unix && !darwin\n\npackage x\n\nvar a = 1\n", "a = 1", "a = 2", false},
	} {
		dir := t.TempDir()
		run := func(name string, args ...string) string {
			cmd := exec.Command(name, args...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "EVENT=pull_request", "BASE_REF=main", "BEFORE=", "GITHUB_OUTPUT=")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s: %s %q: %v\n%s", c.name, name, args, err, out)
			}
			return string(out)
		}
		write := func(body string) {
			if err := os.WriteFile(filepath.Join(dir, c.file), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			run("git", "add", c.file)
			run("git", "commit", "-qm", "x")
		}
		run("git", "init", "-q")
		write(c.before)
		run("git", "update-ref", "refs/remotes/origin/main", "HEAD")
		write(strings.Replace(c.before, c.old, c.new, 1))
		if out := run("bash", script); !strings.Contains(out, fmt.Sprintf("\nmacos=%t\n", c.want)) {
			t.Errorf("%s: a change of %s wants macos=%t:\n%s", c.name, c.file, c.want, out)
		}
		if !c.want {
			if out := run("env", "PATH="+broken+string(os.PathListSeparator)+os.Getenv("PATH"), "bash", script); !strings.Contains(out, "\nmacos=true\n") {
				t.Errorf("%s: git cannot make the diff of %s, so the macOS jobs must run:\n%s", c.name, c.file, out)
			}
		}
	}
}

func TestCIGateAcceptsOnlyTheSkipTheFilterAskedFor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the gate is a bash script; the Linux and macOS jobs run this")
	}
	r := repo{t: t}
	gate := r.jobBody(workflow, "ci-gate")
	_, script, ok := strings.Cut(gate, "\n        run: |\n")
	needs := jobNeeds.FindStringSubmatch(gate)
	android := jobNeeds.FindStringSubmatch(r.jobBody(workflow, "android-gate"))
	if !ok || needs == nil || android == nil {
		t.Fatalf("%s: a gate has no needs list or no run block", workflow)
	}
	gated := strings.Split(needs[1], ", ")

	ungated := []string{"ci-gate", "android-gate", "edge-publish", "edge-iroh", "edge-setup"}
	for _, m := range jobName.FindAllStringSubmatch(r.workflowJobs(workflow), -1) {
		if !slices.Contains(ungated, m[1]) && !slices.Contains(gated, m[1]) && !slices.Contains(strings.Split(android[1], ", "), m[1]) {
			t.Errorf("no gate needs %s, so a pull request can merge before it ends", m[1])
		}
	}

	checks := map[string]string{}
	for _, m := range gateCheck.FindAllStringSubmatch(gate, -1) {
		checks[m[2]] = m[1]
	}
	for _, job := range gated {
		want := "true"
		if m := jobCondition.FindStringSubmatch(r.jobBody(workflow, job)); m != nil {
			want = "${{ needs.ci-detect-changes.outputs." + m[2] + " }}"
			if m[1] != "" {
				want = "${{ github.event_name == 'push' && 'false' || needs.ci-detect-changes.outputs." + m[2] + " }}"
			}
		}
		if checks[job] != want {
			t.Errorf("ci-gate checks %s against %q, its own condition asks for %q", job, checks[job], want)
		}
	}

	run := func(asked string, results map[string]string) bool {
		var list []string
		for _, job := range gated {
			value := asked
			if checks[job] == "true" {
				value = "true"
			}
			list = append(list, value+":"+cmp.Or(results[job], "success"))
		}
		cmd := exec.Command("bash", "-e", "-c", script)
		cmd.Env = append(os.Environ(), "CHECKS="+strings.Join(list, " "))
		return cmd.Run() == nil
	}
	skipped := map[string]string{}
	for _, job := range gated {
		if checks[job] != "true" {
			skipped[job] = "skipped"
		}
	}
	if !run("true", nil) {
		t.Error("every job passed: the gate fails")
	}
	if !run("false", skipped) {
		t.Error("the filter skipped every conditional job: the gate fails")
	}
	for _, job := range gated {
		for _, result := range []string{"failure", "cancelled", ""} {
			for asked, base := range map[string]map[string]string{"true": nil, "false": skipped} {
				results := maps.Clone(base)
				if results == nil {
					results = map[string]string{}
				}
				results[job] = cmp.Or(result, "skipped")
				if result == "" && base[job] == "skipped" {
					continue
				}
				if run(asked, results) {
					t.Errorf("asked=%s and %s ended %s: the gate passes", asked, job, results[job])
				}
			}
		}
	}
	if run("", skipped) {
		t.Error("the filter named nothing and the conditional jobs were skipped: the gate passes")
	}
}

func TestReleaseNeedsBothSystemTestsOnTheTaggedCommit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the check is a bash script; the Linux and macOS jobs run this")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Fatal("this test runs the --jq filters of the release check and needs jq on PATH")
	}
	r := repo{t: t}
	_, step, ok := strings.Cut(r.jobBody(publish, "release-tag"), "\n        id: tested\n")
	_, script, hasRun := strings.Cut(step, "\n        run: |\n")
	if !ok || !hasRun {
		t.Fatalf("%s: release-tag has no step tested with a run block", publish)
	}
	script, _, _ = strings.Cut(script, "\n      - ")
	e2e := r.jobBody(publish, "release-e2e-install")
	for _, want := range []string{"\n    needs: release-tag\n", "ref: ${{ needs.release-tag.outputs.sha }}\n"} {
		if !strings.Contains(e2e+"\n", want) {
			t.Errorf("release-e2e-install does not build the commit that release-tag checked: no %q", strings.TrimSpace(want))
		}
	}

	gh := `gh() {
  case $2 in
    repos/o/r/commits/refs/tags/v1.2.3) printf '{"sha":"c0ffee"}' ;;
    "repos/o/r/actions/workflows/check.yaml/runs?head_sha=c0ffee&event=push&branch=main") printf '%s' "$RUNS" ;;
    repos/o/r/actions/runs/7/jobs?*filter=all*) printf '%s' "$JOBS" ;;
    repos/o/r/actions/runs/7/jobs?*) printf '%s' "$JOBS" | jq '(.jobs | map(.run_attempt) | max) as $last | .jobs |= map(select(.run_attempt == $last))' ;;
    *) echo "unexpected request: $2" >&2; return 1 ;;
  esac | jq -r "$4"
}
`
	job := func(name, status, conclusion string, attempt int) string {
		if conclusion != "null" {
			conclusion = strconv.Quote(conclusion)
		}
		return `{"name":` + strconv.Quote(name) + `,"status":"` + status + `","conclusion":` + conclusion + `,"run_attempt":` + strconv.Itoa(attempt) + `}`
	}
	done := func(name, conclusion string) string { return job(name, "completed", conclusion, 1) }
	mac, win, gate := done("[MacOS] Test", "success"), done("[Windows] Test", "success"), done("[CI] Gate", "success")
	part1 := done("[Windows] Test CLI (A to M)", "success")
	macPart := done("[MacOS] Test CLI (A to M)", "success")
	build, window := done("[CI] Desktop / [Companion (MacOS)] Build", "success"), done("[CI] Desktop / [Companion (MacOS)] Window", "success")
	for _, c := range []struct {
		name    string
		jobs    []string
		refused []string
	}{
		{"all passed", []string{mac, win}, nil},
		{"the build on macOS is missing", []string{mac, win, window}, []string{"[Companion (MacOS)] Build on c0ffee: missing"}},
		{"the window on macOS failed", []string{mac, win, done("[CI] Desktop / [Companion (MacOS)] Window", "failure")}, []string{"[Companion (MacOS)] Window on c0ffee: failure"}},
		{"one failed", []string{done("[MacOS] Test", "failure"), win}, []string{"[MacOS] Test on c0ffee: failure"}},
		{"one missing", []string{mac, gate}, []string{"[Windows] Test on c0ffee: missing"}},
		{"both skipped under a green gate", []string{done("[MacOS] Test", "skipped"), done("[Windows] Test", "skipped"), gate}, []string{"[MacOS] Test on c0ffee: skipped", "[Windows] Test on c0ffee: skipped"}},
		{"one cancelled", []string{mac, done("[Windows] Test", "cancelled")}, []string{"[Windows] Test on c0ffee: cancelled"}},
		{"the second macOS job failed", []string{mac, win, done("[MacOS] Test CLI (A to M)", "failure")}, []string{"[MacOS] Test CLI (A to M) on c0ffee: failure"}},
		{"the second macOS job is missing", []string{mac, win}, []string{"[MacOS] Test CLI (A to M) on c0ffee: missing"}},
		{"the second Windows job failed", []string{mac, win, done("[Windows] Test CLI (A to M)", "failure")}, []string{"[Windows] Test CLI (A to M) on c0ffee: failure"}},
		{"the second Windows job is missing", []string{mac, win}, []string{"[Windows] Test CLI (A to M) on c0ffee: missing"}},
		{"one still running", []string{mac, job("[Windows] Test", "in_progress", "null", 1)}, []string{"[Windows] Test on c0ffee: in_progress"}},
		{"failed first and then passed", []string{mac, done("[Windows] Test", "failure"), job("[MacOS] Test", "completed", "success", 2), job("[MacOS] Test CLI (A to M)", "completed", "success", 2), job("[Windows] Test", "completed", "success", 2), job("[Windows] Test CLI (A to M)", "completed", "success", 2), job("[CI] Desktop / [Companion (MacOS)] Build", "completed", "success", 2), job("[CI] Desktop / [Companion (MacOS)] Window", "completed", "success", 2)}, nil},
		{"no run of a push to main", nil, []string{"[MacOS] Test on c0ffee: missing", "[Windows] Test on c0ffee: missing"}},
	} {
		if c.refused == nil && c.name == "all passed" {
			c.jobs = append(c.jobs, macPart, part1, build, window)
		}
		runs := `{"workflow_runs":[{"id":7}]}`
		if c.jobs == nil {
			runs = `{"workflow_runs":[]}`
		}
		output := path.Join(t.TempDir(), "output")
		cmd := exec.Command("bash", "-e", "-c", gh+script)
		cmd.Env = append(os.Environ(), "GITHUB_REPOSITORY=o/r", "TAG=v1.2.3", "GITHUB_OUTPUT="+output, "RUNS="+runs, `JOBS={"jobs":[`+strings.Join(c.jobs, ",")+`]}`)
		out, err := cmd.CombinedOutput()
		sha, _ := os.ReadFile(output)
		if c.refused == nil {
			if err != nil || string(sha) != "sha=c0ffee\n" {
				t.Errorf("%s: the release is refused or names no commit: %v, output %q\n%s", c.name, err, sha, out)
			}
			continue
		}
		if err == nil || len(sha) != 0 {
			t.Errorf("%s: the release goes on: %v, output %q\n%s", c.name, err, sha, out)
		}
		for _, want := range c.refused {
			if !strings.Contains(string(out), want) {
				t.Errorf("%s: the refusal does not say %q:\n%s", c.name, want, out)
			}
		}
	}
}

func TestEveryFileACIJobReadsTriggersIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the filter is a bash script; the Linux and macOS jobs run this")
	}
	out, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v; run this test in a git checkout", err)
	}
	r := repo{t: t, files: map[string]bool{}, needs: map[need]string{}, parsed: map[string]*ast.File{}, cached: map[string][]string{}}
	for _, f := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		if _, err := os.Lstat(path.Join(root, f)); err == nil {
			r.files[f] = true
		}
	}

	jobs := r.workflowJobs(workflow)
	for _, body := range jobStart.Split(jobs, -1) {
		var outputs []string
		for _, m := range jobOutput.FindAllStringSubmatch(body, -1) {
			if !slices.Contains(outputs, m[1]) {
				outputs = append(outputs, m[1])
			}
		}
		for _, output := range outputs {
			if output != "macos" {
				r.job(output, body)
			}
		}
	}
	for _, m := range declared.FindAllStringSubmatch(jobs, -1) {
		if m[1] != "macos" && !slices.ContainsFunc(slices.Collect(maps.Keys(r.needs)), func(n need) bool { return n.output == m[1] }) {
			t.Errorf("found no file read by a job gated on %q: this test no longer understands %s", m[1], workflow)
		}
	}

	var files []string
	for n := range r.needs {
		files = append(files, n.file)
	}
	slices.Sort(files)
	set := r.triggers(slices.Compact(files))
	var missing []string
	for n, why := range r.needs {
		if !set[n] {
			missing = append(missing, n.output+"=true for "+n.file+" ("+why+")")
		}
	}
	slices.Sort(missing)
	for _, m := range missing {
		t.Errorf("%s does not set %s; add the file to that case there, or reword the string if the job does not read it", filter, m)
	}
}
