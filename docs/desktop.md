# Hand Desktop: rules for a change

Read this before you change `internal/desktop`, `internal/desktop/kit` or `cmd/hand-desktop`. Desktop is a native MyGo window (package `ui`) and a client of the running Board. The system web view is reached only through the `App.OpenWeb` hook and `internal/desktop/webhost`. This file is for contributors and is not published on the site.

Related: `docs/platforms.md` (support), `docs/install.md`, `docs/update.md`, `docs/companion.md` (the `handboard://open/` grammar), `docs/images/desktop/` (one screenshot per scene).

## MyGo pin

- Pinned `github.com/egoist/mygo` v0.7.4; Dependabot ignores it. Never upgrade, bump, fetch the latest or migrate it. A widget or API that v0.7.4 lacks is reported to the operator, not fixed by upgrading.
- Third-party MyGo digests (any `mygo-*` skill, the website) describe newer releases. Trust only the module that compiles:
  `MYGO=$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)`
- Read `$MYGO/cmd/mygo/template/shared/.agents/skills/mygo-maintenance/SKILL.md` once: lifetime, identity, threading and input rules. Widget pages are `$MYGO/docs/ui/<widget>.md` (`README`, `testing`, `list`, `outline`, `tree`, `table`, `sidebar`, `badge`, `toast`, `scroll`, `styling`, `accessibility`, `performance`, `windows`, `views`). Confirm every API against `$MYGO/ui` source before use.
- `$MYGO/docs/ui/migration.md` is for upgrades only.

## Use a MyGo widget before your own

1. Name the need: tree, long list, table, badge, toast, tabs, menu.
2. Look it up in `$MYGO/docs/ui/README.md` and the widget's page.
3. Use the widget before `Column` + `Text`: `ui.Outline` for a tree, `ui.List` for a long list (builds only rows in view), `ui.Tree`, `ui.Table`, `ui.Sidebar`, `ui.Badge`, `ui.Toast`.
4. Hand code that rebuilds every row of a list each frame is a defect; measure rows 50, 500, 1500 in the tester.

## Rules for the code

- Colours come from `internal/desktop/kit`: `kit.ColorsFor(dark)` through the palette, except the Companion QR's fixed black and white (the Black On White Rule in `.impeccable/design.json`). Lengths and type come from its roles and token constants (`kit.Body`, `kit.Heading`, `kit.Message`), with a few one-off sizes literal.
- `kit` colours and fonts are the window's own; `kit/contrast_test.go` holds its text pairs to WCAG AA. Lengths and type sizes come from `docs/tokens.json` through `go generate ./internal/desktop/kit`, which writes `kit/tokens_gen.go`, and `kit/tokens_gen_test.go` keeps the generated file in step. Structural lengths are Go constants instead, not token entries and not checked by that test: `SidebarWidth` 184 and `ListWidth` 276 (`internal/desktop/kit/sidebar.go:6`), and `minChat` 360 and `minWork` 440 (`internal/desktop/panes.go:16`). Fonts are Source Sans 3 and JetBrains Mono (`kit.Sans`, `kit.Mono`), embedded from `kit/fonts/` with their OFL texts; do not name `"monospace"`.
- A message in the conversation sits in `kit.Balloon` and its time is the last text in it, so a selection and a copy start with the message. `rowTime` draws every time in the conversation; the chat window knows from it that a selection reaches the first row.
- Light and dark parity: every new scene runs both `tt.SetDark(false)` and `tt.SetDark(true)`, a test of behaviour runs one; no state is legible in only one theme. Status uses shape or text as well as colour.
- Elements expire each build: store data and `ui.Handle`, never an element. Slow I/O off the UI thread, results through `Window.Update`.
- Never run `hand-desktop` or `go run` a window against a live Board or the operator's fleets. Tests only, with `SECONDHAND_HOME` set to a temp dir.

## What it reads and writes

