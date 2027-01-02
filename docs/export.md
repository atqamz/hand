# Export a fleet

`hand fleet export --out DIR [--with-files]` writes a fleet's database records to JSON Lines files and its plain files' manifest to `DIR`, so another tool can read them without opening `hand.db`.

The directory must be new or empty and outside the fleet home. `hand fleet export` creates it with mode `0700`, writes every file with mode `0600`, and refuses an existing file, a non-empty directory or a symbolic link. The command prints `private: the export holds private text; keep the directory readable only by you and delete it when done` and changes no fleet record or plain file.

The database is read through one read-only SQLite transaction, so the records are one snapshot while the fleet runs. No row is changed, no event is appended, no migration runs and `hand.version` is not touched. The database must be at the current schema; an older schema is refused with an error saying to open the fleet with this hand first. When neither `hand.db-shm` nor `hand.db-wal` exists, a stopped fleet's database is opened immutable so no sidecar files are created in the fleet home; if a writer starts in the narrow interval between that check and the open, SQLite's immutable read does not see its locks. While a fleet runs, SQLite uses or creates its `hand.db-shm`/`hand.db-wal` sidecar files beside the database. Plain files are read outside that database transaction; their manifest entries describe the bytes read, and with `--with-files` the same bytes are copied.

Never included: `board.token`, paired devices and their secrets (`device` and its secret hashes), runners (`runner`, and `attempt.runner_id`), token usage (`usage`), the state of [files from a runner](vocabulary.md#file-of-a-report) (`report_file`), `routing.json`, MCP sets (`mcp/`), harness logins and configuration, projects, alerts, supervisor launch rows and every other fleet-folder file or directory not named below. Event details are kept verbatim and can name a paired device's id and name (`board.paired`, `board.revoked`), a runner (`runner.*`) or an MCP set (`fleet.mcp_set`, `project.mcp_set`, `mcp.*`); no device secret, token or private key is written to an event detail.

## Files

`DIR` always holds these files:

| File | Table | Record |
|---|---|---|
| `manifest.json` | | Format version, Hand version, counts and plain files |
| `tasks.jsonl` | `task` | Tasks, with their attached file names |
| `attempts.jsonl` | `attempt` | Worker attempts |
| `decisions.jsonl` | `decision` | Operator decisions and their answers |
| `reports.jsonl` | `report` | Worker and supervisor reports |
| `messages.jsonl` | `supervisor_input` | Messages queued for the supervisor |
| `replies.jsonl` | `supervisor_reply` | The supervisor's stored prose replies |
| `timers.jsonl` | `timer` | Timers and waits |
| `events.jsonl` | `event` | The fleet's events |

With `--with-files`, the regular files under the fleet's `memory/`, `plans/`, `reports/`, `shots/` and `inbox/` are also copied to the same relative paths under `DIR`, with `0700` directories and `0600` files. Without `--with-files`, none is copied. Only regular files are listed or copied: symbolic links, directories, sockets and devices are skipped. Paths are relative to the fleet home, with `/` separators, and sorted by path.

## JSON Lines

Every record file is UTF-8, one JSON object per line, with a newline after every object and no other whitespace. Each file exists even when it has no records. Records are ordered by their real key ascending: `id` for tasks, attempts, decisions, reports, messages, replies and timers, and `seq` for events. Every object carries every field listed here; an empty string means absent or null, and an empty array is `[]`. Hand writes field names in snake_case.

Refs stay as Hand prints them: tasks `tN`, attempts `aN`, decisions `dN`, reports `rN`, messages `iN`, replies `yN` and timers `wN`. Every non-empty reference field (`parent`, `task`, `attempt`, `continues`) names a record in the export. Free text such as a task title, goal, report body, decision question or event detail is kept verbatim and is never rewritten or guaranteed to name an exported record.

### `tasks.jsonl`

| Field | Type | Meaning |
|---|---|---|
| `ref` | string | `tN` |
| `project` | string | Project name |
| `title` | string | Current title |
| `goal` | string | Goal text |
| `status` | string | `inbox`, `active`, `done` or `abandoned` |
| `parent` | string | Parent task ref, or `""` |
| `created_at` | string | RFC 3339 timestamp |
| `updated_at` | string | RFC 3339 timestamp |
| `finished_at` | string | Time it became `done` or `abandoned`, or `""` while open |
| `former_titles` | array of strings | Earlier titles, newest first |
| `project_names` | array of strings | Project names that `hand project retire` left on the task for history search |
| `files` | array | Attached inbox names ordered by `name`: `{name, added_at}` |

### `attempts.jsonl`

Fields: `ref`, `task`, `continues` (ref of the continued attempt or `""`), `harness`, `model`, `effort`, `account` (the name it started on; `""` for a harness without accounts and for an attempt from before schema 48), `argv` (array of strings), `worktree`, `branch` (empty when `reader` is true), `reader` (the attempt's reports count as no review, delivery or reusable script), `status`, `reason`, `created_at`, `ended_at`, `cleaned_at`, `kept`. Runtime fields of the launch (PID, terminal, pane, Luvus generation, socket, start marker and the last screen) are not exported, nor is whether it ran on its account as the [spare](accounts.md#spare-account).

### `decisions.jsonl`

Fields: `ref`, `task`, `question`, `status` (`open`, `answered` or `withdrawn`), `answer`, `answered_by`, `created_at`, `closed_at`, `multi` (left out when the decision is single-choice), `answer_files_only` (true when the Board stored the answer with attachments and no typed note, left out otherwise), and for a [merge approval](vocabulary.md#merge-approval) `pr_url`, `pr_head`, `pr_checks`, `pr_approve` and `pr_override` (left out when the decision has none).

### `reports.jsonl`

Fields: `ref`, `task`, `attempt` (the reporting attempt, or `""` for a report on a task without an attempt), `status` (`progress`, `done` or `stuck`), `body`, `created_at`, `acked_at`, `acked_by`.

### `messages.jsonl`

Fields: `ref`, `body`, `status` (`queued`, `delivered` or `answered`), `created_at`, `delivered_at`, `answered_at`, `reason`, `reason_detail`.

### `replies.jsonl`

Fields: `ref`, `session` (the harness session the reply came from), `at`, `n` (order among entries sharing `at`), `body`.

### `timers.jsonl`

Fields: `ref`, `due_at`, `every` (repeat interval in whole seconds; `0` means once), `task` (task ref or `""`), `note`, `status` (`armed`, `fired` or `cancelled`), `created_at`, `ended_at`, `waits` (boolean).

### `events.jsonl`

Fields: `seq`, `at`, `kind`, `task` (task ref or `""`), `detail`.

## `manifest.json`

`manifest.json` is one indented JSON object:

```json
{
  "format": 2,
  "hand_version": "0.16.0",
  "hand_commit": "",
  "fleet": {"id": "f0123456789ab", "name": "demo"},
  "with_files": false,
  "counts": {
    "tasks": 1,
    "attempts": 0,
    "decisions": 0,
    "reports": 0,
    "messages": 0,
    "replies": 0,
    "timers": 0,
    "events": 1
  },
  "files": [
    {"path": "memory/operator.md", "size": 42, "sha256": "…", "copied": false}
  ]
}
```

- `format` is `2`, the format version of this layout. Format `1` had a `plans` array in each task; a plan is now a file under `plans/`.
- `hand_version` and `hand_commit` are the Hand build that wrote the export.
- `counts` has one count per record file, equal to the rows exported and to the matching table's row count in the snapshot.
- `files` lists every plain file in the snapshot of `memory/`, `plans/`, `reports/`, `shots/` and `inbox/`, sorted by `path`, with its `size` in bytes and lowercase hexadecimal SHA-256 `sha256`. `copied` says whether the file was copied into `DIR` by `--with-files`.

Importing this format is out of scope; `hand fleet import` merges one fleet into another and reads neither this directory nor `manifest.json`.
