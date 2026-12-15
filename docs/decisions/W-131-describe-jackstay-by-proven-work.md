# W-131 — jackstay is described by proven work

Date: 2026-12-15.

## Context

The README, the documentation site and the repository's description led with safety ("safe,
recorded commands", "Safe, provable work") and did not say the same thing. What jackstay offers has
grown past that: the test cache reuses a pass it can prove, and on one monorepo with a long gate a
full run of 550.6 s took 3.8 s on an unchanged tree, every scope served from the cache (0.6.3).
`jst land` lands a change on confirmed checks, so no one reruns them by hand. Speed alone would put
jackstay beside build systems built for it; what differs is that every pass is recorded evidence
(the tests a test scope counted, the exit status of a check), tied to the commit and its inputs.

## Decision

- One headline idea, used everywhere: work that is proven is not done twice and is not lost.
- Savings follow from it: the test cache keyed by inputs, toolchain and environment, restartable
  gates, and landing on confirmed checks. Keeping work follows from it too: the guard refuses
  commands that destroy work, `jst discard` and `jst trash` log each deletion, background processes
  get a deadline.
- The guard is described as keeping work from loss, never as security. `SECURITY.md` is unchanged.
- jackstay is not compared on speed alone. Its difference is that every pass is recorded evidence,
  which is why a pass can be skipped and a change can land without a person rerunning its checks.
- A claim of savings cites a measurement and names no project. Savings of agent tokens or context
  are not claimed until they are measured. A feature is described as available only once it is
  released.
- The README, the site (its home page, its description and `llms.txt`), the order of the guide and
  the repository's description and topics say the same thing.
- The audience is one developer with coding agents, and large repositories with long gates.

## Consequences

- The guide's daily work starts with tests and the test cache, then landing; the guard follows,
  framed as keeping work.
- A new description of jackstay starts from this idea and backs a number with its measurement.
- A feature that saves time is added to these texts in the release that brings it.
