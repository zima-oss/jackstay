# W-154 — The MCP server carries the card binding and cards from review findings

Date: 2026-12-21.

## Context

`jst mcp` (W-153) offered fifteen operations. The same release added commands an MCP client could
not reach through them: `jst start NAME --card ID`, which binds a new branch to its cards (no
operation started a branch), `jst cards new --from-review`, which makes a card of a review finding,
and `jst land --closes ID`, which finishes one card of several (the landing operations' `closes`
was a yes or no for every card).

## Decision

- `branch.start` is `jst start NAME [--card ID]... [--from REF]`. It answers with a run's id at once,
  and once the run ended `runs.status` gives the branch, its worktree's absolute path and the cards
  bound. It changes the clone and fetches, so it
  is not read-only; it deletes nothing, so it is not destructive.
- `cards.new_from_review` is `jst cards new --from-review TASK ROUND --finding ID [--slug SLUG]`,
  answering with the new card's id and path.
- `land.plan` and `land.run` take `closes_all` (every card) or `closes`, a list of the card ids the
  change finishes. Giving both, naming a card that is not among `cards` when those are given, or
  closing with `cards` `[none]` is refused with `invalid_argument` before anything runs. What
  depends on the branch's binding (no card to finish, or one the branch is not bound to) is
  `jst land`'s to refuse, and arrives as a result: exit 2, `invalid`, with its message (W-158).
- Each call is recorded in jackstay's journal as an `mcp.call` span: the operation, its outcome
  (`ok`, `refused` with the stable code, `failed`), the exit status of a command it ran or the run it
  started, the checkout once it is one, and only the arguments that are names or numbers, masked
  by the shapes of secrets. The commands a call runs, and a run's processes, are recorded under its
  span. No span of a call holds free text (a title, a description, a reason, a focus), the
  environment or a token: the journal's mask keeps only the size of the value of jst's free-text
  options, in every jst command, from MCP or a shell.
- This came with the release's other work, before its first candidate.

## Consequences

- A client can start a branch for its cards, file a finding as a card and land a change that
  finishes some of its cards without a shell.
- `jst log` and `jst stats` see what an MCP client asked for, what was refused and why, and which
  commands each call ran.
- `closes` changed from a boolean to a list in an unreleased version; no released client used it.
