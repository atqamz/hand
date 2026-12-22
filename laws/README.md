# laws

A Bend model of the task, attempt and report rules behind `closable`, three laws about it, and a Go test that keeps the model equal to `internal/state`. Bend proves the laws about the model, not about the Go code; `TestBendModelConformance` is what ties the two.

- `model.bend`: the state (task, newest attempt, newest report with its status `progress`, `done` or `stuck`, whether that report came from an attempt, whether the newest report is unread, whether an older one is unread), the eleven operations and `closable`. `SReport` is a supervisor report on a task that never had an attempt (`AddTaskReport`): it only sets the unread flags, and on a task with an attempt it changes nothing, as the store refuses it. The conformance test drives it as `sdone`, `sprog` and `sstuck`.
- `LAWS.bend`: `live_only_on_active`, `closable_needs_attempt` (a report with no attempt never makes a task closable) and `closable_reachable` (the model is not vacuous).
- `PROOF.bend`: the proof, in the shape of the upstream `app_win_is_bug_2d` demo. The two large matches are generated: `python3 -I laws/gen.py` rewrites them in place after a change to the state or the operations. Do not edit them by hand.
- `oracle.bend`: replays operation names given as arguments and prints `<status> live=<0|1> closable=<0|1>`.

Run, from the repository root:

```sh
python3 -I laws/gen.py && git diff --exit-code laws/PROOF.bend
BEND_NO_TELEMETRY=1 bend laws/PROOF.bend --check-only
bend laws/oracle.bend -o "$TMPDIR/oracle"
BEND_ORACLE="$TMPDIR/oracle" go test ./internal/state -run TestBendModelConformance
```

The `--check-only` run must print the line `ALL PROOFS CHECK`.

The `[CI] Laws` job of `check.yaml` runs these and a grep for a bare `case Red:` on a change to `laws/**`, `internal/state/closable.go`, `task.go`, `attempt.go`, `report.go`, `modelconf_test.go`, `go.mod` or `check.yaml`; it pins Bend 2.0.40 by sha256.

Never run plain `bend laws/PROOF.bend`: it runs `main`. `--verdict` needs Lean and is not used. A change to `model.bend` or `LAWS.bend` comes with a re-run of all of them.

In a Bend file always write a qualified braced pattern, `case C.Red{}:`. A bare `case Red:` is a catch-all binder, so a false law can read as proven (upstream issue 1328).
