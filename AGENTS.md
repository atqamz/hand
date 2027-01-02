# Hand

Hand is a Go command line tool, an API host (the Board) and two clients (a desktop window and an Android app). It lets one operator run a crew of coding agents through one supervisor. Its texts and commands are used by agents on several harnesses, so a change to a command, a state or a printed line is a change to an interface.

## Read before a change

A new feature or a change of behaviour: `docs/spec.md`, from "Core" to the end of "Non-goals", and "Skills" for `hand skills` or reusable scripts. It says what Hand is and what it will not become.

| You change | Read first |
|---|---|
| `internal/desktop`, `cmd/hand-desktop`, `docs/tokens.json` | `docs/desktop.md` |
| `android/` | `android/AGENTS.md`; for a protocol change also `android/CONTRACT.md` |
| `iroh/`, `iroh.yaml`, `internal/sidecar`, `internal/board/peer.go` | `docs/packaging.md`, "`iroh/` and the sidecar" |
| What `hand update`, `hand uninstall`, an installer or the setup wizard places or removes; the desktop rows of `hand doctor`; the desktop step of `hand update`; any release asset name or stamp; `packaging/`, `.github/windows/`, `internal/launcher`, `internal/uninstall`, `internal/desktopasset` | `docs/packaging.md` |
| `laws/`, another `laws` path of `.github/scripts/detect-changes.sh`, or a transition `internal/state/closable.go` reads | `laws/README.md`, and run its commands |
| A Board route or its answer | `docs/api.md` and `docs/board.md` |
| A row of `hand doctor`, what `hand update` reports, a Board route or its answer | `docs/dogfood/README.md`; change the assertions of `.github/e2e` and `internal/e2eapi` too: they drive a release build on three systems |
| `skills/`, the report footer, a wake message or the output of `hand orient` | "Texts that agents read" below |

`docs/vocabulary.md` defines every term, state, wake kind and ref. It is 260 KB: search it with `rg`, and update it when one of them changes.

## Layout

- `main.go`, `internal/cli`: the `hand` command. `internal/orient`: what `hand orient` prints.
- `internal/state`: the SQLite store, its transitions, events and wake rules.
- `internal/harness`: how each agent CLI starts. `internal/transcript`: how its session is read.
- `internal/luvus`, `internal/sidecar`: the only ways to the Luvus runtime and to `hand-iroh`.
- `internal/board`: the API host. `internal/desktop`: the window. `iroh/`: the Rust sidecar.
- `android/`: the Companion app, native Jetpack Compose screens over a Rust core, Android only.
- `www/`: the site, built from the docs that `www/docs.txt` lists. Add a doc there to publish it.
- `.gitignore` ignores everything and then allows paths. A new top-level file or folder needs a line there, or `git status` never shows it.

## Rules

- A new feature lands in `/api/v1` first. The Board has no web pages and gets none; Desktop and the Android app are its clients.
- Every state change goes through `internal/state`, in one transaction that also appends an event. Three rows have none: `alert` (the change it announces has its own event), a `runner.last_seen` refresh (a runner that reconnects in the state it already has, as in `SetRunnerState`) and `usage` (the token sum saved when a run ends; the Board cursor hashes its rows).
- Output is TOON through `internal/toon`. Keep `hand orient` within its byte budget.
- Standard library first. The only modules are `modernc.org/sqlite`, `golang.org/x/sys` (macOS process start times) and `github.com/egoist/mygo` (the desktop window, cgo-free). MyGo is pinned at v0.7.4 and Dependabot ignores it.
- `hand-iroh` runs only through `internal/sidecar`: found next to `hand`, then on `PATH`, version-checked, with an empty environment and a stdin pipe that Hand closes to stop it. Its version is pinned in `internal/sidecar` and in `iroh/Cargo.toml`: change both together.
- Luvus is reached only through `internal/luvus`: UHP over its socket or named pipe, a read of `server.pid`, and the commands `luvus server start`, `luvus --version`, `luvus session list --json` and `luvus attach` or `session attach`. Never call `luvus worktree`, `task`, `pane send` or `server restart --all`.
- A fleet home is any folder that holds `hand.db`. `~/.secondhand` (`$SECONDHAND_HOME`) holds `index/<id>`, one bookmark per fleet home, written temp+rename, and `worktrees/<id>/`. Each fleet home records its known homes in `fleet.home`.
- `hand update` resolves `/releases/latest`, so every `android-v*` release is created with `--latest=false`.
- Write no code comments, except lines a tool reads: shebangs, linter, compiler and build directives. Existing comments stay as they are.

