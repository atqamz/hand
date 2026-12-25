package cli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/atqamz/hand/internal/harness"
	"github.com/atqamz/hand/internal/state"
)

const notifyFailedFile = "notify.failed"

func (w *watcher) noteNotify(err error) {
	w.notified.Lock()
	defer w.notified.Unlock()
	path := filepath.Join(w.r.home, notifyFailedFile)
	if err == nil {
		_ = os.Remove(path)
		return
	}
	why := notifyReason(err)
	_, seen := os.Stat(path)
	_ = writeFile(path, w.r.env.Now().UTC().Format(time.RFC3339)+" "+why+"\n")
	if errors.Is(seen, fs.ErrNotExist) {
		w.say("notify: the command failed: " + why)
	}
}

func notifyReason(err error) string {
	var batch *harness.BatchFileError
	var exit *exec.ExitError
	var path *fs.PathError
	switch {
	case errors.As(err, &batch):
		return "it is a batch file, which Hand does not start"
	case errors.Is(err, harness.ErrNotExecutable):
		return "it is " + harness.ErrNotExecutable.Error()
	case errors.Is(err, state.ErrInvalid), errors.Is(err, exec.ErrNotFound):
		return "not found on PATH"
	case errors.Is(err, context.DeadlineExceeded):
		return "no answer within " + notifyTimeout.String()
	case errors.As(err, &exit):
		return exit.Error()
	case errors.As(err, &path):
		return path.Err.Error()
	}
	return "could not start"
}

func (r *runner) doctorNotify(c *checks) {
	p, err := harness.LoadPolicy(r.home)
	if err != nil || len(p.Notify) == 0 {
		return
	}
	b, err := os.ReadFile(filepath.Join(r.home, notifyFailedFile))
	if err != nil {
		return
	}
	at, why, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	c.add("notify", "warn", "the last `notify` send failed at "+at+": "+why+"; check `notify` in routing.json")
}
