package cli

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/atqamz/hand/internal/state"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func (r *runner) doctorDatabase(ctx context.Context, st *state.Store, c *checks) {
	if st != nil {
		if err := st.Damage(ctx); err != nil {
			c.add("database", "fail", err.Error())
			return
		}
	}
	if err := writeProbe(r.home); err != nil {
		c.add("database", "fail", "cannot write a file in "+r.home+"; free space on its disk or make the folder writable, then run `hand doctor` again ("+err.Error()+")")
		return
	}
	if st == nil {
		return
	}
	err := st.TrialWrite(ctx)
	var e *sqlite.Error
	switch {
	case err == nil:
		c.add("database", "ok", "")
	case errors.As(err, &e) && e.Code()&0xff == sqlite3.SQLITE_BUSY:
		c.add("database", "warn", "busy, not checked: another process holds the write lock; run `hand doctor` again ("+err.Error()+")")
	default:
		c.add("database", "fail", err.Error())
	}
}

func readAhead(path string) {
	if f, err := os.Open(path); err == nil {
		_, _ = io.Copy(io.Discard, f)
		_ = f.Close()
	}
}

func writeProbe(dir string) error {
	f, err := os.CreateTemp(dir, ".doctor-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(make([]byte, 64<<10))
	return errors.Join(err, f.Sync(), f.Close())
}
