# W-154 — The MCP server carries the card binding and cards from review findings

Date: 2026-12-21.

## Context

`jst mcp` (W-153) offered fifteen operations. The same release added commands an MCP client could
not reach through them: `jst start NAME --card ID`, which binds a new branch to its cards (no
operation started a branch), `jst cards new --from-review`, which makes a card of a review finding,
and `jst land --closes ID`, which finishes one card of several (the landing operations' `closes`
was a yes or no for every card).

## Decision

- `branch.start` is `jst start NAME [--card ID]... [--from REF]`. It answers in the call with the
  branch, its worktree's absolute path and the cards bound. It changes the clone and fetches, so it
  is not read-only; it deletes nothing, so it is not destructive.
- `cards.new_from_review` is `jst cards new --from-review TASK ROUND --finding ID [--slug SLUG]`,
  answering with the new card's id and path.
- `land.plan` and `land.run` take `closes_all` (every card) or `closes`, a list of the card ids the
  change finishes. Giving both, naming a card that is not among the change's cards (those given,
  else those the branch is bound to), or closing with no cards at all is refused with
  `invalid_argument` before anything runs.
- This came with the release's other work, before its first candidate.

## Consequences

- A client can start a branch for its cards, file a finding as a card and land a change that
  finishes some of its cards without a shell.
- `closes` changed from a boolean to a list in an unreleased version; no released client used it.