`internal/desktop` and `cmd/hand-desktop` are a client of the running board, never a second owner: they read `board.addr`, the fleet bookmarks in `~/.secondhand/index` and `board.token`, verify the board's proof at `/<fleet id>/proof` before sending the token as the fleet's session cookie, write nothing except the API's actions (a message with its uploaded files, a decision's answer with its uploaded pictures, a report's ack, the supervisor controls, the skills `sync`, `update` and `propose`, on the host only the [Secrets](#secrets) writes and the share and the spare of the [Accounts page](#accounts-page), and there the changes to the list of accounts and to the account that new work uses, and the [sign-in](#sign-in) of an account with the keys that the person types into it, and the OLD FILES ticket's `POST /api/v1/gc` (after its own confirmation card that repeats the file count and size), and the Companion page's app link and revoke, whose link is a credential: never logged, printed or kept once expired, copied only on the person's click), the file Download saves at the path the user picks in the save dialog (`App.SaveAs`; the bytes of `GET /api/v1/doc/{path}?raw` streamed through `ReadModel.DocStream`, via a temporary file beside it) and three local stores, the per-fleet composer draft under `$XDG_STATE_HOME/hand-desktop/drafts/<fleet id>.txt` with its attached files in `<fleet id>.files` beside it and a decision's unsent answer in `<fleet id>.<dN>.answer`, of which only the unsent note stays once the decision is closed, and which never holds the note of a secret decision (falling back to `~/.local/state/hand-desktop/drafts/`; `%LOCALAPPDATA%\hand-desktop\drafts` on Windows) and `prefs.json` beside the drafts folder, and `remote/` beside them (`internal/desktop/remote`: `hosts.json`, a key folder per paired host and `cookies.json`; the keys and cookies are secrets, written 0700 and 0600, and `cookies.json` is refused on Linux and macOS when group or others can read it), and import neither `internal/cli` nor `internal/board` nor `internal/state`; it pairs a remote host only after the user confirms "Add 4d92…6ed6?" (the one write besides the API's actions: `POST /<fleet id>/api/v1/pair` through the host's client), shows a remote fleet's host state as a word and a shape and never offers it `hand open`, Screen, Companion or Refresh models; `internal/desktop/remote` reaches `hand-iroh` only through `internal/sidecar`, never keeps, logs or prints a link, a code or a cookie, and holds a fleet ID once, whichever host or folder it comes from.

## Accounts

The window shows an account beside its harness as `claude (work)` and shows nothing extra for `default`: in Needs rows, Working rows, task attempt rows, the supervisor header, the attempt page and the model menu's "Running now" block. A usage limit card is keyed by harness, provider and account, so two accounts of one harness draw two cards; a named account's card says `claude (work) is at its usage limit` and `New starts on claude (work) are refused until then. Your other accounts and harnesses still work.`, while `default` keeps the old words.

The start form, in the open item "Start a supervisor", adds an `Account` choice only when `/api/v1/models` offers accounts for that harness. The first entry is the fleet's choice. The window sends `account` only when the Board offers accounts, never a folder, so a Board that does not know the field is not sent it.

## Machines

