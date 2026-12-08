package board_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

func TestMain(m *testing.M) {
	fakebin.Main(map[string]func([]string) int{"agy": func(args []string) int {
		if len(args) > 0 && args[0] == "models" {
			fmt.Print(fakebin.Params()["models"])
		}
		if len(args) > 0 && args[0] == "api" {
			fmt.Print(fakebin.Params()["api"])
		}
		return 0
	}, "printer": func(args []string) int {
		if len(args) == 0 || args[0] != "--version" {
			fmt.Print(fakebin.Params()["out"])
		}
		return 0
	}, "gated": func(args []string) int {
		if len(args) == 0 || args[0] != "models" {
			return 0
		}
		fakebin.Append(fakebin.Params()["log"], "models")
		for gate := fakebin.Params()["gate"]; gate != ""; {
			if _, err := os.Stat(gate); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		fmt.Print(fakebin.Params()["out"])
		return 0
	}, "forbidden": func(args []string) int {
		fakebin.Append(fakebin.Params()["log"], strings.Join(args, " "))
		return 1
	}, "opencode": func(args []string) int {
		if len(args) > 1 && args[0] == "session" && args[1] == "export" {
			fakebin.Append(fakebin.Params()["count"], "run")
			if d, err := time.ParseDuration(fakebin.Params()["sleep"]); err == nil {
				time.Sleep(d)
			}
			fmt.Print(fakebin.Params()["export"])
		}
		return 0
	}})
	os.Exit(m.Run())
}

const agyModels = "gemini-3.8-flash-low\tGemini 3.8 Flash (Low)\n"

func TestTheBoardNeverRunsAHarness(t *testing.T) {
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "log")
	for _, name := range []string{"claude", "codex", "opencode", "agy"} {
		fakebin.Install(t, bin, name, "forbidden", map[string]string{"log": log})
	}
	none, running := newFixture(t), newFixture(t)
	running.status = "idle"
	running.supervisor(t, state.AttemptRunning, "gen-1")
	for _, fx := range []*fixture{none, running} {
		vars := map[string]string{"PATH": bin, "HOME": t.TempDir(), "SECONDHAND_HOME": t.TempDir()}
		fx.options.Harness = harness.EnvOf(func(k string) string { return vars[k] })
		for _, path := range []string{"/api/v1/status", "/api/v1/models"} {
			get(t, fx.handler(), path)
		}
	}
	if b, err := os.ReadFile(log); err == nil {
		t.Fatalf("the board ran a harness: %q", b)
	}
}
