//go:build unix

package board_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/board"
)

func TestARefusedLinkIsListedWithItsReasonAndNoTarget(t *testing.T) {
	outside := fleetFolder(t, map[string]string{"secrets/id_ed25519": secret, "notes.md": secret})
	h, home := viewer(t, map[string]string{"hand.db": secret, "luvus/server.pid": secret, "reports/t1/design.md": design, "reports/t1/real/x.md": "x", "reports/t1/pic.png": string(flowPNG)})
	dir := filepath.Join(home, "reports", "t1")
	link(t, filepath.Join(outside, "secrets"), filepath.Join(dir, "escape"))
	link(t, filepath.Join(outside, "notes.md"), filepath.Join(dir, "notes.md"))
	link(t, "../../hand.db", filepath.Join(dir, "db-link"))
	link(t, "../../luvus", filepath.Join(dir, "luvus-link"))
	link(t, "gone.md", filepath.Join(dir, "dangling"))
	link(t, "loop-b", filepath.Join(dir, "loop-a"))
	link(t, "loop-a", filepath.Join(dir, "loop-b"))
	link(t, "design.md", filepath.Join(dir, "design-link.md"))
	link(t, "real", filepath.Join(dir, "real-link"))
	link(t, "pic.png", filepath.Join(dir, "pic-link.png"))
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	link(t, "pipe", filepath.Join(dir, "pipe-link"))
	_, folder := apiInto[board.APIDocFolder](t, h, "/api/v1/doc/reports/t1")
	refused := map[string]string{}
	kinds := map[string]string{}
	for _, e := range folder.Entries {
		kinds[e.Name] = e.Kind
		if e.Refused != "" {
			refused[e.Name] = e.Refused
			if e.Kind != "link" || e.Label != "LINK" || e.Size != nil {
				t.Errorf("refused entry %+v", e)
			}
		}
	}
	want := map[string]string{
		"escape":     "leads outside the fleet folder",
		"notes.md":   "leads outside the fleet folder",
		"db-link":    "points at a file the Board never shows",
		"luvus-link": "points at a file the Board never shows",
		"dangling":   "points at nothing",
		"loop-a":     "cannot be read",
		"loop-b":     "cannot be read",
		"pipe-link":  "points at something that is not a file or folder",
	}
	if len(refused) != len(want) {
		t.Errorf("refused = %v, want %v", refused, want)
	}
	for name, reason := range want {
		if refused[name] != reason {
			t.Errorf("%s refused as %q, want %q", name, refused[name], reason)
		}
	}
	for _, name := range []string{"design-link.md", "real-link", "pic-link.png"} {
		if kinds[name] != "link" || refused[name] != "" {
			t.Errorf("%s = kind %q, refused %q", name, kinds[name], refused[name])
		}
	}
	raw := request(h, "GET", "/api/v1/doc/reports/t1", nil, true).Body.String()
	for _, bad := range []string{outside, "secrets/", "id_ed25519", filepath.Join(home, "hand.db"), "gone.md"} {
		if strings.Contains(raw, bad) {
			t.Errorf("the listing names %q", bad)
		}
	}
}

func TestStepsSkipRefusedEntriesAndFolderLinks(t *testing.T) {
	outside := fleetFolder(t, map[string]string{"n.md": secret})
	h, home := viewer(t, map[string]string{"r/a.md": "a", "r/d.md": "d", "r/real/x.md": "x", "r/e.md": "e"})
	dir := filepath.Join(home, "r")
	link(t, filepath.Join(outside, "n.md"), filepath.Join(dir, "b-out.md"))
	link(t, "real", filepath.Join(dir, "b-real"))
	link(t, "gone", filepath.Join(dir, "c-gone"))
	link(t, "../hand.db", filepath.Join(dir, "c-db"))
	for rel, want := range map[string][2]string{"r/a.md": {"", "d.md"}, "r/d.md": {"a.md", "e.md"}} {
		_, got := apiInto[board.APIDocFile](t, h, "/api/v1/doc/"+rel)
		var prev, next string
		if got.Prev != nil {
			prev = got.Prev.Name
		}
		if got.Next != nil {
			next = got.Next.Name
		}
		if prev != want[0] || next != want[1] {
			t.Errorf("%s: prev %q next %q, want %q %q", rel, prev, next, want[0], want[1])
		}
	}
}

func TestAVeryLargeFolderStaysBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("creates 100,000 files")
	}
	h, home := viewer(t, map[string]string{"big/seed.txt": "x"})
	dir := filepath.Join(home, "big")
	for i := range 100000 {
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("frame-%06d.png", i)))
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	peak := func(path string) (uint64, int, time.Duration) {
		runtime.GC()
		var base runtime.MemStats
		runtime.ReadMemStats(&base)
		var top atomic.Uint64
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			var m runtime.MemStats
			for {
				runtime.ReadMemStats(&m)
				if m.HeapAlloc > top.Load() {
					top.Store(m.HeapAlloc)
				}
				select {
				case <-stop:
					return
				case <-time.After(time.Millisecond):
				}
			}
		}()
		start := time.Now()
		rec := request(h, "GET", path, nil, true)
		took := time.Since(start)
		close(stop)
		<-done
		if rec.Code != 200 {
			t.Fatalf("%s = %d", path, rec.Code)
		}
		return max(top.Load(), base.HeapAlloc) - base.HeapAlloc, rec.Body.Len(), took
	}
	for _, path := range []string{"/api/v1/doc/big", "/api/v1/doc/big?page=200", "/api/v1/doc/big/frame-050000.png", "/api/v1/doc/big/frame-050000.png?raw"} {
		grew, bytes, took := peak(path)
		t.Logf("%s: heap grew %.1f MiB, %.0f KiB of bytes, %v", path, float64(grew)/(1<<20), float64(bytes)/1024, took.Round(time.Millisecond))
		if grew > 40<<20 || bytes > 1<<20 {
			t.Errorf("%s: heap grew %d bytes for %d bytes of HTML", path, grew, bytes)
		}
	}
	_, p200 := apiInto[board.APIDocFolder](t, h, "/api/v1/doc/big?page=200")
	if p200.Page != 200 || p200.Pages != 201 || p200.Total != 100001 || len(p200.Entries) != 500 || p200.Entries[0].Name != "frame-099500.png" || p200.Entries[499].Name != "frame-099999.png" {
		t.Errorf("page 200 = %d of %d, %d entries, total %d", p200.Page, p200.Pages, len(p200.Entries), p200.Total)
	}
	_, last := apiInto[board.APIDocFolder](t, h, "/api/v1/doc/big?page=201")
	if last.Page != 201 || len(last.Entries) != 1 || last.Entries[0].Name != "seed.txt" {
		t.Errorf("last page = %d, %+v", last.Page, last.Entries)
	}
}

func TestAnAbsoluteSymlinkAliasHasTheNeighboursOfItsTarget(t *testing.T) {
	h, home := apiDocBoard(t, map[string]string{"reports/t1/sub/a.txt": "a", "reports/t1/sub/b.txt": "b", "reports/t1/sub/c.txt": "c"})
	t1 := filepath.Join(home, "reports", "t1")
	link(t, "sub", filepath.Join(t1, "rel"))
	real, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	link(t, filepath.Join(real, "reports", "t1", "sub"), filepath.Join(t1, "abs"))
	for _, dir := range []string{"sub", "rel", "abs"} {
		_, got := apiInto[board.APIDocFile](t, h, "/api/v1/doc/reports/t1/"+dir+"/b.txt")
		if got.Prev == nil || got.Prev.Name != "a.txt" || got.Next == nil || got.Next.Name != "c.txt" || got.FolderPage != 1 {
			t.Errorf("%s: neighbours = %+v %+v page %d", dir, got.Prev, got.Next, got.FolderPage)
		}
	}
}

func TestASymlinkToALinkedFileSaysWhy(t *testing.T) {
	h, home := apiDocBoard(t, map[string]string{"hand.db": secret, "reports/t1/ok.txt": "fine\n"})
	t1 := filepath.Join(home, "reports", "t1")
	hardLink(t, filepath.Join(home, "hand.db"), filepath.Join(t1, "db"))
	link(t, "db", filepath.Join(t1, "db-link"))
	_, folder := apiInto[board.APIDocFolder](t, h, "/api/v1/doc/reports/t1")
	for _, e := range folder.Entries {
		if e.Name == "db-link" && (e.Kind != "link" || e.Refused != "has more than one hard link") {
			t.Errorf("db-link = %+v", e)
		}
	}
}
