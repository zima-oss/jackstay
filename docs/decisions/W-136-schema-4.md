# W-136 — 0.7.0 raises jackstay.json to schema 4

Date: 2026-12-15.

## Context

Since 0.6.3, `jackstay.json` gained keys that 0.6.3 does not know:
- on a test scope or step: `inputs`, `exclude`, `refs`, `merge_bases`, `env_unset`, `umask`,
  `run_tmpdir`;
- on a scope: `focus`, and the placeholder `{files}` in its `run` (0.6.3 refuses it as unknown);
- the step kind `setup`;
- `lock.scope`;
- the guard rule ids `sleep-wait`, `poll-loop`, `test-runner`, `git-worktree` and `gh-watch`.

With `jackstay_schema` still 3, a project pinned to 0.6.3 that used one of them got "unknown key"
rather than "upgrade jackstay". A guard rule id 0.6.3 does not know made it drop the project's
guard rules (#55).

A reader that skips unknown keys would make upgrades quieter, but an older release would then
ignore guard levels and run settings it was told to apply.

## Decision

- jackstay 0.7.0 reads schemas 1 to 4. The keys above need `"jackstay_schema": 4`, and a file at
  1 to 3 that uses one is refused, with the keys named.
- An older release meets a schema-4 file with "reads 1 to 3: upgrade jackstay".
- `jst adopt` writes 4 only when the pin is 0.7.0 or later. It refuses a schema-4 key for an
  older pin.

## Consequences

- Files at schemas 1 to 3 without these keys keep working, unchanged.
- A project raises its pin and its schema number in one change.
- See [adopt.md](../guide/adopt.md) and [upgrading.md](../guide/upgrading.md).
