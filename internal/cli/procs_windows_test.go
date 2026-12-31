package cli_test

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/atqamz/hand/internal/luvus"
)

func killGroup(cmd *exec.Cmd) { killTree(cmd.Process.Pid) }

func reapPID(pid int) { killTree(pid) }

func killTree(pid int) {
	ctx, cancel := context.WithTimeout(context.Background(), workerReap)
	defer cancel()
	_ = exec.CommandContext(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run()
}

func alive(pid int) bool {
	_, err := luvus.ProcStartMarker(pid)
	return err == nil
}

func keepersGone(t *testing.T, bin, pids string) {
	t.Helper()
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err := windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ParentProcessID != uint32(os.Getpid()) {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, e.ProcessID)
		if err != nil {
			continue
		}
		if line := commandLine(h); strings.Contains(line, " __keep ") && strings.Contains(line, bin) {
			deadline := time.Now().Add(30 * time.Second)
			for {
				reapWorkers(pids)
				if ev, err := windows.WaitForSingleObject(h, 100); err == nil && ev == windows.WAIT_OBJECT_0 {
					break
				}
				if time.Now().After(deadline) {
					t.Errorf("a program left to finish still runs after 30s: %s", line)
					break
				}
			}
		}
		_ = windows.CloseHandle(h)
	}
}

func commandLine(h windows.Handle) string {
	buf := make([]windows.NTUnicodeString, 5000)
	size := uint32(len(buf)) * uint32(unsafe.Sizeof(buf[0]))
	if windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), size, nil) != nil {
		return ""
	}
	return buf[0].String()
}
