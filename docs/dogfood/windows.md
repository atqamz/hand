# Windows checks

Windows 10 or 11, amd64, in an account without admin rights. The shell is PowerShell, 5.1 or 7; Git Bash appears only where a check says so. Read [`README.md`](README.md) for the safety rules and the result format, and your entry point ([`human.md`](human.md) or [`agent.md`](agent.md)) for how to run and report.

Nobody has run these commands on a real Windows machine before the first dogfood run. A command marked `unverified` may be wrong. A command that fails for a reason that is not Hand is a guide bug: file it as `<ID>: guide command fails`.

CI runs the real `claude.exe` and `codex.exe` against a mock model on Windows ([End-to-end tests](../e2e.md)): the trust screens, keys after a process scan, the 15 KB briefing, a worker's report, and the refusal of a `codex.cmd`. `W1`, `W3`, `W4a` and `W4b` still matter for a real login, a real model, a user profile with a space or a non-ASCII letter, and Windows Terminal.

In each check, **Run** says whether an agent can run it to the end (`agent`) or it ends in a question that only a person at the screen can answer (`needs human`). **Real sessions** counts the Claude Code sessions it starts on your account.

## Two runs: with and without Git Bash

Run the checks twice, and file two run issues.

- **Run A, with Git for Windows.** Git for Windows is installed, so Git Bash (`bash.exe`) exists. Add `with Git for Windows` after the OS version in the run issue title.
- **Run B, without Git Bash.** No Git for Windows: `git.exe` comes from another place, and there is no Git Bash. Add `no Git Bash` after the OS version. See `W0` for how. If you cannot get a `git.exe` without Git Bash, skip run B with that reason.

Which checks differ:

| Check | Run A | Run B |
|---|---|---|
| `W0`, `W1`, `W4a`, `W4b`, `W4c`, `W8`, `W9`, `W11`, `W14` | run | run again: Claude Code may behave differently when there is no Git Bash, and that is a finding |
| `W3` | both halves: the report from PowerShell and from Git Bash | only the PowerShell half; skip the Git Bash half, with the reason |
| `W2`, `W5`, `W6`, `W7`, `W10`, `W12`, `W13` | run | skip with `covered by run A`: they do not depend on Git Bash |

## Checks

The order is by risk, riskiest first. `W0` comes first because every other check needs it.

| ID | Check | Proves, in the Platform support table | Run | Real sessions |
|---|---|---|---|---|
| W0 | Install and the temporary home | Install script; `hand init` and the Luvus pin; Download the tested Luvus | agent, then needs human | 0 |
| W1 | The supervisor starts under the pseudo console, and Hand accepts the trust screen | Start claude, and accept its trust screen; Luvus server, panes and events | agent | 1 |
| W2 | **Start** on the board runs the supervisor | Luvus server, panes and events | needs human | 1 |
| W3 | A worker reports, from PowerShell and Git Bash, and the supervisor wakes | A worker reports through the footer | agent | 1 |
| W4a | codex (the standalone `codex.exe`), agy and opencode start | Start codex or agy; Start opencode; Keys reach an agent whose program has an extension; Accept Codex's trust screens for its own worktree and project | agent, per harness | 1 each, 2 for codex |
| W4b | A codex found only as a `.cmd` shim is refused | Hand refuses a harness found only as a `.cmd` or `.bat` | agent | 0 |
| W4c | A long, awkward brief reaches codex whole, and a brief over its budget is refused | A prompt reaches the harness byte for byte when it fits both limits, and Hand refuses one that does not | agent | 1 |
| W5 | `hand update` renames the running `hand.exe` | `hand update` | agent, then needs human | 0 |
| W6 | `hand open` starts the board, and no console window flashes | `hand open` starts the board and opens the window | needs human | 0 |
| W7 | `hand attach supervisor` in Windows Terminal | `hand attach` | needs human | 0 |
| W8 | Stop and clean a worker that has a child process | Stop a worker | agent | 1 |
| W9 | A worker commits in a worktree with paths over 260 characters | Paths over 260 characters | agent | 1 |
| W10 | The Startup shortcut starts the board after a logon | Start the board at login | agent, then needs human | 0 (a resume) |
| W11 | A folder name with a space and a non-ASCII letter | (the open item on user profile folders in `docs/install.md`) | agent | 1 |
| W12 | The toast recipe shows a toast | Desktop notifications | needs human | 0 |
| W13 | The ssh note: the `ssh-agent` service | (the note on signing and ssh in `docs/install.md`) | agent | 0 |
| W14 | The watcher starts a killed Luvus server again | The watcher starts a killed Luvus server again | agent | 0 |
| WD1 | The wizard downloads and starts as a user meets it | Each release and the `edge` release carry `Hand-Setup-VERSION-x64.exe` | needs human | 0 |
| WD2 | The wizard installs with its defaults | Each release and the `edge` release carry `Hand-Setup-VERSION-x64.exe` | needs human | 0 |
| WD3 | The installed files, the `PATH` entry and `hand doctor` | `hand update` keeps a launcher entry for the window in step with it | agent, then needs human | 0 |
| WD4 | First launch of the window | `hand-desktop` opens a real window | needs human | 0 |
| WD5 | The Start Menu shortcut, and a second start | `hand update` keeps a launcher entry for the window in step with it; the single-instance lock (`hand-desktop --open LINK` is not exercised) | needs human | 0 |
| WD6 | The window starts the Board for a new fleet | `hand-desktop` over a running board | needs human | 0 |
| WD7 | Narrow layout, dark theme and scale | `hand-desktop` opens a real window | needs human | 0 |
| WD8 | A message from the composer | `hand-desktop` over a running board | needs human | 0 |
| WD9 | `hand update` with the window open | `hand update`; The release carries `hand-desktop` | agent, then needs human | 0 |
| WD10 | `hand uninstall --dry-run` and the real one on a script install | `hand uninstall` | agent, then needs human | 0 |
| WD11 | Uninstall of the wizard install from Settings | Each release and the `edge` release carry `Hand-Setup-VERSION-x64.exe` | needs human | 0 |

The checks hand the supervisor on to each other, and each says whether the supervisor must be running or stopped. A supervisor that runs spends nothing while it is idle.

## W0: Install and the temporary home

- **Proves:** the Install script row, the `hand init` and the Luvus pin row, and the Download the tested Luvus row.
- **Run:** agent, then needs human (one question).
- **Real sessions:** 0.
- **Preconditions:** Windows 10 or 11 amd64, no admin rights. `git`. In run B, a `git.exe` without Git Bash. Best: no `luvus.exe` on `PATH`, so that `hand init` has to download it (step 2 shows whether there is one).

Steps:

**1.** Record the versions for the run issue:

```powershell
$PSVersionTable.PSVersion.ToString(); (Get-CimInstance Win32_OperatingSystem).Caption; [Environment]::OSVersion.VersionString; $env:PROCESSOR_ARCHITECTURE
git --version; claude --version
```

**2.** Make the temporary folder. Run B also needs MinGit: see step 4.

```powershell
$D = Join-Path $env:TEMP ('hd-' + [guid]::NewGuid().ToString('N').Substring(0, 6))
New-Item -ItemType Directory -Path "$D\bin", "$D\fleet", "$D\repo", "$D\evidence" | Out-Null
$env:SECONDHAND_HOME = "$D\home"; $env:LUVUS_HOME = "$D\luvus"
Get-Command luvus -All -ErrorAction SilentlyContinue | Select-Object Source
```

The last command should print nothing. If it prints a path, `hand init` will pin that copy instead of downloading one, and the download is not tested: write `download not tested, luvus.exe on PATH` in the run issue, and go on. Do not change your `PATH` to hide it, because its folder may also hold tools that you need.

**3.** Write the environment file, and load it. Load it again at the start of every new shell. `Redact` removes your names, `Toon` turns a value that `hand` prints as a quoted TOON string back into plain text, and `Ev ID` redacts and saves what a command prints to `$D\evidence\ID.txt`:

