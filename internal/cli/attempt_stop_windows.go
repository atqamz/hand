package cli

import (
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/atqamz/hand/internal/luvus"
)

type winProcesses struct{}

func (winProcesses) snapshot() (map[uint32][]uint32, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	children := map[uint32][]uint32{}
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err := windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		children[e.ParentProcessID] = append(children[e.ParentProcessID], e.ProcessID)
	}
	return children, nil
}

func (winProcesses) pin(pid uint32) (member, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return member{}, false
	}
	m := member{pid: pid, release: func() { _ = windows.CloseHandle(h) }}
	var info windows.PROCESS_BASIC_INFORMATION
	if windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil) == nil {
		m.parent = uint32(info.InheritedFromUniqueProcessId)
	}
	if m.marker, err = luvus.ProcStartMarker(int(pid)); err == nil {
		m.born, err = strconv.ParseInt(strings.TrimPrefix(m.marker, "windows:"), 10, 64)
	}
	if err != nil {
		m.release()
		return member{}, false
	}
	return m, true
}

func (winProcesses) terminate(m member) { terminate(m.pid, m.marker) }

func (winProcesses) waitGone(m member, d time.Duration) bool {
	return waitGone(int(m.pid), m.marker, d)
}

func terminate(pid uint32, marker string) {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	if m, err := luvus.ProcStartMarker(int(pid)); err != nil || m != marker {
		return
	}
	_ = windows.TerminateProcess(h, 1)
}

func stopRoot(pid int, marker string) error {
	return stopTree(winProcesses{}, uint32(pid), marker, stopGrace+killGrace)
}

func stopGroup(pid int, marker string) error { return stopRoot(pid, marker) }
