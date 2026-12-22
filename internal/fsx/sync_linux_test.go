package fsx_test

import (
	"testing"

	"github.com/atqamz/hand/internal/fsx"
)

func TestSyncDirIgnoresAFilesystemThatCannotSyncFolders(t *testing.T) {
	if err := fsx.SyncDir("/proc/self"); err != nil {
		t.Fatalf("SyncDir of a folder that cannot be synced = %v", err)
	}
}
