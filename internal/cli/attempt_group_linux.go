package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/state"
)

const workerSlice = "hand-workers.slice"

var (
	groupWait  = 5 * time.Second
	cgroupRoot = "/sys/fs/cgroup"
	ownCgroup  = "/proc/self/cgroup"
)

func workerUnit(fleetID string, attempt int64, pid int, marker string) string {
	return fmt.Sprintf(`app-%s_%d_%s-hand\x2dworker-%d.scope`, fleetID, pid, marker, attempt)
}

func userTool(ctx context.Context, env []string, run, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(run), name), append([]string{"--user"}, args...)...)
	cmd.Env, cmd.WaitDelay = env, time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s did not answer: %w", name, ctx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", name, err, bytes.TrimSpace(stderr.Bytes()))
	}
	return out, nil
}

func enterWorkerGroup(ctx context.Context, env []string, fleetID string, attempt int64) error {
	run, ok := luvus.UserManager(env)
	if !ok {
		return nil
	}
	pid := os.Getpid()
	marker, err := luvus.ProcStartMarker(pid)
	if err != nil {
		return err
	}
	unit := workerUnit(fleetID, attempt, pid, marker)
	ctx, cancel := context.WithTimeout(ctx, groupWait)
	defer cancel()
	start := func(count string, more ...string) error {
		args := []string{"--quiet", "call", "org.freedesktop.systemd1", "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager",
			"StartTransientUnit", "ssa(sv)a(sa(sv))", unit, "fail", count,
			"PIDs", "au", "1", strconv.Itoa(pid), "Slice", "s", workerSlice, "CollectMode", "s", "inactive-or-failed"}
		_, err := userTool(ctx, env, run, "busctl", append(append(args, more...), "0")...)
		return err
	}
	if start("4", "OOMPolicy", "s", "continue") != nil {
		if err := start("3"); err != nil {
			return err
		}
	}
	for {
		b, err := os.ReadFile(ownCgroup)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "/"+unit+"\n") {
			return nil
		}
		if ctx.Err() != nil {
			return errors.New("the process did not move into " + unit)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (r *runner) endWorkerGroup(ctx context.Context, a state.Attempt) (bool, error) {
	env := r.environ()
	run, ok := luvus.UserManager(env)
	if !ok || a.PID <= 0 || !state.FleetID.MatchString(r.fleet.ID) {
		return false, nil
	}
	if _, err := strconv.ParseUint(a.StartMarker, 10, 64); err != nil {
		return false, nil
	}
	unit := workerUnit(r.fleet.ID, a.ID, a.PID, a.StartMarker)
	ctx, cancel := context.WithTimeout(ctx, groupWait)
	defer cancel()
	left := func(err error) (bool, error) {
		return false, fmt.Errorf("the worker's systemd group was not ended, so its processes may still run: %s: %w", unit, err)
	}
	out, err := userTool(ctx, env, run, "systemctl", "show", "-p", "ControlGroup", "--value", unit)
	if err != nil {
		return left(err)
	}
	group := strings.TrimSpace(string(out))
	if !path.IsAbs(group) || path.Clean(group) != group || path.Base(group) != unit || path.Base(path.Dir(group)) != workerSlice {
		return false, nil
	}
	own, err := os.ReadFile(ownCgroup)
	if err != nil {
		return left(err)
	}
	if strings.Contains(string(own), group) {
		return left(errors.New("this command runs inside it"))
	}
	dir := filepath.Join(cgroupRoot, group)
	procs, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if groupGone(err) {
		return false, nil
	} else if err != nil {
		return left(err)
	}
	var members []leftover
	for _, field := range strings.Fields(string(procs)) {
		pid, err := strconv.Atoi(field)
		if err != nil {
			continue
		}
		if marker, err := luvus.ProcStartMarker(pid); err == nil {
			members = append(members, leftover{pid, marker})
		}
	}
	signalLeftovers(members, syscall.SIGTERM)
	deadline := time.Now().Add(killGrace)
	for _, m := range members {
		waitGone(m.pid, m.marker, time.Until(deadline))
	}
	if err := os.WriteFile(filepath.Join(dir, "cgroup.kill"), []byte("1"), 0o600); err != nil && !groupGone(err) {
		return left(err)
	}
	return true, nil
}

func groupGone(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENODEV)
}
