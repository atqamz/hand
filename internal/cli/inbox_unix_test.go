//go:build unix

package cli_test

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestInboxPruneInterruptedAfterTheMoveStillRecordsIt(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	inboxFile(t, h, "20260801-000000-1.png", 5, 56*day)
	db, err := sql.Open("sqlite", filepath.Join(h.home, "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	cmd := exec.Command(exe, "--home", h.home, "inbox", "prune", "--older-than", "30d")
	cmd.Env = append(os.Environ(), "HAND_TEST_AS_HAND=1", "HAND_HOME=", "SECONDHAND_HOME="+h.vars["SECONDHAND_HOME"])
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	eventually(t, func() bool {
		_, err := os.Lstat(filepath.Join(h.home, "inbox", ".trash", "20260801-000000-1.png"))
		return err == nil
	})
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil || !strings.Contains(out.String(), "moved: 1\n") {
		t.Fatalf("wait = %v, stdout %q, stderr %q", err, out.String(), errOut.String())
	}
	if got := pruneEvents(t, h); len(got) != 1 {
		t.Fatalf("events = %q", got)
	}
}
