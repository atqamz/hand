# Run a fleet on a second host

This page takes an empty Linux machine with no desktop, such as a server or a virtual machine, to a fleet that keeps running after a reboot and that the Hand app on your phone opens. The commands for the unit, `hand doctor` and the Board's flags are covered by tests. The whole path, with a reboot, has not yet been run on a real headless machine, so report any step that does not match what you see ([Platform support](platforms.md)).

What you need:

- Linux with systemd, a user you can log in as over SSH, and `sudo` once, for the packages and the linger step.
- `git`, `curl` and `sh`.
- Internet access from the host: the Hand app reaches the Board through [iroh](companion-app.md#the-hand-iroh-sidecar) and a public relay, so the host opens no port and needs no public address.
- The Hand app on the phone. No release is published yet: build it from `android/` ([README](../android/README.md)).
- A harness you can sign in to, and a GitHub account and the GitHub CLI (`gh`) if the workers open pull requests (step 4).

Hand installs no harness and signs in for no one. It never copies a login from another machine: you sign in on the host yourself.

## 1. A user for the fleet

Use your own account, or make a dedicated one so a hijacked worker reaches less ([Safe use](safe-use.md#2-keep-secrets-out-of-reach)). From an account with `sudo`, make the user and turn on linger, which keeps its user manager, and so its services, running from boot with no login:

```sh
sudo useradd --create-home --shell /bin/bash hand-agent
sudo loginctl enable-linger hand-agent
```

For your own account, run only the second command with your name. Then log in as that user. The rest of the page runs as that user over SSH (add your key to its `~/.ssh/authorized_keys`), or in `sudo machinectl shell hand-agent@`. `sudo -iu hand-agent` starts no user session, so `systemctl --user` fails there with `Failed to connect to bus`.

## 2. Install Hand

```sh
s=$(curl -fsSL https://raw.githubusercontent.com/atqamz/hand/main/install.sh) && sh -c "$s"
export PATH="$HOME/.local/bin:$PATH"
hand update
```

The installer puts `hand` and `hand-iroh`, the sidecar that carries the app's connection, in `~/.local/bin`. Add that folder to the `PATH` of your shell profile too: the unit in step 6 keeps the `PATH` of the shell that writes it. `hand update` also installs the Hand window, which a host with no display never opens.

`hand unit board --headless` and the `linger` and `board at boot` rows of `hand doctor` are newer than v0.16.0. If `hand unit board --help` fails or does not list `-headless`, install the `edge` build instead of the latest release: `s=$(curl -fsSL https://raw.githubusercontent.com/atqamz/hand/main/install.sh) && HAND_INSTALL_VERSION=edge sh -c "$s"`.

## 3. Install a harness and sign in

Install a harness by its own instructions ([Install](install.md#requirements)), then sign in with its own command. Run it from the SSH session.

```sh
claude auth login
codex login
```

Sign in on each machine with these commands. Do not copy a login file from another machine: a tool renews its login, and a renewal on one machine can end the copy on the other. Codex documents this and asks for one `auth.json` per machine ([Codex: auth in CI](https://learn.chatgpt.com/docs/auth/ci-cd-auth)).

`hand doctor` has a `signed in` row for each installed harness and for `gh`. It runs the tool's own status command, prints nothing the tool answers, and reads no credential file. `claude` and `codex` have one. Another harness shows `unknown`, because it has no status command that Hand can run: a signed-out one shows only when a worker stops at its login prompt.

## 4. A narrow GitHub token

Skip this when no worker opens a pull request. A worker uses the `gh` login of this account, so give the account a token that can do little ([Safe use](safe-use.md#2-keep-secrets-out-of-reach)). Install `gh` by its own instructions if it is not on `PATH` ([cli/cli](https://github.com/cli/cli#installation)).

1. In GitHub, create a fine-grained personal access token. Limit it to the repositories the fleet works on, give it the **Contents** and **Pull requests** permissions (read and write), nothing else, and set an expiry date.
2. Copy it into `token.txt` on the host through a channel you trust, then pass it on standard input so it stays out of your shell history and `ps`:

```sh
gh auth login --with-token < token.txt
gh auth setup-git
rm token.txt
```

`gh auth setup-git` lets `git push` to an `https://` remote use that login. Keep the default branch protected, so a hijacked worker can propose a change and cannot land one.

## 5. Make the fleet

```sh
mkdir -p ~/fleets/demo
cd ~/fleets/demo
hand init
hand doctor
```

`hand doctor` runs here without a desktop. Every `fail` row names its fix. A `signed in` row that says `fail` shows the exact login command to run; one that says `ok` has a login the tool accepts. Rows for `linger` and `board at boot` appear on a Linux host with no `DISPLAY` or `WAYLAND_DISPLAY`; the `board at boot` row is `fail` until you finish step 6, and `linger` is `fail` when step 1 did not enable it.

## 6. Start the Board at boot

A headless host has no desktop session to start the Board, so the unit must not wait for one.

```sh
mkdir -p ~/.config/systemd/user
hand unit board --headless --iroh > ~/.config/systemd/user/secondhand-board.service
systemctl --user daemon-reload
systemctl --user enable --now secondhand-board
```

`--headless` writes `WantedBy=default.target` and no `After=graphical-session.target`, which a host with no desktop never reaches. `--iroh` adds `--iroh` to the Board's command, so the Board starts the sidecar the app dials; it needs the default loopback `--addr`. Without `--headless`, the unit is the one [Autostart](autostart.md#linux) describes.

Run `hand unit board --headless --iroh` again, and `systemctl --user daemon-reload`, after you install a harness into a new folder.

## 7. Check it

```sh
cd ~/fleets/demo
hand doctor
```

The `linger` row and the `board at boot` row are `ok`, and the `iroh` row is `ok` while the sidecar is ready and shows its endpoint ID in `iroh_id`. `unknown` in either row means Hand could not find a systemd user session or run `loginctl` or `systemctl`; the row says why. If you are in an SSH session and the `systemd` row is `info` or both rows say `no systemd user session in this shell`, check `echo "$XDG_RUNTIME_DIR"`: if it is empty, run `export XDG_RUNTIME_DIR=/run/user/$(id -u)` and run `hand doctor` again; otherwise check that `$XDG_RUNTIME_DIR/systemd/private` exists and `systemd-run` is on `PATH`.

Then reboot the host from an account with `sudo` (`sudo reboot`), and **do not log in as the fleet user**. Wait for it to come back, log in over SSH, and run `hand doctor` again from the fleet folder: the `board` row is `ok` and `systemctl --user status secondhand-board` shows the unit running since the boot, not since your login.

## 8. Pair the phone

On the host:

```sh
hand companion link
```

The link, `handboard://c#…`, is a credential for 5 minutes and one use. It prints to your terminal only: do not paste it into an issue, a report or a log. It prints no QR code. Move it to the phone through a private channel, or draw it as a QR code with `qrencode -t ansiutf8` if you have installed `qrencode`, and then open it in the Hand app, scan it, or paste it there. The app shows the host it is about to pair with. Confirm that it is yours.

The fleet opens in the app. After a reboot with no login, the app opens it again: nothing on the host needs you.

## Workers on a second machine

The host above can start workers on another machine, a [runner](vocabulary.md#runner), such as a laptop. The runner dials the host, so it opens no port either. Read [Safe use](safe-use.md#a-second-machine-that-runs-workers-for-a-host) first: the host can make the runner do almost anything your user can do there. Install Hand, the same build as the host's, and sign in to a harness on the runner. The runner also needs Luvus, as `luvus` on the `PATH` of `hand runner run`: Hand downloads and pins none there. Clone the project on the runner first; its `origin` must name the same repository as on the host.

```sh
hand runner link                        # on the host, from the fleet folder
hand runner join --name laptop LINK     # on the runner, and type yes
hand runner project add demo ~/code/demo
hand runner run                         # keeps running; it is not a service
hand runner list                        # on the host
hand attempt start --runner laptop --harness claude --prompt-file brief.md t1
```

The last command assumes that the host fleet has a project `demo`, which `hand runner project add` names too, and a task `t1` of it whose brief is in `brief.md`.

`hand doctor` on the host has a `runner NAME` row for each paired runner. On the runner it has a `runner of fleet ID` row and one row for each added checkout, beside its own `signed in` rows.

`--account NAME` on such a start names an account in the runner's own [`accounts.json`](accounts.md), and `hand account` there lists them. While `hand runner run` runs there, the Board of the host can [list, add and remove them, and sign in to them](api.md#accounts) too. The logins stay on the runner: only names, folders and states come to the host, and during a sign-in that you start from it the screen of that sign-in and what you type there.

To let a worker there repair its pull request after a review, clean its attempt and start with `--continue`. The new worker runs on the same runner, on the same branch, and `--runner` is not needed:

```sh
hand attempt clean a1
hand attempt start --continue a1 --prompt-file fixes.md t1
```

`hand runner run` watches the workers it started, as the host watches its own: a worker that is blocked, ends a turn without a report, reaches a usage limit or ends wakes the supervisor on the host. `attempt keys` does not reach a runner, so answer a blocked worker on that machine.

When the host has not heard the runner for 45 seconds, as when the laptop sleeps, it shows the runner as [unreachable](vocabulary.md#unreachable-runner). Nothing is ended or moved. The runner goes on watching its workers, and the host hears what happened when it is back. Orders are [held](vocabulary.md#held-order) and run when it is back. `stop` and a plain `clean` run however late; a start, a message and a `clean` that discards are refused after 24 hours. A message the runner was sending when it stopped is not sent again. When the runner refuses or fails a message, a `stop` or a `clean`, the supervisor is woken with `order.failed` and the reason.

The files that you attached to the task with `hand task attach` go with a start: the runner fetches them first, and the worker starts when all are there. The worker's brief names them in `attached/aN/` of the runner's folder, outside its worktree, so they enter no commit, and `hand attempt clean aN` removes them. One start carries at most 20 files of 32 MiB each and 64 MiB together. A start with `--continue` sends the files that are attached then once more, into the folder of the new attempt, and the brief says that the old folder is gone.

A file that a worker there names in its report comes to the host by itself: a path on a `Delivered:` line, and the absolute path of a picture (`.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.bmp` or `.svg`) anywhere in the text. The worker must write it to one of two folders of the runner, `reports/tN/` or `shots/tN/` of its own task, which its brief names. The file then lies in `reports/tN/aM/` of the fleet folder on the host, and the report names it there, so it opens like the file of a worker on the host. A `file:///` link in the text stays as the worker wrote it. Nothing else of that machine is copied, listed or searched. The limits are 32 MiB for a file, 20 files and 64 MiB for a report, and 200 files and 256 MiB for an attempt.

The report does not wait for its files. `hand report show rN` lists those still on their way, `hand runner status` on the runner counts them, and after a cut the transfer goes on where it stopped. When a file stays behind, the report ends with a line `Not on this machine:` that says which and why, and the worker reads the same reason when it reports. One case has no reason: a host that is restored from a backup older than the arrival of a file shows that file as on its way for ever, because the runner has already removed its copy. See [what the host takes from a runner](safe-use.md#a-second-machine-that-runs-workers-for-a-host).

After `hand update` on one machine, update the other too. Until then the host refuses the runner, and both say `needs update`. A `hand runner run` that was already started keeps the old build, so restart it.

When the runner is not coming back, `hand runner remove NAME` on the host lists what would be lost, and `hand runner remove NAME --yes` [removes it](vocabulary.md#removing-a-runner). Then the task can start again. A worker still running on the removed machine is not stopped by that: stop it there, with the command that `hand runner status` prints.

## What differs on NixOS

Run on NixOS 26.11 on 2026-12-21: steps 2, 5 and 6 and the harness installation part of step 3 ran, with the differences below. `linger` (the second command of step 1), harness sign-ins (step 3), the GitHub token login (step 4), the reboot and phone pairing were not run on NixOS.

- `hand`, `hand-iroh` and the pinned Luvus are static binaries, so `install.sh` works in `~/.local/bin` with no packaging. There is no Nix package or flake ([#794](https://github.com/atqamz/hand/issues/794) tracks it).
- `/usr/bin` holds only `env`. `git`, `curl` and `sh` are on the default `PATH` (`/run/current-system/sw/bin`); reach for other tools through `environment.systemPackages` or your user profile, then run step 6 from a shell where they are on `PATH`. The unit keeps that `PATH`, so a `PATH` that holds a `nix shell` store path, which a garbage collection removes, breaks the unit later. Write the unit from a login shell whose `PATH` holds `/run/current-system/sw/bin` and `/etc/profiles/per-user/NAME/bin`.
- A fresh NixOS account has no shell profile. Create `~/.profile` with `export PATH="$HOME/.local/bin:$PATH"`, and set `XDG_RUNTIME_DIR` only when it is unset over SSH (see step 7), for example `if [ -z "${XDG_RUNTIME_DIR:-}" ] && [ -d "/run/user/$(id -u)" ]; then export XDG_RUNTIME_DIR="/run/user/$(id -u)"; fi`: without it `hand doctor` reports `no systemd user session in this shell` even though `systemctl --user` works.
- Claude Code's native installer puts a dynamically linked binary in `~/.local/bin/claude`; with `programs.nix-ld.enable = true;` in `configuration.nix` it starts. Codex's static Linux release and `gh` can also go in `~/.local/bin`. If a downloaded binary fails with `No such file or directory` for a file that exists (the `luvus pin` row, or the `signed in` row of Claude Code or Codex, shows it), enable `programs.nix-ld.enable = true;` and rebuild, or install the program through Nix.
- If you declare users in `configuration.nix`, a rebuild can remove the linger you set by hand: set it in the configuration as your release allows, or run `loginctl enable-linger` again after a rebuild, and watch the `linger` row of `hand doctor`.

## Undo it

As the fleet user, in this order:

```sh
systemctl --user disable --now secondhand-board
rm ~/.config/systemd/user/secondhand-board.service
systemctl --user daemon-reload
hand watch stop
hand uninstall
gh auth logout
```

Then, from an account with `sudo`:

```sh
sudo loginctl disable-linger hand-agent
```

- `hand watch stop` runs in each fleet folder, and `gh auth logout` only if you signed in to `gh`. `hand uninstall` refuses while a Board, a watcher or a fleet's Luvus server runs, names the command that ends each, and keeps `~/.secondhand` and the fleet folders ([Install](install.md#uninstall)).
- Delete the fleet folder and `~/.secondhand` for good. That removes the paired Companion records and the sidecar's key (`~/.secondhand/iroh/hand-iroh.key`), so the host gets a new endpoint ID if you set it up again and the phone must pair again. `~/.secondhand/accounts` holds the logins of the accounts that Hand added: sign out of each one first ([Remove an account](accounts.md#remove-an-account)).
- In the app, **Forget** removes the host from the phone. To revoke one Companion and keep the fleet, use the Companion page of a Hand window ([Revoke a Companion everywhere](board.md#revoke-a-companion-everywhere)), before you stop the Board.
- Delete the GitHub token in your GitHub settings. `gh auth logout` removes only this machine's copy.
- Harness logins are the harnesses' own: sign out with each one's command. To remove the dedicated user, run `sudo userdel --remove hand-agent` after `disable-linger` and once its processes end.
