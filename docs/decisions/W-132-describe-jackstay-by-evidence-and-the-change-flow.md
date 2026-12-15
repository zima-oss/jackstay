# W-132 — Describe jackstay by evidence and the change flow

Date: 2026-12-15.

## Context

The README, the documentation site and the repository's description led with safety ("safe,
recorded commands", "Safe, provable work") and did not say the same thing. Over four weeks of use
by coding agents, the commands called most were `jst test` (2,614 calls), `jst review` (1,243),
`jst wait` (1,082) and `jst land` (1,052), and 225 lands were merged: agents use jackstay to get a
change tested, reviewed and landed. The test cache saves time where nothing changed (a gate of
550.6 s reran in 3.8 s on an unchanged tree, 0.6.3), but across projects the savings so far are
small, and other tools already lead with reuse. The space of agent frameworks and parallel agents
is crowded, and jackstay's chat and status are little used.

## Decision

- jackstay is described by its evidence and the change flow: a coding agent's change is tested,
  counted, reviewed and landed on evidence. What follows is told in this order:
  1. a counted pass at a commit, and a gate;
  2. a cold review by Codex or Claude Code, with a recorded round;
  3. `jst land` lands only on confirmed checks;
  4. proven passes are reused instead of rerun, backed by a measurement;
  5. each session works in its own worktree, and `jst wait` replaces sleep loops;
  6. commands that destroy work are refused.
- Reuse is a consequence of the evidence, not the headline. Neither "framework" nor "parallel
  agents" leads; "for parallel coding agents" names the category once.
- The guard is described as keeping work, never as security. `SECURITY.md` is unchanged.
- A claim of savings cites a measurement and names no project. Savings of agent tokens or context
  are not claimed until they are measured. A feature is described as available only once it is
  released.
- The README, the site (its home page, its description and `llms.txt`), the order of the guide and
  the repository's description say the same thing.

## Consequences

- The guide's daily work runs tests, reviews, landing, the test cache, then the guard as kept work.
- A new description of jackstay starts from the change flow and backs a number with its
  measurement.
