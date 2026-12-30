<!-- managed-by: hand -->
# Refusals, usage limits and blocked screens

## The provider refuses every request

The detail ends in "will not clear by itself: …" (for example omp's `402 Insufficient Balance`, a credit balance that is too low, billing or payment trouble, or a 401 for an invalid or expired API key). It arrives as `attempt.limited`, and again as `attempt.quiet` (a wake) or `attempt.idle` (no wake; the Needs item and `hand orient` still say refused). Treat all of them the same way: "continue" fails again, so `hand attempt stop aN`, then start a fresh attempt on a model of another provider, or ask the operator when the fix is theirs (credit, key, plan).

An "api error: …" detail is different (claude's `API Error: …`, omp's `Error: …` or `Retry failed after N attempts: …`): one request failed, and "continue" can work.

## A usage limit

For claude, codex, agy, copilot and commandcode, Hand holds new starts on that harness and account: `hand attempt start` exits 2 and names the harnesses without a limit (`--anyway` overrides), and `hand orient` shows the limit under `limits`. Start work on another account only when the operator said so for that task or project: it spends another plan. For opencode and omp Hand records no limit and holds nothing: when their screen shows one, start no more on that provider until it resets.

- `reset unknown`: no `limit.reset` wake comes. Arm `hand wake --after 1h --note "check the usage limit"`, or ask the operator when the work is urgent.
- The reset is more than an hour away and the work is urgent: ask one decision, to wait for the reset or to move these tasks to another harness (`hand attempt stop aN`, then `hand attempt start --harness H`).
- Otherwise wait. One `limit.reset` wake covers all the attempts it lists.

## The operator's own share

`is at your own share`: the operator lets only part of a Claude account's week open each workday, and that part is used. Hand refuses starts and messages on that account until the time it names, keeps its own messages to workers, and sends one `limit.reset` wake when more opens. The wake names what was refused at the share and which workers wait; `no worker waits` with no task needs nothing from you, and no wake comes when nothing was refused and nobody waited. So try the command once, and do not poll or arm a timer for it. Hand forgets a start that a fault in `budget.json` refused: start it again after the repair. Pass `--anyway` (it covers one command), or start the work on another account or harness, only when the operator said so for that task: the hold is the operator's choice. When the operator turned on a spare account, Hand itself starts a new worker there while the share holds, and the start prints `account: NAME (… is at its share)`; never turn it on or off yourself, because it sends the work to another subscription. A refusal that says the spare is at its usage limit or has used up its week gets no wake when that ends first: give the time it names to `hand wake --at`. A refusal that names a fault in `budget.json` is the operator's to repair.

A worker on what "was the spare account": the operator turned the spare off or changed it, so no more text may go to that subscription, and Hand types nothing to it. Stop it with `hand attempt stop aN` and start its work fresh on the account that the refusal names. Pass `--anyway` to `hand attempt send` or `hand attempt keys` only to have the worker commit its work first, or when the operator said so.

## A worker at its own limit

`attempt.capped`: the worker reached its own limit of memory or of processes and threads, so the system ends its processes or refuses new ones, and its commands can fail. Look with `hand attempt read aN`, and run `hand attempt stop aN` if it runs away. No second wake comes for that limit.

## A blocked screen

- copilot runs on Auto instead of your model: a launch problem. Stop the attempt and start it again with a model the plan has.
- copilot is not signed in: it dropped the brief. Ask the operator to run `copilot login`, then stop the attempt and start it again.
- A codex worker's `question: …` detail is its question to the operator, and keys cannot answer it. Ask with `hand decision ask tN "QUESTION"`, and when the answer arrives `hand attempt send --text "..." aN` it. `--to` does not reach a worker at a question.
