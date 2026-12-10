package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atqamz/hand/internal/state"
	"github.com/atqamz/hand/internal/toon"
)

func seedReusableReport(t *testing.T, h *harness, project, title, body string) (state.Task, state.Report) {
	t.Helper()
	st, err := state.Open(filepath.Join(h.home, "hand.db"), h.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	task, err := st.AddTask(ctx, project, title, "")
	if err != nil {
		t.Fatal(err)
	}
	report, err := st.AddTaskReport(ctx, task.ID, state.ReportProgress, body)
	if err != nil {
		t.Fatal(err)
	}
	return task, report
}

func TestProjectScriptsListsFieldsAndState(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	repo := t.TempDir()
	script := filepath.Join(repo, "scripts", "shots.sh")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	absent := filepath.Join(repo, "scripts", "gone.sh")
	worktree := filepath.Join(h.vars["SECONDHAND_HOME"], "worktrees", "fab28ae721878", "t1-a1", "scripts", "x.sh")
	h.ok("project", "add", "app", repo)
	task, report := seedReusableReport(t, h, "app", "Shots", strings.Join([]string{
		"Done.",
		"Reusable: " + script + " — screenshot the board at 1280 wide",
		"Reusable: " + absent + " — gone",
		"Reusable: " + worktree + " — worktree",
	}, "\n"))
	out := h.ok("project", "scripts", "app")
	if !strings.Contains(out, "scripts[3]{project,path,usage,task,report,state}:") {
		t.Fatalf("header missing from %q", out)
	}
	taskRef, reportRef := state.TaskRef(task.ID), state.ReportRef(report.ID)
	for _, want := range []string{
		"app," + toon.Value(script) + ",screenshot the board at 1280 wide," + taskRef + "," + reportRef + ",file",
		"app," + toon.Value(absent) + ",gone," + taskRef + "," + reportRef + ",missing",
		"app," + toon.Value(worktree) + ",worktree," + taskRef + "," + reportRef + ",worktree",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestProjectScriptsBareListsEveryProject(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	appRepo, webRepo := t.TempDir(), t.TempDir()
	appScript := filepath.Join(appRepo, "shots.sh")
	webScript := filepath.Join(webRepo, "deploy.sh")
	for _, file := range []string{appScript, webScript} {
		if err := os.WriteFile(file, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h.ok("project", "add", "app", appRepo)
	h.ok("project", "add", "web", webRepo)
	appTask, appReport := seedReusableReport(t, h, "app", "App", "Reusable: "+appScript+" — shots")
	webTask, webReport := seedReusableReport(t, h, "web", "Web", "Reusable: "+webScript+" — deploy")
	out := h.ok("project", "scripts")
	if !strings.Contains(out, "scripts[2]{project,path,usage,task,report,state}:") {
		t.Fatalf("header missing from %q", out)
	}
	if !strings.Contains(out, "app,"+toon.Value(appScript)+",shots,"+state.TaskRef(appTask.ID)+","+state.ReportRef(appReport.ID)+",file") ||
		!strings.Contains(out, "web,"+toon.Value(webScript)+",deploy,"+state.TaskRef(webTask.ID)+","+state.ReportRef(webReport.ID)+",file") {
		t.Fatalf("bare output = %q", out)
	}
	if strings.Index(out, "app,"+toon.Value(appScript)) > strings.Index(out, "web,"+toon.Value(webScript)) {
		t.Errorf("projects are not sorted: %q", out)
	}
}

func TestProjectScriptsRefusesAnUnknownProject(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	h.ok("project", "add", "app", t.TempDir())
	out, errOut, code := h.run("project", "scripts", "nope")
	if code != 3 || !strings.Contains(errOut, "not found: project nope; known projects: app") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestProjectScriptsRefusesAnEmptyName(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	h.ok("project", "add", "app", t.TempDir())
	out, errOut, code := h.run("project", "scripts", "")
	if code != 2 || !strings.Contains(errOut, "project scripts: the project name is empty") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestProjectScriptsSaysWhenThereAreNone(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.ok("init")
	h.ok("project", "add", "app", t.TempDir())
	if out := h.ok("project", "scripts", "app"); !strings.Contains(out, "scripts: no reusable scripts") {
		t.Fatalf("empty output = %q", out)
	}
}
