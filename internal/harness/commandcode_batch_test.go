package harness

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
)

func TestFindCommandCodeIsUnsupportedOnWindowsEvenWithAShimOrCmdExe(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"command-code.cmd", "commandcode.cmd", "cmd.exe", "cmd"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got, err := findCommandCode(Env{Path: dir, Getenv: func(string) string { return "" }}, "windows")
	if got != "" || !errors.Is(err, state.ErrInvalid) || !strings.Contains(err.Error(), "node script") || !strings.Contains(err.Error(), "cmd.exe") {
		t.Fatalf("found %q, err %v", got, err)
	}
	if msg := missing("commandcode", err); msg != "commandcode is unsupported on Windows" {
		t.Fatalf("missing = %q", msg)
	}
}

func TestACommandCodeBatchShimIsRefusedWithTheUsualMessage(t *testing.T) {
	dir := t.TempDir()
	shim := filepath.Join(dir, "command-code.cmd")
	if err := os.WriteFile(shim, []byte("@echo off"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := lookPathExt("command-code", dir, ".COM;.EXE;.BAT;.CMD")
	var batch *BatchFileError
	if !errors.As(err, &batch) || batch.Path != shim || !strings.Contains(err.Error(), "does not start batch files") {
		t.Fatalf("err = %v", err)
	}
}
