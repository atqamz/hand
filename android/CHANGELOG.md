# Changelog

The release job takes the section of the tag's version as the release notes; a tag with no section here fails it. Add the section in the commit the tag names, newest first, under `## MAJOR.MINOR.PATCH`.

## 0.2.0

- A question shows its warning before the choices: the first sentence and every sentence with bold text stay open, and a fold names how many more words and which amounts of money it hides.
- The Send button of a question is off until there is an answer, and it names the picked choice.
- Chat bubbles use the width of the screen, also in landscape and on a tablet.
- With a second machine paired, the Tasks tab names each worker's machine, says **unreachable** for a running task whose machine is not heard, and has a **Machines** list.
- Needs shows when a Claude account is at your own share of the week, when more opens and which workers wait.
- A task, report, decision and attempt page has **Ask about this**: it puts `About <ref>: ` into the Chat draft and opens Chat.
- Fixed: **Ask the supervisor** on a kept worktree no longer replaces the saved Chat draft when Chat was not yet opened.
- Fixed: Markdown code blocks fenced with `~~~` show as code in decisions, reports, supervisor replies and documents, as backtick fences do.
- Fixed: the document viewer's toolbar wraps its buttons so **Copy contents** never runs off the edge, also at large text.
- Every file has a three-dot menu with **Open with another app**, **Save to phone**, **Share** and **Copy the path on the host**, including video, PDF, pictures and files with no viewer; larger files are copied in blocks.
- Videos have **Mute** and **Full screen** controls; playback holds audio focus and continues when the phone turns, and full screen keeps Back and the controls reachable in both orientations.
- Pictures and PDF pages zoom with two fingers or a double tap, pan while zoomed, and offer **Reset zoom**; a picture on its page keeps up to 12 million pixels so zooming stays sharp.
- After an answer or **Mark read**, a bar at the bottom offers the next item in Needs' order: **All needs** or **Next:** the next item's word and ref. A tap opens it and the page never moves by itself; the bar and an item it opens ignore taps for half a second, and a decision's task line is a link.
- The Alerts page has one row for each alert, in plain words, and a tap opens its item. Only an alert that arrived late or was not received carries a mark.
- Fixed: an idle phone confirms an alert as soon as it shows it, so the alert's delay no longer counts the time to the next poll.
- A task page shows what waits for you once, on top: a decision with **Answer**, and an unread report formatted, with **Mark read**. The events are under **History**, closed until a tap.
- Fixed: a tap in Needs no longer answers or types into a question that replaced the one on the screen while your finger was down.
- The Tasks tab shows the tasks first. Status, project and dates are in a sheet behind **Filters**, with a date picker, and an active search shows what it filters on, with **Clear**.
- Fixed: an answer that does not approve a merge says so after it is sent, and the fleet screen keeps the warning until you close it.
- Fixed: an answered merge approval marks an option as your answer only when you picked it or wrote its line. An answer such as `1. not yet`, or a pick of the approving option with a note below it, is shown as you wrote it. A note never approves a merge.
- Chat's Attach button offers Photos, Camera and Files.
- Fixed: Chat, Task, Report, Attempt and the fleet screen no longer stop updating after failed reconnects. They read every 5 seconds until the connection is back, then read what they missed.
- Fixed: coming back to the app no longer closes a connection that still works, so the screen does not wait another second to connect again.
- Hand is in Android's share menu for images, files and text; with several fleets it asks which one, then opens Chat with the item in the draft. Shared files upload to the inbox at once; the message goes only on Send.
- Fixed: the fleet list asks the fleets of a host at the same time, so a slow fleet no longer holds up the others, a fleet that does not answer no longer marks the others as unknown, and a change of network ends the wait before the next reconnect.
- Fixed: your own pictures and files in Chat open in the document viewer.
- A photo over 10 MiB or 36 megapixels is scaled down on the phone, and its location and other Exif data are removed before it is uploaded.
- Fixed: a tall video, or a video on a phone held on its side, no longer covers Back or pushes Play and the time off the screen.
- A decision's answer can carry pictures when the Board supports it, beside the note field.
- Fixed: a picture between 8 and 10 MiB is shown in Chat and opens. It could be sent but never seen.
- A multi-choice decision shows checkboxes and sends every chosen option with one note.
- Fixed: a page opened from a file, a decision or another page is drawn on top, and Back returns in the order of opening. A decision links to its task, a web link that no app on the phone can open says so, and the Release page button no longer closes the app on a phone without a browser.
- The Old files card lists the files `hand gc` would remove, in groups with those in use unticked, and deletes the ticked ones after a confirmation, when the Board supports it.
- An attempt whose worktree Hand kept shows the reason and the changed paths, and offers Clean worktree, Discard changes and clean (after a confirmation that names the file count) and Ask the supervisor, which puts `Settle aN: reason` in the Chat draft. Needs reads the Board's new `dirty` list and `POST /api/v1/attempt/aN/clean`.
- Fixed: Ask the supervisor on an attempt opened from a chat search shows Chat with the line in the draft, not the search.
- Needs and All clear show a usage limit: the harness, when it resets (or "reset unknown") and which attempts and supervisor it stopped.
- Fixed: while the app shows a fleet, the alert for a decision that is no longer open leaves the phone's notifications. So does an attempt's alert, when the app saw the attempt wait in Needs and can tell that the wait is over; in doubt it stays.
- A supervisor that ended twice in 30 minutes without a finished turn shows as held, with the reason beside Resume, when the Board supports it.
- Fixed: a report on a task or attempt page is formatted as on its own page, the copy button no longer covers code, a delivered row has a 48 dp touch area, and TalkBack announces the messages of the task, attempt and report pages.
- The alert watchdog no longer waits behind a call that hangs inside the app, and the phone shows `Alerts are not arriving` when Android refuses to start the alert service again.
- Fixed: a stopped alert service no longer restarts the feed, a bind or close that hangs no longer blocks later checks, and short screen cycles no longer put off the alert watchdog.
- The task screen has no Plan section: a plan is now a delivered file of its task.
- Fixed: after Show in conversation, Back from a picture or a page returns to where you were in Chat, not to the message the search found.
- Fixed: the search page shows its messages. Before a search, with no match and for a fleet that is no longer paired, it was blank. A search closes the keyboard, a message stays in reach on a phone on its side, and TalkBack is told when there is no match, the search failed or the fleet is no longer paired.
- Fixed: a file that cannot be shown says why and what to do: the Board cannot be reached, the file is gone, it cannot be decoded or it is too large. A damaged picture no longer reads as too large.
- Fixed: a video reads ahead so that it does not wait for each block, shows Loading… while it waits, and when the file stops coming says why, keeps the place and offers Retry. The place is also kept when the phone is turned, and leaving a page stops its audio or video.
- Fixed: a Markdown file in the document viewer shows its pictures, and a link to a picture file opens it.
- Needs has a one-line head with arrows, the fixed screen keys as a grid, the other items as a list below the open one and the time until a screen denies itself in the card's head. While you look at Needs, news from the Board never puts another card in the open one's place: after an answer the next item waits for your tap. For half a second after a card opens, its keys and the buttons that act ignore a tap.

## 0.1.0

First published release of Hand's Companion, an Android app for a Hand Board on your host, reached over iroh.

- Pair with a `handboard://` link, from a paste, a QR scan or a tap, and hold several hosts and fleets.
- No supervisor, Stalled, Limited and Old files items in Needs open a card with an action: Start or Resume, Message the supervisor and Interrupt, Switch model, and the command that lists old files.
- Fleet list, Needs, Tasks, a Task, an Attempt, a Report, a Decision, Chat with conversation search, Alerts and Skills, all native.
- Alerts arrive as Android notifications, with the app open or not; a tap opens the item.
- This Companion shows the installed version, and one line with a link to the release page when a host knows a newer app release.
- arm64-v8a only. Install over a later release keeps the pairing; a debug build must be uninstalled first.
