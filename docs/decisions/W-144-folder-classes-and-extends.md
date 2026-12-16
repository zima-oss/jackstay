# W-144 — 0.7.2: folder policy is explicit configuration, with `extends` and numbered presets

Date: 2026-12-16.

## Context

Until 0.7.1, jackstay held three lists of folders in its code: the folders the guard lets `rm -r`
delete, the ignored folders `jst tidy` treats as runtime state (with some agent folders treated as
work), and the folders the test cache's clean check passes over. The lists differed from each
other, a project could only add names to the guard's, and an entry with a path was dropped without
a word. `jst tidy` kept a landed worktree for build outputs a project could not declare, and it
decided for every project which of an agent tool's files were work.

Which folders are build output, runtime state or work is the project's knowledge, and it should be
visible to the person and the agent reading the configuration.

## Decision

- No folder list that changes what jackstay does in a project lives in code. The lists ship as
  presets, named with a number (`jackstay:build/node@1`, `jackstay:agents/omc@1`); a numbered
  preset never changes, and a change ships under a new number.
- `jackstay.json` gains `extends` (schema 5): presets and local files, applied in order, then the
  file itself, merged as tsconfig merges (objects key by key; lists and scalars replace).
  `jst check --effective --origins` prints the merged file and where each key came from.
- Folders fall in classes, `paths.classes`, an object from a name or a root-anchored glob to
  `disposable`, `salvage` or `keep`. Disposable folders may be deleted (by the guard's `rm -r`, by
  `jst tidy` with a worktree). Salvage folders, and ignored files no entry classifies, are moved to
  `jst trash` as a restorable entry before `jst tidy` removes a landed worktree. Keep keeps the
  worktree. The most specific entry wins; on a tie, the safer class.
- `worktrees.dir` says where `jst start` puts worktrees.

## Consequences

- A landed worktree is no longer kept for unknown ignored files, and nothing in it is lost for
  good: past `paths.salvage_limit_mb`, or when the trash move fails, it is kept and the line names
  the key to change.
- Files at schema 4 and below behave as `extends: ["jackstay:legacy@1"]`; see W-145.
- See [configuration.md](../guide/configuration.md) and [upgrading.md](../guide/upgrading.md).
