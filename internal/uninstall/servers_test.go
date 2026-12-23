package uninstall

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/fakebin"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/luvus"
	"github.com/atqamz/hand/internal/luvus/fakeuhp"
	"github.com/atqamz/hand/internal/state"
)

func TestMain(m *testing.M) {
	fakebin.Main(map[string]func([]string) int{"sessions": func(args []string) int {
		if !slices.Equal(args, []string{"session", "list", "--json"}) {
			return 2
		}
		fmt.Println(fakebin.Params()["list"])
		return 0
	}})
	os.Exit(m.Run())
}

type runtimeFleet struct {
	x                 *install
	session, pinned   string
	onPath, sessions  string
	fleetSrv, ownSrv  *fakeuhp.Server
	fleetSock, ownDir string
}

func serve(t *testing.T, socket string) *fakeuhp.Server {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	srv := fakeuhp.Start(t, socket)
	srv.Handle("ping", func(json.RawMessage) (any, error) { return map[string]string{"version": "0.14.3"}, nil })
	return srv
}

func withServers(t *testing.T, goos string) *runtimeFleet {
	t.Helper()
	f := &runtimeFleet{x: newInstall(t, goos), session: "secondhand-f0123456789ab"}
	luvusHome, err := os.MkdirTemp("", "l")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(luvusHome) })
	plain := f.x.opts.Getenv
	var override, path string
	env := func(k string) string {
		switch k {
		case "LUVUS_HOME":
			return luvusHome
		case "HAND_LUVUS_SOCKET":
			return override
		case "PATH":
			return path
		}
		return plain(k)
	}
	own := luvus.SocketPath(env, "default")
	f.fleetSock = luvus.SocketPath(env, f.session)
	if goos == "windows" {
		f.fleetSock, own = fakeuhp.ShortSocket(t), fakeuhp.ShortSocket(t)
	}
	f.ownDir = luvus.SessionDir(env, "default")
	list, _ := json.Marshal(map[string]any{"sessions": []any{
		map[string]any{"name": "default", "session_dir": f.ownDir, "endpoint": map[string]string{"address": own}},
		map[string]any{"name": f.session, "session_dir": luvus.SessionDir(env, f.session), "endpoint": map[string]string{"address": f.fleetSock}},
	}})
	f.sessions = string(list)
	f.fleetSrv, f.ownSrv = serve(t, f.fleetSock), serve(t, own)
	override = own
	put(t, filepath.Join(luvus.SessionDir(env, f.session), "server.pid"), "4242 marker\n")

	store := fleet.LuvusStore(f.x.fleet)
	dir := filepath.Join(store, "0.14.3-test")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f.pinned = fakebin.Install(t, dir, "luvus", "sessions", map[string]string{"list": f.sessions})
	b, err := os.ReadFile(f.pinned)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(store, "pin.json"), fmt.Sprintf(`{"path":"0.14.3-test/%s","sha256":"%x","version":"0.14.3"}`, filepath.Base(f.pinned), sha256.Sum256(b)))
	path = t.TempDir()
	f.onPath = path
	f.x.opts.Getenv = env
	return f
}

func (f *runtimeFleet) luvusOnPath(t *testing.T) string {
	t.Helper()
	return fakebin.Install(t, f.onPath, "luvus", "sessions", map[string]string{"list": f.sessions})
}

func (f *runtimeFleet) command(bin string) string {
	if f.x.goos == "windows" {
		return "`& '" + bin + "' --session " + f.session + " server stop`"
	}
	return "`'" + bin + "' --session " + f.session + " server stop`"
}

func TestAFleetsLuvusServerIsNeverLeftWithoutAWord(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, f *runtimeFleet) (stopWith, note string)
	}{
		{"the fleet's server refuses", func(_ *testing.T, f *runtimeFleet) (string, string) {
			return f.pinned, ""
		}},
		{"a fleet folder that is gone, with luvus on PATH", func(t *testing.T, f *runtimeFleet) (string, string) {
			if err := os.RemoveAll(f.x.fleet); err != nil {
				t.Fatal(err)
			}
			return f.luvusOnPath(t), ""
		}},
		{"a fleet folder that is gone, with no luvus left", func(t *testing.T, f *runtimeFleet) (string, string) {
			if err := os.RemoveAll(f.x.fleet); err != nil {
				t.Fatal(err)
			}
			if f.x.goos == "windows" {
				return "", ""
			}
			return "", "end process 4242"
		}},
		{"a pin that cannot be read", func(t *testing.T, f *runtimeFleet) (string, string) {
			put(t, filepath.Join(fleet.LuvusStore(f.x.fleet), "pin.json"), "not a pin")
			if f.x.goos == "windows" {
				return "", "was not checked"
			}
			return "", "end process 4242"
		}},
		{"another hand beside keeps the fleets", func(t *testing.T, f *runtimeFleet) (string, string) {
			f.x.opts.Target = put(t, filepath.Join(f.x.bin, withExt("hand-dev", f.x.goos)), "dev")
			return "", ""
		}},
	}
	for _, goos := range systems {
		for _, tt := range tests {
			t.Run(goos+"/"+tt.name, func(t *testing.T) {
				if runtime.GOOS == "windows" && goos != "windows" {
					t.Skip("a Unix socket path is not what Windows lists")
				}
				f := withServers(t, goos)
				stopWith, note := tt.setup(t, f)
				before := f.x.snapshot()
				rep, err := f.x.run(false)
				said := strings.Join(append(slices.Clone(rep.Blocked), rep.Help...), "\n")
				if strings.Contains(said, "default") {
					t.Errorf("a person's own Luvus server is named:\n%s", said)
				}
				if n := len(f.ownSrv.Calls("ping")) + len(f.fleetSrv.Calls("server.stop")); n != 0 {
					t.Errorf("%d calls that the uninstall must not make", n)
				}
				if note != "" && !strings.Contains(said, note) || note == "" && stopWith == "" && strings.Contains(said, "Luvus server of") {
					t.Errorf("want note %q, said:\n%s", note, said)
				}
				if stopWith == "" {
					if err != nil || len(rep.Blocked) != 0 {
						t.Fatalf("the uninstall did not run: %v, blocked %v", err, rep.Blocked)
					}
					gone(t, f.x.opts.Target)
					return
				}
				if !errors.Is(err, state.ErrConflict) || len(rep.Blocked) != 1 || !strings.Contains(rep.Blocked[0], f.command(stopWith)) || !strings.Contains(rep.Blocked[0], f.x.fleet) {
					t.Fatalf("err %v, blocked %v, want %s", err, rep.Blocked, f.command(stopWith))
				}
				if f.x.snapshot() != before {
					t.Fatal("a refused uninstall changed files")
				}
				if err := os.Remove(f.fleetSock); err != nil {
					t.Fatal(err)
				}
				if rep, err := f.x.run(false); err != nil || len(rep.Blocked) != 0 {
					t.Fatalf("with the server stopped: %v, blocked %v", err, rep.Blocked)
				}
			})
		}
	}
}
