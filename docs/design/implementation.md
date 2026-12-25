# jackstay: the current specification

jackstay (`jst`) is one Go binary that keeps a repository worked on by coding agents safe and
measured. Rulings that shape the whole: [W-036](../decisions/W-036-go-native-not-python-mimicry.md),
[W-040](../decisions/W-040-python-frozen-tests-by-change-readable-names.md),
[W-020](../decisions/W-020-version-tags.md), [W-013](../decisions/W-013-quality-testing-declarative.md),
[W-017](../decisions/W-017-review-fixes-and-threat-model.md).

## 0. This spec and the feature specs

This file is the map: the layout, the command table, the state, and the contracts of every command
that has no spec of its own. Each feature designed apart has one spec, and this file links to it
rather than repeating it. A command's flags and exit statuses are in its `--help`
(`internal/cli/testdata/help.txt`); a synopsis here names only what the contract needs.

| spec | what it holds |
|---|---|
| [guard.md](guard.md) | the guard hook (`jst guard`, `jst-guard`), its rules and `jst trash` |
| [discard-and-clean-gate.md](discard-and-clean-gate.md) | `jst discard`, the guard's advice, `jst test --commit`, the `guard.rules` settings |
| [testing.md](testing.md) | `jst test <scope>`, `list`, `plan`, `last`, the judges and the gate |
| [testing-compatibility.md](testing-compatibility.md), [testing-multirunner-proposal.md](testing-multirunner-proposal.md), [swift-structured-pilot.md](swift-structured-pilot.md) | the verdict baseline, the structured-evidence proposal and its Swift pilot |
| [review.md](review.md) | `jst review` |
| [release.md](release.md) | `jst release`, `jst changes` in a project with releases, `jst lint pr`'s release checks |
| [adopt.md](adopt.md) | `jst adopt`, profiles and the generated AGENTS block |
| [observability.md](observability.md) | the journal, `jst log`, `jst stats` |
| [land.md](land.md) | `jst land`, the hosting adapter, and where tests run: the scope graph, `jst test changed`, `uncovered`, `ci` (section 7) |
| [chat.md](chat.md) | the agent chat: `jst chat`, `jst hook claude` |
| [context-brief.md](context-brief.md) | `jst brief` |

When the code and a spec disagree, one of them is wrong and is fixed in the same change; neither
is history.

## 1. Layout: one module, one binary

```
go.mod             module github.com/zima-oss/jackstay (go 1.27.0; the toolchain line pins go1.27.5)
cmd/jst/main.go    the binary `jst`; imports every command's package, which registers itself
cmd/jst-licences   a release helper: goreleaser runs it with `go run` (section 6); not installed
cmd/jst-release-notes  a release helper: release.yml runs it with `go run` (section 6); not installed
cmd/jst-sitelinks  a docs helper: `just docs` runs it with `go run` on the built site (section 6); not installed
internal/<package> one package per command or concern (below)
bin/jst            runs the checkout's own build (.build/jst); projects use the installed copy
tests/go.sh        the `go` recipe: vet, every test with -race, a build
justfile           the checks (section 10)
.goreleaser.yaml   the release build (section 6)
install.sh         the quick install: a release for this machine, checked, then `jst install` (section 6)
site/              the documentation site, built with Hugo from docs/ (section 6)
.github/workflows/gate.yml   the gate on GitHub's runners (section 10)
.github/workflows/release.yml, pages.yml   publishing a release, publishing the site (section 6)
```

One binary answers as `jst`, `jackstay` and `jst-guard` (argv[0] makes it `jst guard`), links in
the installed folder (section 7.1).

