# jackstay

jackstay keeps the work you and your coding agents have proven: it is not done twice and it is not
lost. Its one binary, `jst`, runs your test scopes and records each outcome, tied to the commit;
a test scope passes only when the tests it ran were counted. With the test cache on, a gate can
reuse a pass on the same inputs, toolchain and environment instead of running it again: on one
pnpm/vitest monorepo, a nine-minute gate (550.6 s) reruns in four seconds (3.8 s) when nothing
changed, every scope served from the cache (0.6.3). `jst land` lands a change once its checks are
confirmed, with no one rerunning them. The guard refuses shell commands that destroy uncommitted
edits, branches or folders, and names what to run instead; background processes get a deadline.
Each task is one command with a one-line result, `jst wait` replaces sleep loops, and parallel
agent sessions see and message each other.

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
- [Tests](docs/guide/tests.md) and [the test cache](docs/guide/test-cache.md): counted evidence,
  and passes reused instead of run again.
- [Landing a change](docs/guide/branches-and-github.md#jst-land): CI checks and `jst land`.
- [The guide](docs/guide/README.md): every task, one page each.
- [Changelog](CHANGELOG.md): what changed in each release, and how to upgrade.
- [Security notes](SECURITY.md): what the guard does and does not protect, and how to report a
  vulnerability.
- [Contributing](CONTRIBUTING.md), the [design](docs/design/implementation.md) and the
  [decisions](docs/decisions/README.md).

jackstay is distributed under the [Apache License 2.0](LICENSE). Licences of the modules it uses:
[docs/licences.md](docs/licences.md).
