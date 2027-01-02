package cli_test

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/fleet"
	"github.com/atqamz/hand/internal/state"
)

func putPin(t *testing.T, home, version string, schema int) {
	t.Helper()
	if err := fleet.WriteVersion(home, fleet.VersionPin{Version: version, Commit: "abc1234", Schema: schema}); err != nil {
		t.Fatal(err)
	}
}

func readPin(t *testing.T, home string) fleet.VersionPin {
	t.Helper()
	p, found, err := fleet.ReadVersion(home)
	if err != nil || !found {
		t.Fatalf("hand.version: found=%v err=%v", found, err)
	}
	return p
}

func asOldSchema(t *testing.T, home string, version int) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "hand.db"))
	if err != nil {
		t.Fatal(err)
	}
	undo := []string{
		`ALTER TABLE project DROP COLUMN retired_at`,
		`DROP TRIGGER task_fts_insert`,
		`DROP TRIGGER task_fts_delete`,
		`DROP TRIGGER task_fts_update`,
		`DROP VIEW history_task`,
		`ALTER TABLE task DROP COLUMN project_names`,
		`CREATE VIEW history_task AS SELECT id, id AS task_id, created_at, rtrim(title || char(10) || former_titles, char(10)) AS body FROM task`,
		`CREATE TRIGGER task_fts_insert AFTER INSERT ON task BEGIN SELECT 1; END`,
		`CREATE TRIGGER task_fts_delete AFTER DELETE ON task BEGIN SELECT 1; END`,
		`CREATE TRIGGER task_fts_update AFTER UPDATE ON task BEGIN SELECT 1; END`,
	}
	if version < 51 {
		undo = append(undo, `DROP TABLE report_file`)
	}
	if version < 50 {
		undo = append(undo, `ALTER TABLE attempt DROP COLUMN spare`)
	}
	if version < 49 {
		undo = append(undo, `DROP TABLE account_spare`)
	}
	if version < 48 {
		undo = append(undo,
			`ALTER TABLE attempt DROP COLUMN account`,
			`ALTER TABLE supervisor DROP COLUMN account`,
			`DROP TABLE account_default`,
			`DROP TABLE harness_limit`,
			`CREATE TABLE harness_limit (harness TEXT NOT NULL, provider TEXT NOT NULL, line TEXT NOT NULL DEFAULT '', since TEXT NOT NULL, until TEXT NOT NULL DEFAULT '', stopped TEXT NOT NULL DEFAULT '', woken_at TEXT NOT NULL DEFAULT '', sup_ref TEXT NOT NULL DEFAULT '', sup_line TEXT NOT NULL DEFAULT '', sup_until TEXT NOT NULL DEFAULT '', PRIMARY KEY (harness, provider)) STRICT`)
	}
	if version < 47 {
		undo = append(undo, `ALTER TABLE decision DROP COLUMN answer_files_only`)
	}
	if version < 46 {
		undo = append(undo, `CREATE TABLE plan (task_id INTEGER NOT NULL REFERENCES task(id), revision INTEGER NOT NULL CHECK (revision >= 1), body TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY (task_id, revision)) STRICT`)
	}
	if version < 45 {
		undo = append(undo, `DROP TABLE secret_use`, `DROP TABLE secret`)
	}
	if version < 43 {
		undo = append(undo, `DROP TABLE cache`, `DROP TABLE cache_attempt`, `DROP TABLE outbox`, `DROP TABLE order_done`, `DROP TABLE start_order`)
	}
	if version < 42 {
		undo = append(undo, `DROP INDEX event_task`)
	}
	if version < 44 {
		undo = append(undo, `ALTER TABLE attempt DROP COLUMN reader`)
	}
	for _, q := range append(undo, fmt.Sprintf(`PRAGMA user_version = %d`, version)) {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func userVersion(t *testing.T, home string) int {
	t.Helper()
	return adoptCount(t, home, `PRAGMA user_version`)
}

func refuses(t *testing.T, h *harness, want ...string) {
	t.Helper()
	before := snapshotTree(t, h.home)
	for _, args := range [][]string{{"orient"}, {"init"}, {"task", "list"}} {
		_, errOut, code := h.run(args...)
		if code != 2 {
			t.Fatalf("%q: code=%d stderr=%q", args, code, errOut)
		}
		for _, w := range want {
			if !strings.Contains(errOut, w) {
				t.Fatalf("%q: stderr %q lacks %q", args, errOut, w)
			}
		}
	}
	assertTreeUnchanged(t, before, h.home)
	if got := len(snapshotTree(t, h.home)); got != len(before) {
		t.Fatalf("a refused open added %d files", got-len(before))
	}
}

func TestInitWritesThePin(t *testing.T) {
	_, home, _ := initMoveFleet(t)
	if p := readPin(t, home); p.Version != cli.Version || p.Schema != state.SchemaVersion {
		t.Fatalf("pin = %+v", p)
	}
}

func TestPinOfANewerVersionRefusesAndNamesTheUpdateCommand(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	putPin(t, home, "99.0.0", state.SchemaVersion)
	refuses(t, h, "99.0.0", cli.Version, "`hand update", "nothing was changed", "stop the supervisor and board, delete "+filepath.Join(home, fleet.VersionFile), "only if this hand then refuses the schema")
}

func TestPinOfANewerSchemaRefusesAndNamesTheUpdateCommand(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	putPin(t, home, cli.Version, state.SchemaVersion+1)
	refuses(t, h, fmt.Sprintf("schema %d", state.SchemaVersion+1), fmt.Sprintf("schema %d", state.SchemaVersion), "`hand update")
}

func TestRefusedOpenLeavesAnOldSchemaDatabaseUnmigrated(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	asOldSchema(t, home, state.SchemaVersion-1)
	putPin(t, home, "99.0.0", state.SchemaVersion+3)
	refuses(t, h, "`hand update")
	if got := userVersion(t, home); got != state.SchemaVersion-1 {
		t.Fatalf("a refused open migrated the database to schema %d", got)
	}
}

func TestRefusedHostOpenLeavesAnOldSchemaDatabaseUnmigrated(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	asOldSchema(t, home, state.SchemaVersion-1)
	asHost(t, "desk", "boot-b")
	putMarker(t, h, "bench", "boot-x", 10*time.Second)
	before := snapshotTree(t, home)
	for _, args := range [][]string{{"orient"}, {"init"}} {
		if _, errOut, code := h.run(args...); code != 3 || !strings.Contains(errOut, "open on host bench") {
			t.Fatalf("%q: code=%d stderr=%q", args, code, errOut)
		}
	}
	assertTreeUnchanged(t, before, home)
	if got := userVersion(t, home); got != state.SchemaVersion-1 {
		t.Fatalf("a refused open migrated the database to schema %d", got)
	}
}

func TestOldSchemaCopyOnANewerHandMigratesAndRepins(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	asOldSchema(t, home, state.SchemaVersion-1)
	putPin(t, home, "0.1.0", state.SchemaVersion-1)
	h.ok("orient")
	if got := userVersion(t, home); got != state.SchemaVersion {
		t.Fatalf("schema = %d, want %d", got, state.SchemaVersion)
	}
	if p := readPin(t, home); p.Version != cli.Version || p.Schema != state.SchemaVersion {
		t.Fatalf("pin = %+v", p)
	}
}

func TestOpenWritesAMissingPin(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	if err := os.Remove(filepath.Join(home, fleet.VersionFile)); err != nil {
		t.Fatal(err)
	}
	h.ok("orient")
	if p := readPin(t, home); p.Version != cli.Version || p.Schema != state.SchemaVersion {
		t.Fatalf("pin = %+v", p)
	}
}

func TestOpenKeepsAnUpToDatePinAsItIs(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	before := snapshotTree(t, home)[fleet.VersionFile]
	h.ok("orient")
	if after := snapshotTree(t, home)[fleet.VersionFile]; after != before {
		t.Fatal("an open rewrote a current pin")
	}
}

func TestDoctorRowForThePin(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	row := func() string {
		out, _, _ := h.run("doctor")
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "hand.version,") {
				return strings.TrimSpace(l)
			}
		}
		return ""
	}
	if got := row(); !strings.HasPrefix(got, "hand.version,ok") {
		t.Fatalf("row = %q", got)
	}
	putPin(t, home, "0.1.0", state.SchemaVersion-1)
	before := snapshotTree(t, home)
	if got := row(); !strings.HasPrefix(got, "hand.version,info") {
		t.Fatalf("older pin row = %q", got)
	}
	assertTreeUnchanged(t, before, home)
	putPin(t, home, "99.0.0", state.SchemaVersion+1)
	before = snapshotTree(t, home)
	if got := row(); !strings.HasPrefix(got, "hand.version,fail") || !strings.Contains(got, "hand update") {
		t.Fatalf("newer pin row = %q", got)
	}
	assertTreeUnchanged(t, before, home)
}

