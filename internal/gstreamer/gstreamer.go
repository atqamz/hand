package gstreamer

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const Tool = "gst-inspect-1.0"

const (
	base = iota
	good
	libav
)

type part struct {
	pkg      int
	elements []string
}

var common = part{good, []string{"autoaudiosink"}}

var formats = map[string][]part{
	"mp4": {
		common,
		{good, []string{"qtdemux"}},
		{libav, []string{"avdec_h264", "openh264dec", "vah264dec", "nvh264dec", "vulkanh264dec", "v4l2h264dec"}},
		{libav, []string{"avdec_aac", "faad", "fdkaacdec"}},
	},
	"webm": {
		common,
		{good, []string{"matroskademux"}},
		{good, []string{"vp8dec"}},
		{good, []string{"vp9dec", "vavp9dec", "nvvp9dec"}},
		{base, []string{"opusdec"}},
		{base, []string{"vorbisdec"}},
	},
}

type system struct {
	ids     []string
	install string
	names   [3]string
}

var systems = []system{
	{[]string{"arch"}, "sudo pacman -S", [3]string{"gst-plugins-base", "gst-plugins-good", "gst-libav"}},
	{[]string{"debian", "ubuntu"}, "sudo apt install", [3]string{"gstreamer1.0-plugins-base", "gstreamer1.0-plugins-good", "gstreamer1.0-libav"}},
	{[]string{"fedora"}, "sudo dnf install", [3]string{"gstreamer1-plugins-base", "gstreamer1-plugins-good", "gstreamer1-plugin-libav"}},
	{[]string{"suse", "opensuse"}, "sudo zypper install", [3]string{"gstreamer-plugins-base", "gstreamer-plugins-good", "gstreamer-plugins-libav"}},
}

var upstream = [3]string{"gst-plugins-base", "gst-plugins-good", "gst-libav"}

type Missing struct {
	Packages []string
	Command  string
}

func Check(ctx context.Context, inspect, osRelease, name string) (Missing, error) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".m4v":
		return check(ctx, inspect, osRelease, formats["mp4"])
	case ".webm":
		return check(ctx, inspect, osRelease, formats["webm"])
	}
	return Missing{}, nil
}

func CheckAll(ctx context.Context, inspect, osRelease string) (Missing, error) {
	return check(ctx, inspect, osRelease, slices.Concat(formats["mp4"], formats["webm"][1:]))
}

func OSRelease() string {
	for _, p := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		if b, err := os.ReadFile(p); err == nil {
			return string(b)
		}
	}
	return ""
}

func check(ctx context.Context, inspect, osRelease string, parts []part) (Missing, error) {
	var lacks [3]bool
	for _, p := range parts {
		if lacks[p.pkg] {
			continue
		}
		found := false
		for _, element := range p.elements {
			err := exec.CommandContext(ctx, inspect, "--exists", element).Run()
			var exit *exec.ExitError
			if err != nil && (ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 1) {
				return Missing{}, fmt.Errorf("%s --exists %s: %w", inspect, element, err)
			}
			if found = err == nil; found {
				break
			}
		}
		lacks[p.pkg] = !found
	}
	names, install := upstream, ""
	ids := releaseIDs(osRelease)
	for _, id := range ids {
		if i := slices.IndexFunc(systems, func(s system) bool { return slices.Contains(s.ids, id) }); i >= 0 {
			names, install = systems[i].names, systems[i].install
			break
		}
	}
	var m Missing
	for pkg, lack := range lacks {
		if lack {
			m.Packages = append(m.Packages, names[pkg])
		}
	}
	if install != "" && len(m.Packages) > 0 {
		m.Command = install + " " + strings.Join(m.Packages, " ")
	}
	return m, nil
}

func releaseIDs(osRelease string) []string {
	var id, like []string
	s := bufio.NewScanner(strings.NewReader(osRelease))
	for s.Scan() {
		key, value, _ := strings.Cut(s.Text(), "=")
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch key {
		case "ID":
			id = strings.Fields(value)
		case "ID_LIKE":
			like = strings.Fields(value)
		}
	}
	return append(id, like...)
}
