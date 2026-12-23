package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/atqamz/hand/internal/flock"
	"github.com/atqamz/hand/internal/luvus"
)

var sysinfo = syscall.Sysinfo

func workerLimit() ([]string, error) {
	var info syscall.Sysinfo_t
	if err := sysinfo(&info); err != nil {
		return nil, fmt.Errorf("read the total memory: %w", err)
	}
	total := uint64(info.Totalram) * uint64(info.Unit)
	return []string{fmt.Sprintf("MemoryMax=%d", total/5*4), fmt.Sprintf("MemorySwapMax=%d", total/8)}, nil
}

func workerGroup(cgroup []byte) (string, bool) {
	for _, line := range strings.Split(string(cgroup), "\n") {
		if group, ok := strings.CutPrefix(line, "0::"); ok {
			return group, path.Base(path.Dir(group)) == workerSlice && strings.Contains(path.Base(group), `-hand\x2dworker-`)
		}
	}
	return "", false
}

func limitWorkers(ctx context.Context, env []string) error {
	run, ok := luvus.UserManager(env)
	if !ok {
		return nil
	}
	own, err := os.ReadFile(ownCgroup)
	if err != nil {
		return err
	}
	group, ok := workerGroup(own)
	if !ok {
		return nil
	}
	if _, err := os.Stat(filepath.Join(cgroupRoot, path.Dir(group), "memory.max")); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	limit, err := workerLimit()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, groupWait)
	defer cancel()
	lock, err := os.OpenFile(filepath.Join(envValue(env, "XDG_RUNTIME_DIR"), "hand-workers.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer flock.Release(lock)
	for {
		ok, err := flock.Lock(lock, false)
		if err != nil {
			return err
		}
		if ok {
			break
		}
		if ctx.Err() != nil {
			return errors.New("another start still holds " + lock.Name())
		}
		time.Sleep(10 * time.Millisecond)
	}
	set, err := sliceSettings(ctx, env, run)
	if err != nil {
		return err
	}
	args := []string{"set-property", "--runtime", workerSlice}
	for _, property := range limit {
		if name, _, _ := strings.Cut(property, "="); !set[name] {
			args = append(args, property)
		}
	}
	if len(args) == 3 {
		return nil
	}
	_, err = userTool(ctx, env, run, "systemctl", args...)
	return err
}

func sliceSettings(ctx context.Context, env []string, run string) (map[string]bool, error) {
	out, err := userTool(ctx, env, run, "systemctl", "show", "-p", "FragmentPath", "-p", "DropInPaths", "--value", workerSlice)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, file := range strings.Fields(string(out)) {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(b), "\n") {
			if name, _, ok := strings.Cut(line, "="); ok {
				set[strings.TrimSpace(name)] = true
			}
		}
	}
	return set, nil
}

func (r *runner) memoryLimit(ctx context.Context) (level, note string) {
	env := r.environ()
	run, ok := luvus.UserManager(env)
	if !ok {
		return "info", "none: no systemd user session"
	}
	ctx, cancel := context.WithTimeout(ctx, groupWait)
	defer cancel()
	unknown := func(err error) (string, string) { return "info", "unknown: " + err.Error() }
	root, err := userTool(ctx, env, run, "systemctl", "show", "-p", "ControlGroup", "--value", "--", "-.slice")
	if err != nil {
		return unknown(err)
	}
	controllers, err := os.ReadFile(filepath.Join(cgroupRoot, strings.TrimSpace(string(root)), "cgroup.controllers"))
	if errors.Is(err, fs.ErrNotExist) {
		return "info", "none: no cgroup v2"
	} else if err != nil {
		return unknown(err)
	}
	if !slices.Contains(strings.Fields(string(controllers)), "memory") {
		return "info", "none: the systemd user session has no memory controller"
	}
	out, err := userTool(ctx, env, run, "systemctl", "show", "-p", "MemoryMax", "-p", "MemorySwapMax", workerSlice)
	if err != nil {
		return unknown(err)
	}
	size := map[string]string{"MemoryMax": "no limit", "MemorySwapMax": "no limit"}
	for _, line := range strings.Split(string(out), "\n") {
		name, value, _ := strings.Cut(line, "=")
		if n, err := strconv.ParseUint(value, 10, 64); err == nil {
			size[name] = fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
		}
	}
	if size["MemoryMax"] != "no limit" {
		return "ok", fmt.Sprintf("all workers together: memory %s, swap %s", size["MemoryMax"], size["MemorySwapMax"])
	}
	set, err := sliceSettings(ctx, env, run)
	if err != nil {
		return unknown(err)
	}
	note = "none yet: Hand sets it when a worker starts"
	if set["MemoryMax"] {
		note = "none: the settings of " + workerSlice + " say no limit"
	}
	if swap := size["MemorySwapMax"]; swap != "no limit" {
		note += ", swap is limited to " + swap
	}
	return "info", note
}
