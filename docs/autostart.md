# Autostart

## Keep the watcher and the board running

`hand supervisor start`, `resume` and `switch` start the fleet's watcher when none runs. In a systemd user session it runs as the transient unit `secondhand-watch-<fleet id>`. Otherwise it runs detached, with its output in `watch.log` in the fleet folder. `hand orient` shows `watch: running` or `watch: missing`. That watcher stops with the user session, and systemd restarts it after a crash, except when it exits with status 3: another watcher already holds `watch.lock`, the fleet is not found, or the pinned Luvus changed. Retrying would not help in any of them. `hand open` starts the board the same way when none answers: `systemctl --user start secondhand-board` when that unit is installed, otherwise the transient unit `secondhand-board`, otherwise detached with its output in `board.log` in `~/.secondhand`. It fails with the log or journal command to read when the board does not answer within 10 seconds. On every OS, the running board also keeps the watchers alive: at startup and every 30 seconds it starts the watcher of each fleet that has a live supervisor, or that has `autoresume` set in `routing.json` and an ended supervisor to resume, when its `watch.lock` is free. A fleet with neither gets no watcher, and a failure to start one is logged once to the board's log and does not stop the board. See [Autostart](#run-the-board-at-login) to run the board at login.

In a systemd user session, Hand starts each fleet's Luvus server in a transient scope (`systemd-run --user --scope`), so the server leaves the cgroup of whatever started it, and restarting the watcher or the board never stops the agents. The scope is in `hand.slice` with `ManagedOOMPreference=omit`, so `systemd-oomd` does not choose it unless it watches swap or a group that root owns, and `OOMPolicy=continue`, so when the kernel kills one program in it for memory, the server and the other agents keep running (where systemd refuses `OOMPolicy` for a scope, as 252.4 and earlier do, Hand starts the scope without it: 252.0 to 252.4 then end the whole scope at such a kill, and 251 and earlier end only the killed program); a server that already runs gets the slice and both settings only at its next start. Each worker moves itself into a scope of its own in `hand-workers.slice` ([the worker's group](vocabulary.md#attempt)). The scope has no fixed name and nothing restarts the server in it: when the server dies, the watcher's reconnect starts a new, empty one. Without a user session, for example over plain SSH, or when `systemd-run` fails, Hand starts Luvus directly, and its cgroup is its starter's.

## Stop the board or a watcher

`hand board stop` stops the running board. `hand watch stop`, run in a fleet folder or with `--home DIR`, stops that fleet's watcher. Each reads its pid file (`board.pid` in `~/.secondhand`, `watch.pid` in the fleet folder) and stops it only when the process's start time and binary match what the file recorded, the check `hand update` makes: a recycled process ID is never signalled, and neither is a process ID the file recorded on another host or before a reboot (on Linux and macOS the file carries the boot id on a second line): a file whose boot id is not this machine's is removed when it names this host and left when it names another. A file with this machine's boot id is local, whatever host name it records (containers can share a boot id), and is removed when its process is gone. On Linux and macOS they send SIGTERM and wait up to 15 seconds. On Windows the board is asked to stop through a named event and gets the same 15 seconds before `TerminateProcess`; a watcher, or a board too old to be asked, is terminated at once and waited for 2 seconds. Then they print `stopped`, or `not running` when no process runs, in which case a stale pid file is removed. A process that belongs to another binary is left running and the command exits 3, as it does when the process is still alive after that wait.

A board that stops, for a signal, an update or a failed listener, takes no new request and gives the requests it has accepted 8 seconds to finish, so a message that is being sent or an upload that is nearly done is not cut. Event streams and held alert polls end at once, and the window and the app connect again by themselves. A request that takes longer than that is cut, and closing the board's console window on Windows ends it after about 5 seconds.

The stop is a clean exit, so an installed systemd unit (`Restart=on-failure`) or the transient `secondhand-board` unit does not start the board again, and neither does a LaunchAgent, which has no `KeepAlive`. The unit stays inactive until your next login. `systemctl --user stop secondhand-board` is the same stop through systemd, and what to use when you want `systemctl status` to say so.

Stopping a watcher while the board runs does not keep it down: the board starts it again within 30 seconds when the fleet has a live supervisor, or has `autoresume` set and an ended one, and `hand supervisor start`, `resume` and `switch` start it too. `hand watch stop` says so when a board runs. To keep a fleet's watcher down, run `hand board stop` first, then `hand watch stop`. Stopping the board leaves every watcher running. Neither command starts anything: use `hand board` or `hand open` for the board, and `hand watch` or `hand supervisor start` for a watcher. A supervisor never stops the board or a watcher by itself.

## Open the window without a terminal

1. Run the board at login: [Linux](#linux), [macOS](#macos) or [Windows](#windows) below.
2. Open Hand from the launcher entry that `hand update` keeps: the application menu entry on Linux, the Start Menu shortcut `Hand` on Windows and `~/Applications/Hand.app` on macOS ([Install](install.md)).

The window reads the board's address from `board.addr` and the fleet's `board.token`, so it needs no login. When no board runs, it starts one with `hand board start`. The board has no web pages, so a browser has nothing to open.

## Run the board at login

One autostart is enough: run `hand board` once at login. The board starts every fleet's watcher that needs one, so there is no per-fleet unit. Add `--update-every` to its command ([Update on a timer](update.md#update-on-a-timer)) and it also keeps Hand up to date and switches the Luvus server of each fleet that is quiet; without the flag nothing switches by itself. An autostart that already exists needs the flag added to its command (the unit, the plist or the shortcut), and the board restarted, before it does.

### Linux

```sh
mkdir -p ~/.config/systemd/user
hand unit board > ~/.config/systemd/user/secondhand-board.service
systemctl --user daemon-reload
systemctl --user enable --now secondhand-board
```

The unit starts with your graphical session: it is `After=` and `WantedBy=` `graphical-session.target`, which systemd reaches once the session manager has imported `WAYLAND_DISPLAY`, `DISPLAY` and the rest of the session environment. The Luvus server and every pane inherit that environment, so pinentry can prompt. It has no `PartOf=`, so ending the session does not stop the unit or the agents; they keep running while your user manager does, which after the last logout needs `loginctl enable-linger`. The target is started only by a session manager that integrates with systemd, such as uwsm, GNOME or KDE Plasma. A session that does not start it, and a host without a graphical session such as a headless server, never reaches that target, so the unit never starts there. On such a host write the unit with `hand unit board --headless` instead: it has `WantedBy=default.target` and no `After=`. Add `--iroh` to it to start the board with the [sidecar](companion-app.md#the-hand-iroh-sidecar) a Companion dials. If you installed the default unit first, write it again the same way, then run `systemctl --user daemon-reload` and `systemctl --user reenable secondhand-board`, since the old link in `graphical-session.target.wants` stays until you do. Without a login the user manager also needs `loginctl enable-linger`, and `hand doctor` checks both. [Run a fleet on a second host](second-host.md) takes an empty machine through all of it.


The unit gives the board 20 seconds to stop (`TimeoutStopSec=20`), more than the 8 it takes. A unit written without that line keeps systemd's own stop time, which can be shorter: write it again with the same command and run `systemctl --user daemon-reload`.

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


`shell:startup` in the Run dialog opens the same folder, to move or delete the shortcut.