## Checks

Run before you commit:

```sh
gofmt -l .
go vet ./...
go test -race ./...
```

`iroh/`: `cargo fmt --check`, `cargo clippy --locked --all-targets -- -D warnings` and `cargo test --locked`, inside `iroh/`. `android/`: the commands in `android/AGENTS.md`.

`internal/cifilter` checks `.github/scripts/detect-changes.sh` against the file paths it can derive from `check.yaml` and what that runs; it does not see Go imports or paths built at run time. It runs in `go test ./...` and `[Android] Lint`. When it fails, add the file to the named output's case, or reword the string if the job does not read it.

On a pull request, `[Windows] Test` and `[Windows] Test CLI` run only when it changes a file of the `system` case in that script, and every macOS job only when it changes macOS code, which the `macos` cases of that script define; `[Linux] Test` runs `go vet` for both systems. Every run of `main` runs the test jobs of both systems, so a fault of one system can first show there. On `main` a newer push ends `[MacOS] Test`, `[MacOS] Test CLI` and the Companion macOS Build and Window jobs of an older run and nothing else, so check macOS on the newest commit.

## Tests

- Tests set `SECONDHAND_HOME` to a temporary folder and never touch the real one or a live Board.
- A worker's temp folder is inside a fleet home, and CI's Linux jobs run every package but `internal/cli` in such a folder. A package that fails only there ends `TestMain` with `os.Exit(testtmp.Run(m))` (`internal/testtmp`).
- A new test names in the pull request the regression it catches. Without one, there is no test. Add a row to an existing table before a function, and keep a `_test.go` file under 64 KB.
- Pick the form in this order: CLI behaviour through `newHarness`; a `testing.F` fuzz or property test for a parser or a state rule; a table across harnesses or states. A new property-testing module needs a pull request that argues why `testing.F` is not enough and edits the module list above.
- No test proves that a removed thing stays removed. No test asserts the words of source or documentation prose, except the safety rules in the installed fleet texts, which one table test pins. A parity test between two artifacts that must agree (token files, JSON vectors, API docs, commands that a text names) and an import-boundary check are allowed.
- No `time.Sleep` to wait for another goroutine or process: poll with `eventually`.
- In `internal/cli`, call `t.Parallel()` first unless the test touches process-wide state (`t.Setenv`, `t.Chdir`, a `cli.*` hook or timing variable, assigned or passed by pointer to a helper such as `setWait`, or a luvus binary that `luvus pin` or `hand init` copies and runs) or flakes under load even without shared state (a watcher, the supervisor, the inbox, gc, an attempt lock, an assert on elapsed time). Write a test executable with `fakebin.WriteExecutable`, or a concurrent fork fails with "text file busy".
- To delete a test, answer in the pull request: what behaviour does it protect, what regression makes it fail, where else is that covered, and does it exist only as a test seam?

## Texts that agents read

`skills/` holds the files `hand init` writes: `bootstrap.md` becomes a fleet's `AGENTS.md`, and `secondhand/` is its supervisor skill. The report footer is in `internal/cli/report.go`. What an agent loads of them is sent again on each later turn.

- State a rule once, in the text that is always loaded if it must hold after a context cut, otherwise in the skill. A rare case goes in `skills/secondhand/references/`, one level deep, named by a line in `SKILL.md`.
- Write for every harness Hand starts: no feature, file or tool name that only one vendor has, unless the line says which harness it is for.
- Write a command as `` `hand …` ``: Hand replaces the name with the binary's own.
- Say why when a rule guards against something an agent cannot see.

## Issues and pull requests

- An issue has exactly one of the labels `bug`, `enhancement` or `documentation`, and the `area:` and `platform:` labels that its body names.
- On a pull request the labeler sets the labels from the changed paths: never add them by hand. When a pull request closes an issue, copy the pull request's `area:` and `platform:` labels to the issue.
