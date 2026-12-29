<!-- managed-by: hand -->
# Waiting in detail

- Timers belong to the managed supervisor (`hand orient` prints `you: sN`). `hand orient` lists the armed ones; `hand wake list` and `hand wake cancel wN` manage them.
- A timer counts as watching a task only when it is due within 6 hours. For a longer wait on an outside party, such as a contributor's PR, `hand wake --while tN --waits --after 3d --note "outside PR"` (at most 30 days away, one per task) leaves `unwatched` until the timer fires. `hand attempt start` on the task ends the wait.
- `supervisor.answer_within` (60 s by default) is how long your turn may work after its last message or wake before `hand orient` prints `turn_long`. If you are working and not waiting, finish the work.

## `order.failed`

- A runner on another machine did not carry out a `send`, `stop` or `clean`, often one that was held. Unless that command already printed this reason to you, act on it, and check `hand attempt show aN` before you give the order again.
- `aN: send rM`: Hand did not get report rM to aN itself. Act on the reason. After `may have arrived`, read `hand attempt read aN` before you send anything, or aN may get it twice.
- `aN: send dN`: the same for the operator's answer to decision dN. Read it with `hand decision show dN`, then act on it.

## `attempt.unreadable`

- For 5 minutes Luvus has not been able to check that terminal, so Hand cannot tell whether the worker runs. Look at `hand attempt read aN` and at the latest report.
- If the screen shows work, leave it. If the screen cannot be read either, or it stands still, run `hand attempt stop aN`, which works without the terminal, and start a fresh attempt.

## A supervisor the operator opened by hand

It gets no wake messages, and `hand wake` is refused when no managed supervisor runs.

- Make sure `hand watch` runs for this fleet (its systemd unit, or start it in the background). Without it, `hand wait` still wakes for reports and answers, but never for blocked, quiet or ended attempts.
- Run `hand wait --after CURSOR`, in the background if your harness supports it. It returns the wake events and the next cursor. For a wait on something outside Hand, use `hand wait --timeout`. Never poll.