func asChannel(t *testing.T, channel string) {
	t.Helper()
	old := cli.Channel
	cli.Channel = channel
	t.Cleanup(func() { cli.Channel = old })
}

func asVersion(t *testing.T, version string) {
	t.Helper()
	old := cli.Version
	cli.Version = version
	t.Cleanup(func() { cli.Version = old })
}

func TestTheRefusalNamesACommandThatReachesTheEdgePin(t *testing.T) {
	for channel, want := range map[string]string{
		"stable": "Run `hand update --channel edge` to get",
		"edge":   "Run `hand update` to get",
		"source": "Run `hand update --channel stable` to get",
	} {
		t.Run(channel, func(t *testing.T) {
			asChannel(t, channel)
			h, home, _ := initMoveFleet(t)
			putPin(t, home, "99.0.0", state.SchemaVersion)
			refuses(t, h, want)
		})
	}
}

func TestAnUnparseableVersionNeverRefusesOnItsOwn(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	putPin(t, home, "99.0.0-rc1", state.SchemaVersion)
	h.ok("orient")
	asVersion(t, "0.0.0-e2e")
	putPin(t, home, "9.9.9", state.SchemaVersion)
	h.ok("orient")
	if p := readPin(t, home); p.Version != "0.0.0-e2e" {
		t.Fatalf("pin = %+v", p)
	}
	putPin(t, home, "99.0.0-rc1", state.SchemaVersion+1)
	refuses(t, h, fmt.Sprintf("schema %d", state.SchemaVersion+1))
}

