# W-172 — The guard's hook answers and ends

Date: 2026-12-23.

## Context

Claude Code waits for a hook's process to end. Past the hook's timeout it drops the answer, even one
already written, and runs the command. On a heavily loaded machine the guard had its answer in
7-175 ms and then stalled in the marks and the journal entry it wrote after it; its process ended
13-54 s later, and the command had run unchecked (#276). A deadline inside the process did not help:
the process could not end.

## Decision

- The hook's process ends as soon as its answer is written. A separate process, which Claude Code does
  not wait for, writes the marks and the journal entry.
- A guard that failed or did not answer in time still lets the command run: `jst adopt` does not write
  `onFailure: "block"` for the hook. The guard stops mistakes and is no security boundary, and a
  broken one must not stop all work in a project.

## Consequences

- No settings change, and the journal reads as before.
- A call whose recording process cannot start, or stalls for 30 s, is missing from the journal.
- See [guard.md](../design/guard.md), section 7.