With a paired [runner](vocabulary.md#runner), `status` carries [`machines`](api.md#statusdata) and each attempt names its `machine`. A Working row then ends its title line with that name, cut at 96 px, and its accessibility label ends `, machine NAME`. A row on an unreachable machine says `Unreachable` in place of `Working`. A "Machines" list at the end of the workers column, below the day's deliveries, gives each machine `N working`, `no worker` or `paired`, or in the colour of a fault `unreachable since TIME` or `needs update`, with the number of held orders. Without a runner none of this is drawn.

## Accounts page

The sidebar opens the Accounts page. It sets what [accounts](accounts.md) describes, through the [Accounts routes](api.md#accounts):

- "This computer": one row for each Claude and Codex account, with its sign-in state (`signed in`, `not signed in`, `not known`, `not checked` for the `default` login, or `not listed` for an account that a fleet still chooses and `accounts.json` no longer holds) and the fleets and projects that use it. "Sign in" in the row of an account that is not signed in, and "Sign in again" in the "…" menu of each other listed one, open its [sign-in](#sign-in). The second is there because the status command can miss a login that expired.
- "Add account" asks for Claude or Codex and a name; "Add and sign in" adds it and opens its sign-in. "Remove…" in the "…" menu of a row asks once more and offers to sign out too. The folder of the account stays. Both are there only when the Board has `accounts_manage`, and the sign-in only when it has `account_sign_in`. An add and a removal wait up to 2 minutes for the Board, because a sign-out may take a minute and a half; the button that was used says "Signing out…", "Removing…" or "Adding…" until then, also after a visit to another fleet.
- "New work uses": the Claude and the Codex account of the fleet and of each of its projects. A choice applies at once; a worker that runs keeps its account.
- One row for each Claude account that Hand knows, with its state (`61% of the week used, 60% open`), a field for the percent that opens each workday, Save, and Turn off while a share is set. The share holds in every fleet of the host.
- The spare account of the shown fleet, a menu with Off and the other accounts. The text above it says what happens to work that runs on the spare when it is [turned off or changed](accounts.md#turn-the-spare-off), and that only `--anyway` on the command line still types to it. Off applies at once. An account applies only after Turn on, below the sentence that says that the text of this fleet's work then also goes to that subscription.

The window checks only that the field holds a number; the Board holds every other rule, and its refusal is shown in its own words. While `accounts.json` or `budget.json` has a fault, the page names the file and the fault and the share controls are off. A window paired to another host shows the shares and the spare, draws no control and does not ask for the sign-ins. An older Board gets one line that says to update Hand. Typed text stays while the page reads again. It reads the sign-ins every 30 seconds while it is open, because each read starts the status command of the harness once per account. The list of the last visit stays until the new one is in, and on the first visit the shares wait for the list, so no control moves under the pointer. When that first read fails, the shares show at once, and a later read that works moves them down.

An account at its share draws a card like a usage limit card, with when more opens, the workers that wait and, while new workers start on the spare account, its name. The cards head the right-hand list; below 900 px they sit over the Chat, Needs and Working tabs. Accounts with a share that is open are one quiet line each at the foot of the list, or of the Needs and Working tabs, and a fault in the two files is one line with the cards. Without a share nothing is drawn.

### Sign-in

A sign-in takes the place of the Accounts page. It shows the screen of `claude` or `codex` itself, 80 columns by 24 rows, through the [sign-in routes](api.md#accounts). The screen is a terminal that the person types into, for this one program only: there is no shell in it and no scrollback.

- The screen has the focus when it opens, and a ring shows it. Letters, Enter, Esc, Tab, the arrows and Ctrl with a letter go to the program and not to the window. F6 moves the focus out of the screen, first to a link in it, and back; the line under the screen says so.
- Ctrl+V, Ctrl+Shift+V or Shift+Insert (Cmd+V on Apple hardware) and, on Linux, the middle click paste the clipboard as one paste. A drag marks text, and Ctrl+Shift+C (Cmd+C) copies it; a link that runs over several rows is copied as one line.
- A link opens in the browser on a click, or on Enter when it has the focus, and only when it starts with `https://`. All other text of the program is drawn as coloured text: no other control sequence has an effect.
- "Cancel sign-in" ends the program. It reads "Finish" once the account is signed in, and "Close" when the program ended without a sign-in; "Try again" then starts it once more. The buttons keep their place and width when the program ends. After a sign-in the focus goes to "Finish". Without one it stays on the last screen, where a late Enter does nothing, and a screen reader hears that the keys no longer go to the program.
- One request is on its way at a time, so keys arrive in the order they were typed. When one fails, the keys behind it are dropped and the page says so.

The window keeps the screen, the keys and a pasted code in memory only while the sign-in is open, as `Secret` values that print as nothing. They reach no file, log, notice or announcement. One minute after the program has ended the window forgets its last screen, on any page, and keeps only the reason. A visit to another page leaves the sign-in open, and it is there on return; the Board ends it after 2 minutes without a window and after 15 minutes in any case. A window paired to another host offers no sign-in, and neither does an older Board.

Known limits: a link that fills its row takes in the next row when that row holds one word alone, or starts with a word that has more than letters in it, because the screen does not say whether a link goes on. Dim, italic and struck text is drawn as plain text, a character two columns wide can move the rest of its row, text of an input method shows only once it is committed, and Alt with a letter is not sent.

## Secrets

The Secrets view of the Skills screen lists each [secret](vocabulary.md#secret) with its note, value state, permission and last use. On the host it adds a secret, sets a new value, changes the permission, removes a secret after it asks once more, shows the history of its uses and opens the kept output of a use. The card of a missing value has one value field and Save value, which stores the value and answers the card.

A window paired to another host shows the list and the history and says to use the Hand window there. It draws no control that changes a secret, reads an output or takes a value, its client refuses these requests before it sends them, and the [Board](api.md#secrets) refuses them too.

A value lives only in its field and in the body of the one request that stores it:

- The field is hidden, takes no input method and is not part of an unsent answer or a draft.
- It is emptied when it is sent, also when the send fails, when the page, the view or the fleet changes, and when its field leaves the screen.
- While a value is typed, pasted or on its way, no letter, digit or sign works as a shortcut. `F1` still opens the help.
- `Clear`, a refused save, a refused `Not now` and `Retry` put the cursor back in the value field. After an accepted save, letters and digits do nothing until a second passes without one, or until a click.
- Its widget is replaced each time the window empties it, so that undo cannot bring the value back.
- A pasted value of several lines shows only its line count, and Save takes the focus.
- `desktop.Secret`, the type that carries it, prints and marshals as `[hidden]`.

## Fleets on other hosts

`Router` in `internal/desktop` sends each fleet's calls to the host that holds it: the local Board with its token and proof, or a paired host's `hand-iroh` client with that fleet's `hand_phone_<fleet id>` cookie and no proof, never one host's credential to another; it reads a remote host's Needs every 15 s, a host that fails marks only its own fleets unavailable, and `403` with `X-Hand-Error` from a paired host is `revoked`, any other plain `403`, and a plain `401`, `not_recognised`.

## Title, badge and flash

The window tells the OS about a need only through `App.OnTitle`, `OnBadge`, `OnFlash` and `OnNotify`, which `main.go` sets to `Window.SetTitle`, `Application.SetBadgeCount`, `Window.FlashFrame` and a `mygo.NewNotification` shown off the UI thread with a 5 s deadline (`internal/desktop` imports no root `mygo` package; `NotifyOK` is `mygo.NotificationsSupported`, read once at `StartRefresh`): each fires when what it shows changes and never from `View`; the badge is the open fleet's own count and never a sum over fleets; the flash is an edge (a fleet's open needs rise in a fail or wait tone while the window is unfocused or minimized, never on a fleet's first read or its first after the Board failed), and focus, restore, every raising fleet falling to quiet, becoming unavailable or leaving the list, and `Close` end it (`Close` also clears the badge), while a failing Board leaves it on; a minimized window stops the open fleet's poll and reads `GET /api/v1/fleets` every 15 s instead, and `TestRealWindowAttention` (Linux, Xvfb) reads the title, the urgency hint and the launcher count of a real window.

## Notification

The notification is opt-in, off by default, one checkbox item in the overflow menu (disabled with `Notifications are not available here` when `NotifyOK` says no), kept as `notify` in `prefs.json` and never per fleet: it fires only on an edge into a blocked or worker screen (not on any rise of open items, which is what the Board's tab notification does, and not on a decision, a report or a failure) in any fleet while the window is unfocused or minimized, never on a fleet's first read, at most once per fleet per 60 s (`NotifyFleetGap`) and once per 10 s overall (`NotifyGap`), with `ID` `attn:<fleet id>` or `attn:<fleet id>:<ref>` when the body carries a ref, so a newer one replaces the older one for the same fleet and ref, a title of `Hand · <fleet name>` and a body that is only `<ref> is blocked` (a ref of the open fleet that has the shape of one, which a
minimized window never has because the fleets read carries no ref) or `A screen is blocked` (every other case, so also the open
fleet while the window is minimized), never the ask or a command. `OnNotificationClick` is registered before `Run` and a click is
taken only as `attn:` plus the id of a fleet in the sidebar and an optional ref of the same shape (`App.OpenAttention`), then selects
the fleet, opens the ref through `OpenRef` when it names a task, attempt, decision or report, restores and focuses the window;
`ErrNotificationsDenied` turns the setting off and says so in the menu, and focus clears the app's notifications while the setting
is on.

## Documents, video and audio

A PDF, an HTML file or a video is drawn in a `ui.WebView` that `cmd/hand-desktop` makes behind the `App.OpenWeb` hook (`internal/desktop/webhost` holds the policy, tested with a fake engine: `PageOptions.Untrusted`, one ephemeral session per host holding only that host's `hand_phone_<fleet id>` or local session cookie, navigation only to the file's own `?raw` URL (`?raw&frame` for HTML, under the Board's no-script policy), every request outside the Board's origin blocked by the engine's content rules because the cookie is kept by host and not by port (not on WebView2, which MyGo documents as passing WebSockets), downloads, new windows and permissions denied, print blocked by a preload script in every frame that makes `window.print` a no-op (MyGo v0.7.4 exposes no print signal; verified on WebKitGTK only, WebView2 and WKWebView print behaviour not verified), no context menu (`Page.OnContextMenu` prevents it, so no link entry sends a request), links that take no pointer event and no Tab stop (WebKitGTK opens an idle connection to a link's address when the link is activated, by a click or Return, before the policy runs: the same preload script gives each HTML link `pointer-events:none` and `tabindex=-1`, by a rule and inline with priority kept by an observer, and in the PDF viewer each link that leaves the page; a partial measure, an image map, a link in a shadow root and a link child that takes pointer events can still open the idle connection; verified on WebKitGTK with real input only), a rendered HTML or PDF view that does not reload by itself when the file changes on disk ("Changed, reload" does), a missing web engine shown as a sentence, Download and Open, never a rendered page in the default browser, and HTML shows its source with a sentence; a video is drawn from a page the window writes (`webhost.VideoPage`: only `<video controls preload="metadata">`, no autoplay, the address HTML-escaped, a meta policy `default-src 'none'; media-src 'self'`, loaded with `LoadHTML` at the Board's origin, so the view navigates nowhere, not even to the file), a failed load or a gone render process replaces it with a sentence, Download sits beside it always, on Linux `App.VideoParts` (`internal/gstreamer`, the same check as `hand doctor`) runs in the loader before the view is made and a missing part gives a card with the install command instead, and macOS and Windows video is untested), and an audio file is played from the bytes of `?raw` (at most 10 MiB, read whole because the player seeks) through MyGo's `audio` package (WAV and MP3 only: a file that starts `OggS` is refused in `openAudio` before any decoder is asked, because the Vorbis decoder allocates from header fields before it checks them and a failed allocation is a fatal error that no `recover` catches, and no Vorbis package is imported; a sample rate outside 1 to 384000 Hz (`audioMaxRate`) or a channel count outside 1 to 8 (`audioMaxChans`) is refused; any panic, error or refusal gives the cannot-play sentence and Download), released when the page, the fleet or the window goes; `go-mp3` is an indirect module of `audio/mp3`. Files leave the window through the `App.OpenFile` and `App.ShowFile` hooks. `openRules` in `openfile.go` lists every extension that may be opened and the content it must have; a type that is not listed, or a file that no longer matches, is not opened. A new extension is added only for a type whose viewer runs nothing from the file.

While a document or folder is open, each board read asks `GET /api/v1/doc/PATH` for it again. When its time or size differs, its folder listing differs, or the Board now refuses the path, the viewer's top bar offers "Changed, reload"; the check itself never replaces the page. The file is read again when that is used, and also with the rest of the window after an action such as answering a decision; the old page stays until the new read arrives, and the button takes no second press meanwhile. Text, Markdown, a folder and a table keep the scroll position as far as the new content reaches, and a table keeps the chosen row; a PDF, HTML, video or audio file opens in a new view. Find is counted again, a line or the end asked for around the read is still shown, and a text file that no longer reaches the page on screen is read from its first line. A followed file takes the new time and size instead, and turning Follow on while the button is offered reads the file again first. Follow stops when the new file cannot be followed. After Follow stops on a text file, a new time or size is not offered while the file is no smaller and every line on the page is still the same; an HTML file is offered again, because its rendered view is not its lines. A file rewritten while Follow runs passes as grown when the last line shown still matches or was still being written. A picture inside a Markdown file is not watched.

## Colours, lengths and fonts

`internal/desktop/kit` holds the window's own colours (light and dark, `desktop.colors` in `docs/tokens.json`; its test holds every text pair to WCAG AA), lengths, type roles and fonts in Go; `docs/tokens.json` is their one source, and `go generate ./internal/desktop/kit` writes `tokens_gen.go` and the Companion's `HandThemeTokens.kt` from it. The fonts are Source Sans 3 and JetBrains Mono, embedded from `kit/fonts/` (Regular and SemiBold of each, with its OFL text beside it; a font file changes with its licence) and registered through `ui.RegisterFont`; `Bold()` draws the SemiBold face. A letter Source Sans 3 lacks is drawn from a system font. The state signs, page icons and key icons are SVG files in `kit/icons/`, coloured by the theme; `DESIGN.md` says which sign a state takes.

## Launch and links

The window holds a single-instance lock; a second launch hands its arguments to the running window, waits a few seconds for it while it is closing so that the second start opens its own window instead, and shows a native message saying why no window opened when the running window does not answer, then exits with status 1. The takeover after a closing window is not race-free between two contenders: MyGo v0.7.4 removes the socket path before it listens, so two retrying second starts can both become the first instance. `--open LINK` takes only the `handboard://open/` and `handboard://view/` grammars of `docs/companion.md`, validated before the lock and again by the window that receives it. A running window notices when its own executable file on disk is replaced and shows `A newer Hand Desktop is installed; close and open the window.` above the board. The window never runs `hand open` and opens no Board page in a browser, because the Board has none: a Board link with no screen in the window shows an error, a test fails if any window entry runs `hand open`, and outside links (a delivered PR, an external Markdown link) still go to the system opener.

## New fleet form

One named exception to API first: the New fleet form (the zero-fleet card, or the New fleet button at the head of the sidebar's fleets, whose Choose... button runs the folder dialog through the `App.PickFolder` hook) runs, wherever it shows, `hand init --name NAME FOLDER` and then `hand --home FOLDER board start`, argv without a shell, after its own checks of the form, because a fleet that does not exist yet has no Board route to ask; the exception covers only steps taken before a Board can serve them (`init`, `board start`), not any other `hand` verb: `runHand` refuses every argv but those two.

## Tests and scenes

The UI tests use `ui.NewTester` per screen, and one screenshot per scene goes in `docs/images/desktop/` from `FONTCONFIG_FILE=$PWD/internal/desktop/testdata/fonts.conf DESKTOP_SHOTS=$PWD/docs/images/desktop go test ./internal/desktop -run TestScenes` (every test that writes a shot is named `TestScenes*`; the tests fix the clock and the zone, and `fonts.conf` takes the system fonts out of the render, so a render is identical run to run on Linux with that file, and a Pango or FreeType update on the runner can still move pixels, in which case the check fails and the `scenes-render` artifact holds the new renders; `.github/desktop/check-scenes.sh` in the Linux `[Reuse] Desktop` job fails on any committed file that differs from its render, and on any file in `docs/images/desktop/` that is not a scene render, so regenerate on Linux and commit them with the change that moves a pixel); the package builds on Linux, macOS and Windows, and only Linux runs the window (`docs/platforms.md`).

## Driving the tests

- One `ui.NewTester(app.View, w, h)` per screen; fixtures in `fixture_test.go` and the `*fixture_test.go` files. Window scene size is `windowWidth` x `windowHeight` (1100 x 760); also test a narrow window (`narrow_test.go`) and the minimum size.
- Two clocks: the tester's, moved with `tt.Advance(d)` (never `time.Sleep`), and the real one that `Window.Update` and `time.Now` use. Call `tt.Frame` after changing state from outside the view; `tt.FramePending` says whether the view still asks for frames.
- Drive with `tt.Click`, `tt.Key`, `tt.Type`, `tt.RightClick`, `tt.ChooseMenuItem`; read with `tt.HasText`, `tt.Texts`, `tt.Find`, `tt.Announcements`, `tt.SetPreferences`, `tt.SetSize`, `tt.SetZoom`. Not in v0.7.4: `tt.Access`.
- Scenes are `TestScenes*`; a test that writes a shot is named so. The fixtures fix the clock (`newDesktop`, not `desktop.New`) and the zone (`TestMain`). Regenerate: `FONTCONFIG_FILE=$PWD/internal/desktop/testdata/fonts.conf DESKTOP_SHOTS=$PWD/docs/images/desktop go test ./internal/desktop -run TestScenes`. CI (`.github/desktop/check-scenes.sh`, Linux) fails on any committed file that differs byte for byte from its render.
- A UI change that adds a screen or state adds a scene.

## Gate

```sh
gofmt -l .
go vet ./internal/desktop/... ./cmd/hand-desktop/...
for p in ./internal/desktop ./internal/desktop/kit ./cmd/hand-desktop; do go run github.com/egoist/mygo/cmd/mygo vet "$p"; done
go test -race ./internal/desktop/... ./cmd/hand-desktop/...
```

`mygo vet` takes one directory per run and flags stored build values and goroutine captures. `go.mod` and `go.sum` stay unchanged. CI runs the full `go test -race ./...`; do not run `internal/board` or `internal/cli` here unless you touched them.