func TestAnUnreadablePinWarnsAndIsLeftAlone(t *testing.T) {
	for name, body := range map[string]string{
		"truncated":  `{"version":"99.0.0","sch`,
		"empty":      "",
		"null":       "null",
		"no version": `{"schema":23}`,
	} {
		t.Run(name, func(t *testing.T) {
			h, home, _ := initMoveFleet(t)
			path := filepath.Join(home, fleet.VersionFile)
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"orient"}, {"init"}} {
				if _, errOut, code := h.run(args...); code != 0 || !strings.Contains(errOut, "warning: cannot use") || !strings.Contains(errOut, fleet.VersionFile) {
					t.Fatalf("%q: code=%d stderr=%q", args, code, errOut)
				}
			}
			if b, _ := os.ReadFile(path); string(b) != body {
				t.Fatalf("an open rewrote an unreadable pin to %q", b)
			}
			out, _, _ := h.run("doctor")
			if !strings.Contains(out, "hand.version,warn") {
				t.Fatalf("doctor:\n%s", out)
			}
		})
	}
}

func TestWritePinNeverLowersANewerPin(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	env := h.env(&bytes.Buffer{}, &bytes.Buffer{})
	putPin(t, home, "99.0.0", state.SchemaVersion+1)
	cli.WritePin(env, home)
	if p := readPin(t, home); p.Version != "99.0.0" {
		t.Fatalf("pin = %+v", p)
	}
	putPin(t, home, "0.1.0", state.SchemaVersion-1)
	cli.WritePin(env, home)
	if p := readPin(t, home); p.Version != cli.Version {
		t.Fatalf("pin = %+v", p)
	}
}

func TestTakeOverRejudgesAMarkerThatChanged(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	env := h.env(&bytes.Buffer{}, &bytes.Buffer{})
	asHost(t, "desk", "boot-b")
	stale := fleet.HostMarker{Host: "bench", Boot: "boot-x", PID: 31337, At: h.clock().Add(-time.Hour)}
	putMarker(t, h, "bench", "boot-x", time.Second)
	fresh := markerBytes(t, h)
	events := eventCount(t, home, "")
	if err := cli.TakeOver(env, home, stale); err == nil || !strings.Contains(err.Error(), "open on host bench") {
		t.Fatalf("err = %v", err)
	}
	if !bytes.Equal(markerBytes(t, h), fresh) || eventCount(t, home, "") != events {
		t.Fatal("a takeover judged on a stale marker removed the fresh one")
	}
	if err := os.Remove(filepath.Join(home, fleet.HostFile)); err != nil {
		t.Fatal(err)
	}
	if err := cli.TakeOver(env, home, stale); err != nil || eventCount(t, home, "") != events {
		t.Fatalf("a vanished marker: err=%v events=%d", err, eventCount(t, home, "")-events)
	}
	if err := fleet.WriteHost(home, stale); err != nil {
		t.Fatal(err)
	}
	if err := cli.TakeOver(env, home, stale); err != nil || eventCount(t, home, "fleet.took_over") != 1 || markerBytes(t, h) != nil {
		t.Fatalf("an unchanged stale marker was not taken over: %v", err)
	}
}

