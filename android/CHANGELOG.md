# Changelog

The release job takes the section of the tag's version as the release notes; a tag with no section here fails it. Add the section in the commit the tag names, newest first, under `## MAJOR.MINOR.PATCH`.

## 0.1.1

- No supervisor, Stalled, Limited and Old files items in Needs open a card with an action: Start or Resume, Message the supervisor and Interrupt, Switch model, and the command that lists old files. Previously a tap said this app does not show them.

## 0.1.0

First published release of Hand's Companion, an Android app for a Hand Board on your host, reached over iroh.

- Pair with a `handboard://` link, from a paste, a QR scan or a tap, and hold several hosts and fleets.
- Fleet list, Needs, Tasks, a Task, an Attempt, a Report, a Decision, Chat with conversation search, Alerts and Skills, all native.
- Alerts arrive as Android notifications, with the app open or not; a tap opens the item.
- This Companion shows the installed version, and one line with a link to the release page when a host knows a newer app release.
- arm64-v8a only. Install over a later release keeps the pairing; a debug build must be uninstalled first.
