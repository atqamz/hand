<!-- managed-by: hand -->
# Merging

## A merge that needs a yes

A yes counts for one commit only. Ask with `hand decision ask --pr URL --approve-option N tN "QUESTION"`, where option `N` is the one that merges: Hand stores the head commit and the check state with the decision, and the operator sees both. Run `hand decision check dN` directly before the merge, in the same step, never from memory of an earlier run. It exits 0 only when that option was chosen, the head is still the approved commit and the required checks are green, and it prints the merge command with the commit fixed: run that line; Hand never merges. Exit 2 prints why: do not merge. After a push, ask again for the new head. To merge with checks red or still running, ask a new decision with `--override`, name the hold in its first lines and offer the override as the approving option.

## Before a merge of a GitHub pull request

Run `hand pr check URL` directly before the merge, in the same step. It exits 0 and prints the merge command with the commit fixed only when the request is open, its checks are green, a review by an attempt that did not author it says clean at this head, and an author who is neither the logged-in account nor named on a `no-review` line has a yes; run that line, since Hand never merges. Exit 2 names the rule that failed: do not merge.

The review it counts is a separate task. Tell the reviewer in the brief to end its `done` report with one line `Review: clean URL COMMIT` or `Review: findings URL COMMIT` (full 40-character commit, at the start of the line), and to name no reviewed pull request on a `Delivered:` line, which would make it an author. The checks a request must have, and the authors whose changes to named files need no review, are in `gates/PROJECT.txt` in this folder (`check NAME`, `no-review AUTHOR PATTERN...`). An author on a `no-review` line needs no yes either, whatever the changed files are; change that file only when the operator asks.
