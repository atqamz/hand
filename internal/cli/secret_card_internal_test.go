package cli

import (
	"testing"

	"github.com/atqamz/hand/internal/secret"
)

func TestTheSecretCardNamesOnlyPathComparedFilesAsSuch(t *testing.T) {
	got := checkedFiles([]secret.File{
		{Path: "/usr/bin/env", By: secret.ByPath},
		{Path: "/tmp/tool", By: secret.ByContent},
	})
	if want := "/usr/bin/env (by its path only), /tmp/tool"; got != want {
		t.Fatalf("checked files = %q, want %q", got, want)
	}
}
