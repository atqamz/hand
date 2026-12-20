package cli

import (
	"errors"
	"reflect"
	"testing"
)

func TestParseAcceptsFlagsAfterArguments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		args []string
		pos  []string
		full bool
		tag  string
	}{
		{"flags before", []string{"--full", "--tag", "x", "t1"}, []string{"t1"}, true, "x"},
		{"flags after", []string{"t1", "--full", "--tag", "x"}, []string{"t1"}, true, "x"},
		{"between arguments", []string{"t1", "--full", "t2", "--tag=x"}, []string{"t1", "t2"}, true, "x"},
		{"double dash stops flags", []string{"t1", "--", "--full", "-x"}, []string{"t1", "--full", "-x"}, false, ""},
		{"double dash first", []string{"--", "-x", "--tag", "x"}, []string{"-x", "--tag", "x"}, false, ""},
		{"double dash as flag value", []string{"--tag", "--", "t1"}, []string{"t1"}, false, "--"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := flags("test")
			full := fs.Bool("full", false, "")
			tag := fs.String("tag", "", "")
			pos, err := parse(fs, tc.args, len(tc.pos))
			if err != nil {
				t.Fatalf("parse(%q) = %v", tc.args, err)
			}
			if !reflect.DeepEqual(pos, tc.pos) || *full != tc.full || *tag != tc.tag {
				t.Fatalf("parse(%q) = %q full=%v tag=%q", tc.args, pos, *full, *tag)
			}
		})
	}
}

func TestParseReportsTrailingFlagErrorsAndHelp(t *testing.T) {
	t.Parallel()
	fs := flags("test")
	_, err := parse(fs, []string{"t1", "--nope"}, 1)
	var usage usageError
	if !errors.As(err, &usage) {
		t.Fatalf("unknown flag after argument = %v, want usage error", err)
	}
	fs = flags("test")
	_, err = parse(fs, []string{"t1", "--help"}, 1)
	var help helpError
	if !errors.As(err, &help) {
		t.Fatalf("help after argument = %v, want help error", err)
	}
}
