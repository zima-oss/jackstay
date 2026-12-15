# W-132 — Describe jackstay by evidence and the change flow

Date: 2026-12-15.

## Context

The README, the documentation site and the repository's description led with safety ("safe,
recorded commands", "Safe, provable work") and did not say the same thing. Over four weeks of use
by coding agents, the commands called most were `jst test` (2,614 calls), `jst review` (1,243),
`jst wait` (1,082) and `jst land` (1,052), and 225 lands were merged: agents use jackstay to get a
change tested, reviewed and landed. The journal recorded about 142,000 spans across projects in
those weeks, and those spans are what such numbers are measured from. The test cache saves time
where nothing changed (a gate of 550.6 s reran in 3.8 s on an unchanged tree, 0.6.3), but across
projects the savings so far are small, and other tools already lead with reuse. The space of agent
frameworks and parallel agents is crowded, and jackstay's chat and status are little used.

## Decision

- jackstay is described by its evidence and the change flow: a coding agent's change is tested,
  counted and reviewed, and it lands once its required checks pass; the evidence covers the whole
  process, not only tests. `jst land` waits for the required checks; a clear review is required by
  running `jst review check` before it, and no text says that landing checks the review. "For
  parallel coding agents" names the category once; neither "framework" nor "parallel agents" leads.
- Under that headline, everything jackstay can do is told, in these groups and in this order.
  Usage decides only the order and which savings are claimed, never what is left out; an opt-in or
  experimental feature is named as such.
  1. **Evidence of the work**: counted tests at a commit and the gate; cold reviews with recorded
     rounds; the journal, in which every command, guard decision, test run, wait and land is an
     OpenTelemetry span, read with `jst log` and `jst stats`; `jst owner`, which finds what the
     owner said in a session.
  2. **Changes tied to tasks**: `Card:` lines in commits, checked in CI; numbered records and cards
     (`jst id`, `jst new`, `jst cards`); changelog entries (`jst changes`); releases
     (`jst release`).
  3. **Landing on evidence**: `jst land` and `jst checks`.
  4. **Savings**: the test cache and restartable gates, backed by a measurement. Reuse is a
     consequence of the evidence, not the headline.
  5. **Parallel sessions**: a worktree per session (`jst start`, `jst sync`, `jst tidy`), `jst wait`
     and `jst bg` with deadlines, `jst status` and compaction briefs; the chat as opt-in.
  6. **Kept work**: the guard; `jst discard` and `jst trash`, which delete with a log, and
     `jst trash restore` where `trash.keep` (experimental) kept a copy.
  7. **Adoption and health**: `jst adopt` and profiles; `jst doctor`, `jst check`, `jst setup`;
     the install; any shell, with or without an agent.
- The guard is described as keeping work, never as security. `SECURITY.md` is unchanged.
- A claim of savings cites a measurement and names no project. Savings of agent tokens or context
  are not claimed until they are measured. A feature is described as available only once it is
  released.
- The README, the site (its home page, its description and `llms.txt`), the guide's index and the
  repository's description say the same thing.

## Consequences

- The README's "What jst does" section, the home page's cards and the guide's index cover every
  command family `jst help` lists, in the groups' order, each linking to its guide page.
- A new feature is placed in one of the groups; a new description of jackstay starts from the
  change flow and backs a number with its measurement.