func TestTheBoardRefusesAFleetPinnedNewerAndWritesNothingInIt(t *testing.T) {
	h, home, id := initMoveFleet(t)
	putPin(t, home, "99.0.0", state.SchemaVersion)
	before := snapshotTree(t, home)
	base, _ := startBoard(t, h, "127.0.0.1")
	res, err := http.Get(base + "/" + id + "/proof?nonce=x")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode == http.StatusOK || !strings.Contains(string(body), "99.0.0") {
		t.Fatalf("status %d: %s", res.StatusCode, body)
	}
	assertOnlyReadSidecars(t, before, home)
}

func assertOnlyReadSidecars(t *testing.T, before map[string]treeFile, home string) {
	t.Helper()
	for rel, f := range snapshotTree(t, home) {
		want, had := before[rel]
		switch {
		case !had && (rel == "hand.db-wal" || rel == "hand.db-shm"):
		case !had:
			t.Errorf("%s was added to %s", rel, home)
		case rel != "hand.db-wal" && rel != "hand.db-shm" && f != want:
			t.Errorf("%s changed in %s", rel, home)
		}
	}
}

func TestTheBoardMigratesAnOlderFleetAndRepinsIt(t *testing.T) {
	h, home, id := initMoveFleet(t)
	asOldSchema(t, home, state.SchemaVersion-1)
	putPin(t, home, "0.1.0", state.SchemaVersion-1)
	base, _ := startBoard(t, h, "127.0.0.1")
	res, err := http.Get(base + "/" + id + "/proof?nonce=x")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if got := userVersion(t, home); got != state.SchemaVersion {
		t.Fatalf("schema = %d", got)
	}
	if p := readPin(t, home); p.Version != cli.Version || p.Schema != state.SchemaVersion {
		t.Fatalf("pin = %+v", p)
	}
}

func TestFleetAdoptAndMoveRefuseAPinnedNewerFleetAndUnlockStaysOpen(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	putPin(t, home, "99.0.0", state.SchemaVersion)
	dest := filepath.Join(filepath.Dir(home), "elsewhere")
	before := snapshotTree(t, home)
	for _, args := range [][]string{{"fleet", "adopt"}, {"fleet", "move", "--yes", dest}} {
		if _, errOut, code := h.run(args...); code != 2 || !strings.Contains(errOut, "`hand update") || !strings.Contains(errOut, "99.0.0") {
			t.Fatalf("%q: code=%d stderr=%q", args, code, errOut)
		}
	}
	assertTreeUnchanged(t, before, home)
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("a refused move created the destination")
	}
	for _, args := range [][]string{{"fleet", "adopt", "--check"}, {"fleet", "move", "--dry-run", dest}} {
		if _, errOut, code := h.run(args...); code != 0 {
			t.Fatalf("%q: code=%d stderr=%q", args, code, errOut)
		}
	}
	asHost(t, "desk", "boot-b")
	putMarker(t, h, "bench", "boot-x", time.Hour)
	if out := h.ok("fleet", "unlock"); !strings.Contains(out, "unlock: cleared") {
		t.Fatalf("unlock = %q", out)
	}
}

func TestFleetAdoptAndMoveRepinAnOlderFleet(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	putPin(t, home, "0.1.0", state.SchemaVersion-1)
	h.ok("fleet", "adopt")
	if p := readPin(t, home); p.Version != cli.Version {
		t.Fatalf("adopt left the pin at %+v", p)
	}
	putPin(t, home, "0.1.0", state.SchemaVersion-1)
	dest := filepath.Join(filepath.Dir(home), "elsewhere")
	h.ok("fleet", "move", "--yes", dest)
	if p := readPin(t, dest); p.Version != cli.Version {
		t.Fatalf("move left the pin at %+v", p)
	}
}

