# Accounts

An account is a name for one folder in which you signed in to Claude or Codex, so that several logins can live side by side. Hand knows the name and the folder. It never reads, copies or prints a login.

Hand lists and checks accounts. No command starts a worker or a supervisor on one yet.

## Sign in

Sign in with the harness, in a folder of its own.

| Harness | Linux and macOS | PowerShell |
|---|---|---|
| Claude | `CLAUDE_CONFIG_DIR=~/.claude-work claude`, follow the login and the first questions, then `/exit` | `$env:CLAUDE_CONFIG_DIR="$HOME\.claude-work"; claude` |
| Codex | `mkdir -p ~/.codex-work`, then `CODEX_HOME=~/.codex-work codex login` | `mkdir "$HOME\.codex-work"; $env:CODEX_HOME="$HOME\.codex-work"; codex login` |

Start Claude in full, not with `claude auth login`, so that its first-run questions are answered before a worker meets them. PowerShell keeps the variable, so close that window afterwards.

A Claude Console sign-in without an API key cannot be an account for now.

## Name the folders

Write `~/.secondhand/accounts.json` (`$SECONDHAND_HOME/accounts.json` when you set it):

```json
{"claude": {"work": "/home/you/.claude-work"}, "codex": {"work": "/home/you/.codex-work"}}
```

On Windows, write each `\` twice:

```json
{"claude": {"work": "C:\\Users\\you\\.claude-work"}}
```

- A name uses a-z, 0-9 and `-`. `default` is reserved: it is the login the harness uses when Hand chooses no folder.
- A folder is an absolute path (`~` is not expanded), is listed once, and is not `~/.claude` or `~/.codex`.

## Check

`hand account` lists each account as `ok`, `not signed in`, `no folder` or `unknown` (the status command could not be run or did not answer in time). `hand doctor` has one `signed in HARNESS (NAME)` row per account. Both run `claude auth status` or `codex login status` in the folder and use only the exit status. A wrong path is not created.

A provider key wins over the login of a folder, so the check removes these variables: `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_PROFILE`, `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID`, `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`, `CLAUDE_CODE_USE_FOUNDRY`, `CLAUDE_CODE_USE_MANTLE`, `CLAUDE_CODE_USE_ANTHROPIC_AWS`, `CLAUDE_SECURESTORAGE_CONFIG_DIR`, `CODEX_API_KEY` and `CODEX_ACCESS_TOKEN`. For Claude it also sets `ANTHROPIC_CONFIG_DIR` to `anthropic` inside the account's folder, so that no profile outside it signs in.

A `CLAUDE_CONFIG_DIR` or `CODEX_HOME` that names a listed folder counts as not set in Hand, so that Luvus, the Board, the watcher or an update started from a session on one account does not take it as `default`. The command that `hand run` starts keeps it. If you set one of them in your shell and also list that folder, `default` means `~/.claude` or `~/.codex`, and `hand account` says so. After you list such a folder, restart a Luvus server that already runs: until then a supervisor still starts on that folder.

When the file has a fault, a refused entry included, and one of these two variables is set, Hand cannot tell which login you mean. It then starts no Luvus server, Board, watcher, supervisor, worker or update, and names the file, the fault and the variable. Commands that only read and `hand report add` still work, and a watcher or Board that already runs goes on. A watcher or Board that systemd would start stays stopped: start it again after you fix the file.

## Fill a new Claude folder

It starts empty: none of your `CLAUDE.md`, rules, skills, settings or hooks, including any hook that keeps secrets out of transcripts.

```sh
echo '@~/.claude/CLAUDE.md' >> ~/.claude-work/CLAUDE.md
ln -s ~/.claude/rules ~/.claude-work/rules
mkdir -p ~/.claude-work/skills
ln -s ~/.claude/skills/NAME ~/.claude-work/skills/NAME
```

Copy `settings.json` once and read it first: `apiKeyHelper` or a key under `env` makes the new folder use the old account. Codex keeps its settings in `config.toml`, `AGENTS.md` and `skills/` of its folder. Expect to sign in to MCP servers again.

## Remove an account

Sign out with `CLAUDE_CONFIG_DIR=~/.claude-work claude auth logout` or `CODEX_HOME=~/.codex-work codex logout`, delete the entry in the file, then delete the folder yourself. Hand never removes it.

## What this does not protect

- It does not separate company and personal work. All workers run as one OS user, so a worker on your personal account can read the company's folder, its login and its transcripts. Only [another OS user or another machine](safe-use.md#1-run-hand-as-its-own-os-user-or-in-a-vm) separates them.
- Hand trusts the name. It cannot tell which login `work` holds, or that two folders hold the same one.
- A supervisor sees the tasks of every project in its fleet. If company text must not reach your personal account, give the company its own fleet.
- Usage limits exist to be kept. Claude Code's [legal page](https://code.claude.com/docs/en/legal-and-compliance) lets you sign in to the unmodified program with your own subscription and says the plan limits assume ordinary, individual usage. It does not mention two accounts. Hand never moves work to another account to get past a limit.
