---
version: 1
slug: "internal-desktop"
primary_target: "internal/desktop"
related_targets:
  - "internal/board"
  - "cmd/hand-desktop"
---

# Surface brief: the Hand desktop window

The Board has no web pages. Where this brief compares the window with "the Board", it means the design language of `DESIGN.md`, which the window now draws on its own.

## Scope and mode

- **Covers:** `hand-desktop`, a MyGo v0.7.4 window (pinned, cgo-free) that is a client of the running Board:
  - the sidebar, from 900px: 184px on the page colour with a hairline, holding the Go to field, the fleets (New fleet and, where a remote host can be dialled, Connect remote fleet at the head; a row per fleet with its state sign, name and state word and a tint bar on the open one), the open fleet's pages (Chat, Tasks, Skills, Alerts, Conversation with its working dot) and, at the bottom, This computer with Companion, which a remote fleet does not have;
  - the list, from 900px: 276px on the right with a hairline and one scroll: a card for each account at its share, Waiting on you with its counts and a row per need, Working with a row per running or launching attempt, and one quiet line per open share;
  - the go-to box: Ctrl K (Cmd K on macOS) or the sidebar's Go to field opens a dialog with one text field over the open fleet. A ref (`t12`, `d5`, `a2`, `r1`) opens its page, whether or not it is listed; a partial ref lists the refs that start with it, a title fragment lists the tasks that hold it, and a document path or a file name with an extension lists Document. The last row always searches the Tasks page for what was typed. Up and Down move the selection, Enter runs it, a click runs a row, Esc or Ctrl K closes the box; it shows only over a Board that is shown, and it writes nothing;
  - the middle: the supervisor's head, conversation and composer, or a page under one status line; an open need is the last card of the conversation; from a window of 1260px an open page sits beside the conversation, divided by a draggable divider (the chat starts at 38% wide clamped to 400 to 720 px and may be dragged down to 360 px, the other side never under 440 px, the width kept in `prefs.json` and clamped to the room at every frame), and narrower a page covers it;
  - below 900px: no sidebar, list or divider; a 48px top bar with the fleet's tint rule, state sign and name and the tabs Chat, Needs, Working and Places, one panel at a time; Places opens the fleets, the pages and This computer as a sheet; the window opens on Chat, and an opened ref selects the tab that holds it;
  - the window's own size, kept in `prefs.json` beside the zoom and the divider, restored on start and clamped to the monitor's work area;
  - the supervisor's pane head: its ref and model, the controls that apply (Resume with New session in the menu, or Start new, same as the supervisor; Interrupt; Force, a stand-in for the Board's "Screen misread?" until the blocked item is built; Stop with its second press) and an overflow menu with Refresh now and Refresh models; while it runs, the model line is the Board's model menu (Running now, the model and effort change, the switch to another harness, Refresh models) and a pending switch reads next turn with Cancel switch; Drop switch when the last started supervisor carries a pending switch; a conversation that cannot be read shows its own error with Retry in the chat pane and keeps what it held; a link to the blocked Needs item, `Open the question`, while the supervisor is blocked and Needs holds that item (the question and its buttons, or the key toolbar, are in the item);
  - Needs: the list's rows worst first in the Board's order, each with its sign, title, word, ref, age and owner; the top item open as the last card of the conversation, any row opening there and closing again, one open at a time; a report opens to its excerpt and Mark read, a failure to its attempt's reason, a decision to the Board's choice list, its recommended badge and consequence lines, a note and a primary Send answer; a sent answer collapses the row to "Sent <option> · waiting…" until the next status removes it, a picked `other` with no note is refused before the request with the Board's sentence and the note focused, and a server refusal keeps it open with the reason in the receipt; a kind with nothing to show stays inert; after Mark read or an answer a receipt toast shows for 4 seconds and the next item in order opens; the open item stays while it exists, a newer one gets one row with an Open button, and after the open item changes, keys and card controls wait one second (J and K move at once after the operator's own answer or Mark read); without a supervisor to resume, "Start a supervisor" is the first row and opens one form of harness, model, effort and account with one Start supervisor button; nothing waiting, with a running supervisor, shows All clear, what cleared today, when it cleared and the summary, and under Working what was delivered today;
  - the conversation: the entries, the working turn and its queued messages, opened at the newest entry, and the composer pinned below it: one box with a one-line message field, the attach button, the Ctrl Enter key hint and Send beside it; a message that needs more than that line takes the box's full width, with the buttons in a row below at the right, and grows upward as the operator types; the status's hint is under it; without a supervisor the box is dashed, says why it cannot send and keeps the draft;
  - Tasks: the grouped task list that the Tasks page opens on, a virtualized table (32 px rows; State, Ref, Title, Project when the fleet has several, Activity when the room leaves Title 260 px, Delivered) with each group's head stuck at the top while its rows scroll, and each task's page in the middle;
  - the Tasks page, opened by the Tasks row of the sidebar, the go-to box's last row or the fleet page's search field: a search over every task with the status, project, since and until filters, the applied filters as removable chips, the Board's day groups as the same table (32 px rows; State, Ref, Title, Project when the fleet has several, Activity when the room leaves Title 260 px, Delivered, Decisions and Finished, the group head stuck at the top, the table as high as the window less 400 px, and the page scrolling to the pager), the total, and Previous/Next over its pages; an empty search and a page past the last show "No tasks match.", a refused parameter shows the board's sentence with Retry, and a row opens its task in the viewer, which closes back to the search;
  - the pages of a task, an attempt and a decision, opened as a page in the middle, with Back through them (the button, Alt+Left, Super+[ or the platform Back key, each with the scroll it left; Back from the first page closes) and the close button or Escape for the whole history; a supervisor pane beside a page collapses to a 40px strip and expands again, for the session; a report has no page of its own and opens its task at the report's card; a Board link with no page of its own in the window shows "this Board page has no page in this window" with Dismiss, as does a document that fails to open;
  - a document or a folder of the fleet in the same page, from a delivered file, a link to `/<fleet id>/doc/…` or a relative link inside a Markdown file: Markdown rendered, text as numbered lines read in windows of 500 through the API's `next` with Earlier and Later, a picture, a CSV or TSV file as a table, an audio file (WAV and MP3) played in the window's player, a PDF drawn in the system web view, an HTML file drawn in it or shown as source, a video played in the system web view from a page the window writes (controls, no autoplay, so it loads paused, with Download always beside it, and a sentence with Download in its place when the web engine is missing, the load fails or its process ends), and a folder's listing with its pager; a file's crumbs open its folders, Previous and Next step through the folder (a picture's through the pictures only), Copy path copies the fleet-relative path, and every other kind, such as SVG and binary, and any refusal, shows the Board's sentence;
  - an open decision's options, its note field and Send answer, a report's Ack, a message to the supervisor, and the supervisor controls: start, resume, stop, interrupt, force, and, while it is blocked, the ask's option buttons or the fixed key toolbar;
  - the empty and error states, including no board, no fleet (the New fleet form, its field errors and its failure card with the exact command), a token the board refuses and an action the board refuses;
  - auto-refresh: the selected fleet's status, its tasks list and the open page's data poll while the window is open (see Refresh);
  - remote fleets: the sidebar's Connect remote fleet button and the zero-fleet card's button open one card (paste field and device name, then "Add 4d92…6ed6?" with Add and Back before any dial); a remote fleet's sidebar row shows a second line with its host's state, an icon shape and a word (Connected, Connecting, Host busy, Can't reach host, Board not running, Revoked, Not recognised, Key replaced), the supervisor's head repeats it as a pill whose tooltip gives the host and its pairing date, and a refused fleet's card gives the pairing date with Pair again and Forget host; the icons and tones are the existing running, passing, waiting, idle and failure shapes, no new colour. A remote fleet hides Companion and Refresh models and shows no `hand open` or Board-start text; a malformed hosts file shows "Remote hosts are hidden" with its error.
- **Not in v1:** any other write (attachments, because the API sends text only), Companion pairing, and a server-push channel: updates arrive by polling, never over Server-Sent Events.
- **Mode:** Operate.

## Audience, job and constraints

- **Audience and load:** the sole operator, at the same desk as the Board, with a few fleets and seven or more tasks in one.
- **Job:** answer "is anything paged?" without a browser, open one task, attempt or decision to read it, and send the supervisor one message.
- **Constraints:**
  - the window is a client, never a second owner of state: it reads `/api/v1` over loopback, writes only a message, an answer, an acknowledgement or a supervisor control (start, resume, stop, interrupt, force and keys), and, wherever the New fleet form shows (the zero-fleet card or the sidebar's New fleet button), runs `hand init` and `hand board start` from it, because a new fleet has no Board route yet (no other `hand` verb), and keeps its drafts in its own state folder;
  - it lists a fleet when its link resolves and its `hand.db` is there, names it from the board when the board answers, and shows a fleet whose `board.token` is missing with the `hand open` fix, one whose token is unreadable or not a regular file with its own error that says to delete the file, and one whose token the board refuses with the `hand board stop` then `hand board start` fix;
  - the credential is the token the board already writes, `board.token` in the fleet home, sent as the fleet's session cookie `hand_board_<fleet id>`. The desktop reads it; it never prints it and never adds it to a URL. A mutation reads the session's CSRF token from `GET /api/v1/session` and sends it as `X-Hand-CSRF`;
  - the board address is `board.addr` in `$SECONDHAND_HOME`, the file the board writes, and it must be a loopback address, because the API answers nowhere else;
  - opening and closing the window start and stop nothing: the board, the watcher and the fleet keep running;
  - Linux first: the window builds on macOS and Windows, and its binary refuses to start there with that reason, until those runs are green (`docs/platforms.md`);
  - light and dark follow the system through MyGo's theme;
  - the only writes the window sends are a message, an answer to an open decision, an acknowledgement of a report and the supervisor controls, and on the host the Secrets view's writes, the value of a missing-secret card, and the Accounts view's share and spare; its local files are the per-fleet composer draft under `$XDG_STATE_HOME/hand-desktop/drafts/<fleet id>.txt`, an open decision's unsent answer in `<fleet id>.<dN>.answer` beside it (falling back to `~/.local/state/hand-desktop/drafts/`, and `%LOCALAPPDATA%\hand-desktop\drafts` on Windows) and `prefs.json` beside the drafts folder, both mode 0600, no secret in either; navigation changes only which screen it shows.

## Chosen direction and memorable moment

**The same on-call board, with a composer.** The memorable moment is the ref: the window opens on the fleet's state, and one click on a Needs row opens it in place, and one on a task row puts its detail in place, with Back returning to the list exactly where it was left.

## Direction contract

THESIS: The same on-call board, in a native window. The fleet's state is read; the only changes the window makes are a message to the supervisor, an answer to an open decision, an acknowledgement of a report, and the supervisor controls the console already offers. What waits on the operator, the conversation and the tasks are the same rows as the Board's, and a ref opens its detail in place. It refuses a second owner of state, a second design language and any other write.

OWN-WORLD: The window's own palette in both themes (`desktop.colors` in `docs/tokens.json`): the sidebar, the list and the top bar on the page colour with hairlines, blue-black ink `#1a2333` in light, a navy-black page `#121721` in dark; fail red, wait amber and pass green, purple for a decision, one meaning each, and blue for the accent, focus and running work, with their pale fills (`internal/desktop/kit`, DESIGN.md). Five type sizes (24, 18, 16, 15, 13px) in Source Sans 3, JetBrains Mono for refs, times, ages and figures, both embedded. A 184px sidebar, the middle and a 276px list, each scrolling inside itself; resting surfaces carry a hairline, never a shadow.

STORY: The operator opens the window and knows whether anything is paged: the sidebar names each fleet and its state, the pane head the supervisor's, and the list's head counts the Needs, in the tone of the worst. Without a supervisor they start one from the first row of the list. In the pane head they resume, stop (two presses) or interrupt the supervisor; when it is blocked, Force appears, the pane head shows only the state word and a link to Needs, and the blocked Needs item holds the question and its keys, each press carrying the screen's revision, digest and last pressed sequence. They read the list's rows, click the decision, choose an option, add a note and send the answer; a report a step away gets Ack. In the pane beside the work they type a message and press Ctrl+Enter (Cmd+Enter on macOS) to send it, or Enter for a new line; a half-typed draft waits there after a fleet switch or a closed window. Back returns. They close the window; nothing else about the fleet changes.

FIRST VIEWPORT: At 1100×760: the 184px sidebar at the left (Go to, the fleets, the open fleet's pages, This computer); in the middle the supervisor's head, its conversation and its composer; and at the right the 276px list with what waits on the operator and who works.

FORM: It takes these raises:
- from the Board: the severity ramp, the pale tone fills, the word-plus-shape rule and the flat resting surface;
- from a native list: keyboard focus, a hover wash and a pointer on every row, with no page reload between screens;
- from a viewer: a ref opens where it is, Back returns to the exact list, and Refresh now re-reads the screen.

Signature moment: one click from a Needs row to its decision, then Open task to the task, then Back twice; the list is where it was. The only traces are the message, the answer, the acknowledgement and the supervisor action the Board records.

FINISH: unreviewed and undocumented is unfinished; v1 ends with the tester scenes, the fourteen screenshots and this brief.

## Screens and scenes

One screenshot per scene, 1100×760, under `docs/images/desktop/`, written by the tests; the regeneration command is in `docs/desktop.md`:

| File | Scene |
|---|---|
| `01-fleet-switch.png` | the sidebar after a switch, the second fleet open |
| `02-panes.png` | the three columns: the sidebar, the supervisor's head, conversation and composer, and the list |
| `06-detail.png` | a task's page in the middle: its head, waiting rows, goal, reports, decisions, events and the aside |
| `07-empty.png` | no tasks and no supervisor: "Start a supervisor" is the only row, and its form is open in the chat |
| `08-error.png` | a token the board refuses, with Retry |
| remote scenes | the connect form and its confirmation, each connection state, a revoked fleet and a replaced key, and a remote fleet with its local-only buttons hidden, in both themes; written by `TestScenesTheConnectForm...`, `TestScenesEachConnectionState...`, `TestScenesRevokedAndReplacedKey` and `TestScenesARemoteFleetWith...`, kept with the pull request and not in `docs/images/desktop/` |
| `<number>-layout-<scene>-1100x760-<light or dark>.png`, number 142 to 154, one per scene in the order listed | the layout fixtures of the render check, one per state: ready, working, blocked, stopped, many tasks, a long task, deliverables, busy, decisions, nested tasks, an ask worker, a reply first and a long reply; written by `TestScenesLayout`, and held by the `TestLayout*` tests of `internal/desktop/layout_scenes_test.go` at 1440, 1024 and 860 px in both themes; decisions shows the long question card, and many tasks, deliverables and nested tasks scroll their tasks into view; the tests' exemptions and per-platform floors (contrast 4.5 Linux, 4.0 macOS, 3.3 Windows; links 12x16 Linux, exact on purpose, and 11x15 elsewhere; controls in the header band and the rail at `kit.Control`; a rounded control's own border exempt from the doubled-rule check, a scrolled viewer's bottom edge exempt on macOS and Windows only; modal scenes check exactly their dialog's texts) are listed in `docs/dogfood/README.md` |
| `09-decision-answer.png` | an open decision with an option chosen and the note field |
| `10-report-ack.png` | a report with its Ack |
| `11-composer.png` | a typed message in the Board's one composer box, with Send; the chat pane is 418 px here, so the key hint is hidden |
| `12-composer-error.png` | a failed send, its error and the text it kept |
| `13-supervisor-controls.png` | a blocked supervisor's pane head with its controls and Force, the screen not yet in Needs so no link |
| `14-open-error.png` | a Board link with no page in the window, and its inline error |
| `15-delivered.png` | the Delivered aside of a task's page: a PR and a link that open in the browser, a fleet file that opens in the viewer, and a file outside the fleet as plain text |
| `16-blocked-ask.png` | a blocked supervisor: the question with one button per option in the blocked Needs item, in place of the key toolbar, and the pane head's link to it |
| `17-open-link.png` | a page opened from a `handboard://open/` link, on a decision's page |
| `18-overflow-menu.png` | the pane head's menu: Refresh now, Refresh models and the disabled notification row of a window where the system offers none |
| `85-notify-menu-<off, on or unavailable>-<light or dark>.png` | the same menu's notification row: unchecked, checked, and disabled with its reason |
| `19-stop-armed.png` | Stop after its first press: "Confirm" (a screen reader hears "Confirm: press again to stop") |
| `20-panes-<width>x<height>-<light or dark>.png` | the three columns at 1260×760 and 1440×900 in both themes |
| `21-blocked-<width>x<height>-<light or dark>.png` | a blocked supervisor's pane head, at 860×700 and 1100×760 in both themes: the state word and the link to Needs, no ask |
| `21-blocked-other-open-1100x760-<light or dark>.png` | a blocked supervisor while another Needs item is open: the pane head's link to the collapsed blocked item |
| `22-resumable-1100x760-<light or dark>.png` | the head of a supervisor that can be resumed: Resume, with New session in the menu |
| `23-conversation-<light or dark>.png` | the conversation: the supervisor's balloons on the left and the operator's on the right with the time inside, the hand lines as captions, a folded wake group, a day divider and the working line |
| `24-conversation-unfolded-<light or dark>.png` | the same with the wake group unfolded |
| `25-conversation-scrolled-<light or dark>.png` | scrolled up, with the button that returns to the newest entry |
| `26-tasks-1100x760-<light or dark>.png` | the task table in a narrow middle: 32 px rows with a state icon, ref, title (at least 200 px), project badge and the deliverable each in its column, no Activity column, a sub-task indented under its parent, and the group heads |
| `26-tasks-1440x900-<light or dark>.png` | the same table in a wide window, with the attempt and waits line in the Activity column |
| `27-composer-empty-<light or dark>.png` | the composer at rest: one box with the control edge and the placeholder, 58 px high, Send primary |
| `28-composer-hint-<light or dark>.png` | the composer with a blocked supervisor's two-line hint on its foot, the box 98 px high |
| `29-composer-draft-<light or dark>.png` | a typed message with the draft note over the box's top edge |
| `30-composer-focused-<light or dark>.png` | the box with the focus: the accent border and 1 px accent ring |
| `32-zoom-125-<light or dark>.png` | the window at 1440×900 at 125%: text and layout scaled together, the composer still inside the chat pane's margins |
| `33-zoom-150-<light or dark>.png` | the same at 1440×900 with 150% requested and drawn: both panes stay above 900 content px |
| `36-composer-key-1440x900-<light or dark>.png` | the foot row at 1440 px, where the pane is over 520: the Ctrl Enter keycap 8 px from the primary Send |
| `37-composer-long-<880x760 or 1100x760>-<light or dark>.png` | a long message across the box's full width, with attach, the key hint and Send in a row below it; at 1100 the chat pane is under 520, so the key hint is hidden |
| `39-narrow-needs-880x760-<light or dark>.png` | the breakpoint's Needs tab: the top bar with its four tabs, the need rows, no sidebar, list or divider |
| `40-narrow-working-880x760-<light or dark>.png` | the Working tab: a row per running or launching attempt |
| `41-narrow-chat-820x700-<light or dark>.png` | the Chat tab: the pane head, the conversation and the composer in the 760 px column, full height |
| `42-menu-full-<light or dark>.png` | the model menu open on a full list: Running now, the model and effort change, and a switch to each other harness |
| `42-menu-cold-<light or dark>.png` | the same with a cold cache: each harness's listing note, the claude refresh failure in the warn tone |
| `42-menu-now-<light or dark>.png` | the menu with the agent ready: Switch now, with keep sonnet and keep low |
| `42-menu-after-<light or dark>.png` | the menu while the agent works: Switch after this turn |
| `42-menu-pending-<light or dark>.png` | a pending switch: next turn: opus high with Cancel switch, and the running controls |
| `42-menu-cancel-<light or dark>.png` | Cancel switch chosen: the Board's "Switch canceled" receipt |
| `42-menu-drop-<light or dark>.png` | no live supervisor with a pending switch: Drop switch, and their receipt |
| `42-menu-error-<light or dark>.png` | the model list could not be read, in the menu, with Retry |
| `42-menu-first-run-<light or dark>.png` | a fleet with no supervisor ever: the start form in the chat, the missing harness under Unavailable |
| `42-menu-stop-armed-<light or dark>.png` | Stop after its first press in the model menu's slice: "Confirm" (a screen reader hears "Confirm: press again to stop") |
| `42-menu-stop-<light or dark>.png` | the same head at rest: Stop |
| `43-tasks-search-1100x760-<light or dark>.png` | the Tasks page: the breadcrumb, the search field with its Search button, the filters, the two day groups with their counts, and the table's 32 px rows with the state icon, ref, title, activity, delivered, decisions and finish time |
| `79-tasks-search-subtasks-1100x760-<light or dark>.png` | the Tasks page with a parent, its children and a plain task: `under tN` and `N sub-tasks` as links, a done, an abandoned and an inbox child drawn from the task status, and the open-decisions badge |
| `44-tasks-search-page-2-1100x760-<light or dark>.png` | the second of two pages: Previous, the second day's rows, and Page 2 of 2 |
| `45-tasks-search-filters-1100x760-<light or dark>.png` | every filter applied: the status, project, since and until fields, the five chips, the total, and a row with its project badge |
| `46-tasks-search-empty-1100x760-<light or dark>.png` | a search with no result: "No tasks match." and 0 tasks |
| `47-tasks-search-past-1100x760-<light or dark>.png` | a page past the last: "No tasks match.", the total and Previous |
| `48-tasks-search-refused-1100x760-<light or dark>.png` | a refused parameter: the board's sentence and Retry under the filters |
| `49-tasks-search-880x760-<light or dark>.png` | the Tasks page below 900 px: one column of filters, the rows at the window's width |
| `50-tasks-search-overtaken-1100x760-<light or dark>.png` | the newer answer on screen after the slower one lands |
| `51-tasks-search-stale-1100x760-<light or dark>.png` | a failed automatic search: the rows stay with "Stale · retrying" and the total |
| `52-tasks-search-searching-1100x760-<light or dark>.png` | a repeated search in flight: "Searching…" instead of the cleared results |
| `53-tasks-search-page-2-of-1-1100x760-<light or dark>.png` | a page past the only page: Previous, "No tasks match." and the total |
| `54-tasks-search-stale-chips-1100x760-<light or dark>.png` | a failed automatic search beside an applied status chip and Clear: "Stale · retrying", the chip, Clear and the total on one row |
| `55-doc-markdown-1100x760-<light or dark>.png` | a Markdown file in the viewer: the crumbs, the name, the fleet-relative path with Copy path, its size and time, Next with the neighbour's name, and the rendered text |
| `56-doc-folder-1100x760-<light or dark>.png` | a folder's first of two pages: the pager text with Next, and the rows with their badge, name, size and time, a folder first |
| `57-doc-folder-page-2-1100x760-<light or dark>.png` | the second page: Previous, and picture rows |
| `58-doc-text-window-1-1100x760-<light or dark>.png` | a text file's first window: "From line 1 of a 120 B file", Later, Previous and Next, and the numbered lines |
| `59-doc-text-window-2-1100x760-<light or dark>.png` | the second window: "From line 4", Earlier, line numbers 4 and 5, tabs shown as spaces |
| `60-doc-image-1100x760-<light or dark>.png` | a picture drawn from its bytes in a bordered box, Next and no Previous |
| `61-doc-browser-1100x760-<light or dark>.png` | a PDF: the Board's sentence in the notice box |
| `62-doc-refused-1100x760-<light or dark>.png` | a refused path: the Board's words, with no Retry |
| `63-doc-error-1100x760-<light or dark>.png` | a document the board did not answer: the error card with Close and Retry |
| `64-doc-overtaken-1100x760-<light or dark>.png` | the newer document on screen after a slower answer for another one lands |
| `65-doc-markdown-880x760-<light or dark>.png` | a Markdown file below 900 px |
| `66-doc-folder-880x760-<light or dark>.png` | a folder below 900 px |
| `67-doc-text-880x760-<light or dark>.png` | a text window below 900 px |
| `viewer-task-1100x760-<light or dark>.png` | a task's page in the middle: the strip, the head, the waiting rows, the reports and the aside |
| `80-viewer-subtasks-1100x760-<light or dark>.png` | a task's page with a parent link ("Sub-task of tN") and sub-task rows that show the task status |
| `viewer-cards-1100x760-<light or dark>.png` | the same page scrolled to the report cards, three tones, Mark read in flight |
| `viewer-stack-1100x760-<light or dark>.png` | an attempt's page two deep in the stack, Back enabled |
| `viewer-collapsed-<width>x<height>-<light or dark>.png` | a task's page with the supervisor pane collapsed to the 40px strip: its expand button, the state and the ref |
| `viewer-attempt-<width>x<height>-<light or dark>.png` | an attempt's page: the head, its model note, the toned report cards, the brief, the transcript with a queued turn, the timeline and the facts aside with the branch and duration |
| `viewer-decision-<width>x<height>-<light or dark>.png` | an open decision's page: the head, the question, the choice list with the recommended option and its consequence, the note and Send answer |
| `viewer-answered-<width>x<height>-<light or dark>.png` | an answered decision: the chosen option marked "Your answer", the note card with its time, and no form |
| `viewer-report-<width>x<height>-<light or dark>.png` | a report's ref opened its task at the report's card, the page scrolled to it |
| `156-go-to-1100x760-<light or dark>.png` | the go-to box after Ctrl K and `t`: the task refs that start with it, the second row selected, and the last row that searches Tasks |
| `157-columns-900x760-<light or dark>.png` | the narrowest wide width: the three columns with no overlap |
| `226-no-supervisor-<width>x<height>-<light or dark>.png` | no supervisor: the dashed first row, the start form and the dashed composer with a kept draft; `-failed` after a start that failed, `-narrow` below 900 px |
| `227-all-clear-<width>x<height>-<light or dark>.png` | All clear with what cleared today, Working and Delivered today; `-narrow` is the Needs tab |

The composer is the Board's one box, centred to a 760 px measure with a 16 px margin below it: 1 px `line-strong`, radius `r-lg`, background `bg`, padding 4/4/8, the accent border and a 1 px accent ring while anything inside has the focus. It is 58 px at rest and 98 px while the hint wraps to a second line; the text box is borderless, at least 44 px, and grows with its text up to 40% of the window before it scrolls. While the text's unwrapped width fits beside the attach button, the key hint and Send, they share its line; with a longer text or a line break the text takes the box's full inner width and they stand in a row below it, at the right. A long input-method composition moves them at its next update. The hint sits on the foot's left in muted meta and wraps rather than truncating; the blocked hint is an accent link, which opens its item in the chat; the window leaves out the Board's "in Needs", because its needs open in the chat. The key hint reads Ctrl Enter, or ⌘ Enter on Apple hardware, and hides while the chat pane is under 520 px, the Board's container rule. The Board also hides it on a coarse pointer, which MyGo v0.7.4 does not report, so the window cannot yet tell; and since the window refuses to start off Linux, the ⌘ Enter branch is unexercised in a shipped binary. When the key hint shows it sits 8 px from Send, the Board's `.send` gap, and the hint 12 px from it. The draft note over the box's top-right corner says "Draft saved 14:32", or "Draft restored" after a restore, and is set on the save that lands, 300 ms after the last keystroke; it is hidden with no stored draft. There is no Clear button, as on the Board. A network board is refused before the composer is drawn, so the Board's read-only line never shows here, and the status carries no flag for it.

The day divider prints the day in the entries' own clock (`Sat, Oct 31`), not the Board's divider, which names the day in the Board machine's zone with its abbreviation (`Sat 31 Oct WIB`): the window's clocks follow its own `time.Local`, which differs from the Board's zone only when `TZ` differs. A deliberate deviation from the Board.

## Auth decision

The desktop reads the fleet's `board.token` and sends it as the cookie the board already accepts for that fleet, the same value the Board exchanges for a browser cookie. A fleet without a token is named in the error with the fix (`hand open` in the fleet), and one whose token the board refuses with `hand board stop` then `hand board start`; the token never appears in a URL, an error or a log. The API adds the actions and a read-only `GET /api/v1/session` that answers the session's CSRF token; a mutation sends it as `X-Hand-CSRF`, and the board refuses one without it with `403 csrf_required`. There is no local-trust bypass.

## Zoom decision

The window zooms its content as a browser does, through the toolkit's `SetZoom`: text stays crisp because the view is laid out at the smaller size and drawn at the screen's resolution, and pointer, text input and scroll are remapped for it. `Ctrl+=` (and `Ctrl+Shift+=`, which is the `+` key) steps up the browser ladder 25, 33, 50, 67, 75, 80, 90, 100, 110, 125, 150, 175, 200, 250, 300, 400, 500 percent, `Ctrl+-` steps down it, `Ctrl+0` returns to 100%, and the ends hold instead of wrapping. The kit's tokens stay in logical pixels; nothing is scaled by hand. The ladder is the requested zoom: a window too narrow to draw it at that size draws it lower, `min(requested, width/860)`, so the content never drops under the window's 860 px minimum and the work pane keeps its 440 px; widening the window draws the requested rung. The requested zoom is the one value in `prefs.json` beside the drafts folder, read at boot and written on change; a missing, malformed or off-ladder value boots at 100% or the nearest rung.

## Keys decision

The window sends each press with the status's `revision`, `digest` and `pressed` sequence. While the supervisor is blocked and the status carries an `ask` (the question and option labels the Board's Ask card already parses, never the raw screen), the blocked Needs item shows the question and one button per option, each sending that option's keys as one press, and only there. Only without an `ask`, for a screen the parser does not understand, does it show the fixed key toolbar. The pane head shows the state word and, once Needs holds the blocked item, a link, `Open the question` (`Open the screen` without an `ask`), that opens that item in the chat. In an open decision, `1` to `9` pick its numbered options and Enter sends the answer once one is picked; neither fires while a text field has the focus, and they leave the composer's `Ctrl+Enter` and the window's zoom keys alone.

## Rules

**The Actions Rule.** The only forms v1 renders are the New fleet form on the zero-fleet card and behind the sidebar's New fleet button (a name and a folder, with a Choose... button), the composer, an open decision's answer, a report's Ack, the model menu's model, effort and harness fields and the start form's, and on the host the Secrets view's add and new-value forms, the value field of a missing-secret card, and the Accounts view's share fields and spare menu; the supervisor controls are buttons in the pane head, and the ask's option buttons and key toolbar, in the blocked Needs item, press keys, with no fields. Every other click only changes which screen is shown, and the window runs no `hand open`. The composer sends text only; attachments wait for an API contract that carries an inbox file by name.

**The One Owner Rule.** The board owns state. The window reads `board.token`, `board.addr` and the fleet links, opens no fleet database, writes only its draft files and `prefs.json` beside them (and, wherever the New fleet form shows, runs `hand init` and `hand board start` from it: a new fleet has no Board route yet, so these are the only steps taken before a Board can serve them), and does not import the CLI, the board service or the state store.

**The Loopback Rule.** The window opens a board only on a loopback address; a network board is refused with the reason, because the API refuses it too.

**The Kit Palette Rule.** Every colour, size and tone comes from `internal/desktop/kit` through `kit.ColorsFor`, `paletteFor` and `boardTheme`, and every face is `kit.Sans` or `kit.Mono`; a new state takes the existing ramp, never a new colour, and no view names a colour or font literal.

**The Closing Changes Nothing Rule.** The window is a process of its own: its close and its crash leave the board, the watcher and every fleet as they were.

## Refresh

The selected fleet refreshes itself, off the render path: a timer posts a tick to the window's loop, which reads in a goroutine and applies the answer on the window's thread. It asks for the status, the conversation, the tasks list and the open screen's data (the tasks list alone, or the opened task, attempt or decision with the tasks list), never every fleet and never a write, and sends each endpoint's last change cursor as `?since=`.

| Window state | Interval |
|---|---|
| focused | 1 s |
| unfocused | 5 s |
| minimised | paused |

The loop pauses while no fleet is selected, is cancelled on a fleet switch and on close, and starts again clean for the fleet just selected. A `304` changes nothing; a `200` applies the status always and the screen's data only while that screen and ref are still the open one, so a poll never clobbers a screen the operator navigated to meanwhile. A tick is bounded at 5 s; a failure leaves the content in place, shows `Stale · retrying` in the pane head or a page's status line (the error is in its tooltip), and backs off that read alone, doubling its wait up to 60 s and resetting on its next answer, while the other reads go on every tick. A poll clears a read error only when it refreshed every half the error covers: a fresh status does not hide a failed screen's read, nor a fresh screen a failed status. A read that succeeds clears `Stale · retrying`; Refresh now re-arms the loop at the base interval. A refresh never touches the composer draft: the timeline may be replaced while the text stays typed.

While the Tasks page is open, a changed status tick re-reads its search with no cursor (the search path has no `?since=` poll), so a row's state changes within two seconds; an unchanged tick still retries a search or project read that failed, each with the same doubling backoff as any failing read, and a failed search keeps the rows with "Stale · retrying" until one succeeds; closing a task over the page re-reads the search, and a status that changes while a search runs re-runs it when that search finishes.