func TestTakeOverWarnsAndWentOnWhenTheMarkerCannotBeReread(t *testing.T) {
	if os.Getuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("file modes are not enforced here")
	}
	h, home, _ := initMoveFleet(t)
	var errOut bytes.Buffer
	env := h.env(&bytes.Buffer{}, &errOut)
	asHost(t, "desk", "boot-b")
	stale := fleet.HostMarker{Host: "bench", Boot: "boot-x", PID: 31337, At: h.clock().Add(-time.Hour)}
	if err := fleet.WriteHost(home, stale); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, fleet.HostFile)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	events := eventCount(t, home, "")
	if err := cli.TakeOver(env, home, stale); err != nil || !strings.Contains(errOut.String(), "cannot read") || eventCount(t, home, "") != events {
		t.Fatalf("err=%v stderr=%q events=%d", err, errOut.String(), eventCount(t, home, "")-events)
	}
}

func TestFleetImportRefusesAFleetPinnedNewerAndWritesNothing(t *testing.T) {
	t.Parallel()
	for _, which := range []string{"source", "destination"} {
		t.Run(which, func(t *testing.T) {
			fx := importFixture(t)
			pinned := fx.src
			if which == "destination" {
				pinned = fx.dest
			}
			putPin(t, pinned, "99.0.0", state.SchemaVersion)
			srcBefore, destBefore := snapshotTree(t, fx.src), snapshotTree(t, fx.dest)
			_, errOut, code := fx.h.run("fleet", "import", fx.srcID, "INTO", fx.destID)
			if code != 2 || !strings.Contains(errOut, "99.0.0") || !strings.Contains(errOut, "`hand update") {
				t.Fatalf("code=%d stderr=%q", code, errOut)
			}
			assertOnlyReadSidecars(t, srcBefore, fx.src)
			assertOnlyReadSidecars(t, destBefore, fx.dest)
			for _, home := range []string{fx.src, fx.dest} {
				if _, err := os.Stat(state.ImportMarker(home)); err == nil {
					t.Fatalf("a refused import left a marker in %s", home)
				}
			}
			if _, errOut, code := fx.h.run("fleet", "import", "--dry-run", fx.srcID, "INTO", fx.destID); code != 0 {
				t.Fatalf("dry run: code=%d stderr=%q", code, errOut)
			}
		})
	}
}

func onPath(t *testing.T, h *harness, name, target string) string {
	t.Helper()
	bin := t.TempDir()
	path := filepath.Join(bin, name)
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if target == "" {
		if err := os.WriteFile(path, []byte("another hand"), 0o755); err != nil {
			t.Fatal(err)
		}
	} else if err := os.Symlink(target, path); err != nil {
		t.Skip(err)
	}
	h.vars["PATH"] = bin + string(os.PathListSeparator) + h.vars["PATH"]
	return path
}

func TestASourceBuildLeavesAFleetOfTheInstalledHandAsItWas(t *testing.T) {
	fx := newAttemptFixture(t)
	fx.start()
	h, home := fx.h, fx.h.home
	worktree := h.worktree("t1-a1")
	scratch := filepath.Join(home, "scratch", "t1-a1", "test")
	if err := os.MkdirAll(scratch, 0o755); err != nil {
		t.Fatal(err)
	}
	asOldSchema(t, home, state.SchemaVersion-1)
	putPin(t, home, cli.Version, state.SchemaVersion-1)
	installed := onPath(t, h, "hand", "")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h.vars["HAND_HOME"] = ""
	h.cwd = scratch
	before := snapshotTree(t, home)

	if _, errOut, code := h.run("init"); code != 3 || !strings.Contains(errOut, "inside the fleet") {
		t.Fatalf("the test fleet: code=%d stderr=%q", code, errOut)
	}
	refused := func(args ...string) {
		t.Helper()
		_, errOut, code := h.run(args...)
		if code != 2 {
			t.Fatalf("%q: code=%d stderr=%q", args, code, errOut)
		}
		for _, want := range []string{"built from source", "nothing was changed", installed, self + " --home " + home + " orient"} {
			if !strings.Contains(errOut, want) {
				t.Fatalf("%q: stderr %q lacks %q", args, errOut, want)
			}
		}
	}
	refused("orient")
	refused("task", "list")
	refused("--home", "", "orient")
	refused("fleet", "adopt")
	refused("fleet", "move", "--yes", filepath.Join(t.TempDir(), "elsewhere"))
	refused("fleet", "unlock")
	if out, _, _ := h.run("doctor"); !strings.Contains(out, "build,fail") {
		t.Fatalf("doctor:\n%s", out)
	}
	h.cwd = home
	refused("init")
	h.cwd = worktree
	refused("report", "add", "--status", "done", "--text", "x")
	h.cwd, h.vars["HAND_HOME"] = t.TempDir(), home
	refused("orient")
	h.vars["HAND_HOME"] = ""
	assertTreeUnchanged(t, before, home)
	if got := userVersion(t, home); got != state.SchemaVersion-1 {
		t.Fatalf("a refused build migrated the database to schema %d", got)
	}

	h.cwd = scratch
	h.ok("--home", home, "orient")
	if got, p := userVersion(t, home), readPin(t, home); got != state.SchemaVersion || p.Schema != state.SchemaVersion {
		t.Fatalf("on purpose: schema=%d pin=%+v", got, p)
	}
	h.ok("orient")
	h.cwd = worktree
	h.ok("report", "add", "--status", "done", "--text", "x")

	h.cwd = scratch
	onPath(t, h, fileName(self), "")
	putPin(t, home, cli.Version, state.SchemaVersion)
	before = snapshotTree(t, home)
	refused("orient")
	assertTreeUnchanged(t, before, home)
}

