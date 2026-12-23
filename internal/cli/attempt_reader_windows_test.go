package cli_test

import (
	"strings"
	"testing"
)

func TestAReaderIsRefusedOnWindows(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	_, errOut, code := fx.h.run("attempt", "start", "--harness", "claude", "--model", "sonnet", "--effort", "low", "--reader", "--input", fx.brief, "--prompt-file", fx.brief, "t1")
	if code == 0 || !strings.Contains(errOut, "a reader does not run on Windows") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}
