<!-- managed-by: hand -->
# Harnesses, models and what a worker costs

- `hand models` shows what each harness lists, with the efforts each model supports and the age of the list; `hand models --refresh` reads them again (a few seconds, no tokens). A model that is not listed (a gateway name for claude, a custom provider's for codex) is accepted with a `warn` field in the start output: if it names a model you did not mean, stop the attempt and start it again with the right one.
- The levels in `SKILL.md` are Claude's and Codex's effort names. A harness that has none takes none.
- opencode takes neither a level nor `--effort` unless the model lists variants. For an opencode worker that is idle on the wrong model, or at a limit its provider will not lift: `hand attempt switch aN --model provider/id [--effort VARIANT]`. It refuses while the worker works, so wait for `attempt.quiet`. It restarts the pane on the same session: background shells in the pane's process tree and unsent text end.
- agy (Antigravity) takes a model id from `hand models` and no `--effort`, because the id names the level.
- copilot (GitHub Copilot CLI) starts workers only, never the supervisor. It takes `--model` (`auto` always works) and an optional `--effort`, and `hand models` lists what `copilot help config` names, not what your plan allows: a model the plan lacks runs on `auto`, with a line in the pane saying so.
- Memory: about 350 to 440 MB for a Claude worker, 0.5 GB for a Vite dev server and 1.1 GB for a Playwright Chromium (one machine's measurements, not guarantees).
- Tokens: `hand usage tN` shows what a task's attempts used (new input, cache write, cache read and output). `hand usage --by model` and `--by role` compare models and your own sessions, so you can judge whether a stronger model was worth it.
