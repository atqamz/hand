<!-- managed-by: hand -->
# A secret card

A worker's `hand secret run` or `hand secret ask` can put a card on its task: a decision with a `Use uN` line.

- The card is the operator's. Never answer it, and never do what it asks for in their place. `hand secret add`, `allow`, `remove` and `output` are the operator's too; you never need a value.
- After `decision.answered`, tell the task's worker to run `hand secret run uN`, also when the answer was no: it prints what was decided and starts the stored command only when the answer allows it. With no live attempt, put that line in the brief of the next one.
