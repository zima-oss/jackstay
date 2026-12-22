# W-157 — jackstay helps; the harness decides

Date: 2026-12-22.

## Context

0.8.0 was planned around a stage driver (W-151, W-152): jackstay choosing the next card, briefing
subagents, moving worktrees from card to card and refusing a card another branch holds. Agent
harnesses do this work themselves: they run the agents, make the worktrees and choose what comes
next. A second lead inside the tool confuses them.

## Decision

- **jackstay keeps facts and answers when asked; the harness decides and acts.** Nothing about
  cards refuses a harness's ordinary action, suggests a way of working or adds context to a session,
  unless the harness or the project switched it on.
- **Cards stay as records**: their fields, the `Card:` lines, the checks of closed cards in
  `jst land` and `jst lint`, cards made from review findings, and read-only questions about them.
- **A branch's binding to cards** (`jst start --card`) serves card records alone: `jst land` and
  `jst batch add` read it for the `Card:` line. A review's task and a session's brief do not.
- **A held card is reported, not refused.** Behaviour around cards is switched by a flag of the call,
  then a key of `jackstay.json`, then a default.
- **Cut before release**: the refusal of a held card, the review task and the brief's card lines
  taken from the binding, the key for agent skills that jackstay ships, a prompt protocol and
  briefs for subagents, reuse of a worktree for another card and its guard rule, cost per card,
  questions and answers through jackstay, and instructions that prescribe an order of work.

## Consequences

- W-151 and W-152 are superseded in part; each says which part.
- `jst review` without `--task` belongs to the branch, as in 0.7.3.
- The block `jst adopt` writes into `AGENTS.md` lists what the card, branch and batch commands do,
  not when to run them.
- The cut parts were never released, so nothing migrates.
