package cifilter

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path"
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
	for _, m := range goTest.FindAllStringSubmatch(body, -1) {
		r.goTests(output, m[1])
	}
}

func (r repo) triggers(files []string) map[need]bool {
	script := `kept=$(command mktemp); trap 'command rm -f "$kept"' EXIT
mktemp() { echo "$kept"; }; rm() { :; }
git() { case $1 in ls-files) printf '%s\0' "$file" ;; *) return 1 ;; esac; }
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
			cmd.Env = append(os.Environ(), "EVENT=", "AREA=", "BEFORE=", "BASE_REF=", "GITHUB_OUTPUT=")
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

	_, jobs, ok := strings.Cut(yamlComment.ReplaceAllString(r.read(workflow), ""), "\njobs:\n")
	if !ok {
		t.Fatalf("%s has no jobs", workflow)
	}
	for _, body := range jobStart.Split(jobs, -1) {
		var outputs []string
		for _, m := range jobOutput.FindAllStringSubmatch(body, -1) {
			if !slices.Contains(outputs, m[1]) {
				outputs = append(outputs, m[1])
			}
		}
		for _, output := range outputs {
			r.job(output, body)
		}
	}
	for _, m := range declared.FindAllStringSubmatch(jobs, -1) {
		if !slices.ContainsFunc(slices.Collect(maps.Keys(r.needs)), func(n need) bool { return n.output == m[1] }) {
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
