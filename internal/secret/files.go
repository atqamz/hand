package secret

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	RoleProgram = "program"
	RoleFile    = "file"

	ByContent = "content"
	ByPath    = "path"
	Unchecked = "unchecked"
)

type File struct {
	Role string `json:"role"`
	Path string `json:"path"`
	Real string `json:"real"`
	By   string `json:"by"`
	Sum  string `json:"sum,omitempty"`
}

func Files(program, folder string, args []string, look func(string) string) ([]File, error) {
	var out []File
	add := func(role, path string) error {
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil
		}
		info, err := os.Stat(real)
		if err != nil || slices.ContainsFunc(out, func(f File) bool { return f.Path == path }) {
			return nil
		}
		f := File{Role: role, Path: path, Real: real, By: Unchecked}
		switch {
		case !info.Mode().IsRegular():
		case role == RoleProgram && locked(real):
			f.By = ByPath
		default:
			f.By = ByContent
			if f.Sum, err = sum(real); err != nil {
				return err
			}
		}
		out = append(out, f)
		return nil
	}
	in := func(path string) string {
		if filepath.IsAbs(path) {
			return path
		}
		return filepath.Join(folder, path)
	}
	next := program
	for range 4 {
		if next == "" {
			break
		}
		if err := add(RoleProgram, next); err != nil {
			return nil, err
		}
		interpreter, named := shebang(next)
		if interpreter == "" {
			break
		}
		next = in(interpreter)
		if named != "" {
			if err := add(RoleProgram, next); err != nil {
				return nil, err
			}
			next = look(named)
		}
	}
	for _, arg := range args {
		names := []string{arg, strings.TrimPrefix(arg, "@")}
		if _, value, ok := strings.Cut(arg, "="); ok && strings.HasPrefix(arg, "-") {
			names = append(names, value, strings.TrimPrefix(value, "@"))
		}
		for _, name := range names {
			if name == "" {
				continue
			}
			if err := add(RoleFile, in(name)); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func sum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func shebang(path string) (interpreter, named string) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", ""
	}
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	line, _ := bufio.NewReader(io.LimitReader(f, 256)).ReadString('\n')
	rest, ok := strings.CutPrefix(line, "#!")
	if !ok {
		return "", ""
	}
	words := strings.Fields(rest)
	if len(words) == 0 {
		return "", ""
	}
	interpreter = words[0]
	if filepath.Base(interpreter) != "env" {
		return interpreter, ""
	}
	for i := 1; i < len(words); i++ {
		switch {
		case words[i] == "-u" || words[i] == "-C":
			i++
		case !strings.HasPrefix(words[i], "-") && !strings.Contains(words[i], "="):
			return interpreter, words[i]
		}
	}
	return interpreter, ""
}
