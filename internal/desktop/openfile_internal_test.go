package desktop

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenIsOfferedOnlyForWhatAFileReallyIs(t *testing.T) {
	zipped := func(names ...string) string {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for _, name := range names {
			w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
			if err != nil {
				t.Fatal(err)
			}
			if name == "mimetype" {
				_, _ = w.Write([]byte("application/vnd.oasis.opendocument.text"))
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	const script, mp4, plain = "#!/bin/sh\nrm -r ~\n", "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00", `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><rect width="1"/></svg>`
	dir := t.TempDir()
	for _, tc := range []struct{ name, body, want string }{
		{"a.png", "\x89PNG\r\n\x1a\nrest", openPlain},
		{"b.png", script, ""},
		{"a.jpg", "\xff\xd8\xff\xe0", openPlain},
		{"a.mp4", mp4, openVideo},
		{"b.mp4", "\x7fELF\x02\x01\x01\x00\x00\x00", ""},
		{"a.mov", "\x00\x00\x00\x08wide", openVideo},
		{"a.webm", "\x1a\x45\xdf\xa3", openVideo},
		{"a.flac", "fLaC\x00", openSound},
		{"a.mp3", "\xff\xfb\x90\x00", openSound},
		{"a.wav", "RIFF\x00\x00\x00\x00WAVEfmt ", openSound},
		{"a.pdf", "%PDF-1.7", openPlain},
		{"a.docx", zipped("[Content_Types].xml", "word/document.xml"), openPlain},
		{"b.docx", zipped("evil.exe"), ""},
		{"a.odt", zipped("mimetype"), openPlain},
		{"a.zip", zipped("a"), ""},
		{"a.txt", "plain words\n", openPlain},
		{"b.txt", script, ""},
		{"c.txt", "\ufeff" + script, ""},
		{"d.txt", "a\x00b", ""},
		{"long.log", strings.Repeat("é", textHeadMax), openPlain},
		{"a.sh", "echo\n", ""},
		{"a.desktop", "[Desktop Entry]\nExec=sh\n", ""},
		{"a.html", "<p>hi</p>", ""},
		{"a.exe", "MZ", ""},
		{"noext", "words", ""},
		{"a.svg", plain, openPlain},
		{"b.svg", `<svg><script>alert(1)</script></svg>`, ""},
		{"c.svg", `<svg onload="alert(1)"/>`, ""},
		{"d.svg", `<svg><a href=" java&#10;script:alert(1)"/></svg>`, ""},
		{"e.svg", `<?xml-stylesheet href="x.xsl" type="text/xsl"?><svg/>`, ""},
		{"f.svg", `<!DOCTYPE svg [<!ENTITY a "b">]><svg/>`, ""},
		{"g.svg", `<html><body/></html>`, ""},
		{"h.svg", `<svg><foreignObject><meta xmlns="http://www.w3.org/1999/xhtml" http-equiv="refresh" content="0;url=http://127.0.0.1:1/"/></foreignObject></svg>`, ""},
		{"i.svg", `<svg><meta xmlns="http://www.w3.org/1999/xhtml" http-equiv="refresh" content="0;url=http://127.0.0.1:1/"/></svg>`, ""},
		{"j.svg", `<svg><foreignObject><div xmlns="http://www.w3.org/1999/xhtml">label</div></foreignObject></svg>`, ""},
		{"k.svg", `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd"><svg xmlns="http://www.w3.org/2000/svg"><g><text>label</text></g></svg>`, openPlain},
	} {
		path := filepath.Join(dir, tc.name)
		if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := openableFile(path); got != tc.want {
			t.Errorf("%s holding %.20q: label %q, want %q", tc.name, tc.body, got, tc.want)
		}
	}
	folder := filepath.Join(dir, "folder.txt")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := openableFile(folder); got != "" {
		t.Errorf("a folder: label %q", got)
	}
}
