//go:build unix

package board_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
)

func link(t *testing.T, target, at string) {
	t.Helper()
	if err := os.Symlink(target, at); err != nil {
		t.Fatal(err)
	}
}

func TestASymlinkOutOfTheFleetIsRefused(t *testing.T) {
	outside := fleetFolder(t, map[string]string{"secrets/id_ed25519": secret, "notes.md": secret})
	h, home := viewer(t, map[string]string{"reports/t1/design.md": design})
	link(t, filepath.Join(outside, "secrets"), filepath.Join(home, "reports", "t1", "escape"))
	link(t, filepath.Join(outside, "notes.md"), filepath.Join(home, "reports", "t1", "notes.md"))
	link(t, "../../..", filepath.Join(home, "reports", "t1", "up"))
	for _, path := range []string{"/api/v1/doc/reports/t1/escape", "/api/v1/doc/reports/t1/escape/id_ed25519", "/api/v1/doc/reports/t1/notes.md", "/api/v1/doc/reports/t1/notes.md?raw", "/api/v1/doc/reports/t1/up"} {
		refused(t, h, path, policy["outside"])
		if body := request(h, "GET", path, nil, true).Body.String(); strings.Contains(body, outside) || strings.Contains(body, "secrets") {
			t.Errorf("%s names the link's target:\n%s", path, body)
		}
	}
	link(t, filepath.Join(outside, "gone"), filepath.Join(home, "reports", "t1", "dangling"))
	if rec := request(h, "GET", "/api/v1/doc/reports/t1/dangling", nil, true); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), outside) {
		t.Errorf("dangling = %d:\n%s", rec.Code, rec.Body)
	}
}

func TestASymlinkToHandsDatabaseIsRefused(t *testing.T) {
	h, home := viewer(t, map[string]string{"hand.db": secret, "board.token": secret, "projects/app/README.md": secret, "reports/t0/notes.md": "# notes\n"})
	link(t, "../hand.db", filepath.Join(home, "reports", "db-link"))
	link(t, filepath.Join(home, "board.token"), filepath.Join(home, "reports", "token"))
	link(t, "../projects", filepath.Join(home, "reports", "clones"))
	link(t, "..", filepath.Join(home, "reports", "root"))
	link(t, "t0/notes.md", filepath.Join(home, "reports", "notes-link.md"))
	for _, path := range []string{"/api/v1/doc/reports/db-link", "/api/v1/doc/reports/token", "/api/v1/doc/reports/clones/app/README.md", "/api/v1/doc/reports/clones", "/api/v1/doc/reports/root", "/api/v1/doc/reports/root/hand.db"} {
		refused(t, h, path, policy["hidden"])
	}
	contains(t, "a link inside the fleet", get(t, h, "/api/v1/doc/reports/notes-link.md?raw"), "# notes")
	_, folder := apiInto[board.APIDocFolder](t, h, "/api/v1/doc/reports")
	var kinds []string
	for _, e := range folder.Entries {
		if e.Name == "db-link" {
			kinds = append(kinds, e.Kind)
		}
	}
	if len(kinds) != 1 || kinds[0] != "link" {
		t.Errorf("db-link entries = %v", kinds)
	}
}

func TestAFifoIsRefused(t *testing.T) {
	h, home := viewer(t, map[string]string{"reports/t1/design.md": design})
	if err := syscall.Mkfifo(filepath.Join(home, "reports", "t1", "pipe"), 0o644); err != nil {
		t.Skip("no FIFO here:", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		refused(t, h, "/api/v1/doc/reports/t1/pipe", policy["kind"])
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a FIFO blocked the viewer")
	}
	if _, _, _, err := board.Resolve(home, "", "reports/t1/pipe"); err == nil {
		t.Fatal("Resolve allowed a FIFO")
	}
}

func TestARelativePathThroughASymlinkOutIsNotLinked(t *testing.T) {
	outside := fleetFolder(t, map[string]string{"secrets/id_ed25519": secret, "notes.md": secret})
	home := fleetFolder(t, map[string]string{"hand.db": secret, "projects/app/README.md": secret, "reports/t1/design.md": design})
	link(t, filepath.Join(outside, "secrets"), filepath.Join(home, "reports", "t1", "escape"))
	link(t, filepath.Join(outside, "notes.md"), filepath.Join(home, "reports", "t1", "notes.md"))
	link(t, "../../..", filepath.Join(home, "reports", "t1", "up"))
	link(t, "../../hand.db", filepath.Join(home, "reports", "t1", "db"))
	link(t, "../../projects", filepath.Join(home, "reports", "t1", "clones"))
	link(t, "design.md", filepath.Join(home, "reports", "t1", "same.md"))
	for _, rel := range []string{"reports/t1/escape", "reports/t1/escape/id_ed25519", "reports/t1/notes.md", "reports/t1/up", "reports/t1/db", "reports/t1/clones", "reports/t1/clones/app/README.md"} {
		if got := board.DocHref(home, "", "", rel); got != "" {
			t.Errorf("DocHref(%q) = %q, want no link", rel, got)
		}
	}
	if got := board.DocHref(home, "", "", "reports/t1/same.md"); got != "/doc/reports/t1/same.md" {
		t.Errorf("a link inside the fleet = %q", got)
	}
}
