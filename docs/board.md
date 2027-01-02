# The board: API host

The board is the one server that Hand Desktop, the Android app and `hand` itself talk to. It serves a [JSON API](api.md) under `/<fleet id>/api/v1` and nothing else a person reads: it has no web pages. Run `hand board` on the host, and use the [Hand window](platforms.md) there or the Hand app on a phone as the client.

A browser that opens any other path gets one static landing page that names the Hand window and `hand attach`. A navigation (a `GET` or `HEAD` whose `Sec-Fetch-Mode` is `navigate`, or with no such header whose `Accept` names `text/html`) gets that page; any other request to a path that is not served gets `410`.

## What it serves

| Path | What |
|---|---|
| `/<fleet id>/api/v1/…` | the fleet's API: reads, the change stream and the actions ([JSON API](api.md)) |
| `/api/v1/fleets`, `/api/v1/meta` | the fleet list and the host's version and features, which belong to the host, not to a fleet |
| `/<fleet id>/proof` | the board's proof that it holds the fleet's token, for a local client to check before it sends the token |
| `/<fleet id>/alerts/feed` | the alert feed that the Android app polls ([The alert feed](companion.md#the-alert-feed)) |
| `/sw.js`, `/<fleet id>/sw.js` | a script that retires a service worker an older web board installed in a browser |

The board listens on `127.0.0.1:7777`. Each fleet keeps its own token in `board.token` in its folder, and a client signs in with it as the cookie `hand_board_<fleet id>`, so one fleet's login never grants another. A fleet you add or move shows up without a restart. The board also keeps each fleet's watcher alive (see [Keep the watcher and the board running](autostart.md#keep-the-watcher-and-the-board-running)), and it finds its own address for `hand` and Desktop through the `board.addr` file it writes in `~/.secondhand`.

## Who talks to it

- **The Hand window** (`hand-desktop`) reads `board.addr`, the fleet bookmarks and `board.token` itself, checks `/<fleet id>/proof` and then signs in. It writes only through the API's actions. `hand open` starts the window at an item ([commands](commands.md)).
- **The Android app** reaches the board over iroh through the `hand-iroh` sidecar ([Reach the board from a Companion](companion-app.md)). It pairs once with a code and then holds a `hand_phone_<fleet id>` cookie for each fleet.
- **`hand`** commands that need the board sign in with the fleet's token the same way.
- **A [runner](vocabulary.md#runner)**, a second machine that runs workers, reaches only `/<fleet id>/api/v1/runner/…` over the peer listener, with its own cookie ([Runner routes](api.md#runner-routes)). It reaches no account route: the Board asks it for its accounts by order. Its heartbeat while it has nothing to send changes nothing that a client reads again.

The token in `board.token` is the host's session: never paste it into a chat, and pair a Companion with the app link instead.

## Controls and what a network address allows

The supervisor's start, resume, stop, interrupt, force, switch and keys, and the model-list refresh, work only while the board listens on a loopback address, which a tunnel keeps true. On a network address such as `0.0.0.0` the API answers `403` with `forbidden` to every request; keep the board on loopback and reach it through the peer listener or a tunnel ([Reach the board from a Companion](companion-app.md)).

The request, the change cursor, the receipts, the model lists and every action are in [JSON API](api.md).

## `hand open`

`hand open` opens the Hand window from inside a fleet, and starts the board first when none answers:

| Command | Opens |
|---|---|
| `hand open`, `hand open supervisor` | the fleet |
| `hand open companion` (or `hand open phone`) | the Companion screen |
| `hand open tasks [--] [QUERY]` | the Tasks screen, searched for `QUERY` when given |
| `hand open tN` | the task |
| `hand open dN` | the decision |
| `hand open rN`, `hand open aN` | the report or attempt, in its task |
| `hand open tN --delivered` | the task's newest deliverable: a PR, a document, or a file or folder, in the window's document viewer when it is inside the fleet folder |
| `hand open --doc PATH` | the file or folder `PATH` of the fleet folder, in the window's document viewer; it takes no ref and not `--delivered` |

`hand open` runs `hand-desktop --open` with a `handboard://view/<fleet id>/<page>` link ([The view link](companion.md#the-view-link)), and `--print` prints that link as `link` and starts nothing. It never prints the token. With no window it cannot open (headless Linux, or a build with none), it exits 1 with the reason and the link. `hand open screen` is gone: use `hand attach` for the supervisor's terminal.

`--doc` serves the same paths as the API's [documents](api.md#documents) and refuses the rest with the viewer's reason: a path with `..`, an absolute or backslash path, a dot path, a link that leaves the fleet folder, a file at the folder's top level, and `luvus/`, `locks/`, `projects/`, `backups/` and `cache/` exit 2, and a missing file exits 3, all before the board starts.

`--delivered` never opens any other file itself, because the path is text from a worker's report or `hand task done --deliverable` and the OS opener runs programs: for a path outside the fleet folder, gone or refused, it opens the folder that holds the file, or the folder itself, and it opens a URL only when its scheme is `http` or `https`; `--print` prints that path or URL as it is. It never opens a UNC path (`\\host\share\...`), because Windows would connect to the host it names and could leak credentials: it exits with an error that prints the path, and when the newest deliverable is a UNC path it does not fall back to an older one.

## The documents it serves

`GET /api/v1/doc/{path}` reads a file or a folder of the fleet folder, and the clients draw them ([Documents](api.md#documents)). It never serves dot files and dot folders, the files at the top of the fleet folder (`hand.db`, `board.token`, `AGENTS.md` and the rest of Hand's own), `backups/`, `cache/`, `luvus/`, `locks/`, `projects/`, anything in Hand's own folder (`~/.secondhand` or `SECONDHAND_HOME`, also when it lies inside the fleet folder), a FIFO or device, a regular file with more than one hard link (a hard link to `hand.db` or `board.token` would otherwise pass the name check; it counts the links on Linux, macOS and Windows, so copy such a file to show it), or a path whose real path, after symlinks, leaves the fleet folder, and it says which rule refused the path.

## Pair a Companion

A Companion signs in without being given the fleet's token. The Hand window's Companion screen (`hand open companion`) shows the app link as a QR code and as text. The board still listens on loopback: the Hand app reaches it over iroh, and the host needs the sidecar running (`hand board --iroh`, [The `hand-iroh` sidecar](companion-app.md#the-hand-iroh-sidecar)).

1. **On the host,** make a link: choose **Pair the Hand app** on the Companion screen, or call `POST /api/v1/phone/app` ([The Companion page](api.md#the-companion-page)). Only the host's session can. The link, `handboard://c#v=1&e=ID&f=FLEET&c=CODE`, holds the host's iroh endpoint ID, the fleet and a code of 10 characters that works once for 5 minutes; it is as private as the code, so show it only to the Companion. A new code cancels the unused one before it, and codes live in the board's memory, so a restart cancels them.
2. **On the Companion,** scan or paste the link. The app shows the first and last four characters of the host's ID, asks for confirmation, dials the host and redeems the code with `POST /<fleet id>/api/v1/pair` and a name ([Pairing a Companion](api.md#pairing-a-companion)). A code works once; 5 wrong codes in a minute from one endpoint block it, and 10 wrong codes from anyone cancel every code.
3. **The Companion's session** is its own. The board stores a hash of the Companion's secret in `hand.db`, never the secret, and the answer to the pair call carries the secret once. The app sends it as the cookie `hand_phone_<fleet id>` for 90 days, only from the iroh endpoint that paired, and only to that fleet's API and alert feed.
4. **Revoke** a Companion on the Companion screen, or `POST /api/v1/phone/revoke`. The device's row goes, its cookie fails at once, and the endpoint's live connections are closed. A Companion can also end its own pairing with `POST /api/v1/session/revoke` ([Signing a Companion out](api.md#signing-a-companion-out)).

A Companion answers decisions as the host does, with one exception: on a [secret card](vocabulary.md#secret-card) it cannot choose "Always for this secret", which the board answers with `403`. It also reads the [secrets](api.md#secrets) and their history and changes nothing there: giving a value, changing a permission, removing a secret and reading a kept output are refused with `403`. It reads the [accounts](api.md#accounts) and their shares too, and setting a share or the spare account is refused with `403`. Which accounts this computer has, their sign-in status, and adding, removing, choosing or [filling](api.md#accounts) one are for the host only, the read included. A Hand window paired to another host is a Companion here.

The board records `board.paired` and `board.revoked` events (the detail is the Companion's number and name, never a code or a secret).

Through the Companion's address the board also:

- refuses every request that arrives through Tailscale Funnel (`Tailscale-Funnel-Request`) with `403`. Never publish the board with Funnel or any other public proxy;
- refuses an API request that carries `X-Forwarded-For` or `Forwarded`, which a proxy adds, and a request to a network-address board;
- names no fleet in a refusal for a missing, revoked or lapsed login: it says "this Board";
- answers a request that carries one of those headers for a fleet whose store cannot be opened exactly as it answers an unknown fleet id (`404`, `not_found`), so it shows neither the error nor whether the fleet exists but is broken. The board writes the full error to its stderr, and a direct loopback request still gets it;
- sends `Referrer-Policy: no-referrer`, `X-Frame-Options: DENY` and a `Content-Security-Policy` on every answer.

### Several fleets on one Companion

One app link can pair a Companion with several fleets. The Companion screen lists the fleets the host's session proves, with the current one always included and at most 8 in all, and `POST /api/v1/phone/app` names the others ([The Companion page](api.md#the-companion-page)). The board checks the choice again when it makes the link: every fleet id must be one the session proves and still registered, and any other id is refused with `403` and makes no code. The Hand window proves and sends every local fleet's own cookie on the Companion screen; `hand companion link` sends only its own fleet's.

Redeeming the link's code spends it once and makes one secret. For each fleet in the code, that fleet's own board stores an ordinary Companion record (the name, the login, a hash of the secret keyed with that fleet's own `board.token`, and a 16-character hex label that is the same in every record of one pairing and is no credential) and records its own `board.paired` event. No fleet gives another a hash or a token, and a fleet refuses a request to pair a Companion unless the code that was spent names it. The answer holds one cookie name and value per fleet that paired, and `missed` counts the fleets that did not: a fleet that cannot be opened (down, removed) or whose store fails gets no record and the others still pair. A reply that never reaches the Companion leaves records with no cookie: they show on the host's list and you revoke them.

Each fleet keeps its own revoke, its own 90 days and its own `board.token`: revoking in one fleet, or changing its token, signs the Companion out of that fleet only. A Companion's secret for one fleet proves nothing for another. A request's cookies prove only the fleets they name, and `GET /api/v1/fleets` lists exactly those: it never names a fleet the Companion is not paired with and never says how many others exist.

### Revoke a Companion everywhere

The Companion screen shows a Companion paired with several fleets once. Records that carry the same label are one Companion; two pairings of one Companion, or two Companions with one name, carry two labels and stay two rows. A record from before the label has none, shows only on its own fleet and is revoked by its number.

The list reads only the fleets the host's session proves: at most the current fleet and 7 others. A fleet it holds no valid login for is never read, so a Companion's record there is never listed, and the answer names no such fleet. A fleet that cannot be opened, or whose store fails, is named in `unreachable`.

The board reads another fleet's records through a method the host gives each fleet's board, `PhoneRecords`: a number, a name, a login, the label and two times, with no hash and no secret. The host calls it only for a fleet whose `hand_board_<fleet id>` cookie in the request matches that fleet's `board.token`, and checks it again at every call; the fleet you are on is read directly. A board with no host around it, a host that cannot check a login, or a fleet that is down lists nothing from that fleet.

`POST /api/v1/phone/revoke` with a label revokes the Companion in every fleet the session proves, or in one with `fleet`. For each other fleet the board asks the host to revoke through a second method, `RevokePhone`, and the host opens that fleet's board only after it has read that fleet's own `board.token` and compared it with the host's cookie for that fleet, for this call. The fleet id and the label the client posts are never trusted: the fleet must be one the request proves, and the label must be 16 lowercase hex characters; a label that no proven fleet holds changes nothing and is answered like any other repeat, so no answer tells whether a label exists in a fleet the session does not prove. A fleet's own board refuses the call unless it carries a grant that names that fleet, which only the host makes after the proof. A Companion's own session, even one that also carries a host's login for another fleet, is refused before any of this runs: a Companion can sign only itself out of its own fleet.

Revoking goes through the fleets one at a time, this fleet first. In each, one transaction deletes every record with the label and writes one `board.revoked` event for each (the number and the name, never the label or a secret). The Companion's next request to any of those fleets gets "This Companion is no longer paired with this fleet", and its open event streams close. When some fleets do not answer, the others are still revoked, `revoke.failed` names the ones that did not, and the same call again revokes what remains: those already done have nothing left to delete and write no second event.

**Revoke everywhere covers the fleets the session proves.** A record in any other fleet is left alone and not mentioned: open that fleet and revoke there. A Companion's own sign-out stays per fleet, because a sign-out of all of a Companion's fleets would act in other fleets from a Companion's cookie. On a board on a network address the host gives no fleet reach.
