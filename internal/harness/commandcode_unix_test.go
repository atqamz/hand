//go:build unix

package harness

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func commandCodeBin(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFindCommandCodeTakesCommandCodeThenCommandcodeThenCmd(t *testing.T) {
	dir := t.TempDir()
	env := Env{Path: dir, Getenv: func(string) string { return "" }}
	cmd := commandCodeBin(t, dir, "cmd")
	if got, err := Find("commandcode", env); err != nil || got != cmd {
		t.Fatalf("only cmd = %q, %v", got, err)
	}
	long := commandCodeBin(t, dir, "commandcode")
	if got, err := Find("commandcode", env); err != nil || got != long {
		t.Fatalf("commandcode before cmd = %q, %v", got, err)
	}
	dashed := commandCodeBin(t, dir, "command-code")
	if got, err := Find("commandcode", env); err != nil || got != dashed {
		t.Fatalf("command-code first = %q, %v", got, err)
	}
}

func TestFindCommandCodeNeverAcceptsTheHarnessIdCmdAndNamesWhatItLookedFor(t *testing.T) {
	dir := t.TempDir()
	commandCodeBin(t, dir, "cmdc")
	env := Env{Path: dir, Getenv: func(string) string { return "" }}
	_, err := Find("commandcode", env)
	if !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "commandcode not found on PATH (looked for command-code, commandcode and cmd)") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Find("cmd", env); err == nil {
		t.Fatal("cmd is not a harness id")
	}
	if _, err := Check(Spec{"cmd", "m", ""}, env); !errors.Is(err, state.ErrInvalid) {
		t.Fatalf("Check cmd: err = %v", err)
	}
}

func TestFindCommandCodeFallsBackToMiseShimsAndNpmGlobalBin(t *testing.T) {
	home := t.TempDir()
	shims := filepath.Join(home, ".local", "share", "mise", "shims")
	shim := commandCodeBin(t, shims, "commandcode")
	vars := map[string]string{"HOME": home}
	env := Env{Path: t.TempDir(), Getenv: func(k string) string { return vars[k] }}
	if got, err := Find("commandcode", env); err != nil || got != shim {
		t.Fatalf("mise shim = %q, %v", got, err)
	}
	prefix := t.TempDir()
	npm := commandCodeBin(t, filepath.Join(prefix, "bin"), "command-code")
	vars["HOME"], vars["NPM_CONFIG_PREFIX"] = t.TempDir(), prefix
	if got, err := Find("commandcode", env); err != nil || got != npm {
		t.Fatalf("npm bin = %q, %v", got, err)
	}
	vars["NPM_CONFIG_PREFIX"] = ""
	vars["XDG_DATA_HOME"] = ""
	if _, err := Find("claude", Env{Path: t.TempDir(), Getenv: func(k string) string { return map[string]string{"NPM_CONFIG_PREFIX": prefix}[k] }}); err == nil {
		t.Fatal("npm's bin folder is searched for commandcode only")
	}
}
