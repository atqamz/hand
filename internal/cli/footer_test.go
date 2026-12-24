package cli

import (
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/board"
)

func TestReportFooterByOS(t *testing.T) {
	t.Parallel()
	unix := reportFooterFor("linux", "/opt/it's/hand")
	for _, want := range []string{"'/opt/it'\\''s/hand' report add --status done --file - <<'HAND_REPORT_", "until ...; do sleep 30; done"} {
		if !strings.Contains(unix, want) {
			t.Errorf("unix footer lacks %q", want)
		}
	}
	win := reportFooterFor("windows", "C:/Program Files/hand/hand.exe")
	for _, want := range []string{reportMarker, "hand report add --status done --file PATH", "PowerShell or Git Bash", "`\"C:/Program Files/hand/hand.exe\" report add ...`"} {
		if !strings.Contains(win, want) {
			t.Errorf("windows footer lacks %q", want)
		}
	}
	for _, bad := range []string{"<<", "until ..."} {
		if strings.Contains(win, bad) {
			t.Errorf("windows footer has %q", bad)
		}
	}
}

func TestReportFooterNamesTheScratchFolderOnce(t *testing.T) {
	t.Parallel()
	for goos, names := range map[string][]string{
		"linux":   {"`$TMPDIR`", "`$GOTMPDIR`", "not directly under `$HOME`"},
		"windows": {"`%TEMP%`", "`%TMP%`", "not directly under `%USERPROFILE%`"},
	} {
		footer := reportFooterFor(goos, "/bin/hand")
		if n := strings.Count(footer, "scratch folder, which is"); n != 1 {
			t.Errorf("%s footer has %d scratch sentences, want 1", goos, n)
		}
		for _, want := range names {
			if !strings.Contains(footer, want) {
				t.Errorf("%s footer lacks %q", goos, want)
			}
		}
	}
}

func TestReportFooterAsksToScriptRepeats(t *testing.T) {
	t.Parallel()
	for _, want := range []string{"never cookies or tokens", "arguments or the environment", "never from an argument", "never saves or prints it"} {
		if !strings.Contains(scriptNote, want) {
			t.Errorf("scriptNote lacks %q", want)
		}
	}
	for _, goos := range []string{"linux", "windows"} {
		footer := reportFooterFor(goos, "/bin/hand")
		if n := strings.Count(footer, scriptNote); n != 1 {
			t.Errorf("%s footer has %d script notes, want 1", goos, n)
		}
		if n := strings.Count(footer, "scratch folder, which is"); n != 1 {
			t.Errorf("%s footer has %d scratch sentences, want 1", goos, n)
		}
	}
}

func TestReportFooterAsksForADeliveryCheck(t *testing.T) {
	t.Parallel()
	if len(board.Deliverables("Delivered: /x")) != 1 {
		t.Fatal("the Board does not read a `Delivered: ` line")
	}
	for _, goos := range []string{"linux", "darwin", "windows"} {
		footer := reportFooterFor(goos, "/bin/hand")
		for _, want := range []string{"Before the first edit", "name what you need to deliver and to prove the work", "changes nothing", "`git push --dry-run`", "report `stuck` now", "Delivered: ", "Reusable: "} {
			if !strings.Contains(footer, want) {
				t.Errorf("%s footer lacks %q", goos, want)
			}
		}
	}
}

func TestReportFooterAsksToWrapHeavyRunsInHandRun(t *testing.T) {
	t.Parallel()
	const ask = "Wrap full test suites, builds and browsers in `hand run`."
	for _, goos := range []string{"linux", "darwin", "windows"} {
		footer := reportFooterFor(goos, "/bin/hand")
		if n := strings.Count(footer, ask); n != 1 {
			t.Errorf("%s footer has %d run asks, want 1", goos, n)
		}
		if n := strings.Count(footer, "`hand secret run`"); n != 1 {
			t.Errorf("%s footer names the secret command %d times, want 1", goos, n)
		}
	}
}

func TestReportFooterStaysUnderCeiling(t *testing.T) {
	t.Parallel()
	for goos, exe := range map[string]string{
		"linux":   "/usr/local/bin/hand",
		"darwin":  "/usr/local/bin/hand",
		"windows": `C:\Users\me\bin\hand.exe`,
	} {
		if n := len(reportFooterFor(goos, exe)); n > 3200 {
			t.Errorf("%s footer is %d bytes, want at most 3200", goos, n)
		}
	}
}
