<!-- managed-by: hand -->
# Operator memory

The core, `memory/operator.md`, is what `hand orient` prints: one line per rule, each ending `[NAME]` when a topic file has the detail, under 4000 bytes in all. A topic file is `memory/operator/NAME.md`, with the heading `# NAME: when to read it`.

- A new rule goes into its topic file (`mkdir -p memory/operator` first), appended with its date and the operator's words. It goes into the core only as one line, and only when you need it before any task.
- Read a topic file before you write a brief it applies to, and put the rule in the brief: workers do not read memory.
- `memory/handoff.md` holds work in flight, not standing rules. A rule or fact about one project goes in `projects/PROJECT/brief.md`.

## Split a core that is over budget

`hand orient` prints `operator_memory_over`. Do this before you dispatch anything. The commands need bash or zsh.

1. Make the folders: `mkdir -p memory/archive memory/operator`.
2. Copy the core: `cp memory/operator.md memory/archive/operator-DATE.md`.
3. Move the bullets into topic files verbatim, by range: `sed -n 'A,Bp' memory/archive/operator-DATE.md >> memory/operator/NAME.md`. Never reword a moved line.
4. Write the short core.
5. Check that nothing was lost: `grep -vxFf <(cat memory/operator/*.md memory/operator.md) memory/archive/operator-DATE.md`. No output means every line is kept; a line it prints is lost or reworded, so move it.
6. The new core rewrites the operator's rules: ask them to approve it with `hand decision ask TASK QUESTION`, and restore the archive copy if they decline.