```powershell
@"
`$D = '$D'
`$env:SECONDHAND_HOME = "`$D\home"
`$env:LUVUS_HOME = "`$D\luvus"
`$env:Path = "`$D\bin;`$env:Path"
if (Test-Path "`$D\vars.ps1") { . "`$D\vars.ps1" }
function Redact { process { ("`$_" -replace [regex]::Escape(`$env:USERPROFILE), '<home>' -replace [regex]::Escape(`$env:USERNAME), '<user>' -replace [regex]::Escape(`$env:COMPUTERNAME), '<machine>' -replace 'token=[A-Za-z0-9._~-]+', 'token=<token>' -replace 'gh[pousr]_[A-Za-z0-9]{20,}', '<token>') } }
function Toon([string]`$v) { if (`$v.Length -ge 2 -and `$v.StartsWith('"') -and `$v.EndsWith('"')) { `$v.Substring(1, `$v.Length - 2) -replace '\\([\\"])', '`$1' } else { `$v } }
function Ev([string]`$Id) { `$input | Redact | Tee-Object -FilePath "`$D\evidence\`$Id.txt" -Append }
function Find-Ping { Get-CimInstance Win32_Process -Filter "Name = 'ping.exe'" | Where-Object { `$_.CommandLine -like '*-n 1234*' } | Select-Object ProcessId, ParentProcessId }
"@ | Set-Content -Path "$D\env.ps1"
. "$D\env.ps1"
```

A user name that is a common word also changes that word in the output: read the redacted text before you post it.

Many agent harnesses start a new shell for every command, so a value that a step sets (`$t`, `$a`, `$cur`, `$wt`, `$deep`) is also appended to `$D\vars.ps1`, which `env.ps1` loads. Start every block, and every Evidence command, with `. "$D\env.ps1"; Set-Location "$D\fleet"`.

`hand` prints a Windows path as a quoted TOON string with doubled backslashes (`worktree: "C:\\Users\\me\\t1-a1"`), because every such path has a colon. A path without a colon, such as a `\\server\share` one, is printed as it is. Pass every path that you capture from `hand` through `Toon`; ids and numbers need nothing.

**4.** **Run B only:** take Git Bash out of every shell that loads `env.ps1`. Unzip a MinGit 64-bit zip (not the busybox one; it comes from the Git for Windows project's release page) into `$D\mingit`, then (`unverified`: it assumes that MinGit has no `bash.exe`):

```powershell
Add-Content "$D\env.ps1" @"
`$env:Path = ((`$env:Path.Split(';') | Where-Object { `$_ -notmatch '\\Git\\(cmd|bin|usr\\bin|mingw64\\bin)\\?$' }) -join ';')
`$env:Path = "`$D\mingit\cmd;`$env:Path"
Remove-Item Env:CLAUDE_CODE_GIT_BASH_PATH -ErrorAction SilentlyContinue
"@
. "$D\env.ps1"
(Get-Command git).Source
Get-Command bash -All -ErrorAction SilentlyContinue | Select-Object Source
```

`git` must be under `$D\mingit`, and `bash` must print nothing, or only `C:\Windows\System32\bash.exe`, which is WSL's and not Git Bash.

**5.** Install the latest release into the folder. `install.ps1` also adds that folder to your user `PATH` for good: the Teardown removes it. Put the folder first in this shell, so that this copy is the one that runs:

```powershell
$env:HAND_INSTALL_DIR = "$D\bin"
irm https://raw.githubusercontent.com/atqamz/hand/main/install.ps1 | iex
Remove-Item Env:HAND_INSTALL_DIR
$env:Path = "$D\bin;$env:Path"
(Get-Command hand).Source; hand version
```

**6.** Make the throw-away repository. Its local git settings keep your signing configuration out of it:

```powershell
git init -q -b main "$D\repo"
git -C "$D\repo" config user.name dogfood
git -C "$D\repo" config user.email dogfood@example.invalid
git -C "$D\repo" config commit.gpgsign false
Set-Content -Path "$D\repo\README.md" -Value hello
git -C "$D\repo" add README.md
git -C "$D\repo" commit -q -m init
```

**7.** Make the fleet, register the repository, and take the backup of `hand.db`. The workers below start with the cheapest model and effort, `--harness claude --model haiku --effort low`; change `haiku` if `hand models claude` does not list it for you:

```powershell
Set-Location "$D\fleet"
hand init
hand project add demo "$D\repo"
Copy-Item "$D\fleet\hand.db" "$D\hand.db.backup"
hand models claude | Select-Object -First 3
$fid = (Get-ChildItem "$env:SECONDHAND_HOME\index").Name
$luvus = (Toon (hand luvus show | Select-String '^pin: (.*)$').Matches[0].Groups[1].Value) -replace '^\S+ '
Add-Content "$D\env.ps1" "`$fid = '$fid'`n`$luvus = '$luvus'"
. "$D\env.ps1"; hand fleet list
```

**8.** Ask the owner: *While you ran `install.ps1` and `hand`, did SmartScreen, Defender or Windows Security show any prompt, warning or notification about `hand.exe` or `luvus.exe`?* (yes or no, and its text).

Expected:
- the install prints `installed hand version: 0.11.0 to ...\bin\hand.exe` (the version can be newer), and `(Get-Command hand).Source` is that path;
- `hand init` prints `created: true` and a `luvus:` line. With no `luvus.exe` on `PATH` it reads `"downloaded and pinned 0.15.0 (...)"`, and the pinned file is under `$D\home\luvus`; with one on `PATH` it reads `"pinned VERSION (...)"`, where VERSION is the version of that `luvus.exe`. Both are quoted, with doubled backslashes;
- `hand fleet list` shows exactly one fleet, whose home is under the temporary folder, with state `ok`;
- `hand models claude` shows a `claude,haiku` row;
- the answer is no.

Evidence: `& { hand version; hand fleet list; hand luvus show } 2>&1 | Ev W0`, and the answer.

If it fails: file it with the failing step and its output. If `W0` fails, stop: the other checks need it.

## W1: The supervisor starts under the pseudo console, and Hand accepts the trust screen

- **Proves:** the Start claude, and accept its trust screen row, and the Luvus server, panes and events row, over a named pipe.
- **Run:** agent.
- **Real sessions:** 1 (the supervisor).
- **Preconditions:** `W0` passed. `claude` is installed and logged in; otherwise skip `W1` to `W3`, `W8`, `W9`, `W11` and `W14`. No supervisor runs.

Steps:

**1.** Start it, and give it half a minute:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand supervisor start --harness claude --model haiku --effort low
Start-Sleep -Seconds 30
hand supervisor show
hand orient | Select-Object -First 5
hand luvus show
Get-ChildItem "$env:LUVUS_HOME\sessions\secondhand-$fid"
& $luvus session list --json
```

Expected:
- `hand supervisor start` prints `supervisor: s1`, `status: running` and `trust: accepted` (`trust: not asked` is also fine if Claude Code did not ask), and no `prompt:` line, which only an opencode start prints;
- `hand supervisor show` prints an `agent:` of `idle`, `working` or `done`, never `blocked`;
- `hand orient` prints `supervisor: s1 claude haiku low running` and `watch: running`;
- `hand luvus show` prints `match: yes`;
- `luvus session list --json` lists `secondhand-<fleet id>` with `"transport": "windows_named_pipe"` and `"running": true`. The session folder may not be under `$env:LUVUS_HOME`: `LUVUS_HOME` on Windows is `unverified`, and then the Teardown must stop the session by name.

Leave the supervisor running for `W3`.

Evidence: `& { hand supervisor show; hand orient | Select-Object -First 5; hand luvus show; & $luvus session list --json } 2>&1 | Ev W1`.

If it fails: file the output above and the start command's output. If `status` is not `running`, or `trust` is `not pressed`, add `hand supervisor show`. If it is run B, say whether Claude Code started at all, and its message.

## W2: **Start** on the board runs the supervisor

- **Proves:** the Luvus server, panes and events row, through the board.
- **Run:** needs human.
- **Real sessions:** 1 (the supervisor).
- **Preconditions:** `W0` passed. Run A only.

Steps:

**1.** Stop the supervisor that `W1` left, and start a board for this home. If something already listens on port 7777 (probably your real board), start this one on another port; do not stop yours:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand supervisor stop
if (Get-NetTCPConnection -LocalPort 7777 -State Listen -ErrorAction SilentlyContinue) { Start-Process -FilePath (Get-Command hand).Source -ArgumentList 'board', '--addr', '127.0.0.1:7790' -WindowStyle Hidden -RedirectStandardOutput "$D\board.out" -RedirectStandardError "$D\board.err"; Start-Sleep -Seconds 3 }
hand open
```

The last command opens the Hand window at this fleet's page. No check here prints a pairing code or link, so never put a token into an issue.

**2.** Ask the owner to press **Start new, same as** the ref of the supervisor stopped in step 1 (the window offers it for a stopped supervisor), which starts it with the harness, model and effort of `W1`. Then ask: *Within one minute, did the page show the supervisor as running, with no error banner?* (yes or no).

**3.** Check from the shell:

```powershell
Start-Sleep -Seconds 20; hand supervisor show; hand orient | Select-Object -First 5
```

Expected: the answer is yes, `hand supervisor show` prints `status: running` and an `agent:` that is not `blocked`, and `hand orient` prints `supervisor: s2 claude haiku low running` and `watch: running`.

Leave the supervisor running, and the board.

Evidence: `& { hand supervisor show; hand orient | Select-Object -First 5 } 2>&1 | Ev W2`, and the answer. When it fails, add the board's log: `Get-Content "$D\home\board.log", "$D\board.err" -Tail 20 -ErrorAction SilentlyContinue | Ev W2`.

If it fails: file what the owner saw (the text of any banner), the output above, and the log.

## W3: A worker reports, from PowerShell and Git Bash, and the supervisor wakes

- **Proves:** the A worker reports through the footer row, and the wake.
- **Run:** agent.
- **Real sessions:** 1 (the worker), and one short turn of the supervisor when it wakes.
- **Preconditions:** `W1` or `W2` passed, and the supervisor runs. The supervisor may act on the report (acknowledge it, mark the task done): that is expected. Do not answer it. For the Git Bash half: run A, and `bash.exe` of Git for Windows exists.

Steps:

**1.** Write a one-line task and start a worker on it:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
Set-Content -Path "$D\brief.md" -Value @'
Create a file named hello.txt in the repository root containing exactly: hello
Commit it with the message: dogfood
Do nothing else.
'@
$t = (hand task add --goal "Add hello.txt" demo "dogfood hello" | Select-String '^task: (\S+)').Matches[0].Groups[1].Value
hand task start $t
$cur = (hand orient | Select-String '^cursor: (\d+)').Matches[0].Groups[1].Value
$out = hand attempt start --harness claude --model haiku --effort low --prompt-file "$D\brief.md" $t
$out
$a = ($out | Select-String '^attempt: (\S+)').Matches[0].Groups[1].Value
$wt = Toon ($out | Select-String '^worktree: (.*)$').Matches[0].Groups[1].Value
Add-Content "$D\vars.ps1" "`$t = '$t'`n`$a = '$a'`n`$cur = '$cur'`n`$wt = '$wt'"
```

**2.** While the worker runs, report by hand from inside its worktree, from PowerShell and from Git Bash, the way the footer tells a Windows worker to. These are `progress` reports, so they wake nobody. Find Git Bash first (not WSL's `bash.exe`):

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
Set-Content "$D\r-ps.md" "report from PowerShell"
Set-Content "$D\r-gb.md" "report from Git Bash"
Push-Location $wt; hand report add --status progress --file "$D\r-ps.md"; Pop-Location
$bash = @("$env:ProgramFiles\Git\bin\bash.exe", "${env:ProgramFiles(x86)}\Git\bin\bash.exe", "$env:LOCALAPPDATA\Programs\Git\bin\bash.exe") | Where-Object { Test-Path $_ } | Select-Object -First 1
$wtf = $wt -replace '\\', '/'; $df = $D -replace '\\', '/'
if ($bash) { & $bash -c "cd '$wtf' && hand report add --status progress --file '$df/r-gb.md'" }
```

**3.** Wait for the worker's own report. This blocks until an event arrives; run it again with the cursor it prints, at most three times, until a row has the kind `attempt.reported` with detail `done`:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand wait --after $cur --timeout 8m
```

**4.** Read the result:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand report list
hand attempt show $a
git -C "$D\repo" log --oneline "hand/$fid/$t-$a"
hand orient | Select-String -Pattern '^recent' -Context 0, 12
```

Expected:
- `hand attempt start` prints `status: running` and `trust: accepted`;
- both hand reports are accepted (each prints a report ref, with no error), and the list shows them with status `progress`; no console window or error comes from the Git Bash one;
- `hand wait` returns a row `attempt.reported` within 8 minutes, in at most three waits, and `hand report list` has a report with status `done` for the attempt;
- the branch `hand/<fleet id>/<task>-<attempt>` holds a commit `dogfood` over `init`;
- `hand orient` lists `supervisor.delivered` after `attempt.reported`, which is the wake reaching the supervisor (the event name is read from the code: if only that row is missing, say so and add `hand supervisor show`).

Evidence: `& { hand report list; hand attempt show $a; git -C "$D\repo" log --oneline "hand/$fid/$t-$a" } 2>&1 | Ev W3`.

If it fails: file the output above. File the Git Bash half as its own issue (`W3: report from Git Bash ...`) when only it fails. If `trust` is `not pressed` or the attempt is `blocked`, add `hand attempt read $a`, which prints the worker's screen. If the worker finished but wrote no report, add the `hand attempt read $a` output: the Windows footer must reach it.

## W4a: codex (the standalone `codex.exe`), agy and opencode start

- **Proves:** the Start codex or agy row, the Start opencode row, that keys reach a harness whose program has an extension, which Luvus does not know as an agent until Hand asks it for a process scan, and that Hand answers Codex's trust screen for its own worktree or finds none.
- **Run:** agent, once per harness. Skip a harness that is not installed, or that you have no account for, with the reason.
- **Real sessions:** 1 for each harness that runs, and 1 more for codex (its supervisor, step 6).
- **Preconditions:** `W0` passed. Run `hand supervisor stop` first. Run `hand models --refresh` first, so that each harness's model list exists. For codex, use the standalone install (see [Windows](../install.md#windows)): `Get-Command codex -All` must list a `codex.exe` before any `codex.cmd`, and `codex --version` prints the version. For codex, either run `codex` once in the `demo` repository (`$D\repo`) and choose Trust, which removes the prompt entirely and makes Hand print `trust: not asked`, or leave it untrusted, and Hand presses Codex's trust screen itself: `trust: accepted` and a `trusted:` line naming the worktree and `$D\repo`. Both pass; say which one you ran in the evidence. Either way Codex keeps the trust of `$D\repo` in your real `$env:CODEX_HOME\config.toml` (`~\.codex\config.toml` by default); that is harmless and is not edited here. For agy, `agy models` must list models. For opencode, `opencode models` must list a model that has a variant (a name under that model's `variants` in opencode's configuration): take `<provider/id>` and `<variant>` from them, because `hand models` shows no variants. Say what `Get-Command codex -All` and `codex --version` print in the evidence.

Steps (repeat for each harness, with its own `$h`, `$model` and `$effort` from the cheapest row of `hand models` under `models`; for opencode, `$model` is a `<provider/id>` from `opencode models` and `$effort` is a variant name of that model from opencode's configuration, because `hand models` shows no variants):

**1.** List what is valid for you, and pick the cheapest model and effort:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand supervisor stop
hand models
Get-Command codex, agy, opencode -All -ErrorAction SilentlyContinue | Select-Object Name, Source
Add-Content "$D\vars.ps1" "`$h = '<harness>'`n`$model = '<model>'`n`$effort = '<effort>'"
```

Write the real harness, model and effort into that last line (for agy, leave `$effort` empty), by editing `$D\vars.ps1`.

**2.** Write the brief, and start one worker on it. For codex and agy:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
Set-Content -Path "$D\brief.md" -Value @'
Create a file named hello.txt in the repository root containing exactly: hello
Commit it with the message: dogfood
Do nothing else.
'@
$t = (hand task add --goal "Add hello.txt" demo "dogfood $h" | Select-String '^task: (\S+)').Matches[0].Groups[1].Value
hand task start $t
$a = (hand attempt start --harness $h --model $model --effort $effort --prompt-file "$D\brief.md" $t | Tee-Object -FilePath "$D\start-$h.txt" | Select-String '^attempt: (\S+)').Matches[0].Groups[1].Value
Add-Content "$D\vars.ps1" "`$t = '$t'`n`$a = '$a'"
```

For agy, leave out `--effort`. For opencode, the same start with its `$model` and `$effort` (`hand attempt start --harness opencode --model $model --effort $effort --prompt-file "$D\brief.md" $t`), then `hand attempt read $a` straight away: its footer must show the model's name, the provider's name and, after a `·`, the variant (`<model name> <provider name> · <variant>`). A footer without the variant, or `(unavailable)`, is a failure.

**3.** Wait up to eight minutes for the report, then read it:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand wait --timeout 8m
hand attempt show $a
hand report list
```

**4.** Before you stop the worker, press a harmless key pair on it. Hand asks Luvus for a process scan before it sends keys, so an agent started as `codex.exe` must accept them:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
$rev = (hand attempt read $a | Select-String '^revision: (\d+)').Matches[0].Groups[1].Value
hand attempt keys --revision $rev $a down up
hand attempt read $a
```

Expected: `keys: down up`. An answer that says the screen changed since the revision (exit 3) is not a failure: read again, and press once more. `luvus agent_not_ready: target pane is not a running agent` is the failure this step looks for.

**5.** Save the worker's screen, then stop and clean it (`hand attempt read` works only on a running attempt):

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand attempt read $a 2>&1 | Tee-Object -FilePath "$D\screen-$h.txt"
hand attempt stop $a
hand attempt clean $a
```

**6.** For codex only, start its supervisor, read the screen, and stop it:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand supervisor start --harness codex --model $model --effort $effort 2>&1 | Ev W4a
Start-Sleep 60
hand supervisor show 2>&1 | Ev W4a
hand supervisor stop
```

Expected: `hand supervisor start` prints `trust: not asked` (the fleet home is no repository, so Codex shows no screen), or `trust: accepted` if Codex asked and named the fleet home; the screen shows the fleet home as Codex's working directory, and its first `hand orient` succeeded, with no `not inside a fleet home`.

Expected for the worker: the attempt is `running` right after the start, and its `launch:` line shows the harness's own flags (see [`docs/supervisor.md`](../supervisor.md)); for codex its first word is the full path of a `codex.exe`, never a `.cmd`, and the line also shows `--cd` with the worktree path; `hand attempt read $a` shows the worktree folder (the `worktree:` line of `hand attempt show $a`) as the harness's directory, never `C:\Windows`: a pane that starts in another folder is a failure. Step 6 checks the same for a codex supervisor. The worker is not left `blocked` on a trust or permission screen that Hand should have handled; a report with status `done` arrives. For codex, `hand attempt start` prints `trust: not asked`, or `trust: accepted` with a `trusted:` line, and `hand attempt keys` was not needed. If the harness asks something Hand does not answer, the attempt shows `blocked_on`: that is a failure. So is `trust: not pressed` for codex with the note `codex asks to trust a folder that is not its worktree or project`: add `hand attempt read $a`, whose screen shows how Codex writes the folder and the repository root (separators, case, a `\\?\` prefix). Codex's `Working directory · Resume` screen is not answered; if it shows, say so.

Evidence: `& { Get-Content "$D\start-$h.txt"; Get-Content "$D\screen-$h.txt"; hand attempt show $a; hand report list; Get-Command $h -All | Select-Object Name, Source } 2>&1 | Ev W4a`; for codex, step 6 has already written its two outputs to the same evidence file; add whether `$D\repo` was trusted before.

If it fails: file one issue per harness, titled `W4a: <harness> ...`, with `hand attempt show $a` and the saved screen `$D\screen-$h.txt`.

## W4b: A codex found only as a `.cmd` shim is refused

- **Proves:** the Hand refuses a harness found only as a `.cmd` or `.bat` row of the Platform support table.
- **Run:** agent.
- **Real sessions:** 0: nothing starts.
- **Preconditions:** `W0` passed. No supervisor runs. This check puts a stand-in `codex.cmd` first on the `PATH` of one shell, and takes every folder that holds a `codex.exe` out of it, which is what `npm install -g @openai/codex` leaves you with when the standalone Codex is absent. It installs nothing and changes no setting. The `$model` and `$effort` of the cheapest codex row of `hand models` come from `W4a`.

Steps:

**1.** Make the stand-in, change the `PATH` of this shell only, and ask Hand to start it:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
New-Item -ItemType Directory -Force "$D\shim" | Out-Null
Set-Content -Path "$D\shim\codex.cmd" -Value '@exit 0' -Encoding ascii
$env:Path = (@("$D\shim") + ($env:Path.Split(';') | Where-Object { $_ -and -not (Test-Path (Join-Path $_ 'codex.exe')) })) -join ';'
Get-Command codex -All | Select-Object Name, Source
hand doctor | Select-String 'harness codex'
hand supervisor start --harness codex --model $model --effort $effort
hand supervisor show
```

Expected:
- `Get-Command codex -All` lists only `codex.cmd`, in `$D\shim`;
- the `harness codex` row of `hand doctor` is `warn` and names `codex.cmd`;
- `hand supervisor start` exits 2 and prints `codex is installed only as ...\shim\codex.cmd, a batch file; Hand does not start batch files, because cmd.exe runs them in the wrong folder and mangles the prompt; install the standalone codex, or add the folder of codex.exe to PATH`;
- `hand supervisor show` still reports no supervisor: nothing was created.

A real npm shim (`%APPDATA%\npm\codex.cmd`) is refused the same way; this check uses a stand-in so that nothing is downloaded. Close this PowerShell window afterwards: the `PATH` change belongs to it.

Why Hand refuses it, measured on a Windows runner with the tested Luvus and a stand-in `codex.cmd` that passes its arguments to a program: a one-line prompt of up to about 8,100 characters arrives whole; a prompt with a newline arrives cut at the first newline; `%PATH%` in a prompt is replaced by the variable's value; `cmd.exe` starts in `C:\Windows`, because Luvus gives it a `\\?\` folder (`UNC paths are not supported.  Defaulting to Windows directory.`); and a command line of more than about 8,190 characters ends at once with `The command line is too long.` and exit code 1. That last case is a worker that exits with code 1 on a long prompt, as reported in [#984](https://github.com/atqamz/hand/issues/984). The same prompts reach a `codex.exe` whole (`W4c`).

Evidence: `& { Get-Command codex -All | Select-Object Name, Source; hand doctor | Select-String 'harness codex'; hand supervisor start --harness codex --model $model --effort $effort; hand supervisor show } 2>&1 | Ev W4b`.

If it fails: file the output above as `W4b: ...`. If Hand started codex through the shim, add `hand supervisor show` and `hand supervisor stop`.

## W4c: A long, awkward brief reaches codex whole, and a brief over its budget is refused

- **Proves:** the row of the Platform support table about a prompt of up to 16 KiB, with the real Codex: a brief of about 11.5 KB that holds many paragraphs, quotes, backslashes, `%PATH%`, `&`, `|`, `<`, `>`, `!`, `^`, accented letters and an emoji comes through whole, and Hand refuses a brief over its budget before it creates anything.
- **Run:** agent.
- **Real sessions:** 1.
- **Preconditions:** `W0` and `W4a` passed for codex, so that `$model` and `$effort` are set and `codex.exe` is the standalone one. No supervisor runs.

The limits are measured in [Long prompts](../supervisor.md#long-prompts): Luvus takes 16384 bytes in one argument, and Windows starts a command line of at most 32,766 characters once quoted. Hand keeps a report footer of about 3.1 kB on this install and 1,200 bytes for the scripts block out of that cap, so a brief may spend about `16384 − 3100 − 1200 = 12084` bytes.

Steps:

**1.** Write the brief. Its first line holds a head word, its last lines a tail word, and Codex is asked to write both to files, so a cut in the middle or at the end shows:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
$filler = 'Keep "double" and ''single'' quotes, C:\Users\dev\tides\ and a path ending in \, %PATH% ^ & | < > ! and the letters é, 日本語 and 🌊.'
$text = "Head word: ALPHA-7431`n`n" + ((1..75 | ForEach-Object { "Paragraph ${_}: $filler" }) -join "`n`n") + "`n`nCreate head.txt in the repository root containing exactly the head word on the first line of this brief, and tail.txt containing exactly: OMEGA-9152`nCommit both with the message: dogfood`nDo nothing else.`n"
[IO.File]::WriteAllText("$D\long.md", $text, [Text.UTF8Encoding]::new($false))
(Get-Item "$D\long.md").Length
```

The size must print between 11000 and 12000, under the budget above.

**2.** Start a codex worker on it, and wait for the report:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
$t = (hand task add --goal "Add head.txt and tail.txt" demo "dogfood long brief" | Select-String '^task: (\S+)').Matches[0].Groups[1].Value
hand task start $t
$a = (hand attempt start --harness codex --model $model --effort $effort --prompt-file "$D\long.md" $t | Select-String '^attempt: (\S+)').Matches[0].Groups[1].Value
Add-Content "$D\vars.ps1" "`$t = '$t'`n`$a = '$a'"
hand wait --timeout 8m
hand attempt show $a
```

**3.** Read what Codex wrote, in the worktree that `hand attempt show $a` names on its `worktree:` line:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
$wt = Toon (hand attempt show $a | Select-String '^worktree: (.+)$').Matches[0].Groups[1].Value
Add-Content "$D\vars.ps1" "`$wt = '$wt'"
Get-Content "$wt\head.txt", "$wt\tail.txt"
git -C $wt log --oneline -1
```

**4.** Stop the worker, then offer Hand a brief of 20,000 bytes:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand attempt stop $a
hand attempt clean $a
[IO.File]::WriteAllText("$D\huge.md", ('x' * 20000), [Text.UTF8Encoding]::new($false))
hand attempt start --harness codex --model $model --effort $effort --prompt-file "$D\huge.md" $t
"exit $LASTEXITCODE"
hand attempt list
```

Expected:
- the attempt of step 2 is `running` right after the start and reports `done`;
- `head.txt` holds `ALPHA-7431` and `tail.txt` holds `OMEGA-9152`, and the last commit is `dogfood`: the first line and the last line of the brief both arrived, and nothing in the middle stopped Codex;
- step 4 prints `exit 2` and `error: invalid: attempt start: the brief is 20000 bytes but only 12xxx are left for it: the report footer is 31xx bytes, the attached-files block is 0 bytes and 1200 bytes are kept for the scripts block; shorten the brief, or write the long text to a file and make the brief say to read that file`, and `hand attempt list` shows no new attempt.

Evidence: `& { (Get-Item "$D\long.md").Length; hand attempt show $a; Get-Content "$wt\head.txt", "$wt\tail.txt" } 2>&1 | Ev W4c`, and the output of step 4.

If it fails: file it as `W4c: ...`, with `hand attempt show $a` and `hand attempt read $a` (before you stop the worker). A missing or wrong `head.txt` or `tail.txt` says where the prompt was cut: name which one. A worker that exits at once with code 1 is the failure of [#984](https://github.com/atqamz/hand/issues/984): add the first word of the `launch:` line, which must be a `codex.exe`.

## W5: `hand update` renames the running `hand.exe`

- **Proves:** the `hand update` row.
- **Run:** agent, then needs human (one question).
- **Real sessions:** 0.
- **Preconditions:** `W0` passed. Nothing listens on port 7777 (the restarted board uses it): `Get-NetTCPConnection -LocalPort 7777 -State Listen -ErrorAction SilentlyContinue` prints nothing, and no board of `$D\home` runs. Otherwise `skip` with `port 7777 busy`. This check uses its own home, `$D\home2`, and its own copy of the binary in `$D\old`: it never updates the copy in `$D\bin` or any other `hand`. The install adds `$D\old` to your user `PATH`: the Teardown removes it.

Steps:

**1.** Install v0.15.0 as a second copy (the update stops processes by pid file from v0.11.0 on), make a fleet in a second home, and start its watcher and board with that old copy:

```powershell
. "$D\env.ps1"
New-Item -ItemType Directory -Path "$D\fleet2" | Out-Null
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/atqamz/hand/main/install.ps1))) -Dir "$D\old" -Version v0.15.0
$env:SECONDHAND_HOME = "$D\home2"
Set-Location "$D\fleet2"
& "$D\old\hand.exe" init
Copy-Item "$D\fleet2\hand.db" "$D\hand2.db.backup"
Start-Process -FilePath "$D\old\hand.exe" -ArgumentList 'watch' -WorkingDirectory "$D\fleet2" -WindowStyle Hidden -RedirectStandardOutput "$D\watch2.out" -RedirectStandardError "$D\watch2.err"
Start-Process -FilePath "$D\old\hand.exe" -ArgumentList 'board' -WorkingDirectory "$D\fleet2" -WindowStyle Hidden -RedirectStandardOutput "$D\board2.out" -RedirectStandardError "$D\board2.err"
Start-Sleep -Seconds 5
Get-Content "$D\fleet2\watch.pid", "$env:SECONDHAND_HOME\board.pid"
& "$D\old\hand.exe" update --channel edge --check
```

**2.** Update to the rolling build, and look at the result:

```powershell
. "$D\env.ps1"; $env:SECONDHAND_HOME = "$D\home2"; Set-Location "$D\fleet2"
& "$D\old\hand.exe" update --channel edge
Test-Path "$D\old\hand.exe.old"
& "$D\old\hand.exe" version
Test-Path "$D\old\hand.exe.old"
Get-Content "$D\fleet2\watch.pid", "$env:SECONDHAND_HOME\board.pid"
Start-Sleep -Seconds 5
& "$D\old\hand.exe" orient | Select-String '^watch:'
$l = Get-NetTCPConnection -LocalPort ([int](Get-Content "$env:SECONDHAND_HOME\board.addr").Split(':')[-1]) -State Listen -ErrorAction SilentlyContinue; if ($l.OwningProcess -contains [int](Get-Content "$env:SECONDHAND_HOME\board.pid").Split(' ')[0]) { 'board-answers' }
```

**3.** Ask the owner: *During the install and the update, did SmartScreen, Defender or Windows Security show any prompt, warning or notification about `hand.exe`?* (yes or no, and its text).

Expected:
- the check prints `status: checked`; the update prints `status: updated`, `from: 0.15.0 stable ...` and `to: 0.16.0 edge ...` (`to` can be newer, and `from` is the release you installed), a `backups` list, and `init ok` for the fleet;
- the first `Test-Path` after the update prints `True` (the running `hand.exe` was renamed to `hand.exe.old`), and the second, after one more `hand` run, prints `False`;
- `hand version` prints `channel: edge`;
- the watcher's PID file changed and `orient` prints `watch: running`; `board-answers` prints only when the board of that home still runs after the update: the listener on the port in its `board.addr` is the process in its `board.pid`;
- the answer is no.

Evidence: `& { & "$D\old\hand.exe" version; Get-Content "$D\fleet2\watch.pid", "$env:SECONDHAND_HOME\board.pid"; Get-Content "$D\watch2.err", "$D\board2.err" -Tail 5 } 2>&1 | Ev W5`, the update's output, and the answer.

If it fails: file the update's output. The journal `$env:SECONDHAND_HOME\update.json` (if it exists) belongs in the evidence. If the binary was replaced but the board or the watcher did not return, say which. If `hand.exe.old` is never deleted, say so.

The next block of the next check loads `env.ps1` again, which sets the home back.

## W6: `hand open` starts the board, and no console window flashes

- **Proves:** the `hand open` starts the board and opens the window row.
- **Run:** needs human. The owner watches the screen while the agent runs the steps.
- **Real sessions:** 0.
- **Preconditions:** `W1` or `W2` passed, and the supervisor runs, so that the board has a fleet to keep. No board of this home runs: stop one that you started, with `Stop-Process -Id ([int](Get-Content "$env:SECONDHAND_HOME\board.pid").Split(' ')[0])`. Nothing listens on port 7777; otherwise `skip` with `port 7777 busy`, and do not stop what listens. Run A only.

Steps:

**1.** Ask the owner to watch the whole screen for the next two minutes, and to tell you if a console window (black, `cmd` or PowerShell) appears, even for an instant. Then run:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand open
Start-Sleep -Seconds 5
Get-Content "$env:SECONDHAND_HOME\board.addr"
Stop-Process -Id ([int](Get-Content "$D\fleet\watch.pid").Split(' ')[0])
Start-Sleep -Seconds 60
hand orient | Select-String '^watch:'
```

The kill makes the board start the watcher again within 30 seconds, which starts Luvus and git commands too: that is the activity to watch.

**2.** Ask the owner two questions: *Did the Hand window open at the fleet page, with no question about a token?* and *In those two minutes, did any console window appear, even briefly?* (yes or no for each).

Expected: `hand open` prints `opened: "handboard://view/<fleet id>/"` (the link is in quotes) after `hand-desktop` takes it, or exits 1 with one reason line and that link when the window cannot open; `board.addr` holds `127.0.0.1:7777`; `watch: running` returns within 60 seconds; the first answer is yes and the second is no.

Evidence: `& { hand open; Get-Content "$env:SECONDHAND_HOME\board.addr"; hand orient | Select-String '^watch:'; Get-Content "$env:SECONDHAND_HOME\board.log" -Tail 5 -ErrorAction SilentlyContinue } 2>&1 | Ev W6`, and both answers.

If it fails: file the output above and what the owner saw. A console window that flashes is a failure, even when everything else works: say which step it came with.

## W7: `hand attach supervisor` in Windows Terminal

- **Proves:** the `hand attach` row, the one that is `not run` on Windows.
- **Run:** needs human. The owner opens a real Windows Terminal window; the agent cannot attach.
- **Real sessions:** 0 (a resume).
- **Preconditions:** `W0` passed. A supervisor runs: `hand supervisor resume`, or `hand supervisor start --harness claude --model haiku --effort low`. Run A only.

Steps:

**1.** Print the lines that the owner will run, with the real path, and give them to them exactly:

```powershell
. "$D\env.ps1"
Write-Output ". `"$D\env.ps1`"; Set-Location `"$D\fleet`"; hand attach supervisor"
```

Tell the owner to open Windows Terminal (PowerShell) and paste that line.

**2.** Ask the owner: *Did the supervisor's Claude Code screen appear in that tab, and when you typed `x`, did it show in the input box?* (yes or no). Then ask them to delete the `x` and leave: close that tab. (The key that detaches from a Luvus pane is not documented in this repository: unverified.)

**3.** Check that attaching did not harm it:

```powershell
hand supervisor show
```

Expected: the answer is yes, and the supervisor is still `running` afterwards.

Evidence: the answer, and `hand supervisor show | Ev W7`.

If it fails: file what the owner saw, and what `hand attach supervisor` printed (for example `attach needs a terminal`).

## W8: Stop and clean a worker that has a child process

- **Proves:** the Stop a worker row, with a real harness.
- **Run:** agent.
- **Real sessions:** 1 (the worker).
- **Preconditions:** `W0` passed and `claude` works. Run `hand supervisor stop` first, so that the supervisor does not react to the worker.

Steps:

**1.** Start a worker that runs a long command, so that a child process exists. The `ping` runs for about 20 minutes and has its working folder in the worktree, which would block `clean` if it survived:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand supervisor stop
Set-Content -Path "$D\brief8.md" -Value @'
Run exactly this command and wait for it to finish: ping -n 1234 127.0.0.1
Do nothing else.
'@
$t = (hand task add --goal "Hold a child process" demo "dogfood child" | Select-String '^task: (\S+)').Matches[0].Groups[1].Value
hand task start $t
$a = (hand attempt start --harness claude --model haiku --effort low --prompt-file "$D\brief8.md" $t | Select-String '^attempt: (\S+)').Matches[0].Groups[1].Value
Add-Content "$D\vars.ps1" "`$t = '$t'`n`$a = '$a'"
foreach ($i in 1..24) { if (Find-Ping) { break }; Start-Sleep -Seconds 5 }
Find-Ping
```

If no `ping.exe` appears within two minutes, the worker did not run it: run the step once more with a new task; if it fails again, mark `W8` `skip` with that reason.

**2.** Stop the worker, and look for the child:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand attempt stop $a
Start-Sleep -Seconds 3
if (Find-Ping) { 'child left' } else { 'child gone' }
hand attempt show $a
```

**3.** Clean it:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand attempt clean $a
Get-ChildItem "$env:SECONDHAND_HOME\worktrees\$fid" -ErrorAction SilentlyContinue
git -C "$D\repo" branch --list "hand/$fid/*"
```

Expected:
- `hand attempt stop` prints `status: stopped` and `reason: stopped by operator`;
- `child gone` prints: no `ping.exe` of the worker is left (the whole process tree ended, with no graceful phase);
- `hand attempt clean` prints `removed:` with the worktree path, with no "in use" or "access denied" error, and the folder no longer exists;
- the branch `hand/<fleet id>/<task>-<attempt>` is kept.

Evidence: `& { hand attempt show $a; Get-ChildItem "$env:SECONDHAND_HOME\worktrees\$fid" -ErrorAction SilentlyContinue; git -C "$D\repo" branch --list "hand/$fid/*" } 2>&1 | Ev W8`.

If it fails: file the failing step's output. If a process is left, add `Get-CimInstance Win32_Process -Filter "ProcessId = <pid>" | Select-Object ProcessId, ParentProcessId, Name`. If `clean` fails, add its message in full.

## W9: A worker commits in a worktree with paths over 260 characters

- **Proves:** the Paths over 260 characters row, for a worker's git, which is `not run`.
- **Run:** agent.
- **Real sessions:** 1 (the worker).
- **Preconditions:** `W0` passed and `claude` works. Do not set `git config --global core.longpaths`: Hand's own git and the worker's inherit it from Hand, and that is what is tested. Run `hand supervisor stop` first.

Steps:

**1.** Put a file with a long path into the throw-away repository, using git's plumbing so that nothing is checked out in it. Each folder name is 61 characters; the relative path is 256, and with the worktree's folder the whole path is over 260:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand supervisor stop
$deep = ((1..4 | ForEach-Object { ('d' * 60) + $_ }) -join '/') + '/deep.txt'
$blob = 'one' | git -C "$D\repo" hash-object -w --stdin
git -C "$D\repo" update-index --add --cacheinfo "100644,$blob,$deep"
git -C "$D\repo" commit -q -m deep
$deep.Length
Add-Content "$D\vars.ps1" "`$deep = '$deep'"
```

**2.** Start a worker that edits the file and commits:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
Set-Content -Path "$D\brief9.md" -Value @"
Append the line changed to the file $deep (the path is relative to your worktree root), then run git add -A and git commit -m long. If your file tool refuses the path as too long, use git, or PowerShell with a path that starts with \\?\. Do nothing else.
"@
$t = (hand task add --goal "Edit a deep file" demo "dogfood long path" | Select-String '^task: (\S+)').Matches[0].Groups[1].Value
hand task start $t
$out = hand attempt start --harness claude --model haiku --effort low --prompt-file "$D\brief9.md" $t
$a = ($out | Select-String '^attempt: (\S+)').Matches[0].Groups[1].Value
Add-Content "$D\vars.ps1" "`$t = '$t'`n`$a = '$a'"
(Toon ($out | Select-String '^worktree: (.*)$').Matches[0].Groups[1].Value).Length + $deep.Length + 1
hand wait --timeout 8m
```

**3.** Read the result:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand attempt show $a
git -C "$D\repo" -c core.longpaths=true show --stat --format=%s "hand/$fid/$t-$a"
```

Expected:
- the length printed in step 2 is over 260;
- the branch `hand/<fleet id>/<task>-<attempt>` has a commit `long` that changes the deep file;
- no "Filename too long" error appears on the worker's screen or in the attempt.

Evidence: `& { hand attempt show $a; git -C "$D\repo" -c core.longpaths=true show --stat --format=%s "hand/$fid/$t-$a" } 2>&1 | Ev W9`.

If it fails: file the output above and `hand attempt read $a`. Say whether the failure came from git or from the worker's file tool: only a git failure is Hand's.

## W10: The Startup shortcut starts the board after a logon

- **Proves:** the Start the board at login row.
- **Run:** agent, then needs human (logoff and logon).
- **Real sessions:** 0 (a resume).
- **Preconditions:** `W0` passed. A supervisor runs (`hand supervisor resume`). This check writes one file outside the temporary folder, `Hand dogfood board.lnk` in your Startup folder, which it removes; its name is not `Hand board.lnk`, so it cannot overwrite your own. Run A only.

The shortcut differs from the recipe in [`docs/autostart.md`](../autostart.md#windows) in one way: a shortcut cannot set environment variables, so it starts `cmd.exe` to set `SECONDHAND_HOME` and `LUVUS_HOME` for this temporary home first. A shortcut that ran `hand.exe` directly would use your real home.

Steps:

**1.** Check that the shortcut's name is free. The command must print `False`; if it prints `True`, skip `W10` with the reason `shortcut exists`, and do not overwrite or remove that file:

```powershell
Test-Path "$([Environment]::GetFolderPath('Startup'))\Hand dogfood board.lnk"
```

**2.** Make the shortcut, and make the board resume the supervisor by itself:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
$lnk = "$([Environment]::GetFolderPath('Startup'))\Hand dogfood board.lnk"
$link = (New-Object -ComObject WScript.Shell).CreateShortcut($lnk)
$link.TargetPath = "$env:SystemRoot\System32\cmd.exe"
$link.Arguments = "/c set `"SECONDHAND_HOME=$D\home`"&& set `"LUVUS_HOME=$D\luvus`"&& `"$D\bin\hand.exe`" board --addr 127.0.0.1:7790"
$link.WindowStyle = 7
$link.Save()
Test-Path $lnk
Set-Content -Path "$D\fleet\routing.json" -Encoding ascii -Value '{"supervisor":{"autoresume":true}}'
```

`Test-Path` must print `True`. The `cmd.exe` wrapper and its quoting are `unverified`.

**3.** Print the line that the owner will run, with the real path, and give it to them exactly:

```powershell
. "$D\env.ps1"
Write-Output ". `"$D\env.ps1`"; Set-Location `"$D\fleet`"; hand orient | Select-Object -First 5; `$l = Get-NetTCPConnection -LocalPort ([int](Get-Content `$env:SECONDHAND_HOME\board.addr).Split(':')[-1]) -State Listen -ErrorAction SilentlyContinue; if (`$l.OwningProcess -contains [int](Get-Content `$env:SECONDHAND_HOME\board.pid).Split(' ')[0]) { 'board-answers' }"
```

Ask the owner: *Log off from Windows, log on again, wait two minutes, then open PowerShell and run that line. Paste the output here. Did it print `board-answers`, `watch: running`, and a supervisor line that says `running` (resumed by the board's watcher) or `interrupted` (then run `hand supervisor resume`, and say whether it says `running` afterwards)?* (yes or no, and the output).

Logging off ends this session, and the supervisor. An agent cannot finish this step: it leaves the check `waiting for owner`, and the owner runs the Teardown after they answer.

Expected: after the logon the board runs (it was started by the shortcut, minimized), the board starts the watcher (`watch: running`), and the supervisor is running again, or `hand supervisor resume` makes it run and continue its session; the answer is yes.

Evidence: the owner's output, redacted with `Redact`; and `Get-Content "$D\home\board.log" -Tail 10 -ErrorAction SilentlyContinue | Ev W10`.

If it fails: file what happened after the logon, step by step, with the output above.

## W11: A folder name with a space and a non-ASCII letter

- **Proves:** the open item in [`docs/install.md`](../install.md#windows), that a user profile folder with a space or a non-ASCII character is untested. Your own profile folder is the real test; if its name has a space or a non-ASCII character, say so in the run issue, and `W0` already covers it. This check puts a folder with both into the temporary folder, which tests the same paths in Hand's state, worktrees and Luvus pin, though not Claude Code's own use of your profile.
- **Run:** agent.
- **Real sessions:** 1 (the worker).
- **Preconditions:** `W0` passed, and `claude` works.

Steps:

Run steps 1 and 2 in one shell: step 2 uses what step 1 sets.

**1.** Build a second temporary folder `$D2` with the letters made from their code points, so that no console encoding matters, and set it up like `W0`, steps 2, 6 and 7, with `$D2` in place of `$D`: its own `SECONDHAND_HOME` and `LUVUS_HOME`, repository, fleet and `routing.json`. Do not install again: use `hand` from `$D\bin`:

```powershell
. "$D\env.ps1"
$D2 = Join-Path $D ('Hand D' + [char]0xF6 + 'gfood ' + [char]0xDC)
New-Item -ItemType Directory -Path "$D2\fleet", "$D2\repo" | Out-Null
$env:SECONDHAND_HOME = "$D2\home"; $env:LUVUS_HOME = "$D2\luvus"
git init -q -b main "$D2\repo"
git -C "$D2\repo" config user.name dogfood
git -C "$D2\repo" config user.email dogfood@example.invalid
git -C "$D2\repo" config commit.gpgsign false
Set-Content -Path "$D2\repo\README.md" -Value hello
git -C "$D2\repo" add README.md
git -C "$D2\repo" commit -q -m init
Set-Location "$D2\fleet"
hand init
hand project add demo "$D2\repo"
```

**2.** Run a worker to its report, as `W3` steps 1 and 3 do, with `$D2` in place of `$D` and the new fleet. Stop and clean it, then stop the second session:

```powershell
$fid2 = (Get-ChildItem "$env:SECONDHAND_HOME\index").Name
Set-Content -Path "$D2\brief.md" -Value @'
Create a file named hello.txt in the repository root containing exactly: hello
Commit it with the message: dogfood
Do nothing else.
'@
$t = (hand task add --goal "Add hello.txt" demo "dogfood space" | Select-String '^task: (\S+)').Matches[0].Groups[1].Value
hand task start $t
$a = (hand attempt start --harness claude --model haiku --effort low --prompt-file "$D2\brief.md" $t | Select-String '^attempt: (\S+)').Matches[0].Groups[1].Value
hand wait --timeout 8m
hand report list
hand attempt stop $a
hand attempt clean $a
& $luvus session stop "secondhand-$fid2"
```

Then load `env.ps1` again, for the checks that follow.

Expected: every command works with the folder `Hand Dögfood Ü` in its paths: `hand init` and `hand project add` succeed, the attempt reaches `trust: accepted`, a `done` report arrives, and `hand attempt clean` removes the worktree.

Evidence: `& { hand report list; hand fleet list } 2>&1 | Ev W11` (run with the `$D2` home set, before you reload `env.ps1`).

If it fails: file the failing command and its output, and say which path contained the space or the letter in the error text.

## W12: The toast recipe shows a toast

- **Proves:** the Desktop notifications row (`no` in the table), through the toast recipe in [`docs/alerts.md`](../alerts.md).
- **Run:** needs human.
- **Real sessions:** 0.
- **Preconditions:** `W0` passed. Windows may suppress toasts while Focus assist or Do not disturb is on: turn it off for this check.

Steps:

**1.** Stop the supervisor and its watcher, so that the watcher you start reads the recipe, then put the recipe into the throw-away `routing.json`. The line comes from this repository's `docs/alerts.md`, so that it is the one those docs give (the check fails with a message when that line is not found). `$rev` is the docs revision that an agent recorded in `vars.ps1`, so that the recipe is the one of the guide it follows, and `main` when none was recorded:

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
hand supervisor stop
if (Test-Path "$D\fleet\watch.pid") { $p = [int](Get-Content "$D\fleet\watch.pid").Split(' ')[0]; if ((Get-Process -Id $p -ErrorAction SilentlyContinue).ProcessName -eq 'hand') { Stop-Process -Id $p } }
$rev = if ($docsRev) { $docsRev } else { 'main' }
$doc = irm "https://raw.githubusercontent.com/atqamz/hand/$rev/docs/alerts.md"
$line = ($doc -split "`n" | ForEach-Object { $_.Trim() } | Where-Object { $_.StartsWith('"notify": ["powershell.exe"') })[0]
if (-not $line) { throw 'no toast recipe found in docs/alerts.md' }
Set-Content -Path "$D\fleet\routing.json" -Encoding ascii -Value ('{' + $line + '}')
hand doctor | Select-String routing.json
```

**2.** Run the watcher, which reads the recipe, and ask a decision, which it alerts on:

```powershell
$w = Start-Process -FilePath (Get-Command hand).Source -ArgumentList 'watch' -WorkingDirectory "$D\fleet" -WindowStyle Hidden -RedirectStandardOutput "$D\watch-w12.out" -RedirectStandardError "$D\watch-w12.err" -PassThru
Start-Sleep -Seconds 3
$t = (hand task add --goal "Notify me" demo "dogfood toast" | Select-String '^task: (\S+)').Matches[0].Groups[1].Value
hand decision ask $t "Did the toast show?"
```

`hand watch` exits with status 3 and a message if another watcher still holds this fleet's lock: wait a few seconds, and run it again.

**3.** Ask the owner, within 30 seconds: *Did a Windows toast appear with the title `d1` (the decision's ref, for example `d1`) and a text starting with the task's ref and ` decision:`?* (yes or no, and the text). Then stop the watcher:

```powershell
Stop-Process -Id $w.Id
```

Expected: the answer is yes, and no console window flashed while the command ran (say if one did).

Evidence: the answer, and `Get-Content "$D\watch-w12.err", "$D\watch-w12.out" -Tail 5 -ErrorAction SilentlyContinue | Ev W12`.

If it fails: file what the owner saw, and the watcher's output. The recipe is `unverified`: a toast that never appears is the finding to file, with the Focus assist state.

## W13: The ssh note: the `ssh-agent` service

- **Proves:** the paragraph that starts `Signing and ssh` in the Windows section of [`docs/install.md`](../install.md#windows), which says nobody has verified it on a Windows machine. This check reads three facts and changes nothing; it does not push, and does not test signing, which needs the `ssh-agent` service started with admin rights.
- **Run:** agent.
- **Real sessions:** 0.
- **Preconditions:** none.

Steps:

**1.** Read the facts:

```powershell
Get-Service ssh-agent -ErrorAction SilentlyContinue | Format-List Name, Status, StartType
Get-Command ssh -All | Select-Object Source
git config --global --get core.sshCommand
```

Expected: the `ssh-agent` service exists, with `StartType` `Disabled` (the note says it is disabled by default; any other value means that the note needs a correction, and it is not a failure of Hand); `Get-Command ssh -All` lists Windows' OpenSSH (`C:\Windows\System32\OpenSSH\ssh.exe`) and, with Git for Windows, its own `ssh.exe`; the last command prints a value only if you set one. Pass when the facts match the note, and file a documentation issue when they do not. Skip the rest of the note (HTTPS with `gh auth login`, an ssh push) with the reason `needs a remote and admin rights`.

Evidence: `& { Get-Service ssh-agent -ErrorAction SilentlyContinue | Format-List Name, Status, StartType; Get-Command ssh -All | Select-Object Source } 2>&1 | Ev W13`.

If it fails: file it as a documentation issue, with the facts.

## W14: The watcher starts a killed Luvus server again

- **Proves:** the watcher starts a killed Luvus server again row, with a real harness instead of a fake one.
- **Run:** agent.
- **Real sessions:** 0: it resumes the supervisor's session, which spends nothing until a message arrives.
- **Preconditions:** a supervisor runs (`hand supervisor start --harness claude --model haiku --effort low` if none does), and the watcher runs (`hand orient` prints `watch: running`).

Steps:

**1.** Kill the server, and wait up to two minutes for a new one. The session folder is `$sdir`; if `$env:LUVUS_HOME\sessions\secondhand-$fid` does not exist, take `session_dir` of `secondhand-<fleet id>` from `& $luvus session list --json` (`unverified`):

```powershell
. "$D\env.ps1"; Set-Location "$D\fleet"
$sdir = "$env:LUVUS_HOME\sessions\secondhand-$fid"
Get-Content "$sdir\server.pid"
$old = [int](Get-Content "$sdir\server.pid").Split(' ')[0]
Stop-Process -Id $old -Force
foreach ($i in 1..24) { Start-Sleep -Seconds 5; if ((Test-Path "$sdir\server.pid") -and ([int](Get-Content "$sdir\server.pid").Split(' ')[0] -ne $old)) { break } }
Get-Content "$sdir\server.pid"
Start-Sleep -Seconds 15
hand luvus show
hand supervisor show
hand orient | Select-Object -First 5
```

**2.** Resume the supervisor:

```powershell
hand supervisor resume
Start-Sleep -Seconds 20
hand supervisor show
```

Expected:
- within two minutes `server.pid` names a different process, and `hand luvus show` prints `match: yes`;
- the old supervisor is `interrupted` (its pane died with the server), and `hand orient` says so;
- `hand supervisor resume` prints `status: running`, and the new supervisor's `agent:` is not `blocked`;
- `watch: running` throughout.

Evidence: `& { hand luvus show; hand supervisor show; hand orient | Select-Object -First 5 } 2>&1 | Ev W14`.

If it fails: file the output above, and `Get-Content "$D\fleet\watch.log" -Tail 30 -ErrorAction SilentlyContinue` if it exists. If no new server comes within two minutes, say so, and add `hand luvus show`.

## WD1 to WD11: the window, the shortcut, the wizard and uninstall

Nothing has run these on a real Windows PC; they have run in a VM (`docs/platforms.md`), and no person has seen them on a real PC. CI proves them on a runner only (`docs/platforms.md`): a real window on the runner's session drawn on the CPU, the shortcut written by a real PowerShell, the wizard installed and uninstalled silently. Until WD1 to WD11 pass, the Windows rows for the window, the launcher, the wizard, update and uninstall say "not run on a real PC". These checks are the only ones in this file that install into your profile: the wizard writes `%LOCALAPPDATA%\hand`, the Start Menu and your user `PATH`, and the window reads `~\.secondhand` as the real home. Run them in a virtual machine or on a PC where you have no Hand install and no fleet you care about, never on your own working machine. Each check names the screenshot to keep and, if it fails, the report: the [Dogfood failure (Windows) form](https://github.com/atqamz/hand/issues/new?template=dogfood-windows.yml), one issue per failed check titled `WD<n>: <summary>`, with the Check ID the form asks for; it applies `bug` and `platform: windows`, and you add the label `area: desktop` by hand; with the screenshots redacted as the rules in [`README.md`](README.md) say, and a line `Check: WD<n>` linking the run issue. The run issue also records the Windows build, the display scale, and whether it is a VM (software drawing) or a real PC.

All of the window's UI work these checks depend on has landed: U13 (the window starts the Board, #1308) and U4 (two panes, #1250) are on `main`, as are the three tabs below 900 px, the composer and the model menu. No check waits on them. Compare with `docs/images/desktop/20-panes-1100x760-light.png`, which is the headless scene, not a Windows picture.

Get the wizard in. **The real route, for the gate:** in the machine, open the [`edge` release](https://github.com/atqamz/hand/releases/tag/edge), or a stable release once one carries the wizard, in Edge and download `Hand-Setup-VERSION-x64.exe` and its `.sha256`: it is the only route that shows SmartScreen. Say in the run issue which channel you used; the wizard carries `hand-iroh.exe` only when the release had the sidecar when the wizard was built, and the window does not need it. **The quick route, for trying a change:** build `hand` and `hand-desktop` with `GOOS=windows GOARCH=amd64 CGO_ENABLED=0` (`-ldflags=-H=windowsgui` for the window), copy both to `%LOCALAPPDATA%\hand\bin` inside the machine, not onto a network share. That route has no wizard, shortcut, `PATH` entry or `unins000.exe`: skip WD1, WD2, WD3, WD5 and WD11 with that reason, run `hand` by its full path, and start the window by running `hand-desktop.exe`. Git for Windows must be installed, because `hand init` needs `git`. No harness is needed. A VM's virtual display runs the window on the CPU; say so in the run issue.

Before WD1, `Get-Command hand -ErrorAction SilentlyContinue` must print nothing and `Test-Path "$env:LOCALAPPDATA\hand"` must print `False`; otherwise stop, because the checks assume a clean profile.

| Check | Do | Expect | Capture |
|---|---|---|---|
| WD1 | Check the download against its `.sha256` (the two lines in [`docs/install.md`](../install.md#the-setup-wizard)), then double-click the wizard. | The check prints `True`. The wizard starts. If Windows shows "Windows protected your PC" first, **More info** then **Run anyway** starts it; write down whether it did, because Edge's **Keep anyway** can skip it. No administrator prompt (no UAC dialog) appears at any point. | `wd1-smartscreen.png`, `wd1-wizard-first-page.png` |
| WD2 | Click through with the defaults: the desktop icon box is unticked, "Start Hand" is ticked. Finish. | The wizard's pages, text and the folder `%LOCALAPPDATA%\hand` read correctly, with no clipped text. On Finish the Hand window opens. | `wd2-tasks-page.png`, `wd2-last-page.png` |
| WD3 | In a new PowerShell: `Get-ChildItem "$env:LOCALAPPDATA\hand\bin" \| Select-Object Name`, `hand --version`, `hand doctor`. | The folder holds `hand.exe`, `hand-desktop.exe`, `hand.ico` and `unins000.exe` (`unins000.exe` sits in `%LOCALAPPDATA%\hand`), and `hand-iroh.exe` only when the `edge` release carried it at build time: the log of the setup job that built the wizard has the line `checked hand-iroh-windows-amd64.zip` when it did. When that line is there, `hand-iroh.exe` must be in the folder, and its absence fails WD3; when it is not, `hand-iroh.exe` must be absent. `hand` is found without a path (the `PATH` entry). `hand doctor` shows `desktop` ok, `start menu shortcut` ok, and a `desktop window` row that says the window ran on a CI runner only. A desktop icon exists only if you ticked it. | `wd3-doctor.png` |
| WD4 | Look at the window that WD2 opened, the taskbar and the title bar. | One window, no console window behind or beside it, the Hand icon on the taskbar and in the window. The first card reads "No fleet on this computer yet" and shows a form to name a fleet and choose its folder. Text is sharp at the session's scale. | `wd4-first-launch.png`, `wd4-taskbar.png` |
| WD5 | Close the window. Press Start, type `Hand`, open the result. Then, with the window open, start Hand from Start a second time. | The Start Menu lists one **Hand** with the Hand icon and opens the window. The second start brings the first window to the front and opens no second one. | `wd5-start-menu.png`, `wd5-second-start.png` |
| WD6 | In a terminal: `mkdir wd-fleet; cd wd-fleet; hand init`. In the window press **Look again**. Drag the window narrower than 900 px, then wider. | The fleet appears in the rail, then "Starting the Board…", then the shell with Needs, Tasks and Conversation, with no terminal command from you to start the Board. Below 900 px there are three tabs, Needs, Tasks and Chat; above it two panes. | `wd6-fleet-found.png`, `wd6-starting.png`, `wd6-board.png`, `wd6-narrow.png` |
| WD7 | Windows Settings, Personalization, Colors: choose Dark, then Light. If you can, change the display scale. | The window follows the choice; write down whether at once or only after a restart. Text stays sharp and nothing is clipped at the scale. | `wd7-dark.png`, `wd7-scale.png` |
| WD8 | Type a message in the composer and press Ctrl+Enter. | The message is sent and shows in the Conversation. A fleet with no supervisor says so (a `No supervisor` item in Needs). Write down the exact wording and whether the composer cleared. | `wd8-sent.png` |
| WD9 | With the window open: `hand update`, then `hand doctor`. | The update finishes with the window open and reports its steps; if the channel has no newer build it says there is none, and then you mark WD9 `skip` with "no newer build" and do not count it as a pass. `desktop` and `start menu shortcut` stay ok. Close the window, then start it again from the Start Menu, so the launch is a fresh one and not the old window brought forward: it opens and shows the fleet. | `wd9-update.png` |
| WD10 | **This removes the `hand` you installed.** Install the same build with the script on a profile that has no wizard install, or after WD11 (see the order below): `$env:HAND_INSTALL_VERSION = 'edge'; irm https://raw.githubusercontent.com/atqamz/hand/main/install.ps1 \| iex`, then `hand update --channel edge`. `hand uninstall --dry-run`. WD11 stopped the Board, so start it again before the refusal: in `wd-fleet`, `hand open`. Then `hand uninstall` with the Board running. Run `hand board stop` and `hand watch stop` in `wd-fleet`, close the window, then `hand uninstall` again. If it names a `server stop` command for the fleet's Luvus server, run it and `hand uninstall` once more. | The dry run lists what it would remove and what it keeps (the fleets, `~\.secondhand`, the composer drafts) and changes nothing. The first `hand uninstall` exits 3 and removes nothing: it names `hand board stop` while the Board runs and `hand watch stop` while a watcher runs, and says to close the window while it is open. While the fleet's Luvus server runs (`Get-Process luvus`), a refusal also names the `server stop` command that ends it. After they stop, the last run removes the window, `hand-desktop.exe`, `hand.ico`, the `Hand` shortcut and the `PATH` entry, renames `hand.exe` to `hand.exe.old` and prints the line that deletes it; run that line. A new terminal does not find `hand`. `~\.secondhand` and `wd-fleet` remain. | `wd10-dry-run.png`, `wd10-refused.png`, `wd10-removed.png` |
| WD11 | **This removes the wizard install, `hand` included.** After WD9 and with `hand board stop` and `hand watch stop` not yet run: Windows Settings, Apps, Installed apps, Hand, Uninstall. Run `hand uninstall --dry-run` first. | The dry run says the install was made by the wizard, names `unins000.exe` and changes nothing. The first Uninstall stops and names the two stop commands, and, while the fleet's Luvus server runs, the PowerShell command that ends it. After you run them (the two stops in `wd-fleet` first) and Uninstall again, the wizard closes the window if it is open, removes the files, the shortcut and the `PATH` entry, says it keeps your folders, and leaves `~\.secondhand` and `wd-fleet`. Start Menu has no **Hand**. | `wd11-dry-run.png`, `wd11-blocked.png`, `wd11-removed.png` |

Order: WD1 to WD9, then WD11, then WD10 (it needs a profile without the wizard install, and starts the Board again with `hand open` because WD11 stopped it). If you cannot run the script route, mark WD10 `skip` with the reason. WD3 and WD10 end in screenshots, and an agent can run their commands; only a person can see the rest.

Record each result in the run issue as every other check, `pass`, `fail`, `skip` or `waiting for owner`. When all of WD1 to WD11 pass on a real PC (a skipped or failed check keeps the label; say in the run issue which rows the passes support), change the Windows cells of the window, launcher, wizard, update and uninstall rows in [`docs/platforms.md`](../platforms.md) from "not run on a real PC" to the run issue's link, and change `hand doctor`'s `desktop window` row text in `internal/cli/doctor_desktop.go` in the same pull request. A pass in a VM says "run in a VM (software drawing)" and leaves what a VM does not cover stated: Direct3D 11 on a real GPU driver, scales other than the one session's, several monitors, an input method editor, the console session, sleep and resume, and antivirus or company policy against unsigned programs.

## Teardown

Run it at the end, even after a failure, and again after a logoff. In its first line, write the real path of `D`. It removes the Startup shortcut that `W10` made (and only a shortcut whose arguments name your temporary folder) and the `PATH` entries, stops every process of this run, and deletes the temporary folder. Post your evidence first: the evidence files are in that folder.

```powershell
. "C:\Users\<user>\AppData\Local\Temp\hd-xxxxxx\env.ps1"
$lnk = "$([Environment]::GetFolderPath('Startup'))\Hand dogfood board.lnk"
if ((Test-Path $lnk) -and (New-Object -ComObject WScript.Shell).CreateShortcut($lnk).Arguments -like "*$D*") { Remove-Item $lnk }
foreach ($f in @(Get-ChildItem "$D\fleet*\watch.pid", "$D\home*\board.pid" -ErrorAction SilentlyContinue).FullName) {
  if (Test-Path $f) { $p = [int](Get-Content $f).Split(' ')[0]; $proc = Get-Process -Id $p -ErrorAction SilentlyContinue; if ($proc -and $proc.Path -like "$D\*") { Stop-Process -Id $p -Force } }
}
foreach ($s in @(Get-ChildItem "$D\luvus\sessions" -Directory -ErrorAction SilentlyContinue)) { & $luvus session stop $s.Name }
& $luvus session list --json | Select-String '"running": true'
Get-Process | Where-Object { $_.Path -like "$D\*" } | Select-Object Id, Path
```

The last two commands must print nothing; a `secondhand-` session that still runs belongs to this run, so stop it with `& $luvus session stop <name>`, and a process that runs from `$D` is yours, so stop it by its process ID. Then take the temporary folders out of your user `PATH`, where `install.ps1` put them, and delete the folder:

```powershell
$key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
$path = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
$keep = $path.Split(';', [StringSplitOptions]::RemoveEmptyEntries) | Where-Object { -not $_.StartsWith($D) }
$key.SetValue('Path', ($keep -join ';'), [Microsoft.Win32.RegistryValueKind]::ExpandString)
$key.Close()
[Environment]::GetEnvironmentVariable('Path', 'User').Split(';') | Where-Object { $_.StartsWith($D) }
Set-Location $env:TEMP
Remove-Item -Recurse -Force $D
```

The `Where-Object` line must print nothing. If `Remove-Item` reports a file in use, find the process (`Get-Process | Where-Object { $_.Path -like "$D*" }`), stop it, and run it again; if a file stays locked, delete the folder after the next restart. The shortcut is gone: `Test-Path $lnk` prints `False`, unless the `W10` check found a shortcut of your own, which stays. Your real `~\.secondhand` was never used. Claude Code keeps the temporary folders in its list of trusted folders, and Codex keeps `$D\repo`, the repository the worktrees came from, as a trusted project in its `config.toml`; that is harmless and is not edited here.
