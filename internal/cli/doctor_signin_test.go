package cli_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fakebin"
)

func ghStatusMain(args []string) int {
	p := fakebin.Params()
	fakebin.Append(p["log"], strings.Join(args, " "))
	if p["old"] != "" && slices.Contains(args, "--no-refresh") {
		fmt.Fprintln(os.Stderr, "unknown flag: --no-refresh")
		return 1
	}
	fmt.Fprint(os.Stderr, p["stderr"])
	code, _ := strconv.Atoi(p["exit"])
	return code
}

func TestDoctorAsksGhNotToRenewItsLogin(t *testing.T) {
	const expired = "  X Token for github.com account a (hosts.yml) has expired\n  - To refresh it, run gh auth status (without --no-refresh)\n"
	for _, c := range []struct {
		name, level, fix string
		params           map[string]string
		calls            []string
	}{
		{"new gh", "ok", "", nil, []string{"auth status --no-refresh"}},
		{"older gh", "ok", "", map[string]string{"old": "1"}, []string{"auth status --no-refresh", "auth status"}},
		{"older gh signed out", "warn", "gh auth login", map[string]string{"old": "1", "exit": "1"}, []string{"auth status --no-refresh", "auth status"}},
		{"expired token", "unknown", "the next `gh` command does", map[string]string{"exit": "1", "stderr": expired}, []string{"auth status --no-refresh"}},
		{"expired token and one that cannot be renewed", "warn", "gh auth login", map[string]string{"exit": "1", "stderr": expired + "  - To re-authenticate, run: gh auth login -h github.com\n"}, []string{"auth status --no-refresh"}},
		{"expired token and a broken one", "warn", "gh auth login", map[string]string{"exit": "1", "stderr": expired + "  - The token in hosts.yml is invalid.\n"}, []string{"auth status --no-refresh"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := newDoctorFixture(t)
			log := filepath.Join(t.TempDir(), "log")
			params := map[string]string{"log": log}
			for k, v := range c.params {
				params[k] = v
			}
			fakebin.Install(t, fx.tools, "gh", "ghstatus", params)
			out, _, _ := fx.h.run("doctor")
			if row := checkRows(t, out)["signed in gh"]; row[0] != c.level || !strings.Contains(row[1], c.fix) {
				t.Fatalf("signed in gh = %q in %q", row, out)
			}
			b, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Split(strings.TrimSpace(string(b)), "\n"); !slices.Equal(got, c.calls) {
				t.Fatalf("gh ran %q, want %q", got, c.calls)
			}
		})
	}
}

func TestDoctorLeavesASlowStatusCommandToSaveItsLogin(t *testing.T) {
	fx := newDoctorFixture(t)
	log := filepath.Join(t.TempDir(), "log")
	fakebin.Install(t, fx.tools, "claude", "fake", map[string]string{"on --version": "claude 9.9\n", "sleep": "5s", "log": log})
	setWait(t, cli.SignInWait, 2*time.Second)
	out, _, _ := fx.h.run("doctor")
	if row := checkRows(t, out)["signed in claude"]; row[0] != "unknown" || !strings.Contains(row[1], "did not answer in 2s; it is left to finish") {
		t.Fatalf("signed in claude = %q in %q", row, out)
	}
	eventually(t, func() bool {
		b, err := os.ReadFile(log)
		return err == nil && strings.Contains(string(b), "auth status")
	})
}
