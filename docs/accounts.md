# Accounts

An account is a name for one folder in which you signed in to Claude or Codex, so that several logins can live side by side. Hand knows the name and the folder. It never reads, copies or deletes a login file: `.credentials.json`, `auth.json`, `config.toml` or a keychain entry. Of the config file in a Claude folder (`.claude.json`, or its older name `.config.json`) it reads one flag, `hasCompletedOnboarding` (see [Sign in](#sign-in)). `hand account fill`, the `lacks` column of `hand account`, the warnings of `hand account default` and `hand account spare` and the Board's list of accounts also read the `settings.json` of `~/.claude` and of the account (see [Fill a new account](#fill-a-new-account)). When you sign in through the window, the Board passes the screen of the harness and what you type or paste through its memory and keeps none of it.

## Sign in

"Add account" on the Accounts page of the Hand window makes the folder, names it and opens the sign-in. By hand, run `hand init` first, because it makes Hand's folder `~/.secondhand` (or `$SECONDHAND_HOME`) for you only. Then sign in with the harness, in a folder of its own.

| Harness | Linux and macOS | PowerShell |
|---|---|---|
| Claude | `CLAUDE_CONFIG_DIR=~/.secondhand/accounts/claude-work claude`, follow the login and the first questions, then `/exit` | `$env:CLAUDE_CONFIG_DIR="$HOME\.secondhand\accounts\claude-work"; claude` |
| Codex | `mkdir -p ~/.secondhand/accounts/codex-work`, then `CODEX_HOME=~/.secondhand/accounts/codex-work codex login` | `mkdir "$HOME\.secondhand\accounts\codex-work"; $env:CODEX_HOME="$HOME\.secondhand\accounts\codex-work"; codex login` |

Start Claude in full, not with `claude auth login`, so that its first-run questions are answered before a worker meets them. A new folder also asks to accept the bypass permissions warning, which a supervisor meets among its first questions. PowerShell keeps the variable, so close that window afterwards.

A sign-in through the window runs Claude in full until Claude Code has noted its first questions answered, as `hasCompletedOnboarding` in the folder's `.claude.json` (in `.config.json` instead when the folder has one that is not empty), also when you are already signed in, and shows signed in only then. A supervisor or worker that meets one of those questions all the same is `blocked`: answer it in the window or with `hand attach`. A worker's watcher does not yet recognise the theme picker, so a new attempt that stops there is reported only after five minutes, as `attempt.blocked` with `the first turn never started`.

A Claude Console sign-in without an API key cannot be an account for now.

## Name the folders

Write `~/.secondhand/accounts.json` (`$SECONDHAND_HOME/accounts.json` when you set it):

```json
{"claude": {"work": "/home/you/.secondhand/accounts/claude-work"}, "codex": {"work": "/home/you/.secondhand/accounts/codex-work"}}
```

On Windows, write each `\` twice:

```json
{"claude": {"work": "C:\\Users\\you\\.secondhand\\accounts\\claude-work"}}
```

- A name uses a-z, 0-9 and `-`. `default` is reserved: it is the login the harness uses when Hand chooses no folder.
- A folder is an absolute path (`~` is not expanded), is listed once, and is not `~/.claude` or `~/.codex`. It can be anywhere: an entry with a folder outside `accounts/` works the same.

The Accounts page of the Hand window on the host adds and removes a name too, through the Board ([routes](api.md#accounts)). The Board writes the file in one step, keeps the entries it does not know, and changes nothing while the file has a fault. A name that it adds gets the folder `accounts/claude-NAME` or `accounts/codex-NAME` beside the other files of `~/.secondhand`, so every fleet of this computer can use it. Hand makes `accounts/` and a new folder in it for you only (mode `0700`; on Windows they take the rights of the folder that `.secondhand` lies in: those of your profile, unless `SECONDHAND_HOME` or `HOME` names a place outside it). A folder that is there already in that place is used as it is, with its login. A folder `~/.claude-NAME` or `~/.codex-NAME` that you made earlier is neither used nor changed: to keep its login, write it into the file yourself under a name that is not listed yet.

The page also lists the accounts of each [second machine](second-host.md#workers-on-a-second-machine) that runs workers for the host, and adds and removes them in that machine's own `accounts.json`. The login stays on that machine: only names, folders and states come to the host. "Sign in" on that page opens the sign-in there too: the program runs on the second machine, and its screen shows in the window on the host. Codex shows a one-time code there, which you enter in the browser of the host.

## Fill a new account

A new folder has none of what you set up in `~/.claude` or `~/.codex`. `hand account fill claude work` shows what Hand would take from there and writes nothing; `--yes` writes it.

| Part | Claude | Codex |
|---|---|---|
| Instructions | `CLAUDE.md` with one line, `@~/.claude/CLAUDE.md` | links to `AGENTS.md` and `AGENTS.override.md` |
| Rules | a link to `rules/` | none: `rules/` holds rules that Codex writes itself |
| Skills | a link for each skill, without `synced` and names that start with a dot | the same |
| Settings | four entries of `settings.json`: `permissions.deny`, `permissions.ask`, `hooks` and `attribution` | none: Hand starts Codex with its hooks off |

Nothing else arrives, above all not `env`, `apiKeyHelper` or another helper: a key there makes the new folder use your old login. The plan names what stays behind, with the names of `env` variables and never their values. Links follow your later edits; the four entries are a copy, because Claude Code writes that file itself.

- A deny rule that names a file in `~/.claude` is added a second time for the new folder, so that it protects the new login file too. In your user settings, a `Read`, `Edit` or `Write` deny rule whose path starts with one `/` names a file under `~/.claude`: it is copied as it is, which protects the new folder, and added again with `~/.claude/`, which keeps protecting yours.
- A hook arrives whole, and runs in the account as it runs for you. The plan shows `command` with `args`, `if` and `shell`. It hides the values of `env` and of hook headers that are six characters or longer, and text with the shape of a known token; any other secret that is written into a hook is printed. The file holds the hook as you wrote it.
- With `disableAllHooks` set to `true` in your own settings, no hook arrives, and the plan says so under `left_out`.
- Nothing that is there is overwritten or removed. In `settings.json` only missing entries are added, and a command hook with the same event, matcher, `command`, `args`, `if` and `shell` is not added twice. A `settings.json` or a `skills` folder that is a link is left alone; the plan reads a linked `settings.json` and lists an entry that it lacks as `left`. A `settings.json` that Hand writes is for you only (mode `0600`). When one of the two files is not what Claude Code reads, such as a rule that is not text or a hook that is not an object, the command refuses and writes nothing. A `settings.json` of the account that changes between the plan and the write is left as it is, and the command ends with an error. A second run adds only what is missing.
- For Codex, your `AGENTS.override.md` is not linked beside an account's own `AGENTS.md`: Codex reads the override instead of it.
- A hook that you changed is added beside the old one, what you delete from your settings stays in the account, and a skill that you delete leaves a dead link.
- A link that cannot be made is listed, the rest is done, and the command ends with an error; the status is `partly filled`, or `not filled` when nothing was made. On Windows a link needs Developer Mode.
- Restart a running session of the account so that it loads all of it; a resume keeps the conversation.

The `lacks` column of `hand account` names the parts that the account has none of and that `hand account fill` would add: `instructions`, `rules`, `skills`, `deny` and `hooks`. `hand account default` and `hand account spare` warn about such an account. On a [second machine](second-host.md#workers-on-a-second-machine), run `hand account fill` there; it takes from that machine's own folder.

## Check

`hand account` lists each account with what it [lacks](#fill-a-new-account) and as `ok`, `not signed in`, `no folder` or `unknown` (the status command could not be run or did not answer in time). `hand doctor` has one `signed in HARNESS (NAME)` row per account. Both run `claude auth status` or `codex login status` in the folder and use only the exit status. A wrong path is not created.

A provider key wins over the login of a folder, so the check and a start on an account remove the variables of their own harness. On a Claude account they are `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`, `AWS_BEARER_TOKEN_BEDROCK`, `ANTHROPIC_FOUNDRY_API_KEY`, `ANTHROPIC_FOUNDRY_AUTH_TOKEN`, `ANTHROPIC_AWS_API_KEY`, `ANTHROPIC_IDENTITY_TOKEN`, `ANTHROPIC_PROFILE`, `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID`, `ANTHROPIC_IDENTITY_TOKEN_FILE`, `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`, `CLAUDE_CODE_USE_FOUNDRY`, `CLAUDE_CODE_USE_MANTLE`, `CLAUDE_CODE_USE_ANTHROPIC_AWS`, `CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD`, and `CLAUDE_SECURESTORAGE_CONFIG_DIR`. On a Codex account they are `CODEX_API_KEY` and `CODEX_ACCESS_TOKEN`. For Claude it also sets `ANTHROPIC_CONFIG_DIR` to `anthropic` inside the account's folder, so that no profile outside it signs in.

## Use an account

```sh
hand account default claude work                  # the fleet's choice
hand account default --project NAME claude work   # one project's
hand attempt start --account work …               # one start
```

A worker or a reader starts on `--account`, else on the account of the attempt it continues on the same harness (not on a [spare that is off](#turn-the-spare-off)), else on the project's choice, else on the fleet's, else on `default`. While the account of the last two is held at your share, a new start goes on the fleet's [spare account](#spare-account) instead, if you turned one on. `--account default` picks the harness's own login. A [supervisor](#the-supervisor) has its own rules. When the file lists an account for the harness, the start prints which one it used and why, as `account: work (project default)`.

A start on a named account that cannot use it is refused, and never runs on another one: an unknown name, a missing folder, or a folder that is not signed in (`--anyway` starts that one). When the status cannot be read, it starts with a warning. `default` is the harness's own login, and Hand does not check its sign-in or folder.

With `--runner` the host sends the name. The runner looks it up in its own `accounts.json` and refuses one it cannot use.

A usage limit belongs to one account: a limit on one does not stop a start on another. Hand never moves work to another account by itself, except a new worker to the [spare account](#spare-account) that you turned on. `hand usage --by account` sums the tokens of each harness and account.

## The supervisor

`hand supervisor start` takes `--account`, else the fleet's choice, else `default`; a project's choice does not count. `hand supervisor switch --harness` takes the fleet's choice for the new harness. The supervisor then keeps that account: a resume, a model switch, a rollover and `hand update` use the stored one, also after the fleet's choice changed. `hand supervisor show` prints it.

To move the supervisor to another account, set the fleet's choice, then run `hand supervisor stop` and `hand supervisor start`. That starts a new conversation. `hand supervisor resume` goes back to the old one, on its account.

A supervisor whose named account is unknown, has no folder or is signed out is not started on another one: `hand supervisor start`, `resume` and `switch` are refused with the reason (`--anyway` starts, resumes or switches a signed-out one), and you learn of it as of any supervisor that does not come back (see [When the supervisor stands still](supervisor.md#when-the-supervisor-stands-still)). Hand does not record that you passed `--anyway`, so such a supervisor does not come back by itself after a crash or an update: run `hand supervisor resume --anyway`. When its account is unknown or signed out at a rollover, Hand leaves the supervisor running, alerts that it will not ask again, and does not retry until the watcher restarts; `hand supervisor start` begins a fresh session by hand. A switch asks the sign-in when you run it, and not again when it applies after the turn. When the name now points to a folder that does not hold the session, the resume is refused: point it back, or start a new conversation.

A `CLAUDE_CONFIG_DIR` or `CODEX_HOME` that names a listed folder, or the folder that Hand started a worker on, counts in Hand as the value it replaced when Hand set it, and as not set otherwise, so that Luvus, the Board, the watcher or an update started from a session on one account does not take it as `default`: `default` uses the same login folder there as in your shell. The command that `hand run` starts keeps it. If you set one of them in your shell and also list that folder, `default` means `~/.claude` or `~/.codex`, and `hand account` says so. After you list such a folder, restart a Luvus server that already runs: until then a supervisor still starts on that folder.

The same holds for the provider and profile choices that your shell had set and that hold no secret, of these: `ANTHROPIC_PROFILE`, `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID`, `ANTHROPIC_IDENTITY_TOKEN_FILE`, `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`, `CLAUDE_CODE_USE_FOUNDRY`, `CLAUDE_CODE_USE_MANTLE`, `CLAUDE_CODE_USE_ANTHROPIC_AWS`, `CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD` and `CLAUDE_SECURESTORAGE_CONFIG_DIR`. A session on a named Claude account does not have them, and `default` started from inside it gets them back. A choice that your shell had not set keeps the value that the session has. Variables that start with `CLAUDE_CODE_` or `CODEX_`, except `CODEX_HOME`, such as `CLAUDE_CODE_USE_BEDROCK`, do not reach a session through a Luvus server that Hand starts, because Hand removes them when it starts it.

A start on a named account removes the keys and tokens of its own harness and does not keep them: `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`, `AWS_BEARER_TOKEN_BEDROCK`, `ANTHROPIC_FOUNDRY_API_KEY`, `ANTHROPIC_FOUNDRY_AUTH_TOKEN`, `ANTHROPIC_AWS_API_KEY` and `ANTHROPIC_IDENTITY_TOKEN` on a Claude account, `CODEX_API_KEY` and `CODEX_ACCESS_TOKEN` on a Codex account. Those of the other harness stay. When `default` needs a removed one, run `hand update` and start Luvus, the Board and the watcher from a shell outside such a session.

When the file has a fault, a refused entry included, and one of these two variables is set, Hand cannot tell which login you mean. It then starts no Luvus server, Board, watcher, supervisor, worker or update, says that `accounts.json` has a fault and names the variable; `hand account` shows the file and the fault. Commands that only read and `hand report add` still work, and a watcher or Board that already runs goes on. A watcher or Board that systemd would start stays stopped: start it again after you fix the file.

## Share of the week

A share opens a Claude account's weekly limit day by day, so that the week does not run out early. When the use reaches what is open, new work on that account waits until more opens.

Write `~/.secondhand/budget.json` (`$SECONDHAND_HOME/budget.json` when you set it), with `default` or a name of `accounts.json`:

```json
{"claude": {"work": 20}}
```

The number is the percent of the week that each workday opens, above 0 and at most 100. Delete the entry to set no share. Without the file nothing changes.

You can also set it in the Hand window on the host: open Accounts, enter the percent beside the account and press Save, or press Turn off. The window writes the same file, for every fleet of this machine. A number that Hand refuses, or a file with a fault, changes nothing, and the window says why. A paired phone or a window paired to another host cannot change it.

`default` is one name for the whole machine, so list in `accounts.json` each folder that a shell sets with `CLAUDE_CONFIG_DIR`: the numbers of two unlisted folders mix in `default`.

A week runs from one weekly reset of the account to the next, cut at midnight in the host's time zone. Monday to Friday open the number, Saturday and Sunday open nothing, and a workday that the reset cuts is split by its hours. What is not used stays open until the reset; in the week of a clock change the total can end an hour short of 100%. All use of the account counts, yours included. With 20 and a reset on Wednesday at 14:00:

| From | Open |
|---|---|
| Wednesday 14:00 | 8% |
| Thursday | 28% |
| Friday, and the weekend | 48% |
| Monday | 68% |
| Tuesday | 88% |
| Wednesday 00:00 to 14:00 | 100% |

A worker or a supervisor on such an account starts with Hand's own status line, which Hand passes to Claude Code with `--settings`. Claude Code gives a status line the percent of the week used and the time of the reset. Hand saves those two numbers in the `usage` folder beside `budget.json`, one file for each session, which every fleet reads; a file that no new number changed for a week is deleted. Then it runs your own status line, the `statusLine` of the `settings.json` in the account's folder, and prints its output. Hand changes no settings file and opens no login. If the `hand` binary that started a session is removed, that session shows no status line, yours included, and no error.

`hand account` shows the file and each share, and `hand orient` has a `share` line. When the use is within 5 points of what is open, the watcher raises one [alert](alerts.md), at most once each time more opens. While less than 5% is open it raises none, so a week that starts late in a workday can reach its share without a warning.

While the use is at or over what is open, the account is held:

- `hand attempt start` and `hand attempt send` on it are refused, and the message says until when: `claude (work) is at your own share: 61% of the week used, 60% open: held until Wed 00:00`. `--anyway` lets that one command through. A new worker can start on a [spare account](#spare-account) instead.
- Hand Desktop shows a card above the work, with the time at which more opens and the workers that wait. The phone shows one line at the foot of Needs, such as `claude (work) is at your own share, opens at 30 Dec 00:00 · a12 a15`.
- A message that Hand itself types to a worker (review findings, a fix, the answer to a decision) waits and goes out when the share opens. Hand types no [reminder](vocabulary.md#reminder).
- A worker in a turn finishes it. When it ends the turn without a report, it waits, with no wake.
- The supervisor goes on, and no `supervisor.stalled` wake asks it for a worker while the account that a new Claude worker would use is held and no spare can take it. The watcher asks a listed spare for its sign-in at most every 10 minutes, so after you sign it in the wake can come that much later.
- When more opens, one `limit.reset` wake names each worker that waits, each whose message was refused, and each task whose worker was not started. One that nobody continued is named again after the next hold. When nothing was refused and no worker began to wait, no wake comes. When all of them were continued before the opening, with `--anyway` for example, the wake still comes and says `no worker waits`. A real usage limit beside the hold still ends at its own time; a refused start names the one that ends later.

Hand compares the numbers each time, so a changed `budget.json` counts at once. After a reset on a Saturday or a Sunday the account is held until Monday, because those days open nothing. `hand attempt keys` and `hand attach` are your own hands on the terminal and are never held at a share.

- Without a number nothing is held. No number arrives before the first answer of a session, from a reader, or from a login without a weekly limit, such as an API key.
- A session that ran when you added the entry sends nothing until it starts again. A [runner](vocabulary.md#runner) reads its own `budget.json` and keeps its numbers, which `hand account` shows there. Its watcher acts only on its workers, so it gives no warning and no wake of its own, and it holds no work, also when `hand account` there says `held`.
- A project's own status line is not shown in these sessions. `disableAllHooks` and a managed setting can turn the status line off, and then no number arrives.
- On Windows Hand sets no status line, so no number arrives.
- Hand keeps the highest number of the week. When the provider lowers it inside a week, delete the `usage` folder.
- While the file has a fault, a new Claude worker is refused with the file and the fault, unless you pass `--anyway`. Running workers, messages to them and the supervisor go on as if there were no share. A fault is no opening: the `limit.reset` wake comes once the file is repaired and more is open. It does not name a start that the fault refused: start that again after the repair. `hand account` shows the fault and `hand orient` names it.

## Spare account

```sh
hand account spare claude side      # turn it on for this fleet
hand account spare claude --clear   # turn it off
```

A spare is a second Claude account that a new worker or [reader](vocabulary.md#reader) starts on while the fleet's own account is held at your share. It is off until you set it, for each fleet by itself, and `hand account` shows it as `spare`. The Accounts page of the Hand window on the host sets it too, and asks you to confirm before it turns one on. It is `default` or a name of `accounts.json`, never the fleet's own account: the one of `hand account default`, else `default`.

**What it sends where.** The brief, the code that the worker reads and all it writes go to the subscription of the spare. Do not set a personal account as the spare of a fleet that holds company text. The worker also reads the instructions, settings and hooks in the folder of the spare, not those of your own account (see [Fill a new Claude folder](#fill-a-new-claude-folder)).

The start says it, as `account: side (work is at its share)`; `hand attempt show aN` has `account: side`, and `hand orient` prints `a3 running on claude (side)`.

The spare does not serve:

- a start that names an account, also the held one, or that has `--anyway`: it goes on the account it would use without a spare;
- a start with `--continue`, a message, a worker that waits, or the supervisor: each stays on its account, until you [turn the spare off](#turn-the-spare-off);
- a project with its own `hand account default --project`: that choice is a name too;
- a start with `--runner`, which no share holds;
- while the own account is at a real usage limit of the provider, or its week is used up; the refusal names the end of it. Hand knows a usage limit only from a session of this fleet that met it.

The spare has its own limits. Its share, when `budget.json` has one, and its usage limit hold it as they hold any account, and so does a week that reads as used up. Set a share for it, or this fleet can use up its whole week. When both accounts are held, the start is refused with both reasons and the earlier time at which one opens. There is no second spare.

The `limit.reset` wake also comes when the share of the spare opens first, and names the task. When a usage limit or the used-up week of the spare lasts longer than its share, no wake comes for the spare. If that still ends before the own account opens, the refusal names the time in the form that `hand wake --at` takes. After you turn the spare off or name another one, the old one's share wakes nobody for these tasks: they wait for the own account.

A fault starts nothing: with a fault in `budget.json` or `accounts.json`, or a spare that is not listed, not signed in or has no folder, the start is refused and names what is wrong. When the status of its sign-in cannot be read, the worker starts on the spare with a warning. With `default` as the spare, Hand checks neither its sign-in nor its folder, as for any start on `default`: a worker on a signed-out one stops at the login.

### Turn the spare off

Off means off, and naming another spare turns the old one off. Hand then continues nothing on the old spare that ran there only because it was the spare:

- `hand attempt start --continue aN` is refused with the reason. That conversation is lost. Start the work fresh on the fleet's own account: the same command with `--account` and the name that the refusal gives starts a new worker there, on the branch of `aN` with all that `aN` committed. As for every `--continue`, first stop `aN`, commit its changes and clean it. A start that is under way when you turn the spare off is refused as well, unless Hand had already recorded its attempt: that one still launches on the old spare, and `hand account spare` then lists it as `still_running`.
- A worker that runs there is not stopped or moved, and its turn goes on there. Hand types nothing more to it by itself: no review findings, fix, answer to a decision or reminder. The supervisor gets a wake instead, and the wake for a silent turn or an open share gives the reason. `hand attempt send` and `hand attempt keys`, and with them the keys in the window and on the phone, are refused too. Stop the worker with `hand attempt stop aN`. The one exception is `--anyway`: it sends that one message or key on the old subscription, for example to have the worker commit its work before you stop it.
- `hand account spare` names the workers that still run on a former spare as `still_running`.
- `hand attempt clean` still refuses a worktree with work that is not committed, so the refusal loses none.

Work that a start put on that account with `--account`, or that a project's or the fleet's choice put there, is not affected: `--continue` of it stays there. So does work on an account that is now the one of the project or the fleet, and the work of a spare that you turn on again.

Hand records which attempts ran on the spare since schema 50. An older attempt counts as one that did when its account was ever the spare of this fleet, also when you had named the account for it. To continue such work there on purpose, pass `--account` with that name.

## Fill a new Claude folder

It starts empty: none of your `CLAUDE.md`, rules, skills, settings or hooks, including any hook that keeps secrets out of transcripts. Use the folder that `accounts.json` names for the account in place of the one in these commands.

```sh
echo '@~/.claude/CLAUDE.md' >> ~/.secondhand/accounts/claude-work/CLAUDE.md
ln -s ~/.claude/rules ~/.secondhand/accounts/claude-work/rules
mkdir -p ~/.secondhand/accounts/claude-work/skills
ln -s ~/.claude/skills/NAME ~/.secondhand/accounts/claude-work/skills/NAME
```

Copy `settings.json` once and read it first: `apiKeyHelper` or a key under `env` makes the new folder use the old account. Codex keeps its settings in `config.toml`, `AGENTS.md` and `skills/` of its folder. Expect to sign in to MCP servers again.

## Remove an account

Clear the choices that name it (`hand account default … --clear`, `hand account spare claude --clear`), sign out in the folder that the file names for it, for example with `CLAUDE_CONFIG_DIR=~/.secondhand/accounts/claude-work claude auth logout` or `CODEX_HOME=~/.secondhand/accounts/codex-work codex logout`, delete the entry in the file, then delete the folder yourself. Hand never removes it. The Board's [removal](api.md#accounts) takes the entry, the share and this fleet's spare away, and signs the account out when asked to. Its answer carries a warning when the share or the spare could not be cleared. It refuses while a worker, a supervisor, a choice or another fleet's spare uses the account.

## What this does not protect

- It does not separate company and personal work. All workers run as one OS user, so a worker on your personal account can read the company's folder, its login and its transcripts. Only [another OS user or another machine](safe-use.md#1-run-hand-as-its-own-os-user-or-in-a-vm) separates them.
- A project's own `.claude/settings.json` can override the account, with a key helper or a provider switch. Hand does not read or change it.
- `ANTHROPIC_CUSTOM_HEADERS` is not removed, because a proxy may need it: an `Authorization` header in it replaces the account's login.
- `hand secret run` and MCP servers that name a secret pass neither `CLAUDE_CONFIG_DIR` nor `CODEX_HOME`, so a harness started through them uses the default login.
- Hand trusts the name. It cannot tell which login `work` holds, or that two folders hold the same one.
- A supervisor sees the tasks of every project in its fleet. If company text must not reach your personal account, give the company its own fleet.
- Usage limits exist to be kept. Claude Code's [legal page](https://code.claude.com/docs/en/legal-and-compliance) lets you sign in to the unmodified program with your own subscription and says the plan limits assume ordinary, individual usage. It does not mention two accounts. Hand never moves work to another account to get past a limit: a [spare account](#spare-account) serves at your own share, not at a limit of the provider.
