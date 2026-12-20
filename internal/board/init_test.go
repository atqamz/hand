package board_test

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func TestPackageInitDoesNotCompileLargeRegexps(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	env := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GODEBUG=") {
			env = append(env, entry)
		}
	}
	cmd.Env = append(env, "GODEBUG=inittrace=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("inittrace: %v\n%s", err, out)
	}
	limits := map[string]int{
		"github.com/atqamz/hand/internal/board":   1 << 20,
		"github.com/atqamz/hand/internal/inbox":   512 << 10,
		"github.com/atqamz/hand/internal/harness": 256 << 10,
		"github.com/atqamz/hand/internal/sidecar": 256 << 10,
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "init" {
			continue
		}
		limit, ok := limits[fields[1]]
		if !ok {
			continue
		}
		bytes := -1
		for i := range len(fields) - 1 {
			if fields[i+1] == "bytes," {
				n, err := strconv.Atoi(fields[i])
				if err != nil {
					t.Fatalf("%s: %v", line, err)
				}
				bytes = n
			}
		}
		if bytes < 0 {
			t.Fatalf("no byte count in %q", line)
		}
		if bytes > limit {
			t.Errorf("%s init allocated %d bytes, want at most %d", fields[1], bytes, limit)
		}
	}
}
