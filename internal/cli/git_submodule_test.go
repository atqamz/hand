package cli_test

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atqamz/hand/internal/cli"
	"github.com/atqamz/hand/internal/state"
)

func TestCleanRunsNothingASubmoduleSets(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		work    func(t *testing.T, sub string)
		refused string
		kept    string
		listed  string
	}{
		"nothing to commit": {
			work:    func(*testing.T, string) {},
			refused: "holds a git repository of its own, which would be deleted with its commits: sub/.git;",
			kept:    "it holds a git repository of its own: sub/.git",
			listed:  "?? sub/.git",
		},
		"uncommitted work": {
			work: func(t *testing.T, sub string) {
				if err := os.WriteFile(filepath.Join(sub, "new"), []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			refused: "holds a git repository of its own, which would be deleted with its commits: sub/.git;",
			kept:    "it holds a git repository of its own: sub/.git",
			listed:  "?? sub/.git",
		},
		"a commit the worktree does not record": {
			work: func(t *testing.T, sub string) {
				gitIn(t, sub, "commit", "-q", "--allow-empty", "-m", "more")
			},
			refused: "has uncommitted changes;",
			kept:    "it has uncommitted changes",
			listed:  " M sub|?? sub/.git",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newAttemptFixture(t)
			command, log := markerCommand(t)
			fx.start()
			fx.h.ok("attempt", "stop", "a1")
			wt := fx.h.worktree("t1-a1")
			sub := filepath.Join(wt, "sub")
			gitIn(t, wt, "init", "-q", sub)
			for file, content := range map[string]string{
				filepath.Join(sub, "g"):              "x\n",
				filepath.Join(sub, ".gitattributes"): "g filter=y\n",
				filepath.Join(wt, ".gitmodules"):     "[submodule \"sub\"]\n\tpath = sub\n\turl = ./sub\n\tignore = none\n",
			} {
				if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			gitIn(t, sub, "add", ".")
			gitIn(t, sub, "commit", "-q", "-m", "sub")
			gitIn(t, wt, "add", "sub", ".gitmodules")
			gitIn(t, wt, "commit", "-q", "-m", "submodule")
			row.work(t, sub)
			gitIn(t, sub, "config", "filter.y.clean", command)
			gitIn(t, sub, "config", "hook.x.command", command)
			gitIn(t, sub, "config", "hook.x.event", "post-index-change")
			if err := os.Chtimes(filepath.Join(sub, "g"), time.Unix(0, 0), time.Unix(0, 0)); err != nil {
				t.Fatal(err)
			}

			_, errOut, code := fx.h.run("attempt", "clean", "a1")
			nothingRan(t, log)
			if code == 0 || !strings.Contains(errOut, row.refused) {
				t.Fatalf("clean: code=%d stderr=%q", code, errOut)
			}
			st, err := state.Open(filepath.Join(fx.h.home, "hand.db"), fx.h.clock)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			_, dirty := cli.CleanHooks(fx.h.env(io.Discard, io.Discard), fx.h.home, "", st)
			lines, err := dirty(t.Context(), 1)
			nothingRan(t, log)
			if err != nil || strings.Join(lines, "|") != row.listed {
				t.Fatalf("dirty list = %q, %v", lines, err)
			}
			fx.h.advance(8 * day)
			stop := startWatch(t, fx, "--every", "20ms")
			eventually(t, func() bool { return strings.Contains(retentionEvents(t, fx), "a1") })
			stop()
			nothingRan(t, log)
			mustExist(t, wt, true)
			if events := retentionEvents(t, fx); !strings.Contains(events, row.kept) {
				t.Fatalf("watcher = %q", events)
			}
			if out := fx.h.ok("attempt", "clean", "--discard", "a1"); !strings.Contains(out, "removed: ") {
				t.Fatalf("clean --discard = %q", out)
			}
			nothingRan(t, log)
		})
	}
}

func TestAStartFetchesNothingInASubmodule(t *testing.T) {
	t.Parallel()
	fx := newAttemptFixture(t)
	command, log := markerCommand(t)
	source := filepath.ToSlash(gitRepo(t))
	gitIn(t, fx.repo, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", source, "sub")
	gitIn(t, fx.repo, "commit", "-q", "-m", "submodule")
	gitIn(t, fx.repo, "push", "-q", "origin", "main")
	gitIn(t, fx.repo, "config", "fetch.recurseSubmodules", "yes")
	gitIn(t, filepath.Join(fx.repo, "sub"), "config", "remote.origin.uploadpack", command)

	out := fx.start()
	nothingRan(t, log)
	if strings.Contains(out, "warning:") {
		t.Fatalf("start = %q", out)
	}
}
