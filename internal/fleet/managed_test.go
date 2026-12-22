package fleet_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fleet"
)

var (
	frontLines = []string{"license: MIT", "compatibility: any", "allowed-tools:\n- Read", "note: >\n  folded\n  text", "", "# top", "x-hand: managed-by: hand"}
	metaLines  = []string{"owner: me", "tier: \"2\"", "", "# column zero", "      # deeper"}
)

func skillHead(layout []byte, indent string) (head string, field, bare bool) {
	lines, at, meta := []string{"name: notes", "description: x"}, -1, []string{"metadata:"}
	indented := false
	for _, b := range layout {
		switch {
		case b < 100:
			lines = append(lines, frontLines[int(b)%len(frontLines)])
		case b < 200:
			line := metaLines[int(b)%len(metaLines)]
			if line != "" && !strings.Contains(line, "#") {
				line, field = indent+line, true
			}
			indented = indented || strings.HasPrefix(line, " ")
			meta = append(meta, line)
		default:
			at = len(lines)
		}
	}
	if at < 0 {
		return strings.Join(lines, "\n"), false, false
	}
	return strings.Join(slices.Insert(lines, at, meta...), "\n"), field, !indented
}

func FuzzMarkAndHash(f *testing.F) {
	for i, layout := range [][]byte{nil, {200}, {0, 200}, {200, 100}, {200, 103, 100, 2}, {200, 104, 101}, {100, 101, 200, 3, 4}, {200, 102, 100, 1, 5}, {5, 6, 200, 103}, {200, 104}} {
		for _, crlf := range []bool{false, true} {
			f.Add(layout, "\n# notes\nstep one\n---\n  managed-by: hand\n", []string{"  ", "    "}[i%2], crlf, uint(i*7))
		}
	}
	f.Fuzz(func(t *testing.T, layout []byte, body, indent string, crlf bool, at uint) {
		if indent == "" || strings.Trim(indent, " ") != "" {
			indent = "  "
		}
		head, field, bare := skillHead(layout, indent)
		eol := "\n"
		if crlf {
			eol, body = "\r\n", strings.ReplaceAll(body, "\n", "\r\n")
		}
		x := strings.ReplaceAll("---\n"+head+"\n---\n", "\n", eol) + body
		dir := t.TempDir()
		path := filepath.Join(dir, "SKILL.md")
		after := func(change func(string) error) string {
			if err := change(dir); err != nil {
				t.Fatal(err)
			}
			return read(t, path)
		}
		write(t, path, x)
		if got := after(fleet.Unmark); got != x {
			t.Fatalf("Unmark changed an unmarked file:\n%q\n%q", x, got)
		}
		marked := after(fleet.Mark)
		if !fleet.Owned(dir) || !strings.HasSuffix(marked, eol+"---"+eol+body) {
			t.Fatalf("mark: owned=%v\n%q\n%q", fleet.Owned(dir), x, marked)
		}
		if field && !strings.Contains(marked, eol+indent+fleet.Marker+eol) {
			t.Fatalf("the marker is not at the indent of its block: %q", marked)
		}
		if again := after(fleet.Mark); again != marked {
			t.Fatalf("a second mark changed the file:\n%q\n%q", marked, again)
		}
		want := x
		if bare {
			want = strings.Replace(x, "metadata:"+eol, "", 1)
		}
		if got := after(fleet.Unmark); got != want || fleet.Owned(dir) {
			t.Fatalf("Unmark(mark(x)): owned=%v\n%q\n%q", fleet.Owned(dir), want, got)
		}

		text := strings.NewReplacer("\r", "", "\x00", "").Replace(x)
		hash := func(files ...string) string {
			dir := t.TempDir()
			for i := 0; i < len(files); i += 2 {
				write(t, filepath.Join(dir, files[i]), files[i+1])
			}
			sum, err := fleet.ComputedHash(dir)
			if err != nil {
				t.Fatal(err)
			}
			return sum
		}
		sum := hash("SKILL.md", text, "a/b.md", "b\n", "a-b.md", text)
		dos := strings.ReplaceAll(text, "\n", "\r\n")
		if got := hash("a-b.md", dos, "a/b.md", "b\r\n", "SKILL.md", dos); got != sum {
			t.Fatalf("line endings or file order changed the hash of %q", text)
		}
		changed := []byte(dos)
		changed[at%uint(len(changed))] ^= 1
		if hash("SKILL.md", text, "a/b.md", "b\n", "a-b.md", string(changed)) == sum {
			t.Fatalf("a changed byte kept the hash: %q", changed)
		}
		if hash("SKILL.md", text, "a/c.md", "b\n", "a-b.md", text) == sum {
			t.Fatal("a renamed file kept the hash")
		}
	})
}
