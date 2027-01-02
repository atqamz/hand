<!-- managed-by: hand -->
# Operator memory

It holds what is true now, nothing else. What happened is in the tasks, decisions and reports.

| File | Holds | Limit |
|---|---|---|
| `memory/operator.md` | the core, which `hand orient` prints: what you need before any task, one line per rule, `[NAME]` at the end when a topic file has the detail | 4000 bytes |
| `memory/operator/NAME.md` | rules about one topic, heading `# NAME: when to read it` | 8000 bytes |
| `memory/projects/PROJECT.md` | lessons about one project, under headings that a search finds. No diary | 12000 bytes |
| `projects/PROJECT/brief.md` | what every worker of the project must know. Hand adds it to each brief | 4096 bytes |
| `memory/handoff.md` | work in flight, no standing rules. At a rollover Hand copies the old note to `memory/archive/handoffs/` | |

## Write a rule

One bullet for each rule: what to do, the operator's own words when they carry meaning, then who, when and the decision: `(operator, 2027-01-02, d12)`. When it holds only for a time, add its end: `(until 2027-03-31)`.

Before you write, search for an older rule on the same thing: `rg -i TERM memory/operator.md memory/operator/`.

- **None:** add the line to its topic file (`mkdir -p memory/operator` first). Add it to the core only when you need it before any task.
- **The new words leave no room for the old rule:** put the new line in its place, and move the old line, unchanged, to the end of `memory/archive/rules.md` with the date and `replaced by`.
- **The new words are an exception:** write it behind the rule it belongs to. Both hold.
- **You cannot tell:** ask. Two rules that contradict each other are worse than none, because the next session picks one of them by chance.

Read a topic file before you write a brief that it applies to, and put the rule in the brief: workers do not read memory.

## End a rule

A rule ends in three ways: its `(until …)` date has passed, newer words of the operator replace it, or the operator says so. The first two need no question. That a rule is old, or that you never needed it, is no reason.

Move the line, unchanged, to `memory/archive/rules.md` (`mkdir -p memory/archive` first) with the date and the reason. Never delete it, and never shorten, merge or improve a rule that holds: short words lose limits that the operator set.

## What Hand shows

`hand orient` prints `memory:` when a date has passed, a file is over its limit, a path in a note is gone or a rule stands twice. `hand doctor` names the lines. Repair what needs no question before you end the turn in which no work waits.

- A path is gone: write the new path in its place and change nothing else. When nothing took its place and the rule is only about that path, ask.
- A rule stands twice: keep it where it belongs and move the other line to `memory/archive/rules.md`.

Hand judges no path outside this fleet's folder, and cannot tell whether a rule is still true.

## A file over its limit

Move whole lines, unchanged, to the topic file they belong to. For a page of a project, take out first what only tells what happened. The commands need bash or zsh.

1. Keep a copy: `mkdir -p memory/archive memory/operator`, then `cp memory/operator.md memory/archive/operator-DATE.md` (the same for another file).
2. Move the bullets into topic files verbatim, by range: `sed -n 'A,Bp' memory/archive/operator-DATE.md >> memory/operator/NAME.md`. Never reword a moved line.
3. Write the shorter file.
4. Check that nothing was lost: `grep -vxFf <(cat memory/operator/*.md memory/operator.md) memory/archive/operator-DATE.md`. No output means every line is kept; a line it prints is lost or reworded, so move it.
5. A new core rewrites the operator's rules: ask them to approve it with `hand decision ask TASK QUESTION`, and restore the copy if they decline. Ask the same way before you take out more than ten lines of any file, or one you are not sure of, and name them in the question.
