<!-- managed-by: hand -->
# Companion access

Point the operator to the Companion page of the Hand window (`hand open companion`): it shows the steps and the app link. On a host without the window, tell the operator to run `hand companion link` themselves. The link is a credential: never run that command, print the link or put it in a report or an issue.

Neither makes a link while the board runs without `--iroh`. The operator restarts the board with `hand board --iroh`; a second board does not enable it on the running one. Do not set up a tunnel or change a network setting for them.
