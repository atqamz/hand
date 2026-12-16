package main

import (
	"os"
	"strings"
	"testing"
)

func TestLintWorkflowsSetupGoSkipsCache(t *testing.T) {
	data, err := os.ReadFile(".github/workflows/check.yaml")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	start := -1
	for i, line := range lines {
		if line == "  ci-lint-workflows:" {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatal("ci-lint-workflows job not found")
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "  ") && !strings.HasPrefix(lines[i], "   ") && strings.HasSuffix(strings.TrimSpace(lines[i]), ":") {
			end = i
			break
		}
	}
	setup := -1
	for i := start; i < end; i++ {
		if strings.Contains(lines[i], "actions/setup-go@") {
			setup = i
			break
		}
	}
	if setup < 0 {
		t.Fatal("setup-go step not found in ci-lint-workflows")
	}
	step := -1
	for i := setup; i < end; i++ {
		if strings.HasPrefix(lines[i], "      - ") {
			step = i
			break
		}
	}
	if step != setup {
		t.Fatal("setup-go step not found in ci-lint-workflows")
	}
	indent := len(lines[setup]) - len(strings.TrimLeft(lines[setup], " "))
	var hasCacheFalse, hasVersionFile bool
	for i := setup + 1; i < end; i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && len(line)-len(strings.TrimLeft(line, " ")) <= indent {
			break
		}
		if trimmed == "cache: false" {
			hasCacheFalse = true
		}
		if trimmed == "go-version-file: go.mod" {
			hasVersionFile = true
		}
	}
	if !hasCacheFalse {
		t.Error("ci-lint-workflows setup-go must set cache: false")
	}
	if !hasVersionFile {
		t.Error("ci-lint-workflows setup-go must use go-version-file: go.mod")
	}
}
