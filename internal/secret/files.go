package secret

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

var ErrUnnamed = errors.New("Hand cannot tell which interpreter a `#!` line of this program starts; write a full path, `#!/usr/bin/env NAME` or `#!/usr/bin/env -S NAME …`, with NAME in a folder on PATH")

type Unnamed string

func (Unnamed) Error() string { return ErrUnnamed.Error() }

func (Unnamed) Unwrap() error { return ErrUnnamed }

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
		switch {
		case filepath.IsAbs(path):
			return path
		case slices.Contains(strings.Split(filepath.ToSlash(path), "/"), ".."):
			return folder + string(filepath.Separator) + path
		}
		return filepath.Join(folder, path)
	}
	next := program
	for depth := 0; next != ""; depth++ {
		script := Unnamed(next)
		if depth == 8 {
			return nil, script
		}
		if err := add(RoleProgram, next); err != nil {
			return nil, err
		}
		interpreter, named, err := shebang(next)
		if err != nil {
			return nil, script
		}
		if interpreter == "" {
			break
		}
		next = in(interpreter)
		if !runnable(next) {
			return nil, script
		}
		if named != "" {
			if err := add(RoleProgram, next); err != nil {
				return nil, err
			}
			if filepath.Base(named) == named {
				next = look(named)
			} else {
				next = in(named)
			}
			if !runnable(next) {
				return nil, script
			}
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

func shebang(path string) (interpreter, named string, err error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", "", nil
	}
	defer f.Close()
	line, readErr := bufio.NewReader(io.LimitReader(f, 256)).ReadString('\n')
	rest, ok := strings.CutPrefix(line, "#!")
	if !ok {
		return "", "", nil
	}
	if readErr != nil && len(line) == 256 {
		return "", "", ErrUnnamed
	}
	interpreter = strings.Trim(strings.TrimSuffix(rest, "\n"), " \t")
	arg := ""
	if i := strings.IndexAny(interpreter, " \t"); i >= 0 {
		interpreter, arg = interpreter[:i], strings.TrimLeft(interpreter[i:], " \t")
	}
	if strings.Contains(interpreter, "#") {
		return "", "", ErrUnnamed
	}
	if filepath.Base(interpreter) != "env" || arg == "" {
		return interpreter, "", nil
	}
	named = arg
	split, ok := strings.CutPrefix(arg, "-S")
	if !ok {
		split, ok = strings.CutPrefix(arg, "--split-string=")
	}
	if ok {
		words := strings.FieldsFunc(split, func(r rune) bool { return r == ' ' || r == '\t' })
		if len(words) == 0 {
			return "", "", ErrUnnamed
		}
		named = words[0]
	}
	if strings.HasPrefix(named, "-") || strings.ContainsAny(named, " \t=\\\"'$#") || strings.ContainsFunc(named, unicode.IsControl) {
		return "", "", ErrUnnamed
	}
	return interpreter, named, nil
}
