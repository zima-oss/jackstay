# jackstay

jackstay is for parallel coding agents: `jst` counts each test pass at a commit, records every
command in a queryable journal, ties changes to task cards, reviews them with Claude Code or Codex
and lands them only on that evidence. The evidence covers the whole process, not only tests:

- **Evidence of the work.** A test scope passes only on the tests it counted, at a commit, and a
  gate runs every scope it depends on. `jst review` sends a change to a cold reviewer and records
  each round; `jst review check` says whether it is clear. Every command, guard decision, test run,
  wait and land is recorded in a local journal of OpenTelemetry spans, which `jst log` and
  `jst stats` read; `jst owner` finds what you said in an agent session.
- **Changes tied to tasks.** `Card:` lines in commits, checked in CI; numbered records and cards
  (`jst id`, `jst new`, `jst cards`); changelog entries (`jst changes`) and releases
  (`jst release`).
- **Landing on evidence.** `jst land` lands a change only once its required checks are confirmed,
  and `jst checks` waits on them; run `jst review check` before it to require a clear review too.
- **Savings.** With the test cache on, a gate reuses proven passes instead of rerunning them, and a
  restarted gate skips what already passed: on one pnpm/vitest monorepo, a nine-minute gate
  (550.6 s) reran in four seconds (3.8 s) with nothing changed (0.6.3).
- **Parallel sessions.** Each session works in its own worktree (`jst start`, `jst sync`,
  `jst tidy`). `jst wait` replaces sleep loops, `jst bg` gives a background process a deadline,
  and `jst status` and compaction briefs show where work stands. A chat between sessions is opt-in.
- **Kept work.** The guard refuses commands that destroy work and names what to run instead.
  `jst discard` and `jst trash` delete with a log; with `trash.keep` on (experimental) they keep a
  copy that `jst trash restore` puts back.

```sh
script=$(curl -q --proto '=https' --tlsv1.2 -fsSL https://raw.githubusercontent.com/zima-oss/jackstay/main/install.sh) && sh -c "$script"
```

Then, in your project:

```sh
jst doctor                            # is jackstay healthy on this machine
jst adopt --apply                     # write jackstay.json, the AGENTS block and the guard hook;
                                      # it asks who merges and who reviews
jst guard check -- 'git reset --hard' # refused, with what to run instead
```

It works from any shell, with or without an agent; [Claude Code](docs/guide/claude-code.md) and
[Codex](docs/guide/codex.md) can load its guard hook and review changes. It runs on macOS (Apple
silicon, Intel) and Linux (x86-64, arm64), not Windows. It serves one developer with agents as
well as a large repository with a long gate.

## Read on

- [Start in five minutes](docs/guide/getting-started.md): install, adopt, a counted test run, a
  guard check.
- [Install](docs/guide/install.md): read the script first, other ways, update, remove.
- [Tests](docs/guide/tests.md): scopes, counted passes and the gate.
- [Reviews](docs/guide/review.md): cold reviews by Codex or Claude Code, one recorded round each.
- [What jackstay did](docs/guide/observability.md): the journal, `jst log` and `jst stats`.
- [Numbers, records and cards](docs/guide/records.md) and
  [changelogs and releases](docs/guide/releases.md): changes tied to tasks.
- [Landing a change](docs/guide/branches-and-github.md#jst-land): CI checks and `jst land`.
- [The test cache](docs/guide/test-cache.md): proven passes reused instead of rerun.
- [The guide](docs/guide/README.md): every task, one page each.
- [Changelog](CHANGELOG.md): what changed in each release, and how to upgrade.
- [Security notes](SECURITY.md): what the guard does and does not protect, and how to report a
  vulnerability.
- [Contributing](CONTRIBUTING.md), the [design](docs/design/implementation.md) and the
  [decisions](docs/decisions/README.md).

jackstay is distributed under the [Apache License 2.0](LICENSE). Licences of the modules it uses:
[docs/licences.md](docs/licences.md).
