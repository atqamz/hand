package gstreamer_test

import (
	"context"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/gstreamer"
)

func TestCheckNamesTheMissingPackagesOfTheSystem(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gst-inspect-1.0 is a shell script")
	}
	const arch, ubuntu, other = "ID=omarchy\nID_LIKE=arch\n", "ID=ubuntu\nID_LIKE=debian\n", "ID=nixos\n"
	for _, tc := range []struct {
		name, file, release, absent string
		packages                    []string
		command                     string
	}{
		{"all there", "a.mp4", arch, "none", nil, ""},
		{"no audio output", "a.mp4", arch, "autoaudiosink", []string{"gst-plugins-good"}, "sudo pacman -S gst-plugins-good"},
		{"a hardware decoder is enough", "a.mp4", arch, "avdec_h264", nil, ""},
		{"no decoder", "a.m4v", ubuntu, "avdec_*|*h264*|faad|fdkaacdec|qtdemux", []string{"gstreamer1.0-plugins-good", "gstreamer1.0-libav"}, "sudo apt install gstreamer1.0-plugins-good gstreamer1.0-libav"},
		{"webm needs no libav", "a.WEBM", arch, "avdec_*|opusdec", []string{"gst-plugins-base"}, "sudo pacman -S gst-plugins-base"},
		{"fedora", "a.mp4", "ID=fedora\n", "avdec_*|*h264*|faad|fdkaacdec", []string{"gstreamer1-plugin-libav"}, "sudo dnf install gstreamer1-plugin-libav"},
		{"unknown system", "a.mp4", other, "qtdemux", []string{"gst-plugins-good"}, ""},
		{"not a video", "a.pdf", arch, "*", nil, ""},
	} {
		inspect := filepath.Join(t.TempDir(), gstreamer.Tool)
		script := "#!/bin/sh\ncase \"$2\" in\n" + tc.absent + ") exit 1 ;;\nesac\n"
		if err := fakebin.WriteExecutable(inspect, []byte(script)); err != nil {
			t.Fatal(err)
		}
		m, err := gstreamer.Check(context.Background(), inspect, tc.release, tc.file)
		if err != nil || !slices.Equal(m.Packages, tc.packages) || m.Command != tc.command {
			t.Errorf("%s: %q %q, %v; want %q %q", tc.name, m.Packages, m.Command, err, tc.packages, tc.command)
		}
	}
	broken := filepath.Join(t.TempDir(), gstreamer.Tool)
	if err := fakebin.WriteExecutable(broken, []byte("#!/bin/sh\nexit 2\n")); err != nil {
		t.Fatal(err)
	}
	for _, inspect := range []string{broken, filepath.Join(t.TempDir(), "absent")} {
		if m, err := gstreamer.CheckAll(context.Background(), inspect, arch); err == nil || len(m.Packages) != 0 {
			t.Errorf("%s: %q, %v; a tool that cannot answer must not name a package", inspect, m.Packages, err)
		}
	}
}
