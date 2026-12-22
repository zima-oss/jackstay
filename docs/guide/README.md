# The jackstay guide

The guide follows the order work happens in a repository: install `jst`, adopt one project, then
use the commands each day. `jst help` lists the commands on your machine, and
`jst <command> --help` gives each one's flags, an example and its exit codes.

## Start

Install `jst` and bring one project under it.

- [Getting started](getting-started.md): from install to an adopted project, a counted test run
  and a guard check, in five minutes.
- [Install](install.md): the release script, an archive, a source build, `jst setup`, updates and
  removal.
- [Adopting a project](adopt.md): the files jackstay writes, profiles and safe upgrades.

## Daily work

The commands an agent or a person runs while changing code. A change is tested, counted and
reviewed, and lands once its required checks pass; the evidence covers the whole process, and work
is not lost.

- [Tests](tests.md): any command as the runner, counted from structured reports (JUnit, Xcode
  xcresult, Go, Jest, VSTest TRX, SwiftPM); scopes, clean-copy runs of a commit, the gate as a
  graph run the same way in CI, focused reruns (`--failed`, `--filter`), a declared run
  environment, the machine's load on each run, receipts, the lock (opt-in, per machine or per
  repository) and `jst baseline`.
- [Maven Surefire](maven-surefire.md): judging separate XML reports.
- [Reviews](review.md): cold reviews by Codex or Claude Code in recorded rounds, on a read-only
  snapshot, with severities, and the check that a change is reviewed and clear.
- [What jackstay did](observability.md): the journal of every command, guard decision, test run,
  wait and land as OpenTelemetry spans, read with `jst log` and `jst stats` (flaky tests among its
  reports, `jst stats saved` what the cache saved); `jst owner` for what you said in a session.
- [Numbers, records and cards](records.md): changes tied to tasks: `Card:` lines checked in CI,
  `jst cards`, numbers from one counter, numbered records and the tree's rules.
- [Changelogs and releases](releases.md): entries, preparation, the release pull request,
  publication, yanks, overrides and notes for Markdown, text, TestFlight and Sparkle.
- [Branches and GitHub](branches-and-github.md): branches and worktrees, batches of slices, CI checks,
  landing a change with `jst land` once its checks are confirmed, when it stops for a person, tidying up.
- [The test cache and restartable gates](test-cache.md): once you opt in, a gate can reuse a
  pass on the same inputs instead of running it again; skipped nodes, `cache: false`,
  `toolchain`, a scope's own `inputs`, `refs` and `merge_bases`, setup steps, why a node missed,
  `jst cache`, and the run-state folder for a script.
- [Background processes and waiting](background.md): deadlines with `jst bg`, `jst procs`, and
  `jst wait` for a process, a file, a line or quiet.
- [The guard, discard and trash](guard.md): keeping work: commands that would destroy uncommitted
  edits, branches or folders are refused, hints that name the jst command for a raw one, a
  project's own rules and levels, each deletion logged,
  and copies kept with `trash.keep` (experimental).
- [A Homebrew tap formula](homebrew-tap.md): for maintainers of another install channel.

## Working with several agents

Several sessions in one repository, or several repositories at once.

- [`jst status`](status.md): what is going on in this repository, or one row per repository.
- [Compaction briefs](context-brief.md): a task note restored after a compaction.
- [Session chat](session-chat.md): opt-in; parallel local agents talking through MCP, with
  Claude Code doorbells.
- [The MCP server](mcp-server.md): `jst mcp`, jackstay's commands as MCP tools for an agent; long
  runs read back by id, and the person's merge as its own operation.
- [Claude Code](claude-code.md): the guard hook, the sandbox and the reviewer.
- [Codex](codex.md): the reviewer and the guard hook.

## Configuration

[Configuration](configuration.md): `jackstay.json`, its sections, and profiles for many projects.

## Reference

[Commands and configuration](../reference/README.md): every flag, exit code and key, generated
from the code.

## Upgrading

[Upgrading from 0.5.x](upgrading.md): the machine first, then each project in two stages.

## Contributing

- [Contributing](../../CONTRIBUTING.md): building, testing and proposing a change.
- [How the documentation is written](../STYLE.md): the rules every page and help text follows.
- The [design](../design/implementation.md) says how each command works and why;
  [decision records](../decisions/README.md) say what was decided; the
  [backlog](../roadmap/backlog.md) groups the open issues.

## Terms used here

A **project** is a Git repository whose root has a `jackstay.json`. **jackstay home** is the local
state folder, `~/.jackstay`; set `JACKSTAY_HOME` to an absolute path to move it. A **session** is
one agent conversation. The **owner** is the person who directs the work and settles what a tool
cannot decide.
