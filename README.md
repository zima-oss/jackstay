# jackstay

jackstay is for parallel coding agents: `jst` runs your tests and counts each pass at a commit,
reviews changes with Claude Code or Codex, and lands them only on that evidence. A test scope
passes only on the tests it counted, and a gate runs every scope it depends on. `jst review` sends
the change to a cold reviewer and records the round; `jst review check` says whether it is clear.
`jst land` lands a change only once its required checks are confirmed; run `jst review check`
before it to require a clear review too. Proven passes are reused instead of rerun: with the test
cache on, a nine-minute gate (550.6 s) on one pnpm/vitest monorepo reran in four seconds (3.8 s)
with nothing changed (0.6.3). Each session works in its own worktree, `jst wait` replaces sleep
loops, and commands that destroy work are refused, with what to run instead.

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
