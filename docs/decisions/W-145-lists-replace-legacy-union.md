# W-145 — 0.7.2: lists replace across `extends`; `legacy@1` is the union of the old lists

Date: 2026-12-16.

## Context

Appending lists across `extends` would let presets combine, but it departs from tsconfig's rule
that a list replaces, and it makes a preset's entry impossible to override. Files at schema 4 and
below need one preset that stands for the three lists the code held, which were not the same.

## Decision

- Every list replaces across `extends`. Folder classes are an object keyed by entry, so presets
  combine key by key and a project overrides one entry by naming it with another class.
- `legacy@1` is the union of the three old lists.

## Consequences

- Files at schema 4 and below change slightly: the guard lets `rm -r` delete `target`, `.gradle`,
  `.cc-writes`, `.DS_Store` and agent tools' state folders; `jst tidy` removes worktrees whose
  ignored files are only those, and salvages agent folders' other files to the trash instead of
  keeping the worktree; the test cache's clean check passes over a few more Python folders. The
  changelog lists each.
