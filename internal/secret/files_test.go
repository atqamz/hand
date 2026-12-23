package secret_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/atqamz/hand/internal/secret"
)

func TestAProgramTheUserCannotWriteIsComparedByItsPathExceptOnWindows(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write every program")
	}
	system, want := "/bin/sh", secret.ByPath
	if runtime.GOOS == "windows" {
		system, want = filepath.Join(os.Getenv("SystemRoot"), "System32", "whoami.exe"), secret.ByContent
	}
	own := filepath.Join(t.TempDir(), "own")
	if err := os.WriteFile(own, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for program, want := range map[string]string{system: want, own: secret.ByContent} {
		files, err := secret.Files(program, t.TempDir(), []string{program + "-that-is-not-there"}, func(string) string { return "" })
		if err != nil || len(files) != 1 || files[0].By != want || (files[0].Sum == "") != (want == secret.ByPath) {
			t.Errorf("%s: %+v, %v, want by %s", program, files, err, want)
		}
	}
}
