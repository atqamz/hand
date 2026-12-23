package desktop_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atqamz/hand/internal/desktop"
	"github.com/atqamz/hand/internal/gstreamer"
)

const clipBytes = "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00"

type videoRig struct {
	app    *desktop.App
	web    *fakeWeb
	file   string
	opened []string
	shown  []string
}

func videoApp(t *testing.T, host string) *videoRig {
	t.Helper()
	home := t.TempDir()
	f := kindsFixture(t)
	f.fleets[0].Home, f.fleets[0].Host = home, host
	f.docBytes[clipPath] = []byte(clipBytes)
	r := &videoRig{web: &fakeWeb{}, file: filepath.Join(home, filepath.FromSlash(clipPath))}
	if err := os.MkdirAll(filepath.Dir(r.file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.file, []byte(clipBytes), 0o600); err != nil {
		t.Fatal(err)
	}
	r.app = webApp(t, &framedModel{fixture: f}, r.web)
	r.app.OpenFile = func(path string) error { r.opened = append(r.opened, path); return nil }
	r.app.ShowFile = func(path string) { r.shown = append(r.shown, path) }
	return r
}

func TestAVideoWithMissingPartsShowsTheCommandAndPlaysOnceTheyAreInstalled(t *testing.T) {
	const command = "sudo pacman -S gst-plugins-good gst-libav"
	r := videoApp(t, "")
	missing := gstreamer.Missing{Packages: []string{"gst-plugins-good", "gst-libav"}, Command: command}
	r.app.VideoParts = func(string) gstreamer.Missing { return missing }
	r.app.OpenDoc(clipPath)
	tt := newTester(r.app)
	mustText(t, tt, "This video cannot play: gst-plugins-good and gst-libav are not installed.", command, "Copy command", "Open in the video player")
	mustNotText(t, tt, "Document view")
	if n := r.web.opens(); n != 0 {
		t.Fatalf("web views opened = %d, want 0", n)
	}
	click(t, tt, "Copy command")
	if got := tt.Clipboard(); got != command {
		t.Fatalf("clipboard = %q", got)
	}
	click(t, tt, "Open in the video player")
	if len(r.opened) != 1 || r.opened[0] != r.file {
		t.Fatalf("opened %q, want %q", r.opened, r.file)
	}
	missing = gstreamer.Missing{}
	r.app.SetFocused(false)
	r.app.SetFocused(true)
	tt.Frame()
	mustText(t, tt, "Document view", "Open in the video player")
	mustNotText(t, tt, "Copy command")
	if n := r.web.opens(); n != 1 {
		t.Fatalf("web views opened after the install = %d, want 1", n)
	}
}

func TestAFileThatChangedSinceTheButtonWasDrawnIsNotOpened(t *testing.T) {
	r := videoApp(t, "")
	r.app.OpenDoc(clipPath)
	tt := newTester(r.app)
	if err := os.WriteFile(r.file, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	click(t, tt, "Open in the video player")
	tt.Frame()
	if len(r.opened) != 0 {
		t.Fatalf("opened %q", r.opened)
	}
	mustText(t, tt, "Not opened: its content is not what its name says")
}

func TestAFileOfARemoteFleetIsSavedBeforeItOpens(t *testing.T) {
	r := videoApp(t, "worker.example")
	dest := filepath.Join(t.TempDir(), "demo.mp4")
	r.app.SaveAs = func(string) string { return dest }
	r.app.OpenDoc(clipPath)
	tt := newTester(r.app)
	click(t, tt, "Open in the video player")
	tt.Frame()
	if got, err := os.ReadFile(dest); err != nil || string(got) != clipBytes {
		t.Fatalf("saved %q, %v", got, err)
	}
	if len(r.opened) != 1 || r.opened[0] != dest {
		t.Fatalf("opened %q, want the saved copy %q", r.opened, dest)
	}
}

func TestASavedFileShowsItsPathAndOffersItsFolder(t *testing.T) {
	for _, tc := range []struct{ name, open string }{
		{"demo.mp4", "Open the saved file in the video player"},
		{"demo.bin", ""},
	} {
		r := videoApp(t, "")
		dest := filepath.Join(t.TempDir(), tc.name)
		r.app.SaveAs = func(string) string { return dest }
		r.app.OpenDoc(clipPath)
		tt := newTester(r.app)
		click(t, tt, "Download")
		tt.Frame()
		mustText(t, tt, "Saved 16 B to "+dest)
		click(t, tt, "Show in folder")
		if len(r.shown) != 1 || r.shown[0] != dest {
			t.Fatalf("%s: shown %q", tc.name, r.shown)
		}
		if tc.open == "" {
			if err := tt.Click("Open the saved file in the video player"); err == nil {
				t.Fatalf("%s: the saved file is offered to the video player", tc.name)
			}
			continue
		}
		click(t, tt, tc.open)
		if len(r.opened) != 1 || r.opened[0] != dest {
			t.Fatalf("%s: opened %q", tc.name, r.opened)
		}
	}
}

func TestScenesAFileTheWindowCannotShow(t *testing.T) {
	const svgPath = "reports/t1/flow.svg"
	pinZone(t)
	for _, tc := range []struct {
		base, path string
		want       []string
	}{
		{"216-doc-video-missing-parts", clipPath, []string{"This video cannot play: gst-plugins-good and gst-libav are not installed.", "Copy command", "Open in the video player"}},
		{"217-doc-svg-open", svgPath, []string{"An SVG picture cannot be shown in this window.", "Open", "Download"}},
	} {
		for _, theme := range []string{"light", "dark"} {
			name := tc.base + "-1100x760-" + theme
			t.Run(name, func(t *testing.T) {
				f := kindsFixture(t)
				f.docs[svgPath] = desktop.Doc{Path: svgPath, Name: "flow.svg", Kind: "svg", Size: 2048, At: at("1"), FolderPage: 1}
				app := webApp(t, &framedModel{fixture: f}, &fakeWeb{})
				app.OpenFile = func(string) error { return nil }
				app.VideoParts = func(string) gstreamer.Missing {
					return gstreamer.Missing{Packages: []string{"gst-plugins-good", "gst-libav"}, Command: "sudo pacman -S gst-plugins-good gst-libav"}
				}
				app.OpenDoc(tc.path)
				tt := sized(t, app, windowWidth, windowHeight, theme == "dark")
				mustText(t, tt, tc.want...)
				shotSized(t, tt, name, windowWidth, windowHeight)
			})
		}
	}
}
