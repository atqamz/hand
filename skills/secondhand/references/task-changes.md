<!-- managed-by: hand -->
# Pause, resume, rename or record a task

## Pause

When the operator pauses work, or it waits on something that will not move soon, and nobody means to drop it: `hand attempt stop aN` if a worker still runs (park is refused while an attempt is live), then `hand task park --note "WHY" tN`. The task goes back to `inbox`, its armed timers end and its open decisions are withdrawn. Unread reports stay unread: read and ack them as usual.

`hand orient` lists a parked task under `inbox` with a `parked` column (`offer`, the note or `yes`). Never start a parked task unless the operator asks.

When you record an offer, write the file for `--goal-file` with your file tool, not through the shell, and keep backticks and `$` out of the title: a shell runs or expands what they hold.

## Resume

`hand task start tN`, then arm again the timers it needs and ask again a decision you still need. To continue the old worker's branch, run `hand attempt clean aN` first (it refuses a dirty tree without `--discard`), then `hand attempt start --continue aN --prompt-file BRIEF.md tN`.

## Rename or drop

- When a title or goal no longer describes the work: `hand task edit --title "TITLE" --goal "GOAL" tN` (either flag alone is enough; `--goal ""` clears the goal). It works in every status and keeps the attempts, reports, decisions and delivered files. A live worker keeps running with the brief it has: tell it with `hand attempt send --text "..." aN` if the change matters to it.
- Your context still holds the old title, so read it back: `hand orient` for active and inbox tasks, `hand task show tN` for others. The old title keeps finding the task in `hand task list --q` and `hand history search`, for the 10 newest former titles; `hand fleet import` does not carry them.
- `hand task abandon tN` is only for work that is dropped. To move a task to another project, abandon it and add a new one.

## Paperwork you did yourself

A document you drafted is a task with no worker attempt. Give it a report so that `hand task show` is not empty: `hand report add --task tN --status done --file -`, then `hand report ack rN`, then `hand task done tN`. That report never makes a task `closable`.
