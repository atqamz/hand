# Product

<!-- impeccable:product-schema 1 -->

## Platform

adaptive

## Users

Hand has one user: the operator who built it for personal use. They run a few fleets side by side, for example work, personal and research. Each fleet is a folder with its own supervisor agent and its own workers.

The Hand window is what they open on a desktop; a terminal is optional. They use it as much as the Companion, which reaches the board over iroh. Neither is secondary. Both read the same state and neither becomes a second owner of it.

## Product Purpose

Hand is a personal supervisor layer for agents. The operator talks to one supervisor agent per fleet. The supervisor:
- captures every request as a task;
- dispatches Claude Code, Codex or opencode workers into isolated git worktrees through Luvus;
- waits for them at zero token cost;
- reads their reports;
- asks the operator only through decisions.

Hand Desktop and the Companion are the operator's interface to all of this, and the board (`hand board`) is the API host they read. From them, the operator starts, resumes, stops and chats with the background supervisor, answers its blocked screens, and follows the fleet's tasks.

Success means two things: daily work never needs a terminal, and nothing important sinks into chat history.

## Positioning

- Workflow state lives in a SQLite state machine, never in an agent's memory. The same state renders the same view, and idle costs zero tokens.
- The conversation is read from each harness's own session record, filtered with calm rules:
  - final replies always;
  - substantive mid-turn text;
  - the first text after an operator message, however short, so a reply before a tool call shows;
  - never tool calls or thinking.

  Nothing is installed into, or changed in, any harness.
- One supervisor per fleet stays a live terminal session in the background. The clients are a window onto it, not a replacement chat engine.

## Operating Context

- **Platform:** Linux, macOS (Apple silicon) and native Windows (amd64), without WSL.
- **Fleets:** they are registered under `~/.secondhand/fleets`. One board process serves every fleet, each at its own path, `127.0.0.1:7777/<fleet-id>/api/v1`. Each view shows one fleet; there is no combined cross-fleet view.
- **Companion reach:** the Companion is Hand's Android app. It dials the host over iroh through the `hand-iroh` sidecar and the peer listener, after the operator pairs it from the Companion page of Hand Desktop with a QR code that lasts 5 minutes and works once. Revoking signs the Companion out, for one fleet or everywhere. Hand offers no other way in. iOS is deferred.
- **Surfaces:**
  - the native desktop window (`hand-desktop`): the fleet column, the status with the supervisor controls and a blocked supervisor's question and option buttons (the key toolbar when there is none), Needs (a rail of tickets), the conversation with its composer and attached files, the tasks list and search, the task, attempt, decision and document pages (a report opens its task at the report's card), the Alerts and Conversation history pages, the Companion page (pair by QR code, revoke it for one fleet or everywhere), the Skills page and a New fleet form that runs `hand init` and `hand board start` because no Board exists yet to serve them. It reads the JSON API over loopback, takes the actions the API allows (a message, an answer, an acknowledgement, the supervisor controls), keeps a per-fleet draft that survives a closed window, and is a client of the board, never a second owner of state: its local files are the drafts, `prefs.json` beside the drafts folder and `remote/` for paired hosts, and closing it stops neither the board nor a watcher;
  - a JSON API under `/<fleet id>/api/v1`: status and Needs, the timeline, the tasks list, task, attempt, decision and report detail, with an opaque change cursor, plus the actions a client may take: a message to the supervisor, an answer to a decision, an acknowledgement of a report, and the supervisor controls (start, resume, stop, interrupt, force and keys), with the blocked supervisor's revision, digest and pressed sequence so a key press keeps the stale-screen guard;
  - the Companion (Android): native Jetpack Compose screens over the Rust core, reading the same API over the paired iroh connection, with the alert deep links (`handboard://open/<fleet id>/<page>`) opening the named item; iOS is deferred;
  - a landing page that a browser gets on any other path, which names the Hand window and `hand attach`.