func fileName(self string) string {
	return strings.TrimSuffix(filepath.Base(self), ".exe")
}

func TestTheBoardOfASourceBuildLeavesAFleetOfTheInstalledHandAsItWas(t *testing.T) {
	h, home, id := initMoveFleet(t)
	asOldSchema(t, home, state.SchemaVersion-1)
	putPin(t, home, cli.Version, state.SchemaVersion-1)
	onPath(t, h, "hand", "")
	before := snapshotTree(t, home)
	base, _ := startBoard(t, h, "127.0.0.1")
	res, err := http.Get(base + "/" + id + "/proof?nonce=x")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode == http.StatusOK || !strings.Contains(string(body), "built from source") {
		t.Fatalf("status %d: %s", res.StatusCode, body)
	}
	assertOnlyReadSidecars(t, before, home)
}

func TestTheHandsThatStillOpenAnOlderFleet(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		channel string
		setup   func(*testing.T, *harness)
	}{
		"the only hand":    {"source", func(*testing.T, *harness) {}},
		"the hand on PATH": {"source", func(t *testing.T, h *harness) { onPath(t, h, "hand", self) }},
		"on PATH under its own name": {"source", func(t *testing.T, h *harness) {
			onPath(t, h, "hand", "")
			onPath(t, h, fileName(self), self)
		}},
		"a stable release on update": {"stable", func(t *testing.T, h *harness) { onPath(t, h, "hand", "") }},
		"an edge release on update":  {"edge", func(t *testing.T, h *harness) { onPath(t, h, "hand", "") }},
	} {
		t.Run(name, func(t *testing.T) {
			asChannel(t, tc.channel)
			h, home, _ := initMoveFleet(t)
			asOldSchema(t, home, state.SchemaVersion-1)
			putPin(t, home, cli.Version, state.SchemaVersion-1)
			tc.setup(t, h)
			h.ok("init")
			if got := userVersion(t, home); got != state.SchemaVersion {
				t.Fatalf("schema = %d", got)
			}
		})
	}
}

func TestASourceBuildKeepsTheFleetsItMadeBesideAnInstalledHand(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	onPath(t, h, "hand", "")
	moved := filepath.Join(filepath.Dir(home), "moved")
	if err := os.Rename(home, moved); err != nil {
		t.Fatal(err)
	}
	h.home, h.cwd, h.vars["HAND_HOME"] = moved, moved, ""
	h.ok("init")
	h.ok("orient")
	fresh := filepath.Join(filepath.Dir(home), "fresh")
	h.ok("init", fresh)
	h.cwd = fresh
	h.ok("orient")
}

func TestTheRefusalOfASourceBuildQuotesAFleetFolderTheShellWouldChange(t *testing.T) {
	h, home, _ := initMoveFleet(t)
	fleets := []string{"fleet one", "a$b"}
	if os.PathSeparator == '/' {
		fleets = append(fleets, `a\b`, "C#")
	}
	for i, name := range fleets {
		fleets[i] = filepath.Join(filepath.Dir(home), name)
		h.ok("init", fleets[i])
		putPin(t, fleets[i], cli.Version, state.SchemaVersion)
	}
	onPath(t, h, "hand", "")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h.vars["HAND_HOME"] = ""
	for _, dir := range fleets {
		h.cwd = dir
		want := self + " --home '" + dir + "' orient"
		if _, errOut, code := h.run("orient"); code != 2 || !strings.Contains(errOut, want) {
			t.Fatalf("code=%d stderr %q lacks %q", code, errOut, want)
		}
	}
}
