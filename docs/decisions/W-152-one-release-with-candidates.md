# W-152 — One 0.8.0 release with release candidates; the design of cards and stages

Date: 2026-12-17.

Superseded in part by [W-157](W-157-jackstay-helps-the-harness-decides.md): there is no stage
driver, and jackstay proves the candidates on its own repository without adopting cards; there is no
`--here`, and the guard points nowhere for a raw `git switch -c`; answers in the card,
`jst cards verify`, `jst cards report` and a card's `touches` are not built; a held card is reported,
not refused. The one release, the candidates, schema 6, the derived lease within one clone, named
path sets and one squash commit per slice stand.

## Context

The work on cards and on a stage driver was planned as four releases, each with its own schema step,
some of them waiting for a pilot elsewhere. That split means several schema steps for adopters and
no way to try the whole before it ships. A number of design forks in those plans were still open.

## Decision

**Release**
- The work ships as one release, **0.8.0**, with one schema step (6).
- Release candidates `v0.8.0-rc.N` are published on GitHub as prereleases: signed like a release,
  installable, and pinnable by other projects. jackstay's release workflow publishes them.
- jackstay proves each candidate on its own repository: it adopts cards and `test.selection` and
  runs the stage driver on the candidates before the release.

**Design**
- The card lease is derived from the branch binding and the worktree list, with no file. It holds
  within one clone.
- A worktree may be reused for a new card with `jst start --card B --here` when the worktree is
  clean and the old card's branch is landed or has no commits of its own. The same worktree moves
  to a new branch from the default branch, bound to B. A branch is never bound to a second card; the
  guard points a raw `git switch -c` in a bound worktree to that command.
- The owner's answer to an agent's question is stored in the card next to the question, and the
  card names the record in the project's own decision journal; `jst land` refuses to close a card
  whose answer names no record. jackstay prints a draft and never writes the journal.
- `jst cards verify` may write `verified` from evidence.
- `jst cards report` refuses a report when a selected scope below the top scope has no pass at the
  slice tip; the top scope is advised, not required.
- Named path sets (W-150) are used everywhere at once: `land.alone`, `test.selection`,
  `land.human_paths` and guard rule paths name sets, and adopt rewrites existing lists in its
  schema-6 step. A card's `touches` accepts set names and plain globs.
- Card state is written in the closing pull request; a slice enters a batch as one squash commit.
- Cards have no model field; whoever runs the stage chooses the model.

## Consequences

- Adopters take one schema step for everything and can try candidates before the release.
- Departures from W-150 found in jackstay's code are fixed in 0.8.0 or recorded for later.
