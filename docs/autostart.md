# Autostart

## Keep the watcher and the board running

`hand supervisor start`, `resume` and `switch` start the fleet's watcher when none runs. In a systemd user session it runs as the transient unit `secondhand-watch-<fleet id>`. Otherwise it runs detached, with its output in `watch.log` in the fleet folder. `hand orient` shows `watch: running` or `watch: missing`. That watcher stops with the user session, and systemd restarts it after a crash, except when it exits with status 3: another watcher already holds `watch.lock`, the fleet is not found, or the pinned Luvus changed. Retrying would not help in any of them. `hand open` starts the board the same way when none answers: `systemctl --user start secondhand-board` when that unit is installed, otherwise the transient unit `secondhand-board`, otherwise detached with its output in `board.log` in `~/.secondhand`. It fails with the log or journal command to read when the board does not answer within 10 seconds. On every OS, the running board also keeps the watchers alive: at startup and every 30 seconds it starts the watcher of each fleet that has a live supervisor, or that has `autoresume` set in `routing.json` and an ended supervisor to resume, when its `watch.lock` is free. A fleet with neither gets no watcher, and a failure to start one is logged once to the board's log and does not stop the board. See [Autostart](#run-the-board-at-login) to run the board at login.

In a systemd user session, Hand starts each fleet's Luvus server in a transient scope (`systemd-run --user --scope`), so the server leaves the cgroup of whatever started it, and restarting the watcher or the board never stops the agents. The scope has no fixed name and nothing restarts the server in it: when the server dies, the watcher's reconnect starts a new, empty one. Without a user session, for example over plain SSH, or when `systemd-run` fails, Hand starts Luvus directly, and its cgroup is its starter's.

## Stop the board or a watcher

`hand board stop` stops the running board. `hand watch stop`, run in a fleet folder or with `--home DIR`, stops that fleet's watcher. Each reads its pid file (`board.pid` in `~/.secondhand`, `watch.pid` in the fleet folder) and sends SIGTERM (`TerminateProcess` on Windows) only when the process's start time and binary match what the file recorded, the check `hand update` makes: a recycled process ID is never signalled, and neither is a process ID the file recorded on another host or before a reboot (on Linux and macOS the file carries the boot id on a second line): a file whose boot id is not this machine's is removed when it names this host and left when it names another. A file with this machine's boot id is local, whatever host name it records (containers can share a boot id), and is removed when its process is gone. They wait up to 10 seconds, then print `stopped`, or `not running` when no process runs, in which case a stale pid file is removed. A process that belongs to another binary is left running and the command exits 3, as it does when the process is still alive after the 10 seconds.

The stop is a clean exit, so an installed systemd unit (`Restart=on-failure`) or the transient `secondhand-board` unit does not start the board again, and neither does a LaunchAgent, which has no `KeepAlive`. The unit stays inactive until your next login. `systemctl --user stop secondhand-board` is the same stop through systemd, and what to use when you want `systemctl status` to say so.

Stopping a watcher while the board runs does not keep it down: the board starts it again within 30 seconds when the fleet has a live supervisor, or has `autoresume` set and an ended one, and `hand supervisor start`, `resume` and `switch` start it too. `hand watch stop` says so when a board runs. To keep a fleet's watcher down, run `hand board stop` first, then `hand watch stop`. Stopping the board leaves every watcher running. Neither command starts anything: use `hand board` or `hand open` for the board, and `hand watch` or `hand supervisor start` for a watcher. A supervisor never stops the board or a watcher by itself.

## Open the Board without a terminal

This section is about the Board's web pages, which are off by default and going away: the pages answer only when the Board runs with `--web` or `HAND_WEB=1` ([The board](board.md)). Without them, use the Hand window (`hand open`) or the Android app.

No command prints a Board login link any more, so a bookmark opens the Board signed in only in a browser that already holds the fleet's cookie, which lasts 400 days on a loopback Board, or until `board.token` changes. A browser with no cookie, or one signed out by a changed `board.token`, cannot log in again from a command: use the Hand window, which `hand open` opens, or a paired Companion.

1. Run the Board at login: [Linux](#linux), [macOS](#macos) or [Windows](#windows) below.
2. Use a browser that is already signed in to the fleet.
3. Bookmark `http://127.0.0.1:7777/`, or install it as an app, then click the fleet.

Use `127.0.0.1`, not `localhost`: the browser treats `localhost` as a different site, and it does not hold the login.

Install as an app per browser:

- Chrome: **Install page as app** from the menu.
- Edge: **Install this site as an app** from the menu.
- Safari: **Add to Dock**. Sign in to the fleet in Safari first, then add it. Not tried on a Mac.
- Firefox: a bookmark. It installs web apps only on Windows, in version 143 and later.

### As an app window

A Chromium browser shows the Board in its own window, with no tab strip and no address bar, from `--app=`. No manifest is needed. On Linux, save this as `~/.local/share/applications/hand.desktop`:

```ini
[Desktop Entry]
Type=Application
Name=Hand
Exec=chromium --app=http://127.0.0.1:7777/
Terminal=false
```

Use `google-chrome-stable` in place of `chromium` for Chrome, and `microsoft-edge-stable` for Edge. The same `--app=` flag works for Chrome and Edge on the other platforms; this was measured on Linux only. The window runs the browser you already have, in the profile you start it with, so run `hand open` in that browser first and the window opens signed in.

Chrome and Edge also install the page as an app from their menu (**Install page as app** in Chrome, **Install this site as an app** in Edge). That needs no manifest either, and the installed app uses the browser profile and its login.

Measured on Linux with Chrome 157: the `--app` window was usable 500–535 ms after the process started, and 659 ms on a new profile; a tab in a browser that is already running takes 100–120 ms. F5 and Ctrl+R reload the page, Ctrl+plus and Ctrl+minus zoom, and a link that opens a new tab, such as a PR link, opens another window. There is no address bar or tab strip.

The login is per browser profile. The 400-day cookie belongs to that profile, so the app window shares it, and another browser, profile or private window does not.

Two pages mean something is missing:

- Connection refused: the Board is not running. Run `hand open` or `hand board start`, which start it, or start the autostart in step 1.
- "Open this fleet with the Hand window": this browser has no login for the fleet. No command prints a Board login link any more: use the Hand window (`hand open`), or pair a Companion from the Companion page.

## Run the board at login

One autostart is enough: run `hand board` once at login. The board starts every fleet's watcher that needs one, so there is no per-fleet unit. Add `--update-every` to its command ([Update on a timer](update.md#update-on-a-timer)) and it also keeps Hand up to date and switches the Luvus server of each fleet that is quiet; without the flag nothing switches by itself. An autostart that already exists needs the flag added to its command (the unit, the plist or the shortcut), and the board restarted, before it does.

### Linux

```sh
mkdir -p ~/.config/systemd/user
hand unit board > ~/.config/systemd/user/secondhand-board.service
systemctl --user daemon-reload
systemctl --user enable --now secondhand-board
```

The unit starts with your graphical session: it is `After=` and `WantedBy=` `graphical-session.target`, which systemd reaches once the session manager has imported `WAYLAND_DISPLAY`, `DISPLAY` and the rest of the session environment. The Luvus server and every pane inherit that environment, so pinentry can prompt. It has no `PartOf=`, so ending the session does not stop the unit or the agents; they keep running while your user manager does, which after the last logout needs `loginctl enable-linger`. The target is started only by a session manager that integrates with systemd, such as uwsm, GNOME or KDE Plasma. A session that does not start it, and a host without a graphical session such as a headless server, never reaches that target, so the unit never starts there; edit `WantedBy=graphical-session.target` back to `WantedBy=default.target` and delete the `After=` line, then run `systemctl --user daemon-reload` and `systemctl --user reenable secondhand-board`, since the old link in `graphical-session.target.wants` stays until you do.

The unit does not turn the web pages on: `hand unit board` writes no `HAND_WEB`, and the board reads it only from its own environment. To keep them for this release, add `Environment=HAND_WEB=1` under `[Service]` in `~/.config/systemd/user/secondhand-board.service` (or in a drop-in from `systemctl --user edit secondhand-board`), then run `systemctl --user daemon-reload` and `systemctl --user restart secondhand-board`. A board that is already running keeps its setting until it is restarted. Running `hand unit board > …` again replaces the whole file and drops a line added to it, so keep the line in a drop-in instead.

The unit keeps the `PATH` of the shell you ran `hand unit board` from. systemd starts user units at boot, before your desktop session exports its `PATH`, and the board and the watchers and Luvus server it starts need it to find `claude`, `hand` and your tools. Run `hand unit board` again, and `systemctl --user daemon-reload`, after you install tools into a new folder.

Migrating from watch units: earlier versions printed a unit per fleet with `hand unit watch`, which no longer exists. The board starts the watchers again within 30 seconds, and no Luvus restart or quiet time is needed. `hand update` disables and removes an installed watch unit whose `HAND_HOME` is relative or missing, is no longer a registered fleet, or whose fleet's watcher already runs as the transient unit `secondhand-watch-<fleet id>`; it leaves alone a unit Hand wrote that carries no `HAND_HOME`, and `hand doctor` names one it left because Hand did not write it. `hand update --check` only plans that removal. For each installed watch unit:

```sh
systemctl --user disable --now secondhand-watch-<name>
rm ~/.config/systemd/user/secondhand-watch-<name>.service
systemctl --user daemon-reload
```

To move from one board per fleet, remove each old board unit the same way, then install the one above:

```sh
systemctl --user disable --now secondhand-board-<name>
rm ~/.config/systemd/user/secondhand-board-<name>.service
systemctl --user daemon-reload
```

### macOS

Run on a real Mac with Hand 0.11.0: the recipe loads, runs the board and respawns the watcher. Still unverified (issue #761 tracks it): `RunAtLoad` at a real login, the Background Items notice that macOS may show at login, and the real `claude` on macOS. Save this as `~/Library/LaunchAgents/dev.secondhand.board.plist`, with the absolute path of your `hand` binary, and a `PATH` that holds `claude`, `git`, `luvus` and your other tools, since launchd gives agents a minimal one:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>dev.secondhand.board</string>
  <key>ProgramArguments</key>
  <array>
    <string>/usr/local/bin/hand</string>
    <string>board</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
</dict>
</plist>
```

The plist does not turn the web pages on: they are off here too. To keep them for this release, add `<key>HAND_WEB</key><string>1</string>` inside the `EnvironmentVariables` dict.

Load and unload it with:

```sh
launchctl load ~/Library/LaunchAgents/dev.secondhand.board.plist
launchctl unload ~/Library/LaunchAgents/dev.secondhand.board.plist
```

The plist has no `KeepAlive`: a second board exits non-zero when it cannot bind the board's address, and `KeepAlive` would restart it in a loop. launchd therefore does not restart a crashed board; the next `hand open` starts it again.

### Windows

To run the board at logon without admin rights, put a shortcut in the Startup folder. This creates it from PowerShell:

```powershell
$link = (New-Object -ComObject WScript.Shell).CreateShortcut("$([Environment]::GetFolderPath('Startup'))\Hand board.lnk")
$link.TargetPath = "$env:LOCALAPPDATA\hand\bin\hand.exe"
$link.Arguments = "board"
$link.WindowStyle = 7
$link.Save()
```

The shortcut starts the Board with the web pages off. To keep them for this release, set `$link.Arguments = "board --web"`.

`shell:startup` in the Run dialog opens the same folder, to move or delete the shortcut.
