package transfer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func sumOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func TestOnlyAPlainFileBelowTheHomeIsOpened(t *testing.T) {
	t.Parallel()
	home, outside := t.TempDir(), t.TempDir()
	write(t, filepath.Join(outside, "key"), "invented")
	write(t, filepath.Join(home, "reports", "t1", "note.md"), "note")
	write(t, filepath.Join(home, "reports", "t1", "twice.md"), "twice")
	link := func(old, name string) {
		t.Helper()
		if err := os.Symlink(old, filepath.Join(home, filepath.FromSlash(name))); err != nil {
			t.Skipf("no links here: %v", err)
		}
	}
	if err := os.Link(filepath.Join(home, "reports", "t1", "twice.md"), filepath.Join(home, "second")); err != nil {
		t.Fatal(err)
	}
	makePipe(t, filepath.Join(home, "reports", "t1", "pipe"))

	refused := map[string]string{
		"reports/t1/none.md":  "there is no such file",
		"reports/t1":          "it is a folder",
		"reports/t1/twice.md": "a second hard link",
	}
	if havePipes {
		refused["reports/t1/pipe"] = "not a regular file"
	}
	check := func() {
		t.Helper()
		for rel, want := range refused {
			f, err := Open(home, rel)
			if err == nil {
				f.Close()
			}
			if !errors.Is(err, ErrRefused) || !strings.Contains(Reason(err), want) {
				t.Errorf("Open(%s) = %v, want it refused: %s", rel, err, want)
			}
		}
	}
	check()
	if f, err := Open(home, "../"+filepath.Base(outside)+"/key"); err == nil {
		f.Close()
		t.Error("a path with .. was opened")
	}
	f, err := Open(home, "reports/t1/note.md")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()

	link(filepath.Join(outside, "key"), "reports/t1/key.md")
	link(outside, "reports/t2")
	link("t1", "reports/t3")
	refused["reports/t1/key.md"] = "it is a link"
	refused["reports/t2/key"] = "a folder on its path is a link"
	refused["reports/t3/note.md"] = "a folder on its path is a link"
	check()
}

type growing struct {
	io.Writer
	grow func()
}

func (g growing) Write(p []byte) (int, error) {
	g.grow()
	return g.Writer.Write(p)
}

func TestAFileThatGrowsWhileItIsReadIsRefused(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	path := filepath.Join(home, "log.md")
	write(t, path, "one line")
	read := func(limit int64, grow func()) (string, error) {
		t.Helper()
		f, err := Open(home, "log.md")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		sum, _, err := Read(f, limit, growing{io.Discard, grow})
		return sum, err
	}
	if sum, err := read(8, func() {}); err != nil || sum != sumOf("one line") {
		t.Fatalf("Read = %q, %v", sum, err)
	}
	if _, err := read(7, func() {}); !errors.Is(err, ErrRefused) {
		t.Fatalf("a file over the limit = %v, want it refused", err)
	}
	if _, err := read(100, func() { write(t, path, "one line and more") }); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "changed while it was read") {
		t.Fatalf("a growing file = %v, want it refused", err)
	}
}

func TestAnArrivingFileAppearsOnlyWhenItIsWhole(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	const dir, text = "reports/t1/a1", "first half, second half"
	place := filepath.Join(home, filepath.FromSlash(dir), "note.md")
	sum, size := sumOf(text), int64(len(text))
	add := func(offset int64, part string) int64 {
		t.Helper()
		have, err := Append(home, dir, sum, size, offset, strings.NewReader(part))
		if err != nil {
			t.Fatal(err)
		}
		return have
	}
	if have := add(0, text[:11]); have != 11 {
		t.Fatalf("have %d bytes, want 11", have)
	}
	if have := add(0, "XXXXXXXXXXX"); have != 11 {
		t.Fatalf("a piece sent twice: have %d bytes, want 11", have)
	}
	if have := add(11, text[11:]+" and more than was described"); have != size {
		t.Fatalf("have %d bytes, want %d", have, size)
	}
	if _, err := os.Lstat(place); !os.IsNotExist(err) {
		t.Fatalf("the file is there before it was checked: %v", err)
	}
	if err := Finish(home, dir, "note.md", sum, size); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(place); err != nil || string(got) != text {
		t.Fatalf("file = %q, %v", got, err)
	}
	add(0, text)
	if err := Finish(home, dir, "note.md", sum, size); err != nil {
		t.Fatalf("the same file again = %v", err)
	}

	add(0, strings.Repeat("x", int(size)))
	if err := Finish(home, dir, "other.md", sum, size); !errors.Is(err, ErrDamaged) {
		t.Fatalf("wrong bytes = %v, want ErrDamaged", err)
	}
	write(t, place, "the operator's own text")
	add(0, text)
	if err := Finish(home, dir, "note.md", sum, size); !errors.Is(err, ErrExists) {
		t.Fatalf("a taken name = %v, want ErrExists", err)
	}
	if got, _ := os.ReadFile(place); !bytes.Equal(got, []byte("the operator's own text")) {
		t.Fatalf("the file that was there is now %q", got)
	}
	left, err := os.ReadDir(filepath.Dir(place))
	if err != nil || len(left) != 1 {
		t.Fatalf("left in the folder: %v, %v", left, err)
	}
}

func TestAPlantedLinkDoesNotMoveAnArrivingFile(t *testing.T) {
	t.Parallel()
	home, outside := t.TempDir(), t.TempDir()
	victim := filepath.Join(outside, "victim")
	write(t, victim, "untouched")
	const text = "sent"
	sum := sumOf(text)
	if err := os.MkdirAll(filepath.Join(home, "reports"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, "reports", "t1")); err != nil {
		t.Skipf("no links here: %v", err)
	}
	if _, err := Append(home, "reports/t1", sum, 4, 0, strings.NewReader(text)); err == nil {
		t.Error("a folder that is a link out of the home was used")
	}
	dir := filepath.Join(home, "reports", "t2")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, partName(sum))); err != nil {
		t.Fatal(err)
	}
	if _, err := Append(home, "reports/t2", sum, 4, 0, strings.NewReader(text)); err == nil {
		t.Error("a partial file that is a link out of the home was used")
	}
	if err := os.MkdirAll(filepath.Join(home, "reports", "t3"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(victim, filepath.Join(home, "reports", "t3", partName(sum))); err != nil {
		t.Fatal(err)
	}
	if _, err := Append(home, "reports/t3", sum, 20, 9, strings.NewReader(text)); !errors.Is(err, ErrRefused) {
		t.Errorf("a partial file with a second hard link = %v, want it refused", err)
	}
	if have, err := Append(home, "reports/t3", sum, 4, 0, strings.NewReader(text)); err != nil || have != 4 {
		t.Errorf("after the refusal: %d bytes, %v; want the file to start again", have, err)
	}
	if got, _ := os.ReadFile(victim); string(got) != "untouched" {
		t.Errorf("the file outside is now %q", got)
	}
}
