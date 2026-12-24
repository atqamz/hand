package fakebin

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
)

const magic = "\x00fakebin"

type spec struct {
	Behavior string            `json:"behavior"`
	Params   map[string]string `json:"params"`
}

var params map[string]string

func Main(behaviors map[string]func(args []string) int) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	b, err := os.ReadFile(exe + ".fake")
	if err == nil {
		go endWith(exe + ".fake")
	} else if b = embedded(exe); b == nil {
		if _, err := os.Stat(exe); err != nil {
			syscall.Exit(2)
		}
		return
	}
	var s spec
	if err := json.Unmarshal(b, &s); err != nil {
		fmt.Fprintln(os.Stderr, "fakebin:", err)
		os.Exit(2)
	}
	run := behaviors[s.Behavior]
	if run == nil {
		fmt.Fprintf(os.Stderr, "fakebin: no behavior %q\n", s.Behavior)
		os.Exit(2)
	}
	params = s.Params
	syscall.Exit(run(os.Args[1:]))
}

func Params() map[string]string { return params }

func endWith(spec string) {
	for range time.Tick(100 * time.Millisecond) {
		if _, err := os.Stat(spec); errors.Is(err, fs.ErrNotExist) {
			syscall.Exit(2)
		}
	}
}

var source = sync.OnceValues(func() (string, error) {
	exe, err := os.Executable()
	if err != nil || runtime.GOOS != "windows" {
		return exe, err
	}
	src := filepath.Join(filepath.Dir(exe), "fakebin.exe")
	b, err := os.ReadFile(exe)
	if err == nil {
		err = WriteExecutable(src, b)
	}
	return src, err
})

var shareDir string

func Share(dir string) { shareDir = dir }

var shared = sync.OnceValues(func() (string, error) {
	src, err := source()
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	path := filepath.Join(shareDir, "fakebin-shared")
	return path, WriteExecutable(path, b)
})

func linkShared(path string) bool {
	if shareDir == "" {
		return false
	}
	copied, err := shared()
	return err == nil && os.Link(copied, path) == nil
}

// WriteExecutable holds syscall.ForkLock while the file is open: a process forked meanwhile keeps the write handle until it execs, and executing the file then fails with "text file busy".
func WriteExecutable(path string, b []byte) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, b, 0o755)
}

var installed sync.Map

func Install(t testing.TB, dir, name, behavior string, params map[string]string) string {
	t.Helper()
	exe, err := source()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	_, ours := installed.LoadOrStore(path, true)
	if _, err := os.Lstat(path); !ours || err != nil {
		_ = os.Remove(path)
		if os.Link(exe, path) != nil && !linkShared(path) {
			b, err := os.ReadFile(exe)
			if err == nil {
				err = WriteExecutable(path, b)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	b, err := json.Marshal(spec{behavior, params})
	if err == nil {
		err = os.WriteFile(path+".fake", b, 0o644)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if os.Remove(path) == nil {
			_ = os.Remove(path + ".fake")
		}
	})
	return path
}

var (
	mu     sync.Mutex
	self   []byte
	embeds = map[string][]byte{}
)

func Embed(t testing.TB, behavior string, params map[string]string) []byte {
	t.Helper()
	b, err := json.Marshal(spec{behavior, params})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if out, ok := embeds[string(b)]; ok {
		return out
	}
	if self == nil {
		exe, err := os.Executable()
		if err == nil {
			self, err = os.ReadFile(exe)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	out := append(binary.BigEndian.AppendUint64(append(self[:len(self):len(self)], b...), uint64(len(b))), magic...)
	embeds[string(b)] = out
	return out
}

func embedded(exe string) []byte {
	f, err := os.Open(exe)
	if err != nil {
		return nil
	}
	defer f.Close()
	end, err := f.Seek(0, io.SeekEnd)
	tail := make([]byte, 8+len(magic))
	if err != nil || end < int64(len(tail)) {
		return nil
	}
	if _, err := f.ReadAt(tail, end-int64(len(tail))); err != nil || string(tail[8:]) != magic {
		return nil
	}
	n := int64(binary.BigEndian.Uint64(tail))
	b := make([]byte, n)
	if _, err := f.ReadAt(b, end-int64(len(tail))-n); err != nil {
		return nil
	}
	return b
}

func Append(path, line string) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line + "\n")
}

func RecordArgs(args []string) int {
	if len(args) > 0 && args[0] == "app-server" {
		fmt.Println(`{"id":2,"result":{"config":{},"layers":[]}}`)
		return 0
	}
	if len(args) > 1 && args[0] == "mcp" && args[1] == "list" {
		fmt.Println("[]")
		return 0
	}
	out := Params()["out"]
	b, err := json.Marshal(args)
	if err == nil {
		err = os.WriteFile(out+".part", b, 0o644)
	}
	if err == nil {
		err = os.Rename(out+".part", out)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakebin:", err)
		return 1
	}
	for i, a := range args {
		fmt.Printf("arg %d: %d bytes\r\n", i, len(a))
	}
	time.Sleep(5 * time.Minute)
	return 0
}
