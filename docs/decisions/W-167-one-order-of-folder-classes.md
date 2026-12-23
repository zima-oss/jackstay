# W-167 — One order of folder classes: disposable, keep, salvage

Date: 2026-12-23.

## Context

W-144 gave a path the class of its most specific entry and, on a tie, the safer class. The guard,
which reads only the disposable names, does not follow that, so `jst check` refused every `keep` or
`salvage` name as soon as one disposable name was there: a project could not say that its key files
are kept wherever they sit (#272). An ignored file no entry classes is salvaged, so a key in a landed
worktree was copied into the trash. Allowing such names under the old rule needed a special case for
each way two entries can overlap.

## Decision

- A path's class is the first with an entry that covers it, in the order `disposable`, `keep`,
  `salvage`. How specific an entry is does not count. A path no entry covers stays unclassified.
- `jst check` refuses a `keep` or `salvage` entry that a disposable one covers as written, since it
  never applies. It does not work out what two globs could both match.
- Files at schema 4 and below keep their classes: there a disposable name comes after salvage.
- `jackstay:files/secrets@1`, all `keep`, names common secret files. A project opts in; no released
  preset changes.

This replaces the order in W-144; the rest of it holds.

## Consequences

- One sentence tells what happens to a path, and the guard, `jst tidy` and the test cache agree.
- A disposable entry always wins: a key in a disposable build folder is deleted with it, and a
  disposable name counts inside a kept folder too. A project does not write a disposable entry that
  can cover what it keeps.
- A kept name is kept in a salvage folder.
- Some paths change class in files of schema 5 and 6;
  [upgrading.md](../guide/upgrading.md#upgrading-to-080) names them.
- See [configuration.md](../guide/configuration.md#folder-classes-paths).
