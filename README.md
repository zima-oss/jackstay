# jackstay

jackstay is for parallel coding agents: `jst` counts each test pass at a commit, records every
command in a queryable journal, ties changes to task cards, reviews them with Claude Code or Codex,
and lands them once required checks pass. Proven passes are reused, not rerun: with the test cache
on, a nine-minute gate (550.6 s) on one pnpm/vitest monorepo reran in four seconds (3.8 s) with
nothing changed (0.6.3). Sessions work in separate worktrees, which `jst` can make, and commands
that destroy work are refused.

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

It runs on macOS (Apple silicon, Intel) and Linux (x86-64, arm64), not Windows.

## What jst does

Opt-in and experimental features are marked so; `jst help` lists every command.

**Evidence of the work**

- [Counted test runs](docs/guide/tests.md): any command is the runner, judged from its structured
  report ([JUnit](docs/guide/tests.md#structured-test-reports), [Maven
  Surefire](docs/guide/maven-surefire.md), Xcode xcresult, Go, Jest, VSTest TRX, SwiftPM) or its
  exit status for a check.
- [Clean-copy runs](docs/guide/tests.md#the-gate) of a commit (`--commit`), with a check that no
  step changed the tree.
- [The gate as a graph](docs/guide/tests.md#the-gate) of scopes; `jst test ci` runs the same graph
  in CI, [`jst test uncovered`](docs/guide/tests.md#where-tests-run) runs what CI misses,
  `jst test plan` prints the words a scope would run, and
  [`jst test passed`](docs/guide/tests.md#did-a-scope-pass-on-a-commit) says from the log whether a
  scope passed on a commit.
- [Focused reruns](docs/guide/tests.md#rerun-the-failed-files): `jst test SCOPE --failed` reruns
  the files that failed last time, and
  [`--filter PATTERN`](docs/guide/tests.md#focus-a-scope-with-the-runners-own-filter) passes a
  pattern to the runner's own filter.
- [A declared run environment](docs/guide/tests.md#declare-scopes): `env_unset`, `umask` and a
  private TMPDIR per run, without a wrapper script; each run records the machine's load averages
  and CPU count.
- [Receipts](docs/guide/tests.md#receipts): portable records of a pass, exported and verified
  against digests (`jst receipts`).
- [Flaky tests](docs/guide/observability.md#count-over-the-journal-jst-stats): `jst stats flaky`
  lists runs of one key with both a pass and a failure.
- [Cold reviews](docs/guide/review.md) by Codex or Claude Code, in recorded rounds, on a [read-only
  snapshot](docs/guide/review.md#what-a-reviewer-sees), with rated severities;
  [`jst review check`](docs/guide/review.md#check-that-a-change-is-reviewed-jst-review-check) says
  whether a change is reviewed and clear.
- [The journal](docs/guide/observability.md): every command, guard decision, test run, wait and land
  as OpenTelemetry spans in local OTLP JSON files, read with `jst log` and `jst stats`;
  [`jst owner`](docs/guide/observability.md#find-what-you-said-jst-owner) finds what the owner said
  in a session; [`jst baseline`](docs/guide/tests.md#measuring-jst-baseline) measures test runs,
  merges and destructive commands from transcripts, git and the log.

**Changes tied to tasks**

- [`Card:` lines](docs/guide/records.md#say-which-card-a-change-is-for-the-card-line) in commits,
  checked by `jst lint range` and a CI workflow; `jst cards` shows what landed per card.
- [Numbers from one counter](docs/guide/records.md#take-the-next-number-jst-id) per project:
  `jst id`.
- [Numbered records](docs/guide/records.md#keep-one-file-per-record-jst-new-and-jst-view), one file
  each: `jst new`, `jst view`; the tree's rules checked by `jst lint tree`.
- [Changelog entries](docs/guide/releases.md#write-a-changelog-entry-jst-changes): `jst changes`.
- [Releases](docs/guide/releases.md#release-jst-release): `jst release` prepares, opens the release
  pull request, publishes, yanks and overrides a version, and writes notes as Markdown, text,
  TestFlight or Sparkle.

**Landing on evidence**

- [`jst land`](docs/guide/branches-and-github.md#jst-land) lands a change only once its required
  checks are confirmed; the project's autonomy and human paths say when it [stops for a
  person](docs/guide/branches-and-github.md#ready-for-a-person). Run `jst review check` before it to
  require a clear review too.
- [`jst checks`](docs/guide/branches-and-github.md#jst-checks) waits on a pull request's checks and
  a workflow's runs.

**Savings**

- [The test cache and restartable gates](docs/guide/test-cache.md) (opt-in): a gate reuses a pass on
  the same inputs, toolchain and environment instead of rerunning it, and a restarted gate skips
  what already passed. On one pnpm/vitest monorepo, a nine-minute gate (550.6 s) reran in four
  seconds (3.8 s) with nothing changed (0.6.3).
- [Landing without reruns](docs/guide/branches-and-github.md#jst-land): a passing `jst test changed`
  at the head counts for `jst land`.
- [`jst stats saved`](docs/guide/observability.md#what-the-cache-saved-jst-stats-saved): the time
  the cache saved, measured from the journal.
- [`jst cache show` and `jst cache prune`](docs/guide/test-cache.md#look-at-the-cache-and-prune-it):
  what a pass covered, and clearing old entries.
- [The machine-wide lock](docs/guide/tests.md#the-machine-wide-lock-jst-lock) (opt-in): heavy runs
  from many sessions take turns, on the whole machine or per repository.

**Parallel sessions**

- [Branches and worktrees](docs/guide/branches-and-github.md): `jst start`, `jst sync`, `jst tidy`.
- [`jst bg`](docs/guide/background.md) gives a background process a deadline and stops it when its
  session is gone; `jst procs` lists and stops them.
- [`jst wait`](docs/guide/background.md#wait-for-something-jst-wait) waits for a process, a file, a
  line or quiet, with a deadline, instead of a sleep loop.
- [`jst status`](docs/guide/status.md): one repository in detail, or one row per repository.
- [Task briefs](docs/guide/context-brief.md) (`jst brief`) restored after a compaction.
- [Agent chat](docs/guide/session-chat.md) over MCP, with Claude Code doorbells (opt-in).

**Kept work**

- [The guard](docs/guide/guard.md) refuses commands that destroy work and names what to run instead,
  as a hook in [Claude Code](docs/guide/claude-code.md) or [Codex](docs/guide/codex.md); a project
  adds [its own deny rules and sets each rule to warn or
  refuse](docs/guide/guard.md#levels-and-your-own-rules).
- [Hints](docs/guide/guard.md#hints-the-jst-command-for-a-raw-one) warn of a raw test runner,
  `sleep`, a polling loop or `gh run watch`, and name the jst command to run.
- [`jst discard` and `jst trash`](docs/guide/guard.md#drop-uncommitted-changes-jst-discard) log
  every deletion; with `trash.keep` on (experimental) they keep a copy that `jst trash restore` puts
  back.

**Adoption and health**

- [`jst adopt`](docs/guide/adopt.md) writes `jackstay.json`, the AGENTS block, the guard hook and
  workflows; [profiles](docs/guide/adopt.md#profiles) carry a team's rules as portable data
  (`jst profile export`, `jst profile verify`).
- [`jst doctor`, `jst check` and `jst setup`](docs/guide/install.md#check-the-machine): is the
  machine and the project healthy, and the repairs, Claude Code's sandbox included; `jst patterns`
  names the patterns of a `jackstay.json` that are not RE2.
- [An atomic, versioned install](docs/guide/install.md): `jst install` makes a whole version live
  in one rename and `jst uninstall` removes it; on macOS a signed and notarised binary, Linux too.
- It works from any shell, with or without an agent.

## Read on

- [Start in five minutes](docs/guide/getting-started.md): install, adopt, a counted test run, a
  guard check.
- [Install](docs/guide/install.md): read the script first, other ways, update, remove.
- [The guide](docs/guide/README.md): every task, one page each.
- [Changelog](CHANGELOG.md): what changed in each release, and how to upgrade.
- [Security notes](SECURITY.md): what the guard does and does not protect, and how to report a
  vulnerability.
- [Contributing](CONTRIBUTING.md), the [design](docs/design/implementation.md) and the
  [decisions](docs/decisions/README.md).

jackstay is distributed under the [Apache License 2.0](LICENSE). Licences of the modules it uses:
[docs/licences.md](docs/licences.md).
