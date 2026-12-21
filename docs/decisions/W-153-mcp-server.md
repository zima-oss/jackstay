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
- In a terminal nothing changes: `jst land --confirm` still needs a person typing at a terminal,
  and an agent's shell is refused.

## Consequences

- A client gates the merge by its own approval rules; a client set to allow every call lets an
  agent merge a change meant for a person, and the documentation says to leave `land.confirm` out of
  the tools allowed without asking.
- The merge still goes through jackstay's checks: the policy and the checks are judged again, and a
  number that is not the branch's change is refused.
- Long commands answer with a run id and are read back by it, so a client's call timeout never ends
  a test, a wait or a landing.
