# W-113 — A review chain follows a base the branch merged in

Date: 2026-11-30.

## Context

A review task's chain keeps the base of its first round ([the review design](../design/review.md)).
After the branch merged the default branch (`jst sync`), a round given the default branch as `BASE`
was refused, and one that kept the old base read what the default branch brought as the branch's own
change. Users started a new chain with `--fresh` after every sync, a full review each time.

## Decision

- A round whose `BASE` differs from the chain's moves the chain onto it when all of these hold: the
  chain's base is in `BASE`'s history, `BASE` and the last reviewed commit are in the reviewed
  commit's history, `BASE` is not a commit of the branch's own first-parent line, and `BASE` does
  not already contain the last reviewed commit.
- The round's delta is read from the last reviewed commit merged with `BASE` (a merge without a
  checkout), so what `BASE` brought is not shown as the branch's change. Where the last reviewed
  commit already holds `BASE`, it is used as it stands.
- Otherwise, or when that merge conflicts, the round refuses as before, and the refusal now names
  the command that starts a new chain.
- A round with no `BASE` still keeps the chain's base; name the new base to move it.

## Consequences

- After `jst sync`, `jst review origin/main..HEAD` continues the chain and reviews only the branch's
  own new changes; `jst review check` with the same range passes.
- A `BASE` taken from the branch itself, which would skip unreviewed commits, still needs `--fresh`.
