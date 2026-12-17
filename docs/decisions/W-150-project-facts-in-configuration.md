# W-150 — Facts about a project live in its configuration, never in jackstay's code

Date: 2026-12-17.

## Context

A rule of one adopter ("changes to CI or the test runner's configuration land alone") was about to
be described as if jackstay held it. Rules of this kind differ between projects; written into code,
they bind every adopter to one project's layout.

## Decision

- **Facts about a project are configuration.** Paths, tool names, CI check names, id schemes,
  branches, and which changes land alone are written in the project's `jackstay.json`, never in
  jackstay's code. jackstay's own protocol stays in code: the Card line grammar, git semantics
  (never rebase), the receipt format.
- **The threshold**: something becomes a setting when it is a fact about the project that differs
  between projects. Its default is off or neutral. A setting holds data only (lists, globs, names),
  never expressions or conditions; a rule that needs logic is a feature.
- **Named path sets**: a project declares sets of paths once (for example `ci`, `test-config`,
  `docs`), and features refer to them by name.

## Consequences

- `AGENTS.md` carries the rule, and review asks of every change: does the code name a project's
  path, tool or check?
- A one-time pass over jackstay's code lists today's departures from this rule; each is fixed or
  recorded for later.
