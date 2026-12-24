package secret_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/secret"
)

func TestAProgramTheUserCannotWriteIsComparedByItsPathExceptOnWindows(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write every program")
	}
	system, want := "/bin/sh", secret.ByPath
	if runtime.GOOS == "windows" {
		system, want = filepath.Join(os.Getenv("SystemRoot"), "System32", "whoami.exe"), secret.ByContent
	}
	own := filepath.Join(t.TempDir(), "own")
	if err := os.WriteFile(own, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for program, want := range map[string]string{system: want, own: secret.ByContent} {
		files, err := secret.Files(program, t.TempDir(), []string{program + "-that-is-not-there"}, func(string) string { return "" })
		if err != nil || len(files) != 1 || files[0].By != want || (files[0].Sum == "") != (want == secret.ByPath) {
			t.Errorf("%s: %+v, %v, want by %s", program, files, err, want)
		}
	}
}

func TestAnInterpreterIsNamedAsItRunsOrNotAtAll(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	write := func(name, text string, mode os.FileMode) string {
		t.Helper()
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	interp := write("bin/interp", "x", 0o755)
	found := map[string]string{"missing": ""}
	look := func(name string) string {
		if path, ok := found[name]; ok {
			return path
		}
		return interp
	}
	type line struct{ name, line, want string }
	lines := []line{
		{"plain", "#!/usr/bin/env interp", interp},
		{"joined -S", "#!/usr/bin/env -Sinterp -u", interp},
		{"separate -S", "#!/usr/bin/env -S interp -u", interp},
		{"long -S", "#!/usr/bin/env --split-string=interp", interp},
		{"words without -S", "#!/usr/bin/env interp -u", ""},
		{"an option", "#!/usr/bin/env -i", ""},
		{"an option after -S", "#!/usr/bin/env -S -i interp", ""},
		{"a setting", "#!/usr/bin/env A=1", ""},
		{"a setting after -S", "#!/usr/bin/env -S A=1 interp", ""},
		{"a quoted name", "#!/usr/bin/env -S 'interp'", ""},
		{"a carriage return", "#!/usr/bin/env interp\r", ""},
		{"a vertical tab after -S", "#!/usr/bin/env -S interp\vx", ""},
		{"not on the search path", "#!/usr/bin/env missing", ""},
		{"a line too long", "#!/usr/bin/env -S interp " + strings.Repeat("a", 300), ""},
		{"a script that names itself", "#!" + filepath.Join(folder, "tool"), ""},
	}
	if runtime.GOOS != "windows" {
		found["closed"] = write("bin/closed", "x", 0o644)
		lines = append(lines, line{"a file that may not run", "#!/usr/bin/env closed", ""})
		found["stale"] = write("bin/stale", "#!/moved/bin/python3\n", 0o755)
		found["stale-env"] = write("bin/stale-env", "#!/moved/bin/env interp\n", 0o755)
		lines = append(lines, line{"a first match that cannot start, so env takes the next", "#!/usr/bin/env stale", ""},
			line{"the same, with env gone", "#!/usr/bin/env stale-env", ""},
			line{"a folder as the interpreter", "#!" + folder, ""},
			line{"a zero byte after the path", "#!" + interp + "\x00x", ""})
		write("far/interp", "x", 0o755)
		write("far/inner/x", "", 0o644)
		if err := os.Symlink(filepath.Join("far", "inner"), filepath.Join(folder, "link")); err != nil {
			t.Fatal(err)
		}
		write("interp", "x", 0o755)
		lines = append(lines, line{"`..` after a link", "#!link/../interp", folder + "/link/../interp"},
			line{"`..` after a link, through env", "#!/usr/bin/env link/../interp", folder + "/link/../interp"})
	}
	for _, c := range lines {
		tool := write("tool", c.line+"\n", 0o755)
		files, err := secret.Files(tool, folder, nil, look)
		if c.want == "" {
			if !errors.Is(err, secret.ErrUnnamed) {
				t.Errorf("%s: %+v, %v, want an interpreter that Hand cannot tell", c.name, files, err)
			}
			continue
		}
		if err != nil || !slices.ContainsFunc(files, func(f secret.File) bool { return f.Path == c.want }) {
			t.Errorf("%s: %+v, %v, want %s", c.name, files, err, c.want)
			continue
		}
		if strings.Contains(c.want, "..") {
			real, err := filepath.EvalSymlinks(filepath.Join(folder, "far", "interp"))
			if err != nil || files[len(files)-1].Real != real {
				t.Errorf("%s: compared %s, want %s", c.name, files[len(files)-1].Real, real)
			}
		}
	}
}
