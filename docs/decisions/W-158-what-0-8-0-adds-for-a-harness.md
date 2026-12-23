# W-158 — What 0.8.0 adds for a harness that keeps cards

Date: 2026-12-22.

## Context

With the stage driver cut (W-157), 0.8.0 needed a settled list of what a harness can ask jackstay
about cards, stages and batches, and what it can switch.

## Decision

These belong to 0.8.0. Each arrives with a change of its own; the changelog says which are in.

- **Questions**: `jst cards show`, `jst cards next` (held cards listed with their holders; `--free`
  leaves them out) and `jst stage show`. The last two read cards from `cards.branch` alone.
  `jst cards show` does too, but falls back to a branch bound to the card when `cards.branch` has no
  file of it, and names that branch in `source`. None reads a checkout's files or changes anything
  in the repository. A stage summary in `jst status` never changes its exit
  status.
- **Binding**: `jst cards assign` and `jst cards unassign` for a branch the harness made. The default
  branch cannot be bound. Bindings live in the clone's jackstay folder instead of git config, so a
  sandboxed session can write them, and outlive a branch that is deleted and made again until an
  unscoped `jst tidy --fix`.
- **Two keys**: `cards.exclusive` (default off) turns the warning about a held card into a refusal,
  counting only branches checked out in a worktree; `cards.binding_defaults` (default on) lets
  `jst land` and `jst batch add` take the bound cards. A flag of the call goes before either key,
  and both are read from the committed file at `cards.branch`.
- **MCP** carries the same commands, with `jst batch blame` among them. Each exit status has one
  outcome word per operation. A command's refusal is a result; `invalid_argument` means a malformed
  call. Holders and the cards a landing took are structured fields.
- **Exit statuses** 3 (held) and 4 (busy) for binding, and errors as JSON with `--json`.
- **Worktrees**: the guard's hint against `git worktree add` and `git worktree remove` is dropped
  with its rule `git-worktree`; the `AGENTS.md` block names `jst start` and `jst tidy` as commands
  that exist, and says a harness may make its own worktrees. Files below schema 6 may keep the
  rule's entry, without effect; schema 6 refuses it.
- **The brief** names no card, in text or JSON.
- jackstay adopts its own release candidate and lands fixes through a batch before the release.
  The check that a sandboxed harness can bind a card runs on a Mac before an install or a tag; CI
  stays on Linux (W-083).

## Consequences

- By default two sessions can take one card. Each is told, and a project or a call that wants a
  refusal asks for one.
- A project that sets `guard.rules.git-worktree` keeps loading with 0.8.0 and loses the entry when
  `jst adopt` moves it to schema 6.
