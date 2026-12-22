package cli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/luvus"
)

func TestNoWriterRecreatesAFleetHomeThatIsGone(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		write func(t *testing.T, home string) error
	}{
		{"last turns", func(_ *testing.T, home string) error { return writeLastTurns(home, "text\n") }},
		{"Luvus pin", func(t *testing.T, home string) error {
			bin, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			_, err = luvus.Keep(context.Background(), fleet.LuvusStore(home), bin, nil, time.Now())
			return err
		}},
		{"layout migration", func(t *testing.T, home string) error {
			root := t.TempDir()
			for _, p := range []string{filepath.Join(fleet.OldBackups(root, "f1"), "hand-20261101.db"), filepath.Join(fleet.OldModels(root), "claude.json")} {
				if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, err := fleet.Migrate(context.Background(), root, "f1", home, nil, time.Now())
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := filepath.Join(t.TempDir(), "gone")
			if err := c.write(t, home); err == nil {
				t.Error("the write reported success")
			}
			if _, err := os.Stat(home); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the write recreated the home: %v", err)
			}
		})
	}
}
