# W-153 — An MCP server in 0.8.0; the person's merge is an operation the client gates

Date: 2026-12-21.

## Context

Agents run jackstay's commands through a shell and read their text. A client that speaks MCP can
call typed operations instead and read structured results, and a client that asks a person before a
call can hold a step for that person. `jst land --confirm`, the merge a person makes for a change
that stopped ready for a person, needs a terminal; an agent's shell never has one. The plan for
0.8.0 had no MCP server.

## Decision

- 0.8.0 ships `jst mcp`, a stdio MCP server, as a slice beside the release's other work. It offers
  tests, checks, review, status, doctor and landing as operations that run the `jst` commands
  themselves in the checkout, and shares its transport with `jst chat serve`.
- `jst land --confirm` is its own operation, `land.confirm`, offered to every client. jackstay does
  not decide who may call it: the client does, by asking a person before each call. Its
  description and annotations say that it merges on the host and needs a person's approval
  (destructive, not read-only, not idempotent, open-world).
- The approval names the change and its head commit, which `land.run` and `land.status` report and
  the client shows the person. jackstay refuses when the change's head differs or this branch has
  commits not pushed, and an approved merge never pushes: what is merged is what the person saw.
- An operation that changes something takes an optional `request_key`. A client whose connection was
  lost after a call was sent cannot tell whether it ran, and asking again could make the change twice.
  With the key, a repeat of the same call gives the first one's run or answer. The key is kept in the
  run store, written before the change is made, rather than in a store of its own.
- In a terminal nothing changes: `jst land --confirm` still needs a person typing at a terminal,
  and an agent's shell is refused.

## Consequences

- A client gates the merge by its own approval rules; a client set to allow every call lets an
  agent merge a change meant for a person, and the documentation says to leave `land.confirm` out of
  the tools allowed without asking.
- The merge still goes through jackstay's checks: the policy and the checks are judged again, and a
  number that is not the branch's change is refused.
- A server that dies before it recorded a call's end leaves its outcome unknown: a repeat with the
  `request_key` says so (`outcome_unknown`, or a run that is `lost`) instead of running again, and the
  client looks at what is there.
- A `request_key` is remembered as long as a run is: while its record is among the newest 50 of the
  project, for at most 7 days. After that the same key starts anew.
- Long commands answer with a run id and are read back by it, so a client's call timeout never ends
  a test, a wait or a landing.
