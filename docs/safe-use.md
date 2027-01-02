# Safe use

Hand runs its agents with their permission prompts skipped, as your own OS user, with no sandbox. This page says what that allows, what to do about it, and what no setup of today prevents. Read it before you start a supervisor.

## What runs without asking

Every worker and the supervisor start with the flag that skips permission prompts. No Hand setting turns it off. `hand attempt start` takes `--harness`, `--model` and `--effort`, and no permission option. A [reader](#readers) is the one exception.

| Harness | Flags Hand passes (worker; the supervisor passes the same) |
|---|---|
| Claude Code | `--dangerously-skip-permissions`; a worker on 2.1.53 or later also `--settings '{"skipDangerousModePermissionPrompt":true}'` |
| Codex | `--dangerously-bypass-approvals-and-sandbox --disable hooks --cd DIR` |
| opencode | `--standalone --auto` |
| Antigravity (`agy`) | `--dangerously-skip-permissions`; a worker on 1.4.10 or later also `--settings` with `trustedWorkspaces` |
| GitHub Copilot (`copilot`; workers only) | `--allow-all-tools --allow-all-paths` |
| oh-my-pi (`omp`) | `--auto-approve` |
| Command Code (`commandcode`) | `--yolo -t --skip-onboarding --no-auto-update --safe-mode` |

These come from `internal/harness/harness.go` and `internal/harness/supervisor.go`. The model and effort flags are left out above. On an account with a [share of the week](accounts.md#share-of-the-week), a Claude Code worker and supervisor also get a `statusLine` in that `--settings`. Claude Code and agy use only the last `--settings`, so a worker or supervisor that gets one from Hand drops, without a message, the one a wrapper script on `PATH` passes before `"$@"`, for example with a guard hook. Put those settings in the settings file, which still applies.

Codex asks whether to trust a folder, and the flag above does not skip that. A Codex worker's launch answers it with `-c projects={"WORKTREE"={trust_level="trusted"}}`, which trusts the attempt's own worktree for that one run: no screen shows and nothing is saved in your `config.toml`. For that run Codex loads the repository's `.codex` folder, as after an accepted screen: Hand's model, approval and sandbox flags still win (the effort too, when you set one) and hooks stay off, but the other settings Codex lets a project set, its instructions, shell environment and exec policy rules apply, and a file there that Codex rejects stops the start. Hand gives no such trust when you marked the worktree or the repository `untrusted` there, so your choice stands, or when the worktree does not belong to the main checkout in the project's folder (a project registered as a linked worktree, a submodule or a separate git directory). For a repository you marked `untrusted`, Codex shows its "Folder access" screen instead, which offers to open it restricted. Hand does not answer that screen: the worker waits there and the attempt is not noted blocked, so look at it with `hand attempt read` and answer it yourself. A trust screen that shows anyway, in the other case or from a Codex that ignores the setting, is answered by a key press. Hand presses it when the screen names the attempt's own worktree and, if the screen names a repository root, the project's repository: any other folder or repository is left alone and the attempt is noted blocked. Accepting it makes Codex save the trust in `$CODEX_HOME/config.toml` (`~/.codex/config.toml` by default), for good, and for all of your Codex use and not only Hand's workers. For a worker it saves the project's repository, because a worktree is trusted through its main repository. For a supervisor Codex asks only when the fleet home is in a repository, which Hand does not accept, or is itself a repository root (a fleet home Hand did not create), and then it saves the fleet home. Codex then loads that repository's project config, hooks and exec policies whenever you run it there. `hand attempt start` prints what was accepted as `trusted:`, and the attempt records an `attempt.trusted` event with the folder and the repository (`supervisor.trusted` for a supervisor). Hand never edits `config.toml`. To withdraw the trust, delete the `[projects."PATH"]` entry for the path in the event from that file yourself. To decide it yourself instead, run `codex` once in the repository root and choose Trust: Hand then has nothing to press.

agy asks whether to trust a folder, and the flag above does not skip that. A worker on agy 1.4.10 or later starts with `trustedWorkspaces` set to its own worktree for that one run: no screen shows and nothing is saved in your `settings.json`. For that run the list replaces yours. As after an accepted screen, the repository's hooks and MCP servers then run. A supervisor, and a worker on an older version, gets the key press instead, and agy saves that trust in `~/.gemini/antigravity-cli/settings.json` until you delete the path from `trustedWorkspaces`.

Claude Code asks whether to trust a folder too, and its flags do not skip that. For a worker, Yes covers the project's whole repository and not only the worktree: Claude Code saves it in `~/.claude.json`, for good and for all of your Claude Code use, and asks in none of that repository's worktrees again. Where the screen names a repository, Hand presses it only when that is the project's, and it never presses a screen that would trust your home folder together with the repository. When Claude Code saved the Yes, `hand attempt start` prints what was accepted as `trusted:` and the attempt records an `attempt.trusted` event (`supervisor.trusted` for a supervisor). Claude Code trusts the home folder for one session only, and Hand prints no `trusted:` line for that. To decide it yourself instead, run `claude` once in the repository root and choose Yes: Hand then has nothing to press.

Claude Code also warns about bypass mode until you accept the warning once. A worker on Claude Code 2.1.53 or later starts with `skipDangerousModePermissionPrompt` for that one run: the warning does not show, nothing is saved, and the trust screen still shows. On some of these versions, such as 2.1.53 and 2.1.200, the setting also hides the question about the repository's `.mcp.json` servers, which Hand's `--strict-mcp-config` keeps from starting. Hand does not pass the setting to an older version, because from 2.1.40 to 2.1.52 it also skips the trust screen. That holds too when you accept the warning yourself on those versions.

A new omp install shows first-run setup screens. An omp worker starts with `OMP_SKIP_SETUP=1`, so they do not show and omp saves nothing about them. They ask for a sign-in, a model, the look and the update setting, and none of them grants a permission. Skipped, automatic updates stay at omp's default, off. A process the worker starts inherits the variable.

One prompt still appears. Claude Code asks before a recognized `rm` or `rmdir` of a critical path, such as `/`, your home folder or the working directory, even with prompts skipped. Its docs say no allow rule or hook approves one, and that the check can miss some commands, so it is not a safety control ([Claude Code permission modes, Critical paths](https://code.claude.com/docs/en/permission-modes.md)). In `auto` and `bypassPermissions` modes the prompt shows a two-minute countdown. If it runs out, Claude Code denies the command. After three unanswered prompts in a session it denies the next ones at once.

What you see in Hand for that prompt:

- Luvus reads the pane as blocked and the watcher records `attempt.blocked`. The supervisor consumes that persisted wake when it is ready and may finish its current turn first. Its skill tells it to answer a permission screen the task needs with `hand attempt keys` and to send anything else to you.
- The Board shows a worker's blocked screen under Needs only when no supervisor runs, or after 10 minutes. It shows the countdown as a badge, then `denying…` at zero. The countdown is Claude Code's. The Board denies nothing.
- A paired Companion has the same buttons.

What Luvus reads as blocked for Codex, opencode and agy permission screens, and whether the Board parses them: not verified here. The Board's parser is written for Claude's screens. For Copilot, Luvus 0.14.3 read its trust and permission screens as blocked in one check on Linux; the footer of a worker started with the flags above still says "Manual Approval", although tools and paths run without asking.

Copilot asks whether to trust a folder, and the flags above do not skip that. Hand presses `1. Yes` when the screen names the attempt's own worktree and never `2. Yes, and remember this folder`, which would save the folder in your Copilot config for all your Copilot use. After the trust, Copilot loads the repository's own configuration: hooks (`.github/hooks`, and the hooks in `.claude/settings.json`), MCP servers and skills. It has no flag to turn hooks off, only the `disableAllHooks` setting, so a repository's hooks run in a Copilot worker, unlike `--disable hooks` for Codex. Copilot also does not refuse a model its plan lacks: it prints `Model "X" from --model flag is not available. Using "auto" instead.` and runs on Auto, so a worker meant for another model runs on Auto, which bills differently. For a few seconds after the launch Hand reads the screen above the first prompt line, and when it finds that line it notes the attempt blocked with the model's name; it does not stop the attempt. A line that scrolled off the pane before Hand read it is missed, and a long brief scrolls it off a fraction of a second after Copilot prints it. A signed-out Copilot (`Please use /login to sign in to use Copilot`) is noted the same way.

## What that means

A worker can:

- read every file your OS user can read: `~/.ssh`, `~/.config/gh`, `~/.gnupg`, other fleets, each fleet's `board.token` and the key of its [secrets](#secrets);
- run any command as that OS user;
- push with any credential in reach, and call any API with any token in its environment;
- be steered by text it reads: an issue, a PR, a review comment, a web page or a file.

A git worktree is not a fence. It is a folder.

Hand gives each worker a scratch folder under the fleet home's `scratch/` and points its temporary-directory variables at it, so its temporary files, downloads and build output have a correct default. That folder is not a fence either: it sits in the fleet home, and a worker that ignores the variables or writes an absolute path can still reach anything its OS user can.

## What to do about it

In order of value for cost. The first two matter most.

### 1. Run Hand as its own OS user, or in a VM

Then a worker cannot read your own private files: your own `~/.ssh`, `gh` login and other folders stay out of reach. A dedicated user is not a VM. World-readable files, shared paths such as `/tmp`, network services and anything else that user may use stay reachable. Use a VM you can throw away if you want stronger isolation: share no folder with the host.

On Linux, as an administrator:

```sh
ls -ld ~
chmod go-rwx ~
sudo useradd --create-home --shell /bin/bash hand-agent
sudo -iu hand-agent
```

`ls -ld ~` shows whether other users can enter your home folder. Skip the `chmod` if it already reads `drwx------`. Otherwise `chmod go-rwx ~` closes it, so the new user cannot read your files. It also locks out anything else that reads your home folder as another user or group, such as a web server or a shared group, so skip it if you rely on that and close the folders that matter instead. As `hand-agent`, install Hand and a harness, and log in to the harness there. The account uses its own harness login, so a worker spends that login's quota.

```sh
s=$(curl -fsSL https://raw.githubusercontent.com/atqamz/hand/main/install.sh) && sh -c "$s"
```

To start the Board as that user, name the fleet folder with `--home` (replace `fleets/demo` with yours): otherwise Hand looks in the current directory. `.local/bin` is the installer's default folder (see [Install](install.md#install-a-release)); adjust the path if you installed elsewhere. No command prints a Board login link any more, and `hand open` opens the Hand window of the account that runs it. To reach this fleet from your own account, pair a Companion from the Companion page, or tunnel with `ssh -L`:

```sh
sudo -iu hand-agent .local/bin/hand --home /home/hand-agent/fleets/demo board start
```

To keep the watcher and the Board running without a login, run `sudo loginctl enable-linger hand-agent`, then see [Autostart](autostart.md).

The commands above are Linux-specific and were not run here. Do not run them on macOS or Windows. On those systems a standard (non-administrator) user can be created in the system settings, but this page gives no verified steps for the account, fleet or autostart setup: not verified here.

### 2. Keep secrets out of reach

Give the account only what a hijacked worker could use without harm to you.

- **No keys with push rights to repositories that matter.** The account's `~/.ssh` and `gh` login are the ones a worker uses. Make new ones for it.
- **A narrow GitHub token.** Log the account in with a fine-grained personal access token limited to the repositories in use, with the Contents and Pull requests permissions and an expiry date. GitHub recommends an expiry but does not require one, so set it. GitHub advises the minimal repositories and permissions ([managing personal access tokens](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)). Pass the token on standard input, so it stays out of your shell history:

  ```sh
  gh auth login --with-token < token.txt
  ```

  Delete `token.txt` afterwards. Do not use a broad `gh auth login` from a browser.
- **A protected default branch.** Require a pull request and approving reviews, and refuse force-pushes, so a hijacked worker can propose a change and cannot land one. GitHub blocks force-pushes on protected branches by default. It exempts people with admin permission unless "Do not allow bypassing the above settings" is on, so give the account write access, not admin ([about protected branches](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches)). Keep the account, and any role, team or app it belongs to, off every bypass list in branch protection and rulesets.
- **Signed commits**, if the repository requires them: GitHub then accepts only verified, signed commits on the branch (same page). Sign with a key used only by that account. A key on a FIDO device (`ssh-keygen -t ed25519-sk`) needs a touch for each signature, and an unlocked signing agent signs whatever a process that can reach it asks. To sign with an SSH key:

  ```sh
  ssh-keygen -t ed25519 -f ~/.ssh/id_ed25519
  git config --global gpg.format ssh
  git config --global user.signingkey ~/.ssh/id_ed25519.pub
  git config --global commit.gpgsign true
  ```

  Run in a throw-away home, these made `git log --show-signature` report a good signature. That GitHub shows the commit as Verified once you add the public key to the account as a signing key: not verified here.
- **A clean environment.** Start fleets from a shell with no cloud or API secrets. When it starts the Luvus server, Hand removes `HAND_HOME`, `CLAUDECODE`, `CLAUDE_CODE_*`, `CODEX_*` except `CODEX_HOME`, and `LUVUS_*` except `LUVUS_HOME`. Its panes inherit the remaining environment. Keep a harness folder variable absolute and identical in that shell, the shell that started `hand watch` and the Board: the Luvus server keeps the environment it started with, and panes inherit that, not the later `hand` process's. `PI_CODING_AGENT_DIR` is the one that bites: a mismatch leaves `hand supervisor show` with an empty session and its messages queued, and after the two-minute launch grace the command prints a `note:` naming the agent folder Hand reads and saying the server's environment may differ.

### 3. Do not register repositories that hold production credentials

A worktree holds a full checkout. A `.env` file, a deploy key or a credentials file in the repository is in the worker's hands. Hand has no allowlist of paths. If a repository has them, keep it out of the fleet.

### 4. Review what workers push

Read a worker's PR before you merge it, including its workflow files, scripts and dependency changes. Rotate any token after a run that looked wrong.

### 5. Isolate fleets from each other

Workers of one fleet can read the other fleets of the same OS user, with their `board.token` and databases. Use one OS user, or one VM, for each group of fleets that must not see each other. `~/.secondhand` is per user, so a second user gets its own fleets.

### 6. Board and Companion

- **Private board.** Keep the board on loopback and reach it with the Hand app instead of exposing it. Changing `board.token` signs every client of that fleet out. [Reach the board from a Companion](companion-app.md) lists the paths to the board and who can reach it through each. A LAN address is read-only and sends the token in the clear, and a public hostname needs an access policy in front of it.
- **Pair a Companion, do not send the token.** The Companion page of Hand Desktop signs a Companion in with a code that shows only there, works once and lasts 5 minutes. The fleet's token, from `board.token`, stays valid in a chat or on a clipboard until the file changes. A paired Companion has its own session for 90 days and can do everything the board allows over loopback, including answering agents and typing into them, so treat an unlocked paired Companion like the host's window. One code can pair a Companion with up to 8 fleets, and then a stolen phone reaches all of them: the Companion page ticks only the fleet you are on, so tick another only when the Companion needs it.
- **A paired Companion can sync Hand's own skills.** It may run `hand skills sync` in the fleet and project scopes, without a `yes`: your own `atqamz/skills` moves to its latest commit with a backup, and in a project scope that opens a bump pull request on the project's repository with the host's `gh` login. A third-party skill stays `behind` with its diff and a local source is not applied for the phone. It cannot run `update`, `propose`, `add` (an `https` repository included, whose `review` diff and `yes` are for the host's Board) or `remove`, apply a third-party update with a `yes`, or sync the user scope: use the host's Board, the CLI or Desktop. Every `sync` records a `skills.synced` event with the Companion's name. A stolen phone can also ask the supervisor to do any of this in words, so Revoke it (below).
- **The Board adds a third-party skill only after a review, and fetches from any `https` host it is told to.** `POST /api/v1/skills/add` with a plain `https` repository takes two calls: the first installs nothing and returns every file of the skill (mode, size, binaries marked) ahead of its diff, the second installs only the commit named in `yes`. A diff over 64 KiB is cut, and a `yes` is refused while it is cut, so a skill too large to read there is installed by hand after you read the repository. The fetch is a blind git-only request made as the host session's operator, to any `https` host the request names, local and link-local addresses included; a failing fetch answers `500` carrying git's own stderr, scrubbed of logins and paths.
- **Revoke a lost phone.** Press **Revoke everywhere** beside it on the Companion page. The Hand app has no network path of its own to cut: Revoke closes its live connections. The app signs itself out at the host through the API now (`POST /api/v1/session/revoke`, per fleet, without closing the connection), but a lost phone cannot be relied on to do it: Revoke on the host is the step. **Revoke everywhere** covers the fleets the window is signed in to. For a fleet it is not signed in to, open that fleet and revoke there. When the page says a fleet could not be reached, that fleet's record is still active: press the button again when it is back, and do not rely on the revoke alone. Changing `board.token` signs out every Companion and every client of that fleet: do it for a fleet you cannot reach, or when you cannot tell that the revoke arrived.
- **A worker's page shows its conversation.** `GET /api/v1/attempt/{aN}` returns what a `claude` or `copilot` worker on the host says and one line for each tool, to every client that may read the API: the window on the host, a paired Companion, and a window on another computer that is paired with the fleet. Hand reads it from the file that the harness keeps and stores nothing. It hides the values of `hand secret` and what looks like a token, a key, a login in an address or a `password=` setting. Of a command it shows only the program and words from a fixed list, such as `Ran go test ./harbour`. It cannot know every secret: a short password or a private fact that the worker writes in a sentence stays readable, and so does a value in base64 that is wrapped over lines. Do not put a credential in a brief; give it with `hand secret`. Tool output, file contents and thinking are not shown. The Android app writes the conversation to no file, forgets it when the page closes, and blocks screenshots and the app switcher's picture on that page.
- **Point a tunnel at the peer listener, not the board's address.** A raw forward to `127.0.0.1:7777` arrives from loopback, so the board takes it for your host. `hand board --peer-addr 127.0.0.1:7778` opens a listener where every request counts as remote and proxy headers are dropped, so a Companion behind a tunnel must pair, and the fleet's token opens nothing there. The listener's secret is `board.peer` in `~/.secondhand`, mode 0600: protect it as you protect `board.token`. See [the peer listener](companion-app.md#the-peer-listener). `hand board --iroh` is the same listener behind a program Hand runs for you, `hand-iroh`: it opens an endpoint that anyone who knows its public ID may dial, and the board serves a stranger only the two pairing routes, under its caps. Hand starts it with an empty environment (except `SystemRoot` on Windows, which Go adds for DLL loading), the secret's file path and no secret in an argument. A program in your own `~/.secondhand` or next to `hand` runs as you, so keep those folders yours. See [the hand-iroh sidecar](companion-app.md#the-hand-iroh-sidecar).
- **Never Funnel.** Do not publish the board with `tailscale funnel`, a quick tunnel or any public proxy: one session reaches agents with permission prompts skipped. The board refuses requests that Tailscale marks as Funnel traffic, but it cannot tell other public proxies from a tunnel.
- **Alert links name no machine.** The link in an alert, `handboard://open/<fleet id>/...`, holds the fleet's id and an item's ref, and no token, address or machine name. The alert feed carries the same text over the iroh link, and a notify service such as ntfy.sh still reads it: keep it short and use a long random topic.

### What Hand checks before running git

Hand runs git in your projects: `git fetch` and `git worktree add` to start an attempt, and `git status` and `git worktree remove` to clean one. Some settings in a project's git configuration name programs that git runs, for example `core.sshCommand`, a filter's `smudge`, a credential helper, a config-defined hook or an included file. Hand records the values of those settings when a project is registered (a project registered by an earlier version records them the first time Hand runs git in it) and refuses to run git in the project if they have changed since: it runs nothing, exits 2 and names the settings that changed. Read them with `git -C REPO config --list --show-origin`, then accept them with `hand project trust PROJECT`. `hand doctor` has a row for each project.

The check covers the repository's own configuration (with the files it includes and a worktree's own `config.worktree`) and `.git/info/attributes`. It does not cover the global or system git configuration, the environment, a submodule's own configuration or the programs on your `PATH`. Because a submodule's configuration can name programs, Hand starts no git command inside a submodule. It does not look for uncommitted files in one, but `hand attempt clean` still refuses a worktree that holds a submodule checkout. It does not fetch them either, so run `git submodule update` yourself when the project's folder needs one. Before it cleans, Hand also checks what the attempt's worktree reads: a worktree without the `core.sshCommand` or a line of the `.git/info/attributes` that the project's folder has is refused, also when you set `core.sshCommand` by branch or folder. `hand skills` makes the check too, before it acts on a project's checkout and again before each `git status` there. With `--project` it uses this fleet's record. Without it, Hand looks for records of the repository that the checkout belongs to, and for a linked worktree also of the repository that holds its git folder, in this fleet and in every fleet this machine knows, and each of them must accept the settings. When the database of the current fleet is damaged, unreadable, locked or newer than this `hand`, `hand skills` runs nothing in the checkout and stops with that error. The current fleet is the one that `--home` names, else the one that holds the current folder or that `HAND_HOME` names; when those two differ, neither is current. A missing database stops the command in the same way only when the folder that `--home` or `HAND_HOME` names still holds `fleet.home`. A checkout that no fleet has a record of (one that is no project, a project of another fleet whose database this `hand` cannot read, or a worktree outside the fleets' `worktrees` folder whose git files lead to another repository) is not checked, so git there runs what its settings name. That also holds for a folder that a link in the fleets' `worktrees` folder leads to, when the command is not started by the path through `worktrees`. Inside the fleets' `worktrees` folder (`~/.secondhand/worktrees`, or under `$SECONDHAND_HOME`) such a checkout is refused instead, because a worker can point its worktree's git files at another repository, or put a link in the worktree's place; a link is seen only when the command is started by the path through `worktrees`. On a machine that runs workers for a host, `hand skills` does not read the records of the joined fleets, and their worktrees lie outside that folder. `hand skills` also refuses to update, sync or remove a skill folder that holds a git repository or a submodule. Some commands run git without the check, with commands that run no program a setting names: `hand report add` from a worktree without `--attempt` runs `git rev-parse --show-toplevel`, `hand skills outdated --all` and the Board's skills list run `git rev-parse`, and `hand pr` runs `git remote -v` in each project's folder to find a gate list. It is not a sandbox, so the account separation above stays the boundary. Reading the settings and running the command are two steps, so a change made between them is caught by the next command. A project registered by an earlier version accepts the settings it has when Hand first runs git in it: read `git -C REPO config --list --show-origin` once after you upgrade.

### What Hand runs to list models

Hand lists the models of each harness with one command each, with no prompt and no model call, so it spends no tokens. The watcher runs every installed harness's listing command unattended whenever a list is stale or missing, not only for the harnesses a worker uses:

| Harness | Command | What Hand keeps |
|---|---|---|
| Claude Code | `claude -p --input-format stream-json --output-format stream-json --verbose --no-session-persistence`, with one `initialize` request on stdin | the `models` array of the answer: name, display name, supported efforts. The answer also holds `account` data and the command list; Hand's decoder declares neither and drops them |
| Codex | `codex debug models --bundled`, else a read of `$CODEX_HOME/models_cache.json` | slug, display name, visibility, effort levels. Not `identity`, `etag` or any instruction text |
| opencode | `opencode models --standalone`, then `opencode api --standalone GET /api/model` | model names, one per line, and from the answer only each model's provider, id and variant ids; Hand's decoder declares nothing else, so the provider settings the answer carries, which can hold a key, are dropped, and a failed or unreadable call only leaves the variants out. Never without `--standalone`, which leaves a server running; never another `api` call, `auth export` or `debug config`, which can print a key |
| Antigravity (`agy`) | `agy models` | id and label |
| GitHub Copilot (`copilot`) | `copilot help config` | the quoted names under `model`, and `auto`. The page also describes every setting; Hand reads nothing else from it |
| oh-my-pi (`omp`) | `omp models --json` | each model's `selector`, name and `thinking` levels. Never `models.db`, a SQLite catalog |
| Command Code (`commandcode`) | `cmd --list-models` | each row's id and description, and nothing else. It prints no effort. It listed its models with an empty `HOME` and no login here, but it may reach the network, and Command Code has its own telemetry settings, so treat the listing as a command that may make a request, as Claude Code's may |

Each is also run as `<harness> --version`, whose first line is kept. Every run has a time limit (5 to 30 seconds), a 4 MiB output limit and no terminal. A run that lists models is not killed when Hand stops waiting for it, because it may be renewing its login and a kill then can sign you out: see [A program that is left to finish](vocabulary.md#a-program-that-is-left-to-finish). It gets only `PATH`, the home folders and the variables its own harness reads (`ANTHROPIC_*`, `CLAUDE_*`, `CLOUD_ML_*` and the AWS region and profile for Claude Code, `CODEX_*`, `OPENCODE_*`, `COPILOT_*`, `PI_*`, `COMMAND_CODE_*`, `COMMANDCODE_*`, `CMD_LOCAL_ONLY` and `CMD_DISABLE_REMOTE_MODEL_CATALOG`), not the rest of your environment. Claude Code runs in the fleet home, or the current folder, so its project settings apply. Its stderr is read only for agy's sign-in line and is never printed or stored. Hand reads no `settings.json`, `config.toml`, `opencode.json`, `config.yml` or `auth.json`: it only compares the size and modification time of a few of them to know when a list is stale. Nothing is cached but names, labels, efforts and sources, in `~/.secondhand/models/` (folder mode 0700, files 0600): a token, an API key, an account email or an organisation reaches neither that folder, an error, nor a log. If a harness prints one in the part Hand decodes, the decoder keeps it out; tests feed each reader an invented secret and check that it appears nowhere.

Claude Code may reach the network on its own while it answers (an authenticated `GET /v1/models` when you turned on gateway model discovery, and its fast-mode check): that is what every Claude Code start does, with the variables it gets here, and not verified here for a subscription login.

## A second machine that runs workers for a host

`hand runner join` makes this machine a [runner](vocabulary.md#runner) of another machine's fleet. The host can make this machine do almost anything your user can do. The project list chooses where a worker starts; it does not confine it. Join only a host you trust as you would trust a shell on this machine. The host writes the brief, the worker runs with its permission prompts off, and the host can read its screen. The host can also list the Claude and Codex accounts of this machine, add a name to its `accounts.json`, and take one out and sign it out. It gets names, folders and whether each is signed in, never a login. The host can also see a sign-in that you start from it, and the code you paste: the screen and your keys pass through the host's memory and the encrypted connection while the sign-in is open, and neither machine keeps them. The steps above apply to the user that runs `hand runner run`: a user of its own, or a VM, with no secret that the host must not reach. `hand runner remove NAME` on the host ends the pairing, and the runner is refused from then on. An open sign-in ends with it at once, or after at most 2 minutes when the two machines are not connected at that moment; the host forgets its side at once. When `hand runner run` is killed during a sign-in and not started again, the sign-in program stays open on that machine for at most 16 minutes. The removal does not stop a worker that already runs on that machine, which you stop there.

Files go to the runner only when you attached them to the task that starts there, and only the runner of that start can read them, until it has answered it. Files go from the runner to the host only when a report of a worker names them, and both sides limit this.

- **The runner gives away** only files in `reports/tN/` and `shots/tN/` of its own folder for that fleet, for the task of the worker that reports. A path anywhere else, such as `~/.ssh`, and a link, a second hard link, a folder, a device, a pipe or a name that starts with a dot is refused, so a path that hostile text puts into a report sends no key or login file. This does not hold back a worker that itself copies a secret into one of these folders: it has the access of the runner's user, and it could as well write the secret into the report.
- **The host accepts** only a file that the text of the report names, from the runner that runs the attempt, within the [limits](second-host.md#workers-on-a-second-machine). The host chooses the folder, `reports/tN/aM/`, and the name, never writes over a file, and gives the file its name only when its size and SHA-256 are right. Nothing opens or runs the file when it arrives. Its content is still what a worker on another machine made: treat it as data, and look at what it is before you open it in a program.

## What no setup of today prevents

- **Prompt injection that uses access you gave.** A worker that reads hostile text in an issue, a PR or a page can be persuaded to use the repositories, tokens and network it already has. Steps 1 to 4 limit what it can reach. None of them stops it from writing bad code inside that reach, and a prompt would not stop it either: Claude Code's own docs say `bypassPermissions` "offers no protection against prompt injection or unintended actions".
- **One agent typing into another.** Every pane's environment carries `LUVUS_SOCKET_PATH` and `LUVUS_API_ADDRESS`. A worker, or the supervisor, can list the fleet's panes through the Luvus socket and send keys or prompts to the others, including the one that shows a permission prompt. On the same host and OS user, a permission prompt is friction for a hijacked agent, not a boundary. Hand does not prevent this. Only a separate OS user or VM does.
- **Programs git runs for you.** Hand now refuses to run git in a project whose program-naming settings changed. The check has the gaps listed under [What Hand checks before running git](#what-hand-checks-before-running-git), and it does not stop a worker that already runs as your OS user.
- **A compromised worker as your own OS user.** Without steps 1 and 2, it has all of your access.
- **Isolation between workers of one OS user**, egress control, protection of `board.token` from its own fleet's workers, and an audit log. Hand has none of these.

## Readers

`hand attempt start --reader --harness claude --model MODEL --input FILE --prompt-file BRIEF.md tN` is for text that a stranger wrote, such as an issue, a log or a mail ([Reader](vocabulary.md#reader)). Give the files to a reader instead of a worker or the supervisor.

A reader is Claude Code with the tools `Read`, `Grep` and `Glob` only, in a folder that holds copies of the files. It gets no permission to skip, no MCP server, no project rules and no worktree, and of the environment only the variables that find your login, your proxy and your certificates. Before each start Hand runs the same Claude Code against a stand-in for the API on this machine and refuses the start when one of the reaches it tries succeeds. Hand writes the report itself and quotes every line of the answer, so a line in it counts as no review, delivery or script.

What this does not protect:

- **The report can be false.** A hostile file can steer what the reader says, and the supervisor, which runs without prompts, reads it. The quote marks tell a model that the lines are data; they cannot make it obey that. Do not let a report alone decide a step that you cannot undo.
- **The limits are Claude Code's own code.** There is no sandbox: the process runs as your user with your login. The check before a start finds a release that breaks one of the limits it tries, and nothing else.
- **Settings that an administrator manages still apply**, their hooks included.
- **Your account's e-mail address** is in the reader's context when it uses a plan login, so a report can name it. The reader has no tool that sends it anywhere.
- **The transcript** under `~/.claude/projects` keeps the text the reader read.
- **On macOS** nothing ends Claude Code when the process of Hand that started it dies, so it can run on past the 15 minutes until it ends by itself. Linux ends it.

A login by lower-case `https_proxy`, Amazon Bedrock, Google Vertex or `apiKeyHelper` does not work, because a reader does not get what they need. A reader needs Claude Code 2.1.354 or newer, and runs on Linux and macOS, on this machine only.

## MCP servers in workers

A Claude worker starts with `--strict-mcp-config` and no MCP server. Before, it inherited every server in your own Claude config, and one such server can drive a logged-in browser: a worker that follows text from an untrusted issue then had a path to it. `hand attempt start --mcp browser` adds one MCP config, the set `mcp/browser.json` of the fleet home (or a path inside it, like `--mcp mcp.json`) that you maintain, for the tasks that need a credentialed or logged-in browser; see [MCP](vocabulary.md#mcp). Hand never reads your Claude config. `claude` and `codex` support the flag: a Codex worker gets only the set's servers, passed as `-c` overrides, and every server of the repository's `.codex/config.toml`, and every server that `codex mcp list` shows outside the set, is disabled for it. A repository server with the name of a set server merges into that server. The start stops when the repository gives it `env`, `http_headers`, `env_http_headers` or `environment_id`, or a setting of how it is started or reached that the set did not give, such as `args`, `cwd` or `env_vars`. Other settings for that name, such as tool lists and timeouts, apply. A stopped start shows as an `exited` attempt, and `hand attempt show` and the supervisor's wake give the line with the reason. Opencode, agy, Copilot and omp keep loading the servers of their own configuration, Hand claims no isolation for them, and the flag is refused for them. On Codex the launch holds the set's server names, keys and values that do not look like a secret, and it is stored in `hand.db`, shown by `hand attempt show` and the Board and visible in `ps`: write every token as `${VAR}`, which the worker's start refuses unless the variable is set and not empty in the worker's pane, and never as a literal. `--mcp none` is no server, also when a default is set (below). Put in a set only servers you would let any instruction in that task's text reach.

A default saves typing `--mcp`: `hand mcp default browser` makes `browser` the set of every later Claude or Codex worker in the fleet, `hand mcp default --project app browser` only that project's, and `none` turns a level off. A default is wider than a flag: it reaches every task, including one that follows text from an untrusted issue, so set one only for servers you would give every worker, and prefer `--mcp` for a single task. Only you set a default; the supervisor never runs `hand mcp default`. A default refuses a start on opencode, agy, Copilot or omp, which have no strict MCP mode, until you clear it.

A set file is not hidden from a worker: workers run as your user with no sandbox, so any worker can read every file in `mcp/`, and a token written into one is a token every worker holds. `hand mcp list`, `hand mcp check`, `hand doctor` and the API read a set file, read-only, and print server names and the path of a value that looks like a literal secret (`SET.SERVER.env.KEY`), never the value, a URL or a command. A name is shown only when it looks safe: 1 to 64 of letters, digits and `_ . @ : / space -`, and unchanged by `internal/redact`; any other server, key or set name shows as `server #N`, `key #N` or `set #N`, N counting in name order, so a secret written as a name is not printed. That check is a guess from the value's shape: it misses a short or oddly named secret, so a clean `mcp secrets` row is not proof. Keep a set file out of git, mode 0600 on Unix, and put in it only what a worker may hold. Name a [secret](vocabulary.md#server-secret) in `env` instead of writing a token.

### Shared MCP servers

A set with a `hand.shared` key makes Hand run one copy of a stdio server as a local HTTP service that every worker with that set connects to, instead of one process per worker ([MCP](vocabulary.md#mcp)). That widens what a worker can reach, in these ways:

- The service listens on `127.0.0.1` and has no authentication. Any process of any user on the machine can connect to its port and call its tools, not only the workers: a local web page cannot be stopped from sending requests to it by Hand. Hand refuses to keep a service that also accepts connections on another address of the machine, but it does not check what the server does with the connections it gets.
- Workers share one server state. A shared browser server is one logged-in browser: a worker that follows text from an untrusted issue can read or change what another worker's task left open in it. Share a server only where that is acceptable, and keep a browser that holds a login out of a set you give to tasks that read untrusted text.
- The service outlives the attempt that started it, for `idle` (10 minutes by default; `0` is never) after its last worker ends, and keeps running whatever the fleet is doing. `hand mcp status` lists it with its state, `hand doctor` and `GET /api/v1/mcp` show the same state, and `hand mcp stop NAME` ends it. `hand update` that replaces the binary stops it too, and `hand uninstall` refuses while it runs. A server that keeps failing while a worker uses it raises the alert `mcp.down` in the Hand app and the Alerts page, but not through the `notify` command; a service that was killed outright, or a server that hangs while it keeps listening, raises none, so check `hand mcp status` or `hand doctor` when a worker reports that its tools are gone, knowing that for a server that hangs while it listens they show `up` and `ok`: a server that does not answer is only found by its tools failing, and `hand mcp stop NAME` followed by a new `hand attempt start` replaces it.
- The server's `env` from the set file reaches the service process, and so a token in it is in that process's environment, readable by your user's other processes as before. The config a worker is given never holds the server's `env`, only the service's URL, but the set file itself stays readable by every worker, as above.
- On Linux the server is killed when its service process dies, even by SIGKILL. On other systems, and for a process that a `bridge` command started in turn, a service that was killed without a chance to stop it leaves the server running with its port and, for a browser, its windows; `hand mcp stop NAME` and the stop in `hand update` do not find that process, so end it yourself.
- The service's output goes to `mcp-run/NAME.log` in the fleet home, readable by workers; a server that prints a credential writes it there. Hand does not read or filter it, except for a server that names a [secret](vocabulary.md#server-secret): there Hand replaces the stored values as the server writes. A signed-in window or phone can also open `mcp-run/NAME.log` in the Board's file view, and a server may write secrets there.
- A `bridge` command runs whatever the set file says, with a POSIX shell for `{cmd}`: put in it only what you would run yourself.


## Secrets

`hand secret` lets an agent use a secret by its name: `hand secret run --env API_TOKEN=staging-api --reason "Smoke test" -- ./script` puts the value in the environment of that one program ([Secret use](vocabulary.md#secret-use)). The operator adds the value and can let it be used at `always`: on the host, in the Hand window ([Secrets](desktop.md#secrets)) or with `hand secret add NAME` and `hand secret allow NAME always` in a terminal. A new secret is at `ask`: a worker's run with it makes a [secret card](vocabulary.md#secret-card) with the exact command, and nothing runs until the operator answers.

It prevents accidents: a value used this way does not land in a chat, a transcript, a set file, a command line or a search result, and each use through Hand is recorded.

An [MCP server](vocabulary.md#server-secret) gets a secret the same way, after you allow that exact server once. Allowing it goes further than one command:

- Every worker with the set can use the server's tools. A shared server has no authentication, so any process on the machine that reaches its port uses the secret through it.
- The answers of the server to a worker are not filtered. A server that returns the value gives it to the agent.
- A server that a harness starts takes `HOME` and the temporary folder from the process that starts it, so a worker can point a server that reads its config there at other files.
- The replacing in a shared server's log misses wrapped base64, base64 inside longer base64, hex, split values, JSON-escaped values such as a key of several lines logged with `\n`, and values added after the server started.

It does not do the following.

- **It is not a wall against a hostile worker.** Every worker runs as the same user as Hand, so a hostile one can reach the values. It can read the database and `~/.secondhand/secret.key` together, or read the memory and environment of a running program. It can make its own pseudo terminal, which passes the terminal rule, or sign in to the Board as the Hand window does and send the window's [secret requests](api.md#secrets), and then answer a card, set a secret to `always` or read a kept output. It can change the database, the history included. Only a separate OS user or machine gives more.
- **It does not separate two fleets.** One key serves every fleet of the user, and a worker of one fleet can read another fleet's database.
- **It trusts the program it runs.** The program has the value and can send it anywhere or write it to a file, and Hand does not look at files. At `always`, any worker can use the secret with any program. A script that passes the value on should use a file or standard input and not an argument, which other processes can read.
- **An answer covers what the card shows, and no more.** The program, its `#!` interpreter and the files that its arguments name are compared before the start. An argument names a file as a path alone, as `@FILE` or as `--option=FILE`. A file named in another form is not compared, and neither is a file or a module that the program opens by itself. When the system cannot start the program that `env` finds first on the search path, although the file is executable, `env` can take a later one, which the card does not show. `HOME`, the temporary folder, the language and `TERM` are not compared either. The reason on the card is the worker's own words. Never type a value into the note of a card: the note is stored as the answer and agents read it.
- **A crash can keep the value.** A crash record of the system, such as a core dump, can hold the program's environment.
- **The replacing of values in output catches accidents only.** It knows the value, its base64 and URL forms and what else looks like a secret. It does not know wrapped base64, hex, a reversed or a split value.
- **It does not protect a stolen disk** that is not encrypted: the key and the values are both on it.
- **It does not erase.** After `remove`, or when a task closes, old encrypted bytes can stay in the database's free pages, its write-ahead log and older backups.

A backup of `hand.db` is of no use without the key, and the key is in no backup: keep your own copy, away from the backups. Without it you type every value again. A fleet copied to another machine has its secret names and no usable values: remove each secret there and add it again.

## Planned, not built

None of this exists yet. The operator's safe-mode study describes them. It is not in this repository. Which of them get built is decided after this page has been read.

- Read-only roles for Codex, opencode, agy and Copilot workers.
- A sandbox. The study advises against a sandbox that Hand builds itself.

Until then, the setup above is the only protection.

## What each harness offers instead

Hand passes the flags above and none of these. Each is the harness's own feature, from its documentation as fetched on 2026-10-22 (UTC). Not verified here: that any of them works under Hand.

| Harness | What Hand passes | What the harness offers instead |
|---|---|---|
| Claude Code | `--dangerously-skip-permissions` | Modes `default`, `acceptEdits`, `plan`, `auto` (a classifier reviews each action), `dontAsk` and `bypassPermissions`. Allow, ask and deny rules. A Bash sandbox on Linux and macOS, none on native Windows. [Modes](https://code.claude.com/docs/en/permission-modes.md), [rules](https://code.claude.com/docs/en/permissions.md), [sandbox](https://code.claude.com/docs/en/sandboxing.md) |
| Codex | `--dangerously-bypass-approvals-and-sandbox --disable hooks --cd DIR` | `--sandbox` with `read-only`, `workspace-write` or `danger-full-access`, and approval policies. The Auto preset uses workspace-write and approval on request, with network off by default. Codex recommends it for version-controlled folders and read-only for others. [Agent approvals and security](https://developers.openai.com/codex/agent-approvals-security) |
| opencode | `--standalone --auto` | Per-tool `allow`, `ask` and `deny` with patterns, per agent. Without `--auto` the defaults already allow most tools. `--auto` approves whatever is not denied. [Permissions](https://opencode.ai/docs/permissions/) |
| Antigravity (`agy`) | `--dangerously-skip-permissions` | `permissions.allow`, `ask` and `deny` in its settings file, where deny wins over ask and ask over allow. Commands ask by default. `agy --help` also lists `--mode` and `--sandbox`: the docs page does not describe them, not verified here. [Permissions](https://antigravity.google/docs/permissions) |
| Command Code (`commandcode`) | `--yolo -t --skip-onboarding --no-auto-update --safe-mode` | `--permission-mode` with `default`, `plan`, `accept-edits`, `dont-ask` and `yolo`. `--yolo` skips every permission prompt and `-t` the trust prompt of the folder; neither was seen to ask in a probe. `--safe-mode` runs no installed mod, so a repository's mods do not run in a worker, as `--disable hooks` does for Codex. A sandbox was not checked here, so assume none: approval is permission design, not containment |
| oh-my-pi (`omp`) | `--auto-approve` | Approval modes `always-ask`, `always-ask-cached`, `write` and `yolo` (`--approval-mode`), and `--tools=NAME,...` to enable only named tools. It has no OS sandbox, so approval is permission design, not containment. [Approvals](https://omp.sh/docs/approvals) |
