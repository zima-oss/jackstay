# W-168 — The sandbox grants live in the project

Date: 2026-12-23.

## Context

`jst setup` let Claude Code's sandbox write jackstay's folders through the account's
`~/.claude/settings.json`. The list there grew with every project and clone, a session of one project
could write the ids and journal of every other, and a sandbox turned on for one project only was not
seen (#273). The guard's hook was already in each project.

## Decision

- `jst setup`, run in a project, writes the grants to `.claude/settings.local.json` of the clone's main
  checkout: the shared folders, this project's and this clone's. jackstay does not write the account's
  settings.
- Not to the committed `.claude/settings.json`: the entries are one machine's paths and widen what a
  sandboxed command may write outside the repository, which each person decides. Measured on Claude
  Code 2.1.339, the local file also reaches sessions in a linked worktree and in a subdirectory, while
  the committed file does not reach a subdirectory.
- The sandbox's state is read from the account's, the project's and the local file together, as Claude
  Code merges them. A grant counts only when the local file gives it: an account entry opens the folder
  to every project, and a committed one does not reach a session opened in a subdirectory.
- No command removes entries an earlier setup left in the account's file; `jst doctor` names them and
  [upgrading.md](../guide/upgrading.md#upgrading-to-080) says how.

## Consequences

- `jst setup` runs once in each clone, not once on a machine.
- A sandboxed `jst` command on another project than the session's cannot write that project's folders:
  open the session there, or run the command outside the sandbox.
- See [claude-code.md](../guide/claude-code.md#the-sandbox).