- **What needs the operator:**
  - open decisions;
  - blocked supervisor screens;
  - unread reports;
  - failed, exited or interrupted attempts;
  - a supervisor left interrupted after a reboot.
- **Refs and states:**
  - Refs: `tN` task, `aN` attempt, `rN` report, `dN` decision, `sN` supervisor.
  - Task states: inbox, active, done, abandoned.
  - Attempt and supervisor states: launching, running, exited, interrupted, stopped, failed.
  - Agent states: idle, working, done, blocked.
- **Terminal counterpart:** the `hand` CLI, `hand open` (opens the Hand window at an item) and `hand attach` (the live TUI).

## Capabilities and Constraints

- **Server:** Go standard library (`net/http`), in one binary with few dependencies. It serves an API and no web page.
- **Desktop:** MyGo v0.7.4, pinned and cgo-free, draws the window from Go with no webview; it is a separate binary and reads the board over loopback like any local client.
- **Companion app:** `android/` is native Jetpack Compose screens over a Rust core through JNI, Android only; it dials the host over iroh. iOS is deferred.
- **Client design languages:** no client renders another OS's widget set. The desktop window draws from `internal/desktop/kit`; the Companion draws its own Compose screens from the same tokens (`docs/tokens.json`). Android hardware rules (48 dp touch targets, window insets, system Back) bind the Companion.
- **Web:** the Board serves no page. Its only script is `/sw.js`, which retires a service worker an older Board installed.
- **Security:**
  - the board token is exchanged for an `HttpOnly`, `SameSite=Strict` cookie named for one fleet, which only that fleet accepts;
  - the JSON API needs that same session cookie, answers only on a loopback board, to the host's session or to a companion paired over the peer listener, and refuses a mutation without the session's CSRF token; v1 permits a message to the supervisor, an answer to a decision, an acknowledgement of a report and the supervisor controls, keys included; the two pairing routes need no cookie, and the runner routes answer only a paired runner, with its own cookie and no CSRF token;
  - CSRF protects every mutation a session makes;
  - supervisor controls work only on a loopback listener. On a network address the controls are off, while answering decisions and acknowledging reports still work;
  - errors reveal no paths;
  - message text allows no control characters other than newline and tab, is at most 16 KB, and must not start with `[hand v1`.
- **Data sources:**
  - supervisor and worker status comes live from Luvus;
  - the conversation comes from harness transcripts;
  - everything else comes from SQLite.
- **Decided on 2026-09-28:** there is no cross-fleet overview. Each view shows one fleet, and `/api/v1/fleets` only lists the fleets a session proves. A client's fleet column names the fleets it holds a valid token for, or this companion is paired with, so it switches fleets, and it never shows another fleet's counts. The rule is about what a client shows: a fleet mark in the desktop window carries a dot for that fleet's worst need and its word in the accessible name (`golden, blocked`), read from `GET /api/v1/fleets`, and a dot is not a count, so no client shows a digit for a fleet that is not the open one.

## Brand Commitments

- **Name:** the product is Hand. Its CLI is `hand`, with `hand-next` as the development build. The family and storage name is Secondhand (`~/.secondhand`, `secondhand-*` units).
- **Copy:** interface copy is in English, matching the CLI and the docs.
- **Terms:** task, attempt, report, decision, supervisor, fleet, worker.
- **Assets:** no logo or visual assets exist.

## Evidence on Hand

This is a personal tool: it has no testimonials, customers or usage metrics, and none may be invented. The real content is live fleet data: tasks, plans, reports (often with deliverable links), decisions, events, and supervisor transcripts.

## Product Principles

1. What needs the operator comes first: open decisions, blocked screens, unread reports and failures, before anything else.
2. Calm by default: show the supervisor's words, not its machinery, and give Hand's own events one line each.
3. Actions are exact and fenced: every control acts on one known ref or screen revision, and refuses on stale state.
4. Desktop and the Companion are equal first-class scenes.
5. Personal and frugal: few dependencies, and no product-grade ceremony.