| packages | commands and roles | spec |
|---|---|---|
| `adopt` | `jst adopt` | [adopt.md](adopt.md) |
| `guard`, `trash`, `discard`, `cleancopy`, `pinned` | `jst guard` (`latency`: its timing test), `jst trash`, `jst discard`, the clean copy of `jst test --commit` and what it shares with review's pinned trees | [guard.md](guard.md), [discard-and-clean-gate.md](discard-and-clean-gate.md) |
| `testing`, `judge` | `jst test <scope>`, `list`, `plan`; the judges | [testing.md](testing.md) |
| `receipts`, `baseline` | `jst test -- COMMAND`, `jst test last`, `jst receipts`, `jst baseline` | section 9 |
| `review` | `jst review` | [review.md](review.md) |
| `release`, `changes`, `lint`, `delivery` | `jst release`, `jst changes`, `jst lint pr`/`tree`; `delivery`: versioned local checkpoints of `collect` and adoption | [release.md](release.md), section 4 |
| `cards`, `cardbinding`, `landed`, `stage`, `ids`, `series`, `records` | the `Card:` rules (shared with the guard), a branch's bound cards (`<git common dir>/jackstay/bindings`), `jst cards`, `jst lint range`, the board of cards (`jst stage show`, `jst cards next`, `jst cards show`), `jst id`, numbered series, `jst new`, `jst view` | sections 4, 8.5 |
| `config`, `check`, `patterns`, `project`, `strictjson` | `jackstay.json` read strictly against one table; `jst check`; `jst patterns`; the project a command runs in; the strict reader of jackstay's JSON | section 3 |
| `homedir`, `expected` | `~/.jackstay` and its folders, one log line per write; the expected-projects list | sections 3.1, 7.7 |
| `supervise`, `proctree`, `procs`, `wait`, `flock`, `lock` | starting and stopping processes; `jst bg`, `jst procs`, `jst wait`; the machine-wide lock, `jst lock` | section 5 |
| `install`, `layout`, `prove`, `doctor`, `version` | `jst install`, `jst uninstall`, the prefix's layout, the probes, `jst doctor`; the version constant and build commit | section 7 |
| `land`, `hosting` | `jst land`; the host interface it asks | [land.md](land.md) |
| `sandbox` | what Claude Code's sandbox may write for jst: the grants, the evidence, the three settings files read as one, the change `jst setup` makes (read by `doctor`, `adopt` and `branch`) | sections 3.1, 7.7 |
| `status` | `jst status`: the one read-only overview, reading other packages through their public read functions | [W-090](../decisions/W-090-the-shape-of-0-6-0.md#overview) |
| `sessionchat`, `chatevent` | `jst chat`, `jst hook claude`; jackstay's own events published into the chat | [chat.md](chat.md) |
| `contextbrief` | `jst brief` | [context-brief.md](context-brief.md) |
| `choices` | the questions `jst setup` and `jst adopt` both put to a person (reviewer, chat) | [adopt.md](adopt.md) |
| `durable`, `testreport` | whole-or-nothing writes of small state files under a bounded lock; structured test reports carried from a run | sections 10, 9 |
| `gh`, `githubapi`, `remote`, `branch`, `tidy`, `owner` | `jst checks` and the GitHub adapter of `jst land`; the one GitHub client (`githubfake` for tests); the remote and default branch; `jst start`, `jst sync`, `jst batch`, `jst tidy`, `jst owner` | section 8 |
| `gitcli` | the one adapter that runs git: a deadline, a stated environment, typed errors | section 5.2 |
| `telemetry`, `logs`, `stats` | the journal, `jst log`, `jst stats` | [observability.md](observability.md) |
| `cli` | the command table, `jst help`, `--help`, `jst version` | section 2 |
| `licences`, `releasenotes`, `sitelinks`, `installscript`, `docs`, `testrepo` | release licence files; a release's description on GitHub; the site's link check; tests of `install.sh` and of the documents; test repositories | sections 6, 10 |

- **Every command** is a package under `internal/` that registers itself in the table (section 2);
  `cmd/jst/main.go` imports it for that alone. A new `jackstay.json` key goes into
  `internal/config` with the command that reads it.
- **A new hook** is a command, never another argv[0] alias: the projects' settings name
  `jst-guard`.
- Standard library first; a well-kept library where it does a job better (`mvdan.cc/sh/v3`,
  `go-github`, OpenTelemetry's Go SDK). No package imitates another language's runtime
  ([W-036](../decisions/W-036-go-native-not-python-mimicry.md)).
- **Names say what they hold**
  ([W-040](../decisions/W-040-python-frozen-tests-by-change-readable-names.md)): no single-letter or
  cryptic identifier outside tests; golangci-lint's `varnamelen` enforces it.
- Only `internal/supervise` and `internal/gitcli` start, wait for or signal a process.
- **git itself, not Apple's stub.** On a Mac `/usr/bin/git` is xcrun, which looks the real git up at
  every start. Where `git` on PATH is that stub, `gitcli` starts `usr/bin/git` of the active
  developer folder: `DEVELOPER_DIR` when set (a folder or an `Xcode.app`), else what
  `/var/select/developer_dir` or `/var/db/xcode_select_link` names, else Xcode's folder in
  `/Applications`, else `/Library/Developer/CommandLineTools`. Any other git on PATH is run as it
  is, and so is the stub when no git is found there. It is the same git with the same configuration;
  its hooks and helpers only miss what xcrun sets for compilers and man (`SDKROOT`, `CPATH`,
  `LIBRARY_PATH`, `MANPATH`), as with any git that is not Apple's. Apple's compilers in `/usr/bin`
  are stubs too and set them again.
- `CGO_ENABLED=0`: one static file per platform. macOS and Linux are supported
  ([W-069](../decisions/W-069-jackstay-supports-linux.md)); `*_darwin.go` files in
  `gitcli`, `procs`, `receipts`, `supervise`, `telemetry` and `testing` have Linux variants beside
  them.

## 2. The command table

`jst ARGS…` looks up `ARGS[0] ARGS[1]` where a command has two words (`lint pr`), else `ARGS[0]`,
in one table each package fills in its `init` (`cli.Register`); the longer entry wins, and two
entries of one name are a programming error. A command not in the table is named with the usage on
standard error, exit 2. `jst` alone prints the usage with exit 2, `jst help` with exit 0.
`jackstay` is the same; `jst-guard ARGS…` is `jst guard ARGS…`.

Help is the table's: `jst help` lists every command with its summary, and `--help` answers before
a command runs ([adopt.md](adopt.md) section 9; every command's text is the golden file
`internal/cli/testdata/help.txt`). `jst version` prints `jackstay <version> (<commit>)`.

Every command runs inside its span ([observability.md](observability.md)): begun before it runs,
ended with its exit status; a panic is recorded with its stack and then goes on.

The guard's hook answers exit 0 and fails open on its own errors ([guard.md](guard.md) section 7).

Each command's spec is named in its package's row of section 1 (all under `internal/`).

## 3. State and the project file

### 3.1 The user-level folder: `~/.jackstay`

State lives in `~/.jackstay`, found from the account's home in the password database, not `HOME`
([W-008](../decisions/W-008-state-in-dot-jackstay.md)). `JACKSTAY_HOME`, an absolute path, replaces
it. `~/x` in a setting is expanded from the account's home too. Shared state is under `.all`; a
project's is under its **marker name**: small letters, digits, `_`, `-` and a non-leading `.` stay;
a capital is `^` and the small letter (`WebApp` is `^web^app`, since macOS's disk ignores case);
every other character is `%XX` of its UTF-8 bytes; an empty name is `unknown`.

    .all/runs.jsonl                         the run record: every start and end of a `jst test` run, reuses, would-be reuses (section 9)
    .all/runs.1.jsonl                       the run record before it (section 9.5)
    .all/heavy-suite.lock                   the machine-wide lock (section 5.4)
    .all/heavy-suite.lock.holder            who holds it
    .all/heavy-suite.lock.queue/            who waits, one ticket each
    .all/expected-projects                  the list `jst doctor` checks (section 7)
    .all/codesign-identity                  the signing identity `jst install` uses (section 7)
    .all/procs/<id>.json, <id>.stop, sessions/   what `jst bg` supervises (section 5.1)
    .all/reviews/                           `jst review`'s shared state (review.md)
    .all/chat/                              the agent chat's store and its pusher (chat.md section 7)
    .all/context-brief/                     `jst brief`'s briefs (context-brief.md)
    .all/delivery/                          versioned checkpoints of adoption (section 1); `jst changes collect`
                                            keeps its own in the repository's Git folder (`jackstay-changes.json`)
    .all/setup.json                         the answers `jst setup` keeps for adopt to offer first (adopt.md)
    .all/telemetry/                         the journal of calls with no project (observability.md)
    .all/outputs/, .all/clean-copies/       a project's, of runs outside any project
    .trash/                                 `jst trash` (guard.md section 10)
    <project>/receipts/<key>.json           receipts (section 9)
    <project>/receipts/<key>.failed.<when>-<process>   a failure of that key, one file each
    <project>/outputs/<run_id>.log          the output of the newest runs (section 9)
    <project>/durations.jsonl               per-class durations (testing.md section 4)
    <project>/clean-copies/                 copies `--commit` makes (discard-and-clean-gate.md)
    <project>/guard-seen                    touched by every hook call from a session; names the checkout (guard.md)
    <project>/ids/<series>.jsonl            the number counters (`jst id`)
    <project>/reviews/                      `jst review`'s rounds (review.md)
    <project>/telemetry/                    the project's journal (observability.md)

A log line is one JSON object appended in one write, so processes never mix lines; a log that
cannot be written never fails its tool, except `jst test`, which checks its evidence first.
`jst setup`, run in a project, lets Claude Code's sandbox write only what jst writes there from a
sandboxed command (`sandbox.Scope.Grants`: the journals, the heavy-suite lock with its queue and
holder note, `procs`, `chat`, `session-chat`, `context-brief`, the project's `ids` and `clones`, the
trash, the clone folder), in the main checkout's `.claude/settings.local.json`. Evidence (receipts and
failure notes, review rounds, the run log, the delivery record, the expected
projects) stays read-only there, so a sandboxed agent cannot forge a pass (#59): `jst test` and
`jst review` run outside it. Before running, `jst test` appends-opens the run log, makes and removes
a file in the project's receipts (`receipts.UnwritableEvidence`) and removes
the receipt it replaces; when one fails it runs nothing. Outside the sandbox every session
of the account may write here, so receipts and the run record can be forged: a known limit,
not a boundary (guard.md).

### 3.2 The project file: `jackstay.json`

A project's settings are `jackstay.json` at its root, committed. A command uses the nearest one at
or above its folder; anything of that name stops the search (a folder, a broken link), so a project
above never stands in for one whose file cannot be read.

The file is read strictly: one JSON object, no key twice in one object, every number finite.
`"jackstay_schema"` is required, 1 to 6. The sections `cards`, `ids`, `records`, `changes`,
`procs`, `release`, `github`, `review` and `adopt` need 2. The sections and keys a jackstay before
0.6.0 does not know (`config.Stage3Sections`, `config.Schema3Keys`) need 3, and the keys and values
a jackstay before 0.7.0 refuses (`config.Schema4Keys`: new keys of `lock`, of a test scope or step,
`"kind": "setup"`, `{files}` in a scope's `run` and the newer guard rule ids in `guard.rules`)
need 4. `extends`, `paths` and `worktrees` (`config.Stage5Sections`) need 5, which also refuses
`guard.regenerable` (its names go in `paths.classes` as `"disposable"`). The keys of 0.8.0
(`config.Schema6Keys`) need 6. A file for a later jackstay is refused with the advice to upgrade, never half-read.
`project`, a non-empty string, names the project. Without it the name is the main checkout's
folder name, else the folder's own. Inside a clean copy that `--commit` made, the copy's marker
names the project ([discard-and-clean-gate.md](discard-and-clean-gate.md) section 3).

Every section is optional. Keys, types and defaults are one table, `config.Table` in
`internal/config`; a new key goes into it with the command that reads it.

**`extends` (schema 5).** The file may be laid over presets jackstay ships
(`jackstay:GROUP/NAME@N`, JSON files embedded from `internal/config/presets/`) and local files
(paths relative to the file that names them, inside the folder of `jackstay.json`, which may
extend in turn). `config.Resolve` applies them in order, then the file itself, as tsconfig does:
objects merge key by key (an empty one keeps what it lays over), lists and scalars replace.
`$schema`, `jackstay_schema`, `project` and `extends` are never taken from an extended
file. An unknown preset, a missing or malformed file, an unknown key in one, or a cycle makes the
whole file unusable. Extended files are read through a `config.FileReader`: the disk
(`config.Load`, `config.ReadResolved`), or the same commit (`jst land`'s policy and base file,
`jst lint`'s judged tree, `jst test --commit`'s committed configuration, `jst release`'s
`ConfigAt`), so no command reads a layer alone. The origin of each leaf (`config.Origins`) is what `jst check --effective --origins` prints. A numbered
preset never changes once released: a change ships as `@N+1`. Presets hold only `paths`.

**Folder classes (`paths.classes`, schema 5).** An object from path entry to class, so that
presets merge entry by entry: `disposable` is deleted without a word; `salvage` is moved to the
trash before a worktree is removed; `keep` keeps the worktree and names the entry. A path's
class is the first with an entry that covers it, in the order disposable, keep, salvage; in a file of
schema 4 or below a disposable name comes last, so that every path keeps the class it had there. An entry without `/` is a name matched at any depth; one with `/` is a glob from the project's
root (`*`, `?` within a part, `**` for whole parts) and covers what is below what it matches
(`config.MatchPath`; `config.PathClasses.Class`). The check refuses a malformed glob, one that
would cover nearly everything, a disposable one that can match an `.env` file at any depth, and a
keep or salvage entry whose text a disposable one covers, since it never applies. A file of schema 4 or below
has the classes of `jackstay:legacy@1`, the lists held in code before schema 5 (the guard's
regenerable names, the test cache's regenerable and agent folders, tidy's runtime names and
paths), plus its `guard.regenerable`. No consumer holds a list of its own: the guard (guard.md
section 0), `jst tidy` (section 8.4) and the test cache's clean check (land.md section 7.3) read
`config.Config.PathClasses`.

| section | read by | specified in |
|---|---|---|
| `guard` | the guard; `regenerable` (schema 4 and below) through `config.Config.PathClasses` | guard.md; `rules`: discard-and-clean-gate.md section 9 |
| `lock` | `jst lock`, `jst test` | section 5.4 |
| `receipts` | `jst test`, `jst receipts` | section 9 |
| `test` | `jst test <scope>`, `list`, `plan` | testing.md |
| `baseline` | `jst baseline` | section 9.6 |
| `github` | `jst checks`, `jst land`, `jst tidy`, `jst sync`, `jst start`, `jst lint pr`, `jst release` | section 8.1 |
| `land` | `jst land` | land.md section 1 |
| `procs` | `jst bg` | section 5.1 |
| `trash` | `jst trash` | guard.md section 10 |
| `cards`, `ids`, `records`, `changes` | `jst lint`, `jst id`, `jst new`, `jst changes`, the guard's push rule | section 4 |
| `release` | `jst release` | release.md |
| `review` | `jst review` | review.md |
| `adopt` | `jst adopt` | adopt.md |
| `telemetry` | the journal | observability.md section 10 |
| `extends` | every command, through `config.Load` | this section |
| `paths`, `worktrees` | not read yet: the guard, `jst tidy`, the test cache and `jst start` move to them | this section |

**Checked in two passes.** First every key against the table: an unknown key (the allowed keys
named), a wrong type, a pattern that does not compile. Then each section's meaning, as its spec
states it. The meaning checks this file owns:

- `receipts`: a `commands` entry needs exactly one of `argv` and `argv_prefix`, naming a word.
  `"reuse": true` needs `argv`, an `evidence` pattern, and `receipts.env` and `receipts.toolchain`
  written out (an empty list counts). An `evidence` pattern needs a group.
- `lock`: an `also_hold` entry needs `path` (absolute or `~/…`) and `held_env` (a variable's name).
- `baseline`: `kinds` names are unique; `merge_unit` is `pr` or `commit`.
- `guard`: a `regenerable` entry may not mean everything (`*`, `**`, `.`, `..`, `/`, `*/*`,
  `**/*`).

**A section is usable or not on its own.** A problem never lets a section be half-read, so a
misspelt safety setting is never silently off. A broken section stops only the commands that read
it; the file's own keys (`jackstay_schema`, `project`, an unknown section) stop every command.
`jst test -- …` reads `lock` and `receipts`, so a broken `test` section stops `jst test <scope>`
and not it. On a broken section the guard applies its built-in rules and says so; `jst lock` and
`jst test` exit 2 and run nothing (`not-started`); `jst tidy` notes it and skips GitHub or
classes with `jackstay:legacy@1`'s.

Without a `jackstay.json` the guard applies its built-in rules, `jst lock` and `jst test` name the
project after the main checkout's folder, and `jst test -- COMMAND` only records: no lock, no key,
and a run that ends 0 is `exited-0`, never `passed` (section 9).

**Patterns are RE2**, Go's dialect ([W-036](../decisions/W-036-go-native-not-python-mimicry.md)):
no lookaround, no backreferences.

`jst check [DIR]` judges every section and the rules other packages own (`review`, `test`,
release); exit 0 usable, 2 naming every problem or no file. It also warns about a scope or step
with no timeout, and a step over a 60 s median before one under 10 s. `jst patterns [DIR...]` lists
each pattern RE2 does not take; exit 0 none, 1 some, 2 a file missing or not JSON.

## 4. Git and files: `jst cards`, `jst lint`, `jst id`, `jst new`, `jst view`, `jst changes`, `jst check`

These commands read the repository on every call and keep almost nothing of their own: what a
change was for is read from commit messages; numbers and records are files and file names
([W-004](../decisions/W-004-stage-0-and-ground-rules.md),
[W-009](../decisions/W-009-stage-1-scope-history-and-remote.md)). How to use them is the
[records guide](../guide/records.md). Their sections, with the example in that guide:

- `cards`: `dir`, `id`, `unit` and `since` are required. `unit` is `pr` or `commit`; `since` is a
  `YYYY-MM-DD` date; `id` is RE2 without inline flags (it is used inside larger patterns);
  `first_new` matches `id` and ends in its number.
- `ids.<S>`: `S` is letters and digits starting with a letter. `files` holds `{n}` exactly once,
  in the file's name (no `{n}` or glob in the folder), inside the repository. `width` is 1 to 9.
- `records.<S>`: needs an `ids.<S>` entry whose `files` is `<dir>/<S>-{n}-*.md`, and `dir` and
  `template`.
- `changes`: `dir`, `into` and `heading` (with `{version}`) are required; `newest` is `first` or
  `last`.
- `procs.default_minutes` is not above `procs.max_minutes`.

Paths are written from the repository's root and stay inside it. A **commit** is new when its date
is on or after `cards.since`; a **card** is new from `cards.first_new` on. Neither mark is read
from git, so no rewrite moves them.

### 4.1 The `Card:` line: the convention, `jst cards`, `jst lint`

A card names its work by a line in the change's message, not by commit hashes in its front matter:
a squash merge's hash exists only after the merge.

#### The convention

A change that reaches `cards.branch` names its cards on lines of their own, from the first column:

    Card: T-140
    Card: T-140, T-141
    Card: T-140 (closes)
    Card: docs/work/tasks/T-140-empty-state.md
    Card: none (handoff after the release)

The grammar:

    CardLine := "Card: " ( Items | "none (" REASON ")" ) [ "." ]
    Items    := Item { "," Item }
    Item     := Card [ " (closes)" ]
    Card     := ID | "`" ID "`" | PATH-in-cards.dir | "`" PATH "`"

- With `unit: "pr"` the lines are in the pull request's description (a squash merge carries it);
  with `unit: "commit"`, in each commit's message.
- A card is its ID or its file's path in `cards.dir` (the ID starts the name, then `-` or `.`; the
  file ends in `.md`). Items are comma-separated, lines add up, an ID twice counts once; backquotes
  and a trailing full stop are allowed. Each ID matches `cards.id` and has a file directly in
  `cards.dir` in the tree judged; another project's card is `Card: none (<project> <ID>)`.
- `none` needs a non-empty reason in brackets and stands alone. Line ends are normalised first.
- A bare item says the change is work for the card, not that it is finished. `ID (closes)` says the
  change finishes it; a card written bare on one line and `(closes)` on another is closed. Any
  other bracket word after a card is `card-line-unreadable`. `state` stays in the card, written by
  hand: the change that closes a card sets its `state` to `done` or `verified` in the same change.
  A new card keeps `"commits": []`.

**Every line that starts with `Card: ` is read, not git's trailers**: GitHub appends
`Co-authored-by:` after the description, and git then no longer reads `Card:` as a trailer. A line
of prose that starts so is refused unless it parses. The rules are one package, `internal/cards`,
shared by `jst lint`, `jst cards`, `jst land` and the guard's push rule. Rule ids:
`card-line-missing`, `card-line-unreadable`, `card-none-reason`, `card-unknown`,
`card-closes-open` (a `(closes)` card whose file in the tree judged does not say `done` or
`verified`; the guard parses the lines only, so it does not apply it), and `card-line-incomplete`
(below).

**The description carries the commits' lines.** Where `cards.unit` is `pr` the description is what
lands, so it must carry every card any commit of `merge-base(base, head)..head` names on a Card
line, `ID (closes)` for every card a commit closes, and every `Batch-member: BRANCH@SHA` line a
commit carries (column one). One that lacks any is `card-line-incomplete`, refused by `jst land`
and `jst lint pr` with each missing item, the commit that brought it, and the full lines to paste.
`jst lint pr` judges it only when base and head are the pull request's (an event, `--pr`, or
`--body-file` with both `--base` and `--head`); `--body-file` alone gives a note instead.

What the base has landed since a commit left it is not asked for: after a lower stacked branch is
squash-merged its commits stay in `base..head` of the upper one, and the squash carries their lines.
Each card, `(closes)` and `Batch-member:` line of a commit C is let off when a first-parent commit of
the base that C does not have (`C..base`) carries it, a `(closes)` only when that landing closes the card too
(`cards.Rules.Unlanded`, one judgement for `jst land` and `jst lint pr`, made only when a line would
otherwise be refused). A landing that a later commit reverts gives nothing, matched as `jst cards`
matches a revert (`cards.Reverts`), nor does a commit that itself reverts something. In a shallow
clone, or without a merge base, everything is asked for. The rule reads lines, not files, so it has a
limit: when other work of the same card lands while a branch is open, that branch's description may
leave the card out and is not refused. `jst land` still writes the commits' cards into the
descriptions it builds.

#### `jst cards`: what landed, read from history

`jst cards` shows each card's state and what landed; `--check` shows the disagreements below (exit
1 on one); `--stage S` keeps, in either, only the cards whose file says `"stage": "S"`; `--stale` lists `commits` hashes not on the branch (`--commit-map` adds new hashes). It
edits no card. History is `cards.branch` (default `main`; the remote-tracking copy unless the local
one is ahead; `--ref` overrides), first parents for `pr`, every non-merge commit for `commit`,
dated by **author date**.

"Landed" for a card is every such commit whose `Card:` line names it, joined with the snapshots in
`cards.snapshots` (section 4.4). An entry gives the date, author, subject, pull-request number (a
`(#N)` ending the subject) and current hash; the hash is printed, never stored. A commit before
`since` is read loosely: every ID found on its `Card:` line counts; without a line, an ID in its
subject is reported apart as `named in the subject`. An entry whose line wrote the card
`(closes)` is a closing landing (`"closes": true`).

A closing landing is cancelled by any commit of the history whose message has `This reverts commit
H` (H the closing commit, full or a prefix of at least 7 characters; what `git revert` writes) or
`Reverts OWNER/REPO#N` (N the pull request the closing commit's subject ends with; what GitHub's
revert button writes). It is matched by hash or number, not by position. `jst land` keeps these
lines when it builds a description from more than one commit.

| `--check` kind | Disagreement |
|---|---|
| `no-card-line` | a commit on or after `since` with no `Card:` line |
| `unreadable-card-line` | a commit on or after `since` whose line does not parse, or mixes `none` with a card |
| `no-card-file` | a `Card:` line naming an ID with no card file |
| `closed-with-nothing-landed` | a new card `done` or `verified` with nothing landed |
| `ready-with-work-landed` | a card `ready` with something landed |
| `hashes-in-a-new-card` | a new card with anything in `commits` |
| `open-after-closing-landing` | a card `active`, `blocked` or `dropped` with a closing landing not cancelled |

Written state against history ("new" is from `first_new` on):

| written \ history | no landing | landings, none closing | a closing landing (not cancelled) |
|---|---|---|---|
| ready | — | `ready-with-work-landed` | `ready-with-work-landed` |
| active, blocked, dropped | — | — | `open-after-closing-landing` |
| done, verified | new: `closed-with-nothing-landed` | — | — |

#### `jst lint`: the check

`jst lint pr` judges a pull request's description and its tree; `jst lint range A..B` judges every
commit in the range; `jst lint tree` applies the tree's rules only. Flags: `jst lint pr --help`.

**Rules for the lines** (`pr`, `range`): at least one `Card:` line; each parses; every ID has a card
file in the tree judged; `none` has a reason and stands alone; a `(closes)` card's file in the tree
judged says `done` or `verified` (`card-closes-open`; `lint range` applies it only where
`cards.unit` is `commit`, on each commit's own tree, where the card's file must also exist). No description is `card-line-missing`.

**Rules for the tree** (`tree`, and part of `pr`):

| Rule | What it refuses |
|---|---|
| `duplicate-number` | two files of one series with one number, counted as `jst id` counts (section 4.2), or a number too large to count; a suffix id (below) is a duplicate only of the same id |
| `new-card-commits` | a new card whose `commits` is not an empty list |
| `card-depends-unknown` | a `depends_on` that is not a list of card IDs with files |
| `card-depends-cycle` | cards whose `depends_on` go round in a cycle (a card on itself included), named once |
| `card-blocked-shape` | a `blocked_on` of another shape (below), or a new card `blocked` without one |
| `card-decides-unknown-series` | a `decides` that is not `<S>-<n>` of a series in `ids` |
| `card-dropped-without-decision` | a `dropped_by` that is not `<S>-<n>` of a series in `ids` with a record file in the tree (named as `ids.<S>.files` says; a backup is not one), or a new card `dropped` without one |
| `card-stage-shape` | a `stage` that is not a non-empty string |
| `snapshot-changed`, `snapshot-deleted` | a snapshot file that differs from, or is gone since, the commit that first added it |
| `record-out-of-place` | a record file (`<S>-<n>[-…].md`) outside its series' `dir` |
| `frozen-ledger-row` | a row of a series' `before` file naming a number at or above the lowest record file the series ever had |

**A card's fields.** Besides `state` and `commits`, a card's front matter may carry these; each rule
above fires only where its field, or the state that needs it, is written, and the state rules only
on a new card:

| field | shape |
|---|---|
| `depends_on` | `["ID", …]`: cards that come first |
| `blocked_on` | exactly one of `"owner": QUESTION` (with `"options": [ANSWER, …]` if the question has them), `"card": ID`, `"external": URL` (http or https); `"since": "YYYY-MM-DD"`; optional `"was": STATE`, the state before |
| `decides` | `<S>-<n>`: the record of series `S` (in `ids`) this card decides; the record may not exist yet |
| `dropped_by` | `<S>-<n>`: the record that dropped the card, a file of series `S` in the tree |
| `stage` | a string: the stage the card belongs to; `jst cards --stage S` lists its cards |
| `from_review` | `{"task", "round", "finding"}`: the review finding the card was made from; written by `jst cards new --from-review`, which takes the number from `cards.series` and the file from `cards.template` (schema 6, no default; unset → exit 2) |

**Suffix ids.** A card split from another takes its id and one lower-case letter (`APP-170a` from
`APP-170`), when `cards.id` allows it: it counts as its number for `first_new`, and it is no
duplicate of the card it was split from (only a file that `cards.id` reads as such an id; another
series' file with a letter after its number is still a duplicate).

An empty `cards.dir` is exit 2. Tree rules follow the judged tree's `jackstay.json`; line rules and
exemptions follow the base's, so a pull request cannot loosen its check. A head in
`cards.exempt_branches` gets the tree rules only. The release rules and `jst lint pr`'s inputs are
[release.md](release.md) section 7. `lint range` judges commits by **committer date** against
`since` and reads which cards exist at the tip; apart from `card-closes-open` it ignores `unit` (a
`pr` project checks descriptions instead).

Exit: 0 fine; 1 a rule broken, each named with its rule id and line or path (for `pr`, also a head
that does not merge cleanly with its base); 2 the request or `jackstay.json` is unusable; 5 an event
file or a `git log` record of an unexpected shape.

#### Where the check runs

- **On the pull-request runner**: the `card-line` workflow `jst adopt` writes
  ([adopt.md](adopt.md)). It listens for `opened`, `reopened`, `synchronize`, `ready_for_review`
  **and `edited`**, checks out the merge with the base, downloads the pinned release with its
  checksums, and runs `jst lint pr --event "$GITHUB_EVENT_PATH"`. It runs only for branches of the
  same repository.
- **Before a merge, locally**: `jst land`, where the base's `cards.unit` is `pr`, judges the
  description exactly as it sends it for the merge commit's message, against the files of the
  in-memory merge (`git merge-tree`) of the head with the base commit it judged, by the base's
  `cards` section, and, where the base has `changes`, its changelog rule (D1: an entry or a
  `Changes: none (reason)` line); the recheck before the merge stops if the description changes.
  The tree's rules are the `card-line` workflow's, a required check (W-092): no local gate on the
  tree.
- **When `jst land` opens the pull request**: `--card ID` (repeatable; `--card none --reason TEXT`)
  adds the line to the description it writes; `--closes` writes those cards `ID (closes)`, and
  each card's file in the merge must then say `done` or `verified`. Where the base asks for the line, it opens no pull
  request whose description it cannot judge first (no `--card` and no `--body-file`) or whose
  description fails the rules on the merge with the base's tip; it stops before the push. `--card`
  for a pull request that is open already is refused. A base whose Card line is in the
  description refuses `land.method: rebase`, which lands no description.
- **Before a push to the branch itself**: the guard's `cards-push` and
  `card-push-unreadable-config` rules ([guard.md](guard.md) section 5). A project that pushes to
  its branch runs `jst lint range origin/main..HEAD` and `jst lint tree` in its gate.

**Limits.** A wrong card passes (`Card: T-140` on work for T-141). A merge the check did not gate
(an unprotected branch, a merge with its own message, a push from outside a session) is not
stopped; `jst cards --check` lists it afterwards. A local `git merge --squash` indents every folded
line, so it loses them. Two pull requests that land at once, each adding a file with one number,
both pass; `jst lint tree` on the branch then fails, naming both, and one is renumbered by hand.
Off the first-parent line in a `pr` project only the merge commit's message is read. A runner that
cannot download jackstay, or does not know the project's `jackstay_schema`, is red. GitHub
unreachable locally makes `jst lint pr --pr` exit 2.

### 4.2 The counter of numbers: `jst id`

One counter per machine serves every session and worktree, since a "next free number" taken on a
branch collides on the default branch ([W-004](../decisions/W-004-stage-0-and-ground-rules.md),
[W-009](../decisions/W-009-stage-1-scope-history-and-remote.md)). Under one `flock` per project,
`jst id next` takes the highest number it sees, adds one, records it and only then prints it
(`peek` hands out nothing; `list` shows what was handed out). It sees the largest of: the record
`~/.jackstay/<project>/ids/<SERIES>.jsonl`; the series' folder in every worktree on disk,
committed or not; the same folder in the tree of every local branch and remote-tracking ref; and
the series' numbers in the main checkout's `also_in` files.

A file holds a number when its name begins as the pattern's up to `{n}` (`*` and `?` keep their
glob meaning), then the number, then a non-digit or nothing (`internal/series`, shared with
`jst lint tree`). So the counter never falls behind a number made by hand, and a deleted state
folder loses only numbers with no file yet. An unused number is a gap; nothing is renumbered. An ID
is the series, a dash, and the number padded to `width`; `--count` takes 1 to 100.

**Failure falls towards no number** (exit 2, the place named): the record cannot be written or holds
a line that is not a record; a number above 10^12 in the record or a file name; a ref, worktree or
tree git cannot read; a missing `also_in` file; a series `jackstay.json` lacks. A number it could
not record is never printed; of several, those recorded before are named as gaps. A caller killed
after recording leaves a gap. A dead lock holder's `flock` is freed by the system.

One machine only: a number from elsewhere is seen once a file holds it; section 4.1's check keeps
duplicates off the branch.

### 4.3 One file per record: `jst new`, `jst view`, `jst changes`

Shared appended files are where merges conflict, so each record of a `records` series is one file.

#### Records

Usage: [records guide](../guide/records.md). A record is `<records.S.dir>/<ID>-<slug>.md`: one JSON object between two `---` lines (read
strictly, line ends normalised), then a body in the project's words.

- `jst new` takes a number, copies the template and sets `id`, `card` (matching `cards.id`) and
  each `--set` key, nothing else; the slug is lower-case letters, digits and dashes, at most 80; the
  file is created exclusively.
- `jst view` reads the working tree's record files in number order and prints the `columns`
  (default `id`) and each body's first line. **It writes no file, and nothing rendered is
  committed**: a committed table is the shared file again.
- The old ledger (`before`) stays, frozen: `jst view` names it under the table, and `jst lint tree`
  refuses a new row in it.
- A record that changes is an edit of its own file; two sessions conflict only on the same record.

`jst new` exits 2 with no file on any problem (an existing name also leaves a gap). A record
`jst view` cannot read is named after the other rows, exit 1: never a silently short table.

#### Changelog entries

One file per entry in `changes.dir`, written with the change; typed entries and releases are
[release.md](release.md). Without a `release` section:

- `jst changes new --slug SLUG` writes `<slug>.md` from `changes.template` (`{card}` and `{slug}`
  filled in), or a one-line entry; `--type`, `--audience` and `--title` make it typed.
- `jst changes collect --version V` runs once per release, in the release commit. It writes one
  section under `heading` at the place `changes.newest` says (`last` by default), entries in the
  order of release.md section 2, and removes the entry files (`git rm` for tracked ones).
  `--dry-run` only prints. In a project with `release` it exits 2 and names `jst release prepare`.

`collect` exits 1 and collects nothing when it finds no entry, an invalid entry, uncommitted changes
in `changes.into` or `changes.dir`, an untracked entry, or a changelog or entry that changes
meanwhile. Two runs in one checkout take turns on a lock in the git folder. Before replacing the
changelog it records HEAD, the new changelog blob and each entry's path, mode and blob in the
worktree's git folder. A rerun at the same HEAD and changelog removes only unchanged tracked entries
that record names; a heading with no unfinished record leaves entries in place (exit 1). A release
that forgets `collect` leaves the entries for the next section.

### 4.4 What a history rewrite keeps

**jackstay writes no commit hash into any file it keeps or commits.** Numbers and records are files;
`Card:` lines are read from messages on every call. What a rewrite does to messages:

| Rewrite | `Card:` lines and `(#N)` | What changes |
|---|---|---|
| GitHub squash merge with the description | kept | — |
| plain `git rebase`, `commit --amend` keeping the message, `cherry-pick` | kept | every hash; the committer's date |
| a rebase that folds or drops commits (`fixup`, `squash`, `drop`, an emptied commit, merges without `--rebase-merges`) | **lost** for each message folded or dropped | as above |
| `git filter-repo` on contents or paths | kept in the commits that remain | hashes from the first changed commit; tags move |
| `git filter-repo` with a message callback | whatever the callback leaves | — |
| a local `git merge --squash` with the default message | **lost** (indented) | — |
| a collapse into one commit, a new root, a shallow graft | **lost** | everything |

After a rewrite that keeps messages, `jst cards` shows the same entries with new hashes. Cards' old
`commits` are wrong after any rewrite (`--stale --commit-map` prints old and new). Records, entries
and numbers survive whatever leaves the last tree unchanged.

#### The snapshot

For a collapse, the one loss git cannot prevent, there is a snapshot (W-009). `jst cards snapshot
--write` writes `<cards.snapshots>/landed-<date>[-n].json`: every landed and `named in the subject`
entry with the author's date, author, subject, pull-request number and hash **as it was**, and the
facts of revert cancellation, never a conclusion: `"closes": true` for a closing landing, and what
the landing's own message reverts (`reverts`, commit hashes or prefixes; `reverts_pulls`, pull
request numbers); at its top level, the same two lists for commits that left no entry (a revert
with `Card: none`). A snapshot without them holds plain landings; a reader ignores members it does
not know. It is
committed before the rewrite, created exclusively, and never edited (`jst lint tree` refuses a
change or deletion).

`jst cards` shows the union of history and every snapshot. An entry is the same when card and
pull-request number match, or, without a number, card, author date, author and subject; copies of
one entry are one, their facts joined, every hash any copy had kept. Revert cancellation (section
4.1) is then decided once over that whole list and every snapshot's cardless references, by each
hash an entry had and its pull-request number, so a revert in a later snapshot, or committed after
a collapse, cancels a closing landing only a snapshot holds, whatever order the snapshots are read
in. Old hashes
are a record, never resolved. `jst cards compare FILE`, run in the rewritten clone before the push,
lists every snapshot entry history no longer has and how many commits landed after the snapshot's
`head_then`; it exits 1 for either. The steps: snapshot and commit; rewrite in a fresh clone (the
guard refuses `filter-repo` elsewhere); `compare`; `jst lint tree`; the force-push is the owner's.

**Limits.** Without a snapshot a collapse loses old entries silently. A message edited so it still
parses, or a changed subject or author date, makes `compare` report an entry lost (and, without a
pull-request number, `jst cards` show it twice). Two entries of one card with the same author, date
and subject and no number are one.

### 4.5 State files of these commands

| File | Fields |
|---|---|
| `~/.jackstay/<project>/ids/lock` | empty; held with `flock(LOCK_EX)` while a number is taken |
| `~/.jackstay/<project>/ids/<SERIES>.jsonl` | one object per line, appended in one `write` with `O_APPEND`, mode 0600: `series`, `number` (integer, 0 to 10^12), `id`, `at`, `epoch`, `worktree`, `session` (from the session note, section 5.1; `null` when unknown), `pid` (the caller's parent). Read strictly: a line that is not such a record stops the counter. |
| `<cards.snapshots>/landed-<date>[-n].json` (committed in the project) | `format: "jackstay-cards-snapshot"`, `version: 1`, `written`, `branch`, `head_then`, `note`, `entries[]` of `card`, `kind` (`landed` or `named`), `author_date`, `author`, `subject`, `pr` (number or `null`), `hash_then`. Read strictly (one document, no member twice). |
| `<records.S.dir>/<ID>-<slug>.md` (committed) | the template's front matter with `id` (and `card`, and `--set` keys) filled in |
| `<changes.dir>/<slug>.md` (committed) | an entry: [release.md](release.md) section 2 |

`jst cards`, `jst lint`, `jst view` and `jst check` keep no state.

### 4.6 The board: `jst stage show`, `jst cards next`, `jst cards show`

The board (`internal/stage`) is what is known of the project's cards, for whoever asks
([W-158](../decisions/W-158-what-0-8-0-adds-for-a-harness.md)). It is read from local git and the
clone's bindings alone; nothing is fetched, nothing in the repository is written, and no host is
asked. Git runs with `GIT_NO_LAZY_FETCH=1`, so in a partial clone an object that is not here is an
error, not a fetch. A shallow clone is refused (exit 2): a closing landing outside its history would
leave a finished card ready.

- **Which copy.** One commit gives everything: the tip of `cards.branch` as `jst cards` resolves it
  (`landed.ResolveBranch`: the remote-tracking copy unless the local branch is ahead). `cards.dir`,
  `cards.id` and the rest of the `cards` section come from its `jackstay.json` (`landed.ReadPolicy`),
  the card files and snapshots from its tree, the landings from its history. The checkout only says
  which branch and which remote. No work branch's copy of a card is looked at, with one exception:
  `jst cards show` of a card with no file at that commit reads it from a branch bound to it (one that
  holds it first, then by name) and says so: `source` is `branch B` in place of `cards.branch`, and
  `ref` and `commit` are those of the branch. Its landings are still those on `cards.branch`. Such a
  card is in no list.
- **Bound branches and holders**: `cardbinding.Bound` and `cardbinding.Held` (section 8.5). A binding
  that cannot be read is an error naming its file.
- **Batches**: each local branch NAME with a commit past `cards.branch` whose subject is
  `Batch: NAME` (section 8.7) is a batch; a card is in it when a commit of the batch that carries
  a `Batch-member:` line names the card on a Card line.
- **Landed**: the landings of section 4.1, and the commit of a closing landing no revert cancelled.
- **Closed** is `done` or `verified`, or a closing landing; **open** is neither closed nor
  `dropped`; **blocked** is open and `blocked` or with a `blocked_on`.
- **Waves**: among the cards asked about, 1 for a card that depends on none of them, else one more
  than the highest wave of those it depends on (the longest path over `depends_on`); a cycle names
  its cards. **Next**: the open cards `ready`, with no `blocked_on`, every card of `depends_on` closed (one
  without a card file, or an item that is no text, is not), by wave and then ID. A holder does not take a card out of next: it is
  shown beside it, and `jst cards next --free` leaves held cards out.

`jst stage show STAGE` gives the cards whose file says `"stage": "STAGE"`, with `next:` and
`blocked:`; `jst cards next [--stage STAGE]` the next cards of the stage, or of the project;
`jst cards show ID` one card, its landings and its whole front matter. Exit 0 shown (an empty list
too); 1 the `depends_on` of the cards asked about go round in a cycle (`stage show` still prints its
rows, without waves and `next:`; `cards show` asks about no other card and has no such exit); 2 the
request, a project with no `cards` section on `cards.branch`, a card file, a binding or git unusable,
or an unknown stage or card; 5 git output of an unexpected shape.

`jst status` reads the same board for its `stages`: one row per stage with an open card, its open
cards counted by state, `next`, `held` and `blocked`. Git has 20 seconds to answer, a read that ends
later is `unknown`, and the source is no part of whether the report is complete: a failure, or a
cycle, is said in its place and changes neither the exit status nor the word `status.repository`
answers with over MCP.

## 5. Processes: `jst bg`, `jst procs`, `jst wait`, `jst lock`

How to use these commands is the [background guide](../guide/background.md); this section is their
contract.

### 5.1 Background processes: `jst bg`, `jst procs`

A process is supervised only because it was started through `jst bg` (no hook learns a background
process id). `jst bg -- COMMAND` runs in the foreground of its own background Bash call and:

- runs the command in a **session of its own** without a terminal, passing on INT, TERM, HUP, QUIT;
- **stops it at a wall-clock deadline**: `--for`, else `procs.default_minutes` (30), never above
  `procs.max_minutes` (240; said when the cap applies);
- **stops it when its session is gone**: every 30 s it checks that the process it started under is
  the same (id and start time) and not a zombie;
- with `--keep`, has neither: only `jst procs stop` (answered within 0.25 s) ends it;
- keeps `~/.jackstay/.all/procs/<id>.json` while it runs, and stops what the command left in its
  session (TERM, 5 s, KILL).

A stop signals the group and the session's members outside it. Before a stop for a deadline or a
lost session, `lsof` (20 s bound) is asked: a regular file open for writing from descriptor 3 on,
outside `/tmp`, `/var/folders`, `/var/tmp` and `$TMPDIR`, **holds** the process (`held`, asked again
at each check). No answer from `lsof`, or `jst procs stop`, stops it all the same.

**Which session.** Claude Code gives each Bash command its session (`CLAUDE_CODE_SESSION_ID`, updated
on `/clear`) and, from 2.1.214, its own process id (`CLAUDE_PID`). The guard's recorder also notes, for
the hook's nearest ancestor that is not a shell, a wrapper, Python or jackstay, the `session_id` it
serves (`procs/sessions/<pid>-<start>`), after the answer ([guard.md](guard.md#7-the-hook)). `jst bg`,
`jst procs`, `jst id next` and the chat walk up their ancestors to the first that `CLAUDE_PID` names,
which serves the session of the variable, or that has a note. Without either `jst bg` watches a likely
session process (`session unknown`), or with none supervises by the deadline only, and says so.

The note says which session the process serves, since when (`at`, when the call that said so began). It
changes only when the session does, and the latest call wins: a recorder reads, compares and replaces it
as one step under the note's lock (`<pid>-<start>.lock`, 30 s at most; `internal/procs/sessions`), and
leaves it when it names the same session or one whose call began later. The usual call finds its session
noted by a plain read, takes no lock and writes nothing. The exception: a session switched to and back
again while its recorder is held up can be noted late, until the next call of the session that runs.

The variable counts only with the process: an MCP server keeps the session it was started with, and
gets no `CLAUDE_PID`, so what `jst mcp` runs goes by the note, as of the session's last judged call.

Written limits, accepted:

- Without `CLAUDE_PID` (Claude Code before 2.1.214, `jst mcp`, another harness) the note decides. A
  command that is the first after a `/clear` can read the earlier session's before the recorder, a few
  milliseconds behind on a machine that is not stalled, replaces it. `jst procs stop NAME` can then stop
  the earlier session's job, and `jst bg` and `jst id next` record the earlier session.
- An agent of another kind started inside a Claude Code Bash command inherits both variables, and is taken
  for the outer session until its own first note: the walk meets its process first, but knows it only by
  that note.

**`jst procs`** lists this session's entries (`--all` every one): `running` or `held` while the
supervisor lives, `orphaned` when only its group does, else `gone`. It removes gone entries and
stale notes, and stops an orphan past its deadline whose leader is proven by its start. **`jst
procs stop`** asks a living supervisor through `<id>.stop` (15 s), and signals a group itself only
when the supervisor is proven gone and the leader proven. A NAME means this session's entries; with
no known session it is refused. The guard counts background calls made without `jst bg`.

Exit of `jst bg`: the command's status (128+N for signal N); 2 a bad request; 126 the command could
not start; 127 not found; stopped by a signal, it ends by that signal. `jst procs`: 0; `stop` 1 when
something was not stopped; 2 a bad request. `--watch PID` and `--check-every S` are for tests only.

**Failures.** With `--keep`, an unwritable state folder stops the command at once. Unconfirmed
cleanup keeps the entry as `cleanup-incomplete` and turns success into 1. An orphan that cannot be
proven or signalled is named with what to run; an unanswered stop is exit 1, the request kept. Not
seen: processes not started through `jst bg`, daemons, a subagent ended inside a living session.

| File | Fields |
|---|---|
| `~/.jackstay/.all/procs/<id>.json` | id `<epoch s>-<pid>`; `id`, `name`, `supervisor`, `supervisor_start`, `group`, `started`, `leader_start`, `deadline` (epoch seconds; `null` with `--keep`), `keep`, `session`, `watched{pid, start, name}`, `cwd`, `command`, `status` (`running` or `held`), `held` (the files). Written whole (temporary file, sync, rename), mode 0600 folder 0700. `orphaned` and `gone` are states shown, not written. |
| `~/.jackstay/.all/procs/<id>.stop` | empty: a request to stop, removed with the entry |
| `~/.jackstay/.all/procs/sessions/<pid>-<start>` | `session`, `pid`, `start` (whole seconds), `name`, `at` (when the call began, epoch nanoseconds); written by the guard's recorder under `<pid>-<start>.lock` beside it, both removed once the process is gone |

### 5.2 The process model: signals, deadlines, process groups, the closer

Every command jackstay starts and lives beside goes through `internal/supervise`, and every stop
through `internal/proctree`. There are two ways to start:

- a **session** of its own without a terminal (`jst test <scope>`, `jst bg`), stopped as a session
  tree: processes remembered by session and parent links, sampled every second, found by session
  even when reparented to process 1;
- a **process group** of its own, given the terminal when jackstay has one (`jst lock`,
  `jst test -- COMMAND`), stopped as the group plus every session recorded in
  `JACKSTAY_LOCK_SESSIONS_FILE`. A process that left the group (`setsid`, a double fork) runs on.

The grace between SIGTERM and SIGKILL: 30 s for `jst lock` and `jst test --`
(`JACKSTAY_LOCK_GROUP_WAIT` replaces it), 10 s for a scope's session and a recorded session, 5 s
for `jst bg`. After SIGKILL the killed have 5 s more.

**Identity.** A process is its id and start (microseconds): a reused id is never signalled, and a
group or session only while a remembered member is in it. The leader's end is learnt without
reaping (kqueue `NOTE_EXIT`, `waitid` with `WNOWAIT`); it is reaped last, after which nothing is
signalled. With no readable process table the stop goes to the group by id, its end unconfirmed.

**The agent sandbox** (macOS) reads the process table but refuses signals to processes the command
did not start (EPERM: "run outside the sandbox"; another account's: "not this account's"), and its
`lsof` silently lists only the caller's processes. So a view resting on `lsof` (`jst tidy`, section
8.4) is complete only when `lsof` named the folder of every process of the account that ran
throughout its walk (same start before and after); otherwise it is partial and names up to eight
unseen processes (`proctree.View.Unseen`). A look that is partial for at most eight, and found
none in the folder, is taken anew, whole, for about a second: on Linux `lsof` leaves out a process
whose main thread is a zombie, which runs on in the table until its last thread has gone. A partial
look is never amended, since what ended may have left a child in the folder: only a look complete by
itself says that nothing works there.
A look that found a process there stands: by the next one it may have written in the folder and gone.

**Signals.** One loop owns SIGINT, SIGTERM, SIGHUP and SIGQUIT (one ignored at start stays ignored)
and passes each on. The first starts the stop; the grace runs from it, so a command ignoring TERM
is killed when it ends. A stopped run ends by the signal (the caller sees 130, 143, 129); QUIT
exits 131.

**After the command's own end** the lock and record are freed only when the group is gone: leftovers
get 0.3 s, then TERM, the grace, KILL and 5 s; survivors are named. In
`JACKSTAY_LOCK_SESSIONS_FILE` a run under a group records each session it starts (`<session id>
<leader start µs>`), and the group's supervisor stops what is left of them after any end.

**The terminal.** When jackstay's group has the terminal, the command's group is given it before
exec (retried without it on ENOTTY, EPERM or EOPNOTSUPP) and taken back after. SIGTSTP is ignored
while a group's command runs and while `jst lock` waits.

**Output** is read line by line, escape sequences removed; readers get 10 s after the stop, and
output not read to its end is not a pass (section 9.3). Never `exec.CommandContext`, never
`Cmd.Wait`. One closer undoes setup, last first. Clocks are injected
([W-013](../decisions/W-013-quality-testing-declarative.md)); terminal tests (`just terminal`) run
outside the gate.

Variables between nested runs: `JACKSTAY_LOCK_HELD` (section 5.4), `JACKSTAY_LOCK_SESSIONS_FILE`,
and `JACKSTAY_TEST_RUN_ID` / `JACKSTAY_TEST_RUN_PROJECT`, which make a nested `jst test` of the same
project part of the outer run (`inside`, section 9.5).

### 5.3 `jst wait`

One wait for one condition with a deadline ([W-007](../decisions/W-007-tools-from-the-usage-study.md);
usage: [background guide](../guide/background.md)). Default deadline 540 s, under a tool call's 10
minutes; it prints the matching line and the last `--tail` (20) lines of the final 64 KiB.

- The `--in` path may start missing; an existing one must be a regular file. One that disappears
  or changes kind is unavailable, and an unavailable path is never quiet. A file cut short, replaced
  (a new inode) or rewritten in place without growing is read again from its start.
- Matching reads 64 KiB windows and checks the deadline between them. A line over 1 MiB ends it
  with exit 1, naming the file and the limit.
- `--fail RE` ends at once with 1, wins over a wanted line in the same piece, and counts before its
  line end; with `--pid` the process's last words are checked too.
- `--while-pid P` ends with 1 when the writer dies first, after one more look; it does not cut
  `--quiet` short. `--new` counts only lines written after the start.
- A zombie counts as ended. The first known start time identifies the PID, so a reused PID does
  not keep the wait alive; when the kernel withholds the row, only existence is checked.
- A wrong request (exit 2) is counted per parent process in a record of at most 64 callers in the
  temporary folder (`jackstay-wait-wrong-UID.json`, best effort); another request from the caller,
  wrong or good, starts the count again. Past 5 of the same in a row,
  each within a minute of the last, the answer says a loop is calling, the span's outcome is
  `looping` with `jackstay.wait.repeats`, and it comes after a fixed 10-second pause: a loop that
  discards the answer slows to a few calls a minute
  ([#194](https://github.com/zima-oss/jackstay/issues/194)). An option it does not have but knows a
  spelling for (`--log`, `--match`, …) is answered with the one to give instead.

Exit 0 it happened; 1 it cannot any more, or a `--fail` line; 2 a wrong request; 3 the deadline.

### 5.4 The machine-wide test lock: `jst lock`

**Off by default** ([W-005](../decisions/W-005-lock-off-by-default.md)): `lock.enabled` or `jst test
--lock` turns it on, `--no-lock` off; `jst lock -- COMMAND` always locks, holding one `flock` for the
machine, `~/.jackstay/.all/heavy-suite.lock` (`JACKSTAY_LOCK` replaces it). A project turns it on
only when `jst baseline` shows a need (section 9.6).

- **The repository's lock** ([#186](https://github.com/zima-oss/jackstay/issues/186)):
  `"lock": {"scope": "repository"}` makes `jst test` and `jst lock` take
  `<git common folder>/jackstay/heavy-suite.lock` instead, one file for every worktree of the
  repository, with its queue and holder note beside it. Runs of one repository take turns; runs of
  other repositories do not wait for them. The waiting run says it waits for a run "of this
  repository". `JACKSTAY_LOCK` names only the machine's lock; outside a repository this scope is
  exit 2.

- **In turn.** Runs queue by tickets in `heavy-suite.lock.queue/` (clock nanoseconds and pid); a
  dead run's ticket is passed over and stale ones removed. A waiter polls up to once a second and
  every minute says how long, how many are ahead and who last took the lock.
- **Freed only when the command's group is gone** (section 5.2). What survives SIGKILL is named,
  and the lock freed.
- **Nested runs.** The command gets `JACKSTAY_LOCK_HELD=<realpath of the lock>:<pid>`; a locked
  command under a holder does not lock again once the claim is proved: this lock, held, by a living
  ancestor (where the table cannot be read, the holder note must name the pid).
- **The holder note** (`heavy-suite.lock.holder`): `project P: WORDS in DIR, the command's process
  group G (the lock's PID), since …`, written only once every lock the run needs is held. The
  project is `--project`, else `jackstay.json`'s, else the main checkout's folder; the words are the
  command's, `--note-words` or `JACKSTAY_LOCK_NOTE_WORDS`.
- **`jst lock status`** lists who runs and who waits, in order, for each lock.
- **`--wait SECONDS`** gives up with status 75, having run nothing; without it a run waits.
- **Older locks** (`lock.also_hold`, `--also-hold PATH=VARIABLE`): a project's earlier lock file is
  held with the shared one, and its variable set, so both scripts exclude each other. One an
  ancestor holds is skipped. A run waits in one line only while holding nothing: it tries the
  others without waiting, and when one is busy gives everything back and waits in that one's line,
  so no two runs deadlock (a run that gave the shared lock back rejoins its line's end). An older
  lock that is the shared lock's file, or not absolute, is exit 2; one named twice is taken once.
- **`JACKSTAY_LOCK_OUTCOME_FILE`** tells the lock's statuses from the command's: the lock empties
  it at the start and writes `ran`, `gave-up` (75), `unusable` (2) or `cannot-start` (127); empty
  means it was stopped while waiting. This variable, `JACKSTAY_LOCK_NOTE_WORDS` and
  `JACKSTAY_LOCK_GROUP_WAIT` are not passed to the command.

Exit: the command's status; 2 a lock, `jackstay.json` or the words cannot be used (also inside the
sandbox: "Heavy runs go outside the agent sandbox"); 75 gave up ("Nothing was run"); 127 cannot
start; stopped by a signal, it ends by it. A holder killed outright frees the lock while its command
may run on; the note names the group. The lock is advisory, and not in a cache folder (a deleted
lock file becomes a second lock).

### 5.5 `jst mcp`

How to use it is the [MCP server guide](../guide/mcp-server.md); its operations are the
[MCP operations](../reference/mcp.md) reference.

**Settings are read per call.** The server keeps nothing of `jackstay.json`: the tools list and the
instructions are fixed, `--repo` is only a folder, and each call finds and judges the file anew
(`Server.checkout`). An unusable file is therefore a refusal of the call (`invalid_settings`), never the end of
the server: a client that lost the server would lose every operation and see the reason nowhere. An
operation is let through when its command needs no settings (`status.doctor`, `cards.held`) or needs only
the project's name (`runs.*`). A file that does not parse names no project, and the folder's name
could be another project's, so the runs are then refused rather than looked for in the wrong store.

**A request key makes a change safe to repeat** (`requests.go`). It follows the idempotency keys of
[Stripe](https://docs.stripe.com/api/idempotent_requests) and the IETF's
[Idempotency-Key draft](https://datatracker.ietf.org/doc/html/draft-ietf-httpapi-idempotency-key-header):
the client makes the key; it is kept with a hash of what was asked, and the same key with something
else is refused; a repeat while the first call runs is a conflict; a call refused before it began is
not kept; what began is kept with its answer, a failure included. The
[guide](../guide/mcp-server.md#repeat-a-call-whose-answer-was-lost) has the rules a client needs.
Three things differ:

- A repeat of a long operation gives its run as it is now, not the bytes of the first answer: the run
  is what the client lost.
- A server can die between the change and the record of its answer, and nothing here can tell which
  it was. A repeat then says so (`lost`, `outcome_unknown`) instead of running again.
- A key lives as long as its record in the run store, by count (50) as well as age (7 days), where
  Stripe keeps each for at least 24 hours. A key is for a connection lost moments ago, and a second
  store with rules of its own would buy only the longer memory.

The claim comes first. For a run it is the run's own record, written before its holder is launched,
with the key and the hash in it. For an operation that answers in the call it is a record with no
kind, `<id>.json`, written before the command starts; the server holds `<id>.lock` until
`<id>.answer.json` is written, so a record with neither an answer nor a held lock is a call whose
server is gone. `runs.status` and `runs.list` leave these records out. Keyed calls of a project start
one at a time, under one lock held from the look for the key until the claim stands or the run has
its holder (at most 10 seconds waited for, then `busy`), so two calls with one key never both find
none. A record that cannot be read refuses keyed calls, since it may be the key's own. When a refusal
follows the claim with nothing run (the kind is busy, the holder cannot be launched), the record is
removed, and the key with it.

## 6. Builds and releases

**The build.** `.goreleaser.yaml` builds `./cmd/jst` for darwin and linux, amd64 and arm64, with
`CGO_ENABLED=0`, `-trimpath`, `-s -w` and the commit in `-ldflags`. Each platform's
`jackstay_<version>_<os>_<arch>.tar.gz` holds `jst`, `LICENSE` and, under `licenses/<module>/`, the
licence files (`LICENSE*`, `PATENTS`, `NOTICE*`, `COPYING*`) of every compiled-in module; one
`checksums.txt` covers them. The before hook `go run ./cmd/jst-licences "$JST_LICENCES"` copies
those files (modules from `go list -deps ./cmd/jst` for darwin and linux) into a folder it must
create; a module without a licence file stops the release. GoReleaser publishes nothing.

**macOS signing** ([W-075](../decisions/W-075-release-through-public-ci.md)). GoReleaser signs and
notarises through quill (no Mac, no keychain) with the Developer ID certificate (`MACOS_SIGN_P12`,
`MACOS_SIGN_PASSWORD`) and an App Store Connect key (`MACOS_NOTARY_KEY`, `MACOS_NOTARY_KEY_ID`,
`MACOS_NOTARY_ISSUER_ID`). It waits for Apple at most **18 minutes** (Apple refuses a token over 20
minutes; quill's lives the timeout plus 2); a slower answer or a refusal fails before publishing.
The identifier is `jst`, as `jst install` uses (section 7.4). Without `MACOS_SIGN_P12` a local
snapshot is unsigned; the release workflow refuses to run without all five secrets.

**Publishing** is `.github/workflows/release.yml`, run by a pushed `v*` tag in `zima-oss/jackstay`
only, on `ubuntu-latest` in the `release` environment (the secrets, the owner's approval), with
`actions: read`, `contents: write`, `id-token: write`, `attestations: write` and
`artifact-metadata: write`. Actions are pinned by commit hash; GoReleaser runs pinned through
`go run`, Go's build cache off. Before approving, the maintainer has run `jst test uncovered` on a
Mac on the tagged commit ([W-083](../decisions/W-083-no-macos-job-in-ci.md)). In order:

1. Refuse a tag that is not annotated, not the commit checked out, not on main, or not
   `v` + `internal/version`'s `Version`.
2. The gate already passed on that commit: `gate.yml` (the job `jst test ci (linux)`, section 10)
   has a successful run for the tagged commit, pushed to main or started by hand on main or the tag
   (a newer push to main can cancel a waiting push run), read through the GitHub API with the job's
   token (`actions: read`). None stops the release; the error names
   `gh workflow run gate.yml --ref TAG`, after which the release is rerun. The same test does not
   run twice on one commit.
3. Compose the release's description ("The description" below), before anything is built: a missing
   or empty page, or a missing changelog section, stops the release and is named.
4. GoReleaser builds, signs and notarises with that tag (`GORELEASER_CURRENT_TAG`,
   `--skip=publish,announce`).
5. `actions/attest` signs build provenance for each archive, bound to the repository, workflow and
   commit; a failure stops the release.
6. Publish by release id: the tag must still name the commit built, and no published release of it
   may exist (a confirmed 404; W-020: never redone). A draft of the tag an earlier failed run left
   is deleted (its id is logged); it holds nothing the run does not rebuild. Create a draft with
   the request `.github/scripts/release-request.sh` prints for the tag (a candidate's makes a
   prerelease, below), upload
   the four archives and `checksums.txt`, check the draft holds exactly them by GitHub's sha256
   digests, check again that nothing was published meanwhile, publish the draft, and check the tag's
   release is that id, is a prerelease exactly when the tag is a candidate's and has a description. A run that failed while publishing may have published, so its assets are
   checked against `checksums.txt` before anything is repeated.

7. Publish the site: a last job, `pages`, calls `pages.yml` once the release is published, so the
   documentation site is published only with a release and always matches the latest one (below).
   It is skipped for a candidate's prerelease.
   It is a call, not a `release` event, because a release made with the repository's token starts
   no other workflow.

Nothing is published from a maintainer's machine; `just release-snapshot` builds locally only.

**The description** of a release or candidate on GitHub starts with a page a maintainer writes by
hand, `docs/releases/vX.Y.Z[-rc.N].md`, in the pull request that sets `Version`; the tests of
`internal/docs` (`x-repo`) refuse a version without one. The page has no title (GitHub shows the
tag). It opens with a lead of one or two sentences saying what the version is, then has those of
these headings that apply, in this order: `Since rc.N` (a candidate from rc.2 on: what changed since
the one before), `Highlights` (three to seven), `Fixed`, `Security`, `Before you upgrade`, `Known
problems`. It says what a user gains or must do; the detail stays in `CHANGELOG.md`.

`cmd/jst-release-notes` (`internal/releasenotes`) adds the version's section of `CHANGELOG.md` folded
under "All changes" (`## X.Y.Z — DATE`; `## Unreleased` for a candidate), then links to the install
guide at the tag and to the comparison with the version published before: a candidate's with the
candidate before it, else the last release; a release's with the release before it. Relative links
lead to the files at the tag, and wrapped lines are joined, since GitHub shows each line end of a
description as a break. A description over GitHub's 125,000 characters links to the changelog
instead. See one before the tag with
`git tag --list 'v*' | go run ./cmd/jst-release-notes vX.Y.Z`. The site does not carry these pages:
they are read on the releases page.

**Release candidates** ([W-152](../decisions/W-152-one-release-with-candidates.md)). Before a
release, jackstay may publish candidates `vX.Y.Z-rc.N` through the same workflow; every tag, a
candidate's too, is pushed on the owner's word. A pull request sets `Version = "X.Y.Z-rc.N"` (and
regenerates `schemas/jackstay.schema.json`, whose `$id` names the tag), brings the page of its
description and lands; the annotated tag
`vX.Y.Z-rc.N` on that commit runs `release.yml`, which checks the gate passed on it, builds, signs,
notarises and attests as for a release, and publishes a GitHub prerelease with
`make_latest: false`: `releases/latest`, and so `install.sh` without `JACKSTAY_VERSION`, stays on
the last release, the site is not published, and a candidate is never made into a Homebrew formula.
The archives carry the whole version, `jackstay_X.Y.Z-rc.N_<os>_<arch>.tar.gz`. The release itself
is the same flow with `Version = "X.Y.Z"`. `internal/releasescript` tests the request for both kinds
of tag and that `pages` runs only for a release; `just check` runs shellcheck on the script.

A candidate counts as its release wherever a version decides a schema: `install.CompareCore`
compares core versions (`-rc.N` dropped), so an `X.Y.Z-rc.N` binary proposes the adopt step to the
schema `X.Y.Z` reads, and a pin `vX.Y.Z-rc.N` reads it. Installs keep Semantic Versioning order
(`install.Compare`): rc.1, rc.2, then the release; between candidates `main` carries the last
candidate's version, and `jst install` takes a build of a descendant commit and refuses an
unrelated one without `--older` (section 7.2). Adopters' `jst release` makes releases only,
`MAJOR.MINOR.PATCH` ([W-026](../decisions/W-026-release-scope-now-in-parallel.md)).

**The quick install** ([W-076](../decisions/W-076-quick-install-and-docs-site.md)) is `install.sh`,
POSIX `sh` with `set -eu`, served from `main` and, as of the latest release, as the site's `/install.sh`; its settings, checks
and exits are the [install guide](../guide/install.md#the-quick-install). Beyond them: it runs from
`main` on its last line, so a cut-short download only defines functions; curl always uses `-q
--proto =https --proto-redir =https --tlsv1.2`; only Darwin or Linux on x86_64/amd64 or
arm64/aarch64 (Rosetta gets arm64) gets past the first check; the archive's `checksums.txt` line is
matched by whole name; it runs `jst install --binary` from a removed `mktemp -d` folder with
`JACKSTAY_TELEMETRY=off`, never `sudo`, writing nothing outside the prefix
([W-078](../decisions/W-078-setup-after-install.md)). `JACKSTAY_RELEASES` names a fake releases page
for tests. `internal/installscript` runs the README's one-liner under `sh` and `dash` against such a
page over TLS, covering each refusal, and checks the guide, home page and script carry one
one-liner; `just check` runs shellcheck.

**The documentation site** ([W-076](../decisions/W-076-quick-install-and-docs-site.md),
[W-077](../decisions/W-077-docs-site-for-users-only.md) amended by
[W-093](../decisions/W-093-docs-for-people-and-agents.md)), Hugo and Hextra from `site/`, carries the
home page, the guide by task, the generated reference and the contributors' pages; the design and
the decisions stay on GitHub. For agents it writes `/llms.txt`, `/llms-full.txt` and each page's
Markdown.

- `site/hugo.yaml` mounts `docs/` and the root's Markdown files; `site/content/_content.gotmpl`
  makes a page of each file of `docs/guide` and `docs/reference`, titled by its `# Title`. The
  guide's `README.md` orders the sidebar: its `## ` headings that the adapter names are the groups,
  and a page goes to the group its first link is under; a page moved into a group keeps its old
  address as a redirect.
- The Markdown served to agents takes each link's address from the link hook (below), so it is
  absolute; a reference definition split over two lines stops the build.
- The link hook (`site/layouts/_markup/render-link.html`) turns a link to a guide file into its
  page and one to another mounted file into a GitHub link, checking each `#fragment` against
  GitHub's heading ids; a dead link stops the build.
- `cmd/jst-sitelinks` (`internal/sitelinks`) checks the built site: every `href` and `src` to the
  site's host stays under `/jackstay/`, reaches a written file and names an existing `id`.
- Hugo runs pinned through `go run`; the theme is pinned by `site/go.mod` and `site/go.sum`;
  FlexSearch is vendored in `site/assets/lib/`. `just docs` builds with `--panicOnWarning` and runs
  `jst-sitelinks`; `just site` checks the `.build/site` the workflow publishes.
- `pages.yml` (in `zima-oss/jackstay`) is published only with a release, so the site, `/install.sh`
  and `/llms.txt` always match the latest released version. It runs as the last job of
  `release.yml` (`workflow_call`, after the release is published) and by hand
  (`workflow_dispatch`) to redeploy after a fix to the site's build. Its first step refuses a ref
  that is not the tag of the latest release (a branch, or an older tag), and the build checks out
  that tag, never `main`. It builds with `contents: read`, `pages: read` and deploys with
  `pages: write`, `id-token: write` in the `github-pages` environment, whose deployment rules must
  allow `v*` tags; one deployment at a time, never cancelled. A change to `docs/` reaches the site
  with the next release.

**Runners** (a project's `card-line` and `release` workflows) download the pinned version's archive
with `gh release download` and check it against `checksums.txt`.

## 7. Install, uninstall, doctor

How to install, update and remove is the [install guide](../guide/install.md).

### 7.1 The layout

`P` is the prefix: `--prefix DIR`, else `~/.local` of the account (`homedir.AccountHome`, never
`$HOME`).

```
P/bin/jst                -> ../lib/jackstay/jst         a fixed link, never rewritten
P/bin/jackstay           -> ../lib/jackstay/jackstay    a fixed link
P/bin/jst-guard          -> ../lib/jackstay/jst-guard   a fixed link
P/lib/jackstay           -> jackstay-0.5.4-1a2b3c4-1795…-4242   the one activation point
P/lib/jackstay-0.5.4-1a2b3c4-1795…-4242/
    jst                  the Go binary (regular file, 0755)
    jackstay             -> jst
    jst-guard            -> jst  (argv[0]'s base name makes it `jst guard`)
    VERSION              "0.5.4 (1a2b3c4)"
    SOURCE               the checkout it was built from, "binary FILE", or "release"
P/lib/.jackstay-install.lock   the install lock (flock), shared by install and uninstall
```

A version folder (`jackstay-<version>-<commit>-<seconds>-<pid>`, `-2`… when taken) is
**jackstay's** only when it holds a `VERSION`, an executable `jst` and the two links. It is made as
`<name>.partial`, renamed whole and never written again. A **launcher** is `fixed` (exactly the
link above), `absent` or `foreign`; a `foreign` launcher or a `lib/jackstay` that is not a link to
a folder of jackstay's is never touched (install refuses, uninstall keeps and names it). Install,
uninstall and doctor all decide from `layout.Read(P)`.

### 7.2 `jst install`

**Where the binary comes from.**
- A checkout (`--checkout DIR`, else the nearest one above): built with `CGO_ENABLED=0 go build
  -trimpath` under a 10-minute deadline, from the commit's git archive when the build inputs
  (`cmd`, `internal`, `go.mod`, `go.sum`) are clean, else from the working tree with `+changes`.
- `--binary FILE`, or with neither flag and no checkout the running binary (`SOURCE` `release`).

Its `jst version` text, `jackstay <version> (<commit>)`, is `VERSION`. A `go install` build names
its tag (`v0.7.3`) or pseudo-version commit, so a tag-named and a hash-named build of one version
are two commits of it.

**Refused** (exit 2, nothing changed): a commit `unknown` or `+changes` (a `+changes` checkout build
is taken only into another `--prefix`, for tests); the install lock held; a `foreign` launcher or a
`lib/jackstay` not jackstay's; without `--older`, a version lower than the live one, or the same
version into the account's prefix from a commit that does not descend from the live one's
(`git merge-base --is-ancestor` in the checkout it is built from; a `--binary` has none, so it is
refused); a signing or proof that fails (sections 7.3, 7.4); an unreadable signing setting; a failed build.

**The steps.** Each change is one `rename(2)` and each decision is read from the prefix, so a stop
at any step is finished by running install again.

1. Read the signing setting (section 7.4), get the binary, read its version.
2. Take the install lock; `layout.Read`; the refusals.
3. Same `VERSION` live: probe the live launchers; on a failed proof, or a signature to repair
   (section 7.4), prepare and prove a replacement beside the executable before renaming it in.
   Another version: make the folder, sign it when configured, prove it. A failure here leaves the
   live files intact.
4. **Activate** (skipped when already live with every launcher `fixed`): `lib/jackstay` is
   replaced by the new folder in one rename, then each non-fixed launcher by its link. Every
   launcher runs what `lib/jackstay` names, so that one rename switches all three.
5. **Prune** (section 7.5).

Output names the version, launchers, folder and the version before ("already installed" when it
was), then each path removed. Exit 0 installed or already installed; 2 refused; 1 a rename failed
half-way (the message names the step; install again finishes it).

### 7.3 Proving a folder (before any rename that would make it live)

Each probe runs through `supervise.Capture` (30 s, in `/`, a `JACKSTAY_HOME` no folder can be made in, so
nothing is left behind, other `JACKSTAY_*` dropped):

- `FOLDER/jst version` and `FOLDER/jackstay version` print `jackstay <VERSION's text>`, exit 0;
- `FOLDER/jst-guard` given `{"tool_name":"Bash","cwd":"/","session_id":"jackstay-prove","tool_input":{"command":"git reset --hard"}}`
  answers `permissionDecision: deny` (read as JSON).

### 7.4 Signing at install ([W-070](../decisions/W-070-sign-jst-at-install.md))

So that a firewall's rule follows `jst` across installs, a new folder's binary is signed with the
machine's identity and identifier `jst` before it is proved:

1. `codesign --sign <identity> --identifier jst --options runtime --timestamp --force <folder>/jst`
   (`--timestamp` reaches Apple's timestamp server);
2. `codesign --verify --strict <folder>/jst`;
3. `codesign --display --verbose=2 <folder>/jst`: the identifier and first authority must match.

A failing step is exit 2; the folder is removed and the message names the fix. A binary already
signed by a certificate with identifier `jst` that verifies strictly (a release's) is kept as it
is, since re-signing would lose its notarisation. With an identity configured, a live binary with
an unsigned, ad-hoc, other-identifier or invalid signature (on macOS, also a working ad-hoc one
meeting a verified incoming one) is replaced: staged in `<folder>/resign.partial/` under the lock,
signed, probed, then renamed over `<folder>/jst`; a failed preparation is exit 2.

**The identity setting** is one line in `~/.jackstay/.all/codesign-identity`, the name as
`security find-identity -v -p codesigning` prints it: the machine's, so not an environment variable
or `jackstay.json`. Without it, and on Linux, nothing is signed. `jst doctor` reports what fails
this rule (section 7.7); `jst install --binary` with the live version mends it.

### 7.5 What is kept and what is pruned

Install keeps the live folder and **the version before** (live when it began; on a reinstall, the
newest with another `VERSION`) and removes every other folder and `.partial` name; a failed removal
is a warning.

### 7.6 `jst uninstall`

Under the install lock it removes the `fixed` launchers first (a hook meanwhile gets 127, never a
half-removed folder), then `lib/jackstay`, then every folder of jackstay's and `.partial` name;
foreign ones and the lock file stay. `~/.jackstay` stays, with a warning that hooks naming the
launchers now run unguarded. Exit 0 (also "nothing (it was not installed here)"), 1
something could not be removed, 2 usage, a held lock or an unreadable prefix.

### 7.7 `jst doctor`

The prefix is `--prefix`, else the running binary's install, else `~/.local`. Every check is a
function of `doctor.Inputs`, so tests use fixtures and a fixed clock. A finding has a **kind**;
problems make exit 1 and each names its **fix** ([W-078](../decisions/W-078-setup-after-install.md);
`TestEveryProblemNamesItsFix`): a broken install's is the one-liner with `JACKSTAY_PREFIX='P'`
(never an uninstall); `sandbox-blocks-state`'s `jst setup` in the project, a narrower `denyWrite` or another
`JACKSTAY_HOME`, never removing a deny; `sandbox-writes-evidence`'s `jst setup` for an entry of the
project's local settings naming the home itself, else changing the entry by hand in the file it names.

| check | finding |
|-------|---------|
| the prefix can be read | `layout-unreadable` |
| every launcher `fixed`, `lib/jackstay` a folder of jackstay's | `launcher-missing`, `launcher-not-fixed`, `link-missing`, `folder-incomplete` |
| leftover `.partial` names; the install lock held | notes `partial-left`, `install-running` |
| `P/bin/jst-guard` refuses the probe of section 7.3, with a home of its own | `guard-does-not-refuse` |
| `P/bin/jst version` equals the live `VERSION` | `version-mismatch` |
| the `SOURCE` checkout has no build-input change since the installed commit (other files: a fact) | `checkout-moved` |
| on macOS: the signing setting, the identity, the live signature (section 7.4) | `codesign-setting-unreadable`, `codesign-identity-invalid`, `codesign-uninspected`, `binary-not-signed` |
| the guard's spans of the last 7 days in every project's journal | `failed-open`, `config-error` per project; ignored tools as a fact |
| each project's `guard-seen` mark and the expected list | note `guard-quiet` (quiet over 3 days); `expected-never-called`; `guard-never-called` (no mark, nothing expected); `expected-unreadable` |
| in a project whose sandbox is on: a grant under the jackstay home not given by the project's local settings, or denied by any file | `sandbox-blocks-state` |
| the same for the clone folder (`<git common dir>/jackstay`) of the clone here | `sandbox-blocks-clone-state` |
| an `allowWrite` entry of any file covering or reaching into any project's evidence path no `denyWrite` covers | `sandbox-writes-evidence` |
| `allowWrite` entries of the account's file strictly under the jackstay home, or a `.git/jackstay` | note `sandbox-account-entries` |
| the lock and its queue, or else the lock's folder, can be written | `lock-unwritable` |
| the project around the working folder is adopted (`adopt.Check`, [adopt.md](adopt.md) section 10) | `adoption` |

`--json` prints `{"facts": {…}, "problems": [{"kind", "text", "fix"}], "notes": [{"kind", "text"}]}`;
as text each problem is followed by `  fix: …`. The sandbox checks read three files as Claude
Code merges them (`internal/sandbox`): the account's `~/.claude/settings.json`, and
`.claude/settings.json` and `.claude/settings.local.json` of the main checkout of the clone around the
working folder. The last that gives `enabled` a boolean decides, and the lists add up; a file that
cannot be read says nothing. A grant counts only in the local file, since an account entry opens the
folder to every project's sessions and a committed one does not reach a session opened in a
subdirectory; a deny counts in any. A pattern's part before its first
`*?[` is resolved as a real path and the rest matched per element (`**` any number); a `denyWrite`
covering a grant wins. A `jackstay.json` above the checkout's top is another project's
(`sandbox.FindClone`). Outside a project, and in a clone with no main checkout (a note while the sandbox
is on, `sandbox-no-main-checkout`), the two `blocks` checks are silent and `jst setup` says to run it in a project (selected: exit 1).

Setup writes the local file only: it removes `allowWrite` entries there naming the home itself, makes
each grant before naming it, adds `/.claude/settings.local.json` to the clone's `info/exclude` first
when git does not ignore the file, and asks git right before writing: while a rule of a `.gitignore`
still wins, it names the rule (`git check-ignore -v`) and writes no settings. The line stays whatever
happens next, since another setup may rely on it by then. It writes the settings
through the ordered model adopt uses. The backup is kept, and the new content staged, in the clone's
`.git/info`, where git does not list them; on another file system than the settings, it refuses. It
refuses a file git tracks, a symbolic link, malformed settings and one that changed since the plan. It never writes the account's
file.

**`--expect NAME` / `--forget NAME`** change `~/.jackstay/.all/expected-projects` (sorted marker
names) under `flock` on `expected-projects.lock` (up to 30 s), written atomically; `--forget` also
drops the project's `guard-seen`. A blank name is exit 2; a failed change, exit 1. A list that
exists and cannot be read whole is an error, never empty.

## 8. GitHub and branches: `jst checks`, the `github` section, `jst tidy`, `jst start`, `jst sync`, `jst owner`

jackstay talks to GitHub through one client, `internal/githubapi` (go-github and GraphQL), shared by
`jst checks`, `jst land`, `jst tidy`, `jst lint pr` and `jst release`
([W-050](../decisions/W-050-go-part3-design-github-account-all-steps-here.md)). It runs the `gh` CLI
only to ask for a token; git pushes, fetches and deletes remote branches. How to use these commands
is the [branches and GitHub guide](../guide/branches-and-github.md).

### 8.1 The `github` section: which account

The account jackstay acts as, so it never depends on, or changes, `gh`'s active one.

| key | meaning |
|---|---|
| `account` | required in the section: the login jackstay acts as (letters, digits, single hyphens, at most 39) |
| `remote` | the remote that names the repository and that `sync`, `start`, `tidy` fetch (section 8.2) |
| `repository` | `owner/name`, when not read from the remote's URL |
| `wait` | `timeout_seconds`, `interval_seconds`, `log_lines`: defaults for `jst checks wait`, `run-wait` and `jst land`; flags win |

**Two ways to a token**, chosen once per call:

- **Inside GitHub Actions** (`GITHUB_ACTIONS=true`): `GH_TOKEN` only; `account` is not read and
  `GET /user` not asked (an installation token cannot answer it). No `GH_TOKEN`: exit 2.
- **Elsewhere**: the account is `JACKSTAY_GITHUB_ACCOUNT`, else `github.account`; its token comes
  from `gh auth token --hostname github.com --user <account>`, which does not switch `gh`'s active
  one. `GET /user` once per call: another login is exit 2. An account not signed in is exit 2
  naming `gh auth login --hostname github.com`; a keychain or TLS failure is named apart. A
  `GH_TOKEN`, `GITHUB_TOKEN`, `GH_HOST` or enterprise variable is ignored, and said once.

Without `github.account`, outside Actions, `jst checks`, `jst land` and `jst lint pr --pr` exit 2 and `jst tidy`
skips `pr-merged`; offline commands need none.

**The account is the API's, not git's.** git's credentials (the URL's user, a credential helper,
which for `gh` answers with the *active* account, an SSH key) are not verified. Before a push or a
deletion, `jst land` checks that every effective push URL of the remote (`pushurl` and rewrites
included) names the pull request's repository, and the deletion requires GitHub to confirm the
merged head's repository, branch and SHA. jackstay never rewrites a remote or git's settings.

**The repository** is `github.repository`, else the remote's configured URL (`insteadOf` not
applied); a pull request's URL wins. A host other than github.com is exit 2.
`JACKSTAY_GITHUB_API_URL` (tests) must be loopback http.

**Retries.** Only reads are retried, on 5xx and network errors: four calls about 1, 2 and 4 s apart
(±50 %), inside the deadline. Writes are never retried; a lost answer is settled by reading again.
A primary rate limit waits for its reset inside the deadline, else exit 1; a secondary one honours
`Retry-After`.

**Checks** are one GraphQL query of the head's `statusCheckRollup`, paged to the end: the newest run
of each check name per suite, and other apps' commit statuses. A cancelled check is superseded only
when a bounded listing of runs for the commit shows a newer run of the same workflow (and the same
event and branch when known); that run's matching job is judged, pending until it appears. Buckets:
SUCCESS pass; SKIPPED, NEUTRAL skipping; FAILURE, ERROR, TIMED_OUT, ACTION_REQUIRED,
STARTUP_FAILURE fail; CANCELLED cancel (failing); anything else pending. No checks at all is
pending. The head is compared after the rows are read, and the pull request's identity again before
landing.

A pull request is found by its tip with GraphQL `search`. A failed step's log is its job's log cut
by the step's times, else the last lines, saying so.

### 8.2 The remote and the default branch

The remote is `github.remote` (one that names no remote is an error), else `origin`, else what the
local `main` (then `master`) tracks, else the only remote; anything else is an error naming them.
The default branch is the remote's as fetched (`<remote>/HEAD`, else `/main`, `/master`), else the
local `main`, else `master`. `jst land` takes the base from the host's own default branch.

### 8.3 `jst checks` and `jst land`

    jst checks wait [PR|URL] [--timeout S] [--interval S] [--lines N] [--any-head]
    jst checks status [PR|URL]
    jst checks run-wait WORKFLOW [--ref BRANCH|SHA] [--repo URL] [--timeout S] [--interval S] [--appear S]

Sessions that wait on GitHub by hand write many loop shapes around `gh pr checks`, some of them
wrong; these commands replace them ([W-006](../decisions/W-006-tidy-and-github-tools.md)).

- `wait` waits until every check on the pull request's **current** head settles (default: this
  branch's pull request); a red check prints its failing step's log if time remains (`--lines`
  per check). One deadline covers lookup, requests, retries and optional error detail.
  `--timeout 0` allows one look with a ten-second request budget. A head that moves while waiting
  is exit 4 (checks for the old head say nothing about the new one), or with `--any-head` is
  followed. `status` is the same, once. Every check is waited for: `jst checks` does not read the
  base's rules.
- `run-wait` waits for one workflow run to complete, on a branch or a commit (a SHA prefix of 7 or
  more); the run may take `--appear` seconds (default 120) to be scheduled.

Defaults: `--timeout` 1800 s, `--interval` 20 s, `--lines` 25, or the `github.wait` values.
Exit: 0 fine; 1 not fine, the reason printed; 2 the request was wrong (also no account, a wrong
login, a host that is not github.com); 3 still pending at the deadline; 4 the head moved while
waiting; 5 an external format is not what jackstay assumes.

Landing a change (`jst land`, `jst land status`, `jst land find`) is specified in
[land.md](land.md): the `land` section, the hosting adapter, who may merge, required checks and the
exit states. They replace 0.5.x's `jst gh pr-land`, `pr-status` and `pr-find`; `jst checks`
replaces `jst gh ci-wait`, `ci-status` and `run-wait` with the same flags.

### 8.4 `jst tidy`

The guard's advice for deleting branches and worktrees: `jst tidy` asks git, GitHub and the process
table first ([W-006](../decisions/W-006-tidy-and-github-tools.md)). It fetches, reports, and removes
only with `--fix`. An open pull request keeps a branch whatever git says.

| A branch is finished when | It is kept when |
|---|---|
| every commit is on the default branch, the remote's or the local one (`merged`) | it is the default branch, or checked out in a kept worktree |
| merging it into the default branch changes no file and takes no work back (`adds-nothing`, the guard's test) | a pull request from it is open (`pr-open`) |
| a landed batch took it at this very tip: a local batch branch that is finished (merged, adding nothing, or the head of a merged pull request whose squash is not reverted), or a batch merged into the default branch, holds a member commit of it, every one of them in effect, the newest naming its tip (`batch-landed`, section 8.7) | its batch's landing cannot be told: GitHub was not asked or could not say while a commit of the default branch names the batch, or its merged pull request's landed commit is not found (`batch-landing-unknown`); a batch branch whose landing is undone or unknown is kept too (`batch-landing-undone`, `batch-landing-unknown`) |
| GitHub lists a merged pull request from it whose head is or holds its tip (`pr-merged`) | it has commits after its merged pull request's head |
| with no pull request of its name, GitHub's search by its tip finds a merged one whose head is or holds it (`pr-merged`) | a pull request that search finds is open |
| | none of the above can be shown (`own-work`) |

A worktree is removed when its branch is finished (detached: its commit is on the default branch or
held by a ref) and:

- `git status` shows nothing modified, staged or untracked, and no file is skip-worktree or
  assume-unchanged;
- no ignored path is classed `keep` by the main checkout's `paths.classes` (section 3.2; a folder
  git names whole is looked into when an entry of another class could cover something inside it),
  and the salvage and unclassified ones total at most `paths.salvage_limit_mb`. Classes that cannot
  be established (`config.ClassesAt`: a `jackstay.json` whose `extends` or `paths` is unusable) keep
  every finished worktree (`classes-unknown`); no `jackstay.json` at all means `jackstay:legacy@1`. Disposable ones go
  with the worktree; salvage and unclassified ones are moved first into one kept `jst trash` entry
  (`trash.Salvage`: a folder of the worktree's name holding them with their layout, kept
  `trash.keep_days` whatever `trash.keep` says, put back by `jst trash restore`). A move that fails
  moves back what it moved and keeps the worktree. The main checkout's classes decide, not the
  worktree's own `jackstay.json`: the branch is finished, and its file cannot make its own files
  disposable;
- it is not locked and not the main checkout;
- no process works in it, `jst tidy` included, and the view of processes is complete (section 5.2).

`--fix` judges each item again without fetching, then runs `git worktree remove` without `--force`
and `git update-ref -d refs/heads/<name> <tip>` at the tip judged; an item called off ends 1.
Records of named worktrees whose folder is gone are pruned; a sweep leaves them and exits 1.
Remote branches are not touched. Whatever cannot be shown keeps its item, reported: no GitHub (no
`pr-merged`), a failed fetch (old refs), an unreadable or partial process view (every worktree,
always inside the sandbox), an unusable `jackstay.json` (`jackstay:legacy@1`'s classes). A line
that keeps a worktree for its files names the entry, its origin (`jst check --effective --origins`)
and what to change. Exit 0 nothing
finished is left; 1 something finished stays or a removal failed; 2 a wrong request. Not seen:
stashes, other hosts, a process holding a file from elsewhere.

**`jst tidy --projects`** looks at the jackstay home instead of a clone: which project folders no
checkout uses (#183). It is a mode of `jst tidy` because it reports first and deletes with `--fix`;
`jst cache prune` deletes at once. Outside it are the names jst itself uses there (a leading dot,
the test cache's folder, by default `cache`) and links. A folder is deleted when all of these hold:

- it holds no file in `receipts`, `reviews` or `ids`: what a project cannot make again is never
  deleted here, since nothing in the folder proves the project gone. The report names it and `jst
  trash PATH`;
- no checkout it names is there: the one in its `guard-seen` mark and its known clones
  (`clonestate.Known`);
- the project is neither expected nor the working folder's; while that one's `jackstay.json` cannot
  be used, every folder is kept;
- it holds only what jst writes in a project's folder;
- nothing in it has changed for `testcache.KeepDays` (30) days;
- no `*.lock` in it is held, no process works in it, and the view of processes is complete.

`--fix` judges each folder again and deletes it through `trash.Delete`, logged first. Written limits: a
project moved elsewhere, on a disk that is not mounted or in a folder that cannot be read, and unused for that long looks gone and
loses its old journal and outputs; what starts to use the folder between the last look and the deletion is
not seen.

### 8.5 `jst sync`, `jst start` and `jst cards assign`

([W-007](../decisions/W-007-tools-from-the-usage-study.md)).
**`jst sync` merges only** ([W-019](../decisions/W-019-repeated-findings-mean-redesign.md)):
`--rebase` is exit 2, because a rebase can write over or delete an ignored file neither end's tree
has. It fetches (section 8.2) and refuses (exit 2) a merge, rebase, cherry-pick or revert under way,
uncommitted or untracked work, assume-unchanged or skip-worktree files, or a detached HEAD. On the
default branch it fast-forwards; elsewhere it merges with `git merge`'s message. A conflict ends 1,
the files named and the merge left in place.

**The ignored file.** A three-way merge writes over an ignored file silently, so HEAD is first
compared with the merge's result made in memory (`git merge-tree --write-tree`): a path it adds that
is untracked here, holds untracked files, or meets a file where a folder must be stops the sync
(exit 1, named). Both merges run with `--no-overwrite-ignore`.

`--push` pushes exactly this branch to its upstream (`git push <remote> HEAD:<branch>`, with `-u`
the first time), never a bare `git push`; it is decided before the merge.

**`jst start NAME`** fetches and makes the branch on the fetched default branch (or `--from REF`),
with no upstream, in a worktree at `.claude/worktrees/<name>` when git ignores that folder, else
`<main checkout>-worktrees/<name>` (`--path` chooses; `/` becomes `-`). With no default branch git
can name it asks for `--from`. An invalid name, an existing branch or folder, or a `REF` that is
not a commit is exit 2.

**The binding.** `jst start NAME --card ID` (repeatable) binds the branch to the cards it is work
for: `{"branch": NAME, "cards": [ID, …]}` in
`<git common dir>/jackstay/bindings/<first 24 hex digits of the name's SHA-256>.json`, replaced whole
(`durable.WriteAtomic`) and removed when the list empties. It is not in git's configuration: a
sandbox that lets a session write the clone's jackstay folder often denies `<git common dir>/config`
([W-158](../decisions/W-158-what-0-8-0-adds-for-a-harness.md)). An ID with no card file, a project
with no `cards` section, and an ID with a comma or a space, which a `Card:` line could not hold, are
exit 2 before anything is made.

**The card policy** (`landed.ReadPolicy`) is what every command that binds or reads bound cards
judges them by: `cards.dir`, `cards.id`, `cards.exclusive` and `cards.binding_defaults` of the
committed `jackstay.json` on `cards.branch` (its `extends` read there too), never the checkout's
file or the start commit's. `landed.ResolveBranch` says which copy of that branch: the
remote-tracking one (`github.remote`'s when it is set, else `origin`'s, else the first remote that
has it), unless the local branch is ahead of it; `jst cards` reads the same one. Only the names of the
branch and of the remote come from the checkout's file, whose `cards` and `github` sections must
both be usable (else exit 2): a mistake in `github` never means another remote's copy. Nothing is fetched for it: `jst start` reads
after its own fetch. A card's file is looked for at the commit the branch starts from, then on that
branch (`Policy.CardFiles`). The branches the policy lets no card be bound to are `cards.branch` and
`release.base` (exit 2). `jst start --card`, `jst cards assign` and `jst cards unassign` read the policy
as last fetched (a start after its own fetch) and refuse (exit 2) a project with no `cards` section
there. `jst land` reads it after its fetch of the base, whose remote it asks first when the base is
`cards.branch` (`ReadPolicyFetched`), and `jst batch add` as last fetched.

**`jst cards assign ID...`** binds a branch that is there (`--branch`, else the checked-out one; a
detached HEAD without it is exit 2) to more cards, the union written whole and nothing written when
it has them all. It judges the cards as a start does, at the branch's tip, read under the name's lock:
what held the name before may have made the branch again elsewhere. Git failing to answer is exit 1,
in the policy and the card files too; exit 2 is what the caller can correct. With `--json`,
`unreadable` lists the binding files that may hide a holder, so `held` never passes for complete.
**`jst cards unassign`** takes the given cards, or all, out of the binding. The
branch need not exist, and without IDs the file goes whatever it holds, so the errors about a file
that cannot be read name this command. With `--json` each prints one object, errors
included (`{"error": {"code", "message"}}`), and says errors and notes on stderr too. Neither writes
the known clones. Their locks have one bound of 30 seconds together, below that of an MCP call; past
it they exit 4.

**The spellings of a name.** A loose ref is a file, so where the file system folds case (git's
`core.ignorecase`) git finds `Fix-Parser` for `fix-parser`, makes `feature/two` as `Feature/two` beside
`Feature/one`, and leaves HEAD spelled as `git switch` was asked. There the store takes such names for
one: the binding's file and the name's lock are those of the case-folded name
(`cardbinding.Spelling.Key`), elsewhere of the exact one. Whatever compares branch names for a binding,
`cards.branch` and `release.base` included, compares their keys, and what is printed is the name git
lists (`cardbinding.Listed`), when there is one. `jst start` checks the new branch out, and
`jst batch new` marks it, under that name: once refs are packed, git finds no other.

**The name's lock.** A branch name has a clone-wide lock: an exclusive `flock` on
`<git common dir>/jackstay/locks/branch-<hash of the name>.lock` (`cardbinding.Lock`, the shared
`internal/flock` file lock), which the kernel gives back when the process ends, however it ends.
Only its holder makes or deletes the branch of that name, or writes or removes its binding, so
none of `jst start`, `jst cards assign`, `jst cards unassign` and `jst tidy --fix` sees another half done.
`jst start`:

1. takes the lock (waiting for a tidy or another start that holds it), then, with `--card`, each
   card's lock (below); when they are not all free within five minutes, exit 4;
2. refuses (exit 2) a branch of the name that is already there, writing nothing: of two starts of
   one name the second finds the first one's branch; then, with `--card`, refuses (exit 1) a
   bindings folder it cannot write, and reads the branches that hold its cards. It names them on
   stdout after its worktree, at the end of its output, where `jst mcp` reads them from a run's log;
   a binding of another branch that cannot be read is a line that names its file. An exclusive start
   (below) ends here instead: exit 3 for a held card, 1 for such a file;
3. removes a binding the name still has, whatever its file holds (a branch deleted without jst left
   it: no branch has the name, and this start holds it);
4. makes the branch alone (`git branch --no-track NAME COMMIT`);
5. with `--card`, writes the binding, the whole list in one write;
6. adds the worktree (`git worktree add PATH NAME`) and records the clone, then gives the lock
   back. A failure there, a
   failing `post-checkout` hook included, keeps the branch and its binding: `jst start` names the
   branch, the worktree that remains, and `jst tidy --fix --branch NAME`, and exits 1. A branch
   deleted by hand since step 4 is said to be gone, and its binding is removed.

**Held cards.** A card is held while a branch whose binding names it is checked out in a worktree
of this clone, as `git worktree list --porcelain` gives them (the main checkout included, and a
worktree whose folder is gone until `git worktree prune`, as git still counts its branch checked
out). Nothing is stored and nothing expires: the lease is derived each time from the binding and
the worktree list (`cardbinding.Held`), so removing the worktree (`jst tidy --fix`) ends that hold,
and a bound branch with no worktree holds nothing. Other clones have their own bindings and worktrees
and are not seen: two clones can each start one card. `jst cards held [--json]` lists what is held.
`cards.exclusive` (off by default) makes a held card a refusal: `jst start --card` and `jst cards assign`
exit 3, print a `card held` line per holder (card, branch, worktree, tab-separated) and write
nothing, and stderr names the `jst cards unassign` that ends each hold. `--exclusive` or `--shared` of
the call goes before the key. When a checked-out branch's binding cannot be read, an exclusive
command exits 1 and names the file. Only checked-out branches count, so two assigns made before either
branch is checked out both pass. A shared assign takes no card lock, so an exclusive one at the same
moment may miss it.
A card has a clone-wide lock beside the names' (`card-<hash of the ID>.lock`,
`cardbinding.LockCards`): `jst start --card` takes its cards' after the name's, in sorted order,
and holds them from its look at the held cards to its worktree, so of two starts of one card under
two names the second waits, then names the first as a holder. An exclusive `jst cards assign` holds them
from that look to its write. Whatever takes more than one of
these locks takes the name's first and the cards' in sorted order, so none waits while holding a
lock its waiter holds; `jst tidy --fix` takes no card lock (removing a worktree only ends a hold).
`git worktree add` runs in a process group of its own and inherits the name's and the cards' locks
(`gitcli.Git.Inherit`, the files as its descriptors 3 and up): a start that ends while git goes on
leaves them held until git and its hooks have ended, so no other start reads the card's holders before
the worktree that holds it is there. A known limit: a process a hook leaves running after a
successful start inherits the locks too, and holds the name and its cards until it ends.

A start stopped between steps 4 and 5 leaves a branch with no binding: an absent binding, never
part of one and never an older branch's. Starting it again is refused for the existing branch;
tidy the branch and start again. `jst tidy --fix` takes the same lock before its last look at a
branch, judges it again under the lock (checked out anywhere? still finished at the tip judged?),
deletes the ref only if it still is (`git update-ref -d` at that tip) and removes the binding, then
gives the lock back. So tidy never judges a branch a
start has made and not yet checked out: it waits, then finds it checked out and keeps it. Every change
tidy makes to a branch's name happens in one hold of that name's lock: a worktree on the branch is
judged again under it (the same branch at the same commit, still finished), removed, and the branch
judged again and deleted with its binding before the lock is given back. A worktree whose
branch's lock tidy had to wait for is kept for that sweep: its survey, which takes no lock, may
have seen it while a start was still publishing it. A clone has one
`jst tidy --fix` at a time, from its survey to its last removal (an exclusive flock on
`<git common dir>/jackstay/locks/tidy.lock`; a second one says it waits, and waits; a plain
`jst tidy` takes no lock). So a worktree path a sweep judged is freed only by that sweep, and
`jst start` refuses a path that is taken: no other worktree can be made at it before the sweep
removes it, and tidy need not tell one worktree at a path from another.

**Reading the bindings.** `internal/cardbinding` reads and writes them. A file at an existing
branch's own hash name that does not parse, names another branch or holds no list of IDs is an error
naming the file, never read as no card: a lost binding must not read as none. Any other name in the
folder, a write cut short (`.….partial`) included, is not read. `Cards` reads one branch's file;
`Bound` lists the bindings of the branches the clone has, asked of git once, so the binding of a
branch that is gone reads as none. A lookup that fails is said, never taken for no binding (a detached HEAD is no binding).
Its readers beside the commands that write it are `jst land`, which without `--card` takes the bound
cards for it unless a flag or `cards.binding_defaults` says no ([land.md](land.md) section 3),
`jst batch add` (section 8.7), `jst cards held` and the board of cards (section 4.6); `jst review` and
`jst brief` never read it ([W-157](../decisions/W-157-jackstay-helps-the-harness-decides.md)).

**A branch that goes without jst.** Its binding stays: a branch deleted and made again under the name
(a harness restoring a worktree) is bound as before, and `git branch -m` leaves the binding on the
old name (`jst cards assign --branch NEW` binds the new one). `jst start` removes it when it takes the
name, `jst cards unassign --branch NAME` when asked, and `jst tidy --fix` with neither `--branch`
nor `--worktree` sweeps the bindings of all gone branches (a plain `jst tidy` notes them), looking for
each branch again under its name's lock just before the removal. A known limit: a branch git makes
between that look and the removal, without jst's lock, loses its binding.

Exit for `jst sync` and `jst start`: 0 done or nothing to do; 1 a conflict or git refused; 2 the
request; for a start also 3 a held card refused, 4 a lock not free in time. `jst cards assign` and
`jst cards unassign`: 0 done; 1 git refused, or the clone folder or a binding cannot be used; 2 the
request; 3 held (assign); 4 busy; 5 git answered in an unexpected shape.

### 8.6 `jst owner`

Reads what the person said in a Claude Code transcript ([W-006](../decisions/W-006-tidy-and-github-tools.md)):
typed, queued (a typed copy within 5 s shown once) and `AskUserQuestion` answers in both spellings
(`The user answered:`, `Your questions have been answered:`), a declined question being its own
kind. `--session` is a substring of a session file's name or `all` (default the newest); `--grep`
is case-insensitive RE2; `--stats` shows where the session's tool calls went. The transcripts are in
Claude Code's projects folder (`CLAUDE_CONFIG_DIR`'s, else the account's), under the checkout's real
path with every non-ASCII-alphanumeric character as `-`.

Exit 0 read (filters matching nothing still 0, said); 1 nothing to read; 2 a bad request; 5 the
transcript format or place changed (a transcript with no message from the person is a changed
format); 6 a widget answer in an unknown spelling.

### 8.7 `jst batch`

A batch gathers slices, each as one commit, and lands through one change request
(`internal/branch/batch.go`). Its state is git's alone: the branch, its first commit `Batch: NAME`,
and the `Batch-member: SLICE@TIP` lines of its commits (a branch name may hold `@`; the commit
follows the last one). No file, ref or config key of jackstay's records it.

- **`jst batch new NAME`** is `jst start NAME` (section 8.5, the same flags) with `marker`: the
  empty commit `Batch: NAME` is made on the start commit with `git commit-tree` before the branch,
  and the branch is made at it, so the branch is born marked.
- **The batch** is read over the default branch as it is here (no fetch): the commits of
  `DEFAULT..NAME`, one of whose subjects is exactly `Batch: NAME` (else exit 2). Each member is at
  the tip of its last member line.
- **`jst batch add SLICE`** runs in the batch's checkout holding the batch name's lock
  (`cardbinding.Lock`, the one `jst start` and `jst tidy --fix` take) from its first look at the
  batch to its commit or conflict, so two adds never share the checkout's index; then sync's
  refusals (a merge, rebase, cherry-pick or revert under way; uncommitted, staged or untracked
  work; hidden files), on the local branch SLICE, HEAD and SLICE's tip each read once:
  1. the tip the batch holds is SLICE's tip: nothing to add, exit 0;
  2. `land.alone` (the batch checkout's `jackstay.json`): a path of a named set that the slice's
     own commits change (`git log --name-only TIP ^HEAD ^DEFAULT`, and `^PREV` on a re-add; merges
     name none) refuses the slice, exit 1, naming the set and the paths;
  3. the message: subject (`--subject`; without it, a slice of one own commit, merges aside, takes that commit's
     subject and a slice of several is exit 2), a blank line, the union (`cards.Rules.UnionOf`) of the bound cards
     (`cardbinding`, first; each `(closes)` with `--closes`; none with `--no-binding-defaults`, or
     with `cards.binding_defaults` false and no `--binding-defaults`: `--closes` is then exit 2) and
     the Card lines of the slice's own
     commits (`TIP ^HEAD ^DEFAULT`, and `^PREV` on a re-add), the slice's revert lines, and
     `Batch-member: SLICE@TIP`. With `--closes`, `card-closes-open` judged at TIP is a warning.
     The card policy is that of `cards.branch` as last fetched (section 8.5); without one, a slice
     that is not bound, or added with `--no-binding-defaults`, goes in with its items kept as written
     and no `bound cards:` line, and a bound one is exit 2. When the slice is bound or one of the two flags is
     given, `bound cards: ID, ID (policy at COMMIT)`, or `none`, is said on standard output before
     the merge;
  4. **first add**: the merge's tree (`git merge-tree --write-tree`) must write over no untracked
     file (sync's check), then `git merge --squash --no-overwrite-ignore TIP` and one commit. A
     conflict is left in place, the message written to `SQUASH_MSG`, exit 1 (when it cannot be
     written, the error says so and prints the message to commit with). git adds `# Conflicts:`
     lines when that commit is made, and `--no-edit` keeps them (cleanup `whitespace`), so the
     advice is `git commit --no-edit --cleanup=strip`;
  5. **re-add** (a member line names `PREV`): PREV must be an ancestor of TIP (else the slice was
     rewritten, exit 1); `git merge-tree --write-tree --merge-base FROM HEAD TIP` (git 2.40 or
     later) gives the tree with only FROM..TIP applied. FROM is PREV, unless the slice has merged
     the batch since: when `merge-base(HEAD, TIP)` holds the batch commit that recorded PREV, FROM
     is that merge base, so a conflict the slice resolved in the merge goes in as resolved. A
     conflict changes nothing, exit 1; else
     `git read-tree -u -m HEAD TREE` and one commit `Batch: update SLICE`, empty when the delta
     changes no file, so the new tip is recorded.
- **`jst batch show [NAME]`**: ahead and behind the default branch, the members with the slice
  commits past each recorded tip (none when the branch is gone; exit 1 when they cannot be
  counted), the union of the commits' Card
  lines, the commits, and the open change request from the branch (`OpenChanges`; any error is a
  line, exit 0).
- **`jst batch blame CHECK [NAME]`**: `test.checks` (schema 6, `{"CHECK": ["SET", ...]}`, read
  from the checkout's `jackstay.json`; a set must exist and hold no `~/` glob, refused at load)
  gives the sets; a check with no entry is exit 2 naming the key. For each member, at the tip its
  newest member line names, the paths of `git log --name-only TIP ^NAME ^DEFAULT` (add's own-commit
  selection with the batch in place of HEAD and no `^PREV`, so every commit the batch holds of it
  counts, re-adds included; merges name none) are matched against the sets with
  `PathSet.Matches`, in any case, as `land.alone` is: a rule that names suspects judges more, never
  less. The members touching one are printed with the set and paths, exit 0; none is a line on
  stdout, exit 3, apart from git refusing (exit 1), so a program can tell "no member" from "not
  known". `--json` gives `{check, batch, members: [{branch, tip, sets: [{set, paths}]}]}`, which
  `jst mcp`'s `batch.blame` answers with. The
  answer is as fine as the map: one umbrella check mapped to every set names most members.
- **After landing**, a slice that does not overlap another adds nothing to the default branch
  (`adds-nothing`, section 8.4). Slices that touched the same lines, or whose lines a later slice
  rewrote, do not merge cleanly once the batch resolved them, so tidy reads the batch's commits
  (`batch-landed`, section 8.4), from one of two sources: a local batch branch (`DEFAULT..NAME`)
  that tidy finds finished, or a batch merged into the default
  branch (a merge on its first-parent line since the slice whose other parent's first-parent line
  reaches `Batch: NAME`). A batch branch is finished when it is merged into the default branch,
  adds nothing to it, or is the head of a merged pull request (`pr-merged`, the same lookup as for
  any branch, made once): a squashed batch stops adding nothing as soon as the default branch
  changes the lines it resolved again, and the pull request still says it landed. Then the squash
  must still be in effect on the default branch: the commit since the batch whose subject ends
  `(#N)`, as the host writes it, reverted by none in effect (`This reverts commit H`, or the host's
  `Reverts OWNER/REPO#N`). When no such commit is found (a rebase landing, an edited title) the
  landing cannot be told and fails closed: the slices are kept (`batch-landing-unknown`, naming
  #N). Without GitHub (`--no-github`, offline, a failed lookup) a batch's slices are kept the same
  way, with a note, only when a commit of the default branch since the batch names it (a line
  `Batch: NAME`, a list item of a squash's message included, or one of its member lines);
  otherwise the batch is no more likely landed than any branch and its slices are own-work. A
  batch branch whose landing is undone (its squash or its merge reverted, `batch-landing-undone`)
  or unknown is kept whatever its own verdict: it is the only record of its members. Each batch
  branch is judged before any slice. Over the source's commits, child before parent, a commit is in effect
  unless a later commit in effect reverts it (`This reverts commit H`, H whole or a prefix;
  `Reverts OWNER/REPO#N`, the commit whose subject ends `(#N)`), so a
  revert of a revert restores it; for a merged batch every commit since the slice counts, a revert
  on the default branch too, and the merge itself must be in effect (a revert of the merge, `git
  revert -m 1` or a host's revert button, takes the whole batch back out). A merged batch branch
  has no commits over the default branch, so it is read only as a merged batch, whether its
  branch is here or gone; a squash reverted on the default branch makes the batch branch add
  something again, so it is no source. A slice is finished when the source has at least one member commit of
  it, every one is in effect, and the newest names exactly its tip. The member lines of a squash's
  message are never read: a revert there names a commit that is not on the default branch, so it
  cannot be judged. A batch landed by a squash is known by its branch while that is here: tidy reads
  every local batch before it judges anything, and `--fix` keeps what it read when it removes the
  batch, so one sweep removes the batch and its slices; a batch branch deleted by hand first leaves
  its slices kept. A slice with commits past its recorded tip, or one a member commit of which was
  reverted, is kept: the safe direction, the branch stays for a person to judge.

Exit: 0 done or nothing to add; 1 refused (`land.alone`, a rewritten slice, nothing of its own), a
conflict, or git refused; 2 the request; 5 git answered in an unexpected shape.

## 9. Receipts and the baseline: `jst test -- COMMAND`, `jst receipts`, `jst baseline`

`jst test <scope>` is [testing.md](testing.md) and builds on this section. `jst test -- COMMAND` is
the raw form: any command, judged, recorded and keyed by the tree. How to use receipts is the
[tests guide](../guide/tests.md).

### 9.1 `jst test -- COMMAND`

It reads `lock` and `receipts` only and runs the command in a process group (section 5.2), locked
only when asked (section 5.4); every run is recorded. A green, counted run stores a **receipt** keyed
by the tree; for a command opted in, a receipt of the same key is printed and nothing runs. A
`"reuse": false` command is still keyed, and a repeat is logged as `would-hit`. With the lock on,
the lookup is made before the lock and again under it.

### 9.2 The key

A SHA-256 over:

- the project's name, the command's words, its folder relative to the checkout, jackstay's version;
- each input's path, kind (file, link, missing), permission bits and content. Inputs are the tracked
  files under `receipts.inputs` and the untracked files the committed `.gitignore` files do not
  ignore, less `receipts.exclude`, plus `receipts.extra_files`. Only committed ignore rules hide a
  file (`.git/info/exclude` and global ignores hide nothing). The working tree is read, not the
  index. A link is its target's name, and its content when it is a file. An `exclude` pattern
  matches the whole path from the root (`*.md` at the root, `**/*.md` anywhere);
- what each `receipts.toolchain` command prints, the system's version and build, the machine kind,
  and every variable matching `receipts.env`; `MAKEFLAGS`, `MFLAGS` and `MAKEOVERRIDES` always
  (less the job server's address);
- the commits `receipts.refs` name and HEAD's merge bases with `receipts.merge_bases` (a command's
  entry may add to both);
- the input lists, the evidence and veto patterns;
- HEAD's commit, only with `receipts.include_head`.

No key (no receipt, no reuse, no `would-hit`) when: there is no `jackstay.json` or no
`receipts.inputs`; an input is not a plain path inside the checkout or the inputs are no file; a
folder (a submodule) or a link to one is an input; a `.gitignore` is untracked, differs from HEAD or
is hidden by assume-unchanged or skip-worktree (except an untracked one inside an already ignored
folder); a ref cannot be resolved, a toolchain command fails (60 s each) or git fails (120 s each).
`jst receipts key -- COMMAND` prints the key, its material and whether a receipt would be reused.

**Not in the key**, so tests depending on them are not candidates for reuse: unlisted variables;
ignored files the build reads (a `.gitignore` outside the inputs unless in `extra_files`);
anything outside the checkout; empty untracked folders; flakiness.

### 9.3 Outcomes, evidence and the veto

The last `jst test:` line on standard error names exactly one outcome. The outcomes, their
meanings and exit statuses are one table, in the [tests guide](../guide/tests.md#read-the-last-jst-test-line).
The contract behind it:

- `passed` only when the command ran now, ended 0, its output was read to its end, its tests were
  **counted** above zero and no veto line was seen. Nothing else is `passed`, and only `passed`
  stores a receipt.
- `exited-0`: ended 0 with nothing to count its tests (no `evidence` pattern, or the `exit` judge);
  the line reads `outcome=exited-0 (no test count: not proof that tests ran)`. Never a pass in any
  count. A command with `swift test` in its words and no `judge` or `evidence` in its entry is read
  by the `swift-test` judge (either engine will do); when that judge cannot read the output, the
  command stays `exited-0`.
- `failed` with status 1 when the status was 0 but a veto line was seen; otherwise the command's
  own status.
- `unjudged` (77) when the output could not be read to its end, a leftover could not be confirmed
  gone, or the evidence group matched something that is no number.
- `stopped` / `stopped-waiting`: asked to stop after the start, or while waiting for the lock
  (nothing ran); it ends by that signal. `gave-up` (75) and `not-started` (2) ran nothing; a
  command that cannot start is 127. `timed-out` (124) is a scope's (testing.md section 3);
  `skipped`, `not-run`, `left-to-ci` and `needs-other-system` are a graph's ([land.md](land.md)
  sections 7.2 and 7.4).

A command's own 2, 75–78 shows as `failed`, so the line, not the status, is read. An unwritable
record line adds a `WARNING` just before it and never turns a pass into a failure.

**Counted** is the entry's `evidence` pattern, one number group summed over matching lines of both
streams (`Executed ([0-9]+) tests?`): a floor, not a total. A `veto` pattern names a failure line
whatever the status, with or without evidence. Escape sequences are removed first; scope judges are
[testing.md](testing.md) section 2. If a leftover holds the output open (`server &`), the group is
stopped so the last line is read; not read within 10 s is `unjudged`.

**Output.** Each run's output is kept in `~/.jackstay/<project>/outputs/<run_id>.log` (the newest 30 of
the runs that ended; one with no end is not counted and is kept up to a week) and named in its record. A run that did not pass prints up to 40
failure lines and the output's path before its outcome line ([testing.md](testing.md) section 7).
A reuse prints the receipt on standard error, nothing on standard output.

### 9.4 When a receipt is written, removed and used

**Written** (receipt schema 3: `schema`, `key`, `outcome`, `project`, `command`, `seconds`,
`evidence_count`, `started`/`started_epoch`, `ended`/`ended_epoch`, `material`, `jackstay`,
`run_id`, `worktree`, `head`, `branch`) only when: status 0; the output read to its end; no veto;
evidence above zero; a key could be made; the key after the run equals the key before; no input was
rewritten meanwhile, even to the same content (identity and times compared); and no run of the same
key failed after this one started. Why a pass stored none is its record's `not_stored_kind`:
`no-key`, `tree-changed`, `input-rewritten`, `failed-since`, `write-failed`, `no-evidence`.

**Removed** before the key's command runs again, so a stopped or failed run leaves none. A run that
does not pass leaves a failure note (`<key>.failed.<when>-<process>`, one file each, never
rewritten): a pass that started before the newest note stores nothing, and a receipt whose run
started before it is never used. **Pruned**: whoever writes a receipt or note removes the project's
receipts and notes older than the larger of `receipts.max_age_hours` and 24 hours.

**Used** only when all hold:

- the command is in `receipts.commands` by its exact words (`argv`) with `"reuse": true` and a
  usable `evidence` pattern (`argv_prefix`, longest match, is for `"reuse": false` only);
- `receipts.env` and `receipts.toolchain` are written out;
- no `--no-reuse` and no `JACKSTAY_NO_REUSE`;
- the branch is not in `receipts.no_reuse_branches` (default `main`, `master`), and HEAD is not the
  commit such a branch, local or any remote's, points at (a detached HEAD at `origin/main` is
  `main`);
- the receipt is at most `receipts.max_age_hours` old (default 72; up to five minutes in the future
  counts), holds this key and `passed`, has this jackstay's schema, and no failure note is newer
  than its run's start;
- the reuse can be written to the record.

So on `main` the command always runs. `jst receipts list` lists stored receipts.

### 9.5 The run record and `jst receipts stats`

`~/.jackstay/.all/runs.jsonl`, one JSON object per line, written before any span describes it
(observability.md section 9). Every line has `at`, `epoch`, `event`, `project`, `command`, `key`,
`version`, `worktree`, `head`, `branch`, `clean` (`git status --porcelain` was empty when the run
began), `base` and `merge_base` (the commit of `refs/remotes/origin/HEAD` and HEAD's merge base
with it; null without one), `asked` (`changed`) for a run of a whole `jst test changed` (no `--base`, range or test names), and
`inside` (the outer run's id) for a run nested in a `jst test` of the same project, which every
count skips. A run's last line (`gate`, or a scope's `run` outside a gate) adds `clean_at_end`,
`tree` and `graph` (testing.md section 5). `jst land` reads `clean`, `clean_at_end`, `base`,
`merge_base` and `asked` (land.md section 3.4); `jst test passed` reads those of the last line. A
started command writes two lines joined
by `run_id` (`<nanoseconds hex>-<pid>`):

- `start`, just before the command starts: `run_id`, `pid`, `started_epoch`, `locked`;
- `run`, when it has ended: `run_id`, `pid`, `locked`, `outcome`, `started_epoch` and `ended_epoch`
  (the command's own), `seconds`, `evidence`, `receipt_removed`, `output`, and per outcome
  `evidence_count`, `stored` or `not_stored` and `not_stored_kind` (`passed`, `exited-0`); `status`
  and `veto_line` (`failed`); `why` (`unjudged`); `signal` (`stopped`). A scope adds its fields
  ([testing.md](testing.md) section 7).

At 16 MiB the file becomes `runs.1.jsonl`, in place of the one before, and a new one begins, under a
lock of the file itself; every reader takes both, the older first, and reads again when the file was
turned over meanwhile. So the record holds its newest 16 to 32 MiB, and older runs leave
`jst receipts stats`, `jst stats` and `jst baseline`. A kept output whose run began before the record
does counts as one of a run that ended.

A `start` with no `run` is a run that died silently or still goes; reports call it `unfinished`.
`gave-up` and `stopped-waiting` are `run` lines with `waited_seconds` and no `run_id`. Beside them:
every `reused` (`saved_seconds`, `lookup`, `receipt_of`) and every `would-hit` (`reason`,
`saved_seconds`, `receipt`, `forced`). A `would-hit` is counted from the record, not a stored
receipt: the key's last `passed` run counted tests, is within the age limit, and no run of the key
failed or ran nothing since. So a project that never gets a receipt is still measured.

`jst receipts stats` sums runs, reuses and seconds saved per project (`exited-0` apart; forced runs
apart). Every failure falls towards running the command; the one way to a false green is an input
the key does not hold (section 9.2).

### 9.6 `jst baseline`

It measures one project over UTC days from transcripts, git and the run record, changing nothing.
The `baseline` section (or `--config`) gives `kinds` (a name and an RE2 pattern over one simple
command; `gate` marks one before a merge), `merge_unit`, `branch` and `transcripts`. It reports test
runs by kind (attempted, refused, denied, started, wall time; a call under 5 s is not timed),
merges, overlap of gate runs (with `--also` projects), Bash commands today's guard would refuse
(`--examples FILE` writes them; private text), and the run record's outcomes, reuses and lock
evidence.

**Whether simultaneous runs cause a problem** ([W-005](../decisions/W-005-lock-off-by-default.md))
splits recorded runs by what ran beside them for at least 5 s: `other` (another project's run),
`same` (only the same project's), `alone`. Per split: `runs`; `not_well` (`failed`, `unjudged`,
`stopped`); `then_passed_unchanged` (the key passed again in a run starting after the failure and
ending within two hours, its tree unchanged). `lock_evidence.shown` is true only when the span is
at least 7 days (`span-under-7-days`), with at least 50 runs (`under-50-runs`) on at least 5 days
(`runs-on-under-5-days`), at least 20 alone (`under-20-alone`), at least 5 re-passed failures beside
another run (`under-5-repassed-beside`), at a rate at least 3 times the alone rate and above zero
(`rate-not-3-times-alone`); `why_not` names each that failed. It shows a correlation, never a cause,
and is a proposal, never a switch.

Not seen: Codex sessions, terminal runs outside a session, results behind `| tail`, runs not
through `jst test`, runs with no or a moved key.

## 10. Versions, checks and practices ([W-037](../decisions/W-037-current-go-and-dependencies.md))

Each was the newest release at its source when pinned:

| what | version | released |
|------|---------|----------|
| Go (`go.mod`: `go 1.27.0`, `toolchain go1.27.5`) | 1.27.5 | latest stable on go.dev/dl when pinned |
| mvdan.cc/sh/v3 (the guard's parser) | v3.14.1 | 2026-09-06 |
| golang.org/x/sys (`flock`, the process table on darwin) | v0.50.0 | 2026-11-06 |
| golang.org/x/sync (`errgroup`) | v0.25.0 | 2026-10-15 |
| github.com/google/go-github/v93 (`internal/githubapi`) | v93.0.0 | 2026-10-15 |
| go.opentelemetry.io/otel, `/trace`, `/sdk`, and `proto/otlp` with protobuf | [observability.md](observability.md) section 1 | |
| goreleaser (`go run` pinned in the justfile and `release.yml`) | v2.20.2 | 2026-11-12 |
| golangci-lint | v2.15.0 | 2026-10-16 |
| govulncheck (golang.org/x/vuln) | v1.9.0 | 2026-10-11 |
| gosec | v2.30.0 | 2026-10-23 |
| golang.org/x/net (`internal/sitelinks`'s HTML parser; not in the binary) | v0.63.0 | 2026-11-17 |
| Hugo (`go run` pinned in the justfile; the site, section 6) | v0.170.1 | 2026-11-17 |
| the Hextra theme (`site/go.mod`) | v0.13.0 | 2026-09-29 |
| FlexSearch (vendored in `site/assets/lib`, the version Hextra names) | 0.8.143 | the npm registry |
| actions/checkout, actions/setup-go, extractions/setup-just (`gate.yml`, `release.yml`, `pages.yml`) | v7.0.1, v7.0.0, v4 | pinned by full commit hash |
| actions/configure-pages, actions/upload-pages-artifact, actions/deploy-pages (`pages.yml`) | v6.0.0, v5.0.0, v5.0.1 | pinned by full commit hash |

A tool runs pinned (`go run module/cmd@version`), never `@latest`; an update changes its line here
and in the justfile (and `release.yml`). Each workflow action is pinned by its full commit hash,
its version in a comment.

**Checks** are `just` recipes ([W-035](../decisions/W-035-justfile-not-makefile.md)): `check`
(gofmt over `cmd` and `internal`, `go vet`, golangci-lint v2 per `.golangci.yml`, shellcheck on
`install.sh`), `go` (`tests/go.sh`: `go vet`, every test with `-race`, a build), `integration`
(`//go:build integration`, real git or processes, `-race`), `security` (govulncheck; gosec at high
severity and medium confidence, `.claude/` left out) and `docs` (the site built with no warning or
broken link; the documents' own checks, links and anchors and every decision listed, are the Go
tests of `internal/docs`, which `x-repo` runs: section 6). **The gate**
([W-040](../decisions/W-040-python-frozen-tests-by-change-readable-names.md)) is the `gate` scope
of `jackstay.json`: a node whose `deps` are the scopes `x-check` (`just check`), `x-go` (every unit
and integration test, once, with `-race`, judged from `go test -json`), `x-repo` (the tests of
`internal/docs`, which read every tracked file, kept out of `x-go` so that a change to documents
alone does not rerun it), `x-sec` (`just security`) and `x-docs` (`just docs`), run as a task graph ([land.md](land.md) section 7). `just gate` still
runs the recipes in order for a quick local pass; it is not what CI runs. Outside it: `terminal` (needs a terminal the sandbox refuses; run
before an install), `guard-latency` (timing is no pass or fail on a shared machine) and the scope
`x-harness` (`//go:build harness`, macOS only): the built `jst` binds, unbinds and starts branches in
a linked worktree under a `sandbox-exec` profile like an agent harness's, which lets a session write
the shared git folder but not git's config, its hooks, any worktree's `config.worktree` or the
pointers of the session's own worktree (`.git` and `commondir`); the pointers of other worktrees, one
made later included, stay writable. No CI job runs it; `jst test uncovered` on a Mac does. The justfile
sets `GOCACHE`, `GOMODCACHE`, `GOLANGCI_LINT_CACHE` and `HUGO_CACHEDIR` for every recipe.

**The workflow** `.github/workflows/gate.yml` has one job, `jst test ci (linux)`, which runs
`bin/jst test ci` (every scope whose `ci` names `linux`, each once) on `ubuntu-latest` for every
pull request, push to `main` and by hand; `release.yml` runs the same before GoReleaser: Go from `go.mod`'s toolchain line, read-only permissions,
credentials not kept, a 30-minute limit, a pull request's older run cancelled. `main` requires it, and `card-line`.
The Vitest producer check runs separately. There is no macOS job
([W-083](../decisions/W-083-no-macos-job-in-ci.md)): `*_darwin.go` is checked by the maintainers'
`jst test uncovered` on a Mac before an install and a release: on macOS no scope is covered by CI,
so it runs every scope, and its pass is the record `jst install` from a checkout needs
([land.md](land.md) section 7.6).

**Practices:**
- The commit is injected at build (`-X …/internal/version.Commit`), else the build info's
  revision (`+changes` dirty, `unknown` none). No logging library: spans in the journal.
- Strict JSON (`internal/strictjson`, `encoding/json/v2`) refuses unknown and repeated members,
  trailing data and oversize. Atomic writes: temporary file, `Sync`, `Rename`.
- Interfaces declared where used, faked by hand; standard `testing`, no assertion library; tests
  clear inherited `JACKSTAY_*` and work in `t.TempDir()`.
- Outside reads retry with jittered backoff inside the context; writes never retry; no goroutine's
  error is lost (`errgroup`). Shipped texts are `//go:embed`ded.
- Not taken: lenient config libraries, RFC 7807 errors, `os.Exit` below `main`, `@latest`, unpinned CI.

## 11. Not in this spec

Ideas kept for later are not specified here, and nothing of them is built until it becomes a spec.
Among them: a mail hook, not built. jackstay keeps no merge queue of its own; a person queues a
change in the host's ([land.md](land.md)).
