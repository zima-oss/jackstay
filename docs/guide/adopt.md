# Adopting a project

You get jackstay's files into a project with one command, `jst adopt`, and commit them. It writes
`jackstay.json`, the block in `AGENTS.md` that tells agents which `jst` commands to use, the guard
hook, and the workflows a project's sections need, and it tells you what it will not decide for
you.

## Adopt a project

```sh
cd my-service
jst adopt
```

```text
jst adopt: project my-service (/home/you/my-service), no profile
changes (4):
  agents-block                 AGENTS.md: new, with the block
  claude-md                    CLAUDE.md: new: @AGENTS.md (Claude Code reads CLAUDE.md)
  hook:guard                   .claude/settings.json: add the guard hook (PreToolUse, Bash, jst-guard)
  jackstay.json                jackstay.json: new: $schema, jackstay_schema, project
conflicts (0)
```

`jst adopt` alone (or `--plan`) prints the changes and the conflicts and writes nothing. Write them,
check that nothing is left, and commit:

```sh
jst adopt --apply
jst adopt
git add jackstay.json AGENTS.md CLAUDE.md .claude/settings.json
git commit -m "Adopt jackstay"
```

From jackstay 0.6.0, `jst adopt` also writes the `land` section, which says who merges a change
(see [branches and GitHub](branches-and-github.md#the-land-section)). Before it does, `--apply` asks
one question at the terminal:

```text
Who merges this project's changes (land.autonomy)?
  1) The agent merges when the required checks pass; the paths `land.human_paths` lists need a person (recommended)
  2) The agent prepares; a person merges.
Answer [1]:
```

Without a terminal, give the answer as `--autonomy merge-when-green` or `--autonomy prepare`;
`--apply` without it exits 2. An answer the file already has is kept unless `--autonomy` gives
another, which the plan's notes say. The section adopt writes lists `.claude/settings.json` in
`human_paths`; add `jackstay.json` or `.github/workflows/**` there if a person must land them. Answer
once per machine with `jst setup` and adopt offers that answer first.

`jst adopt` owns four places and changes nothing else:

| Place | What jackstay writes |
|---|---|
| `jackstay.json` | created with `jackstay_schema` and `project` (and, from jackstay 0.6.0, an editor schema association) when missing; a profile's defaults added where the project has no value; never a value you set |
| `AGENTS.md` | the tools block, between two `jackstay-adopt` markers; `CLAUDE.md` holding `@AGENTS.md` when there is no `CLAUDE.md` |
| `.claude/settings.json` | the guard hook (`PreToolUse`, matcher `Bash`, `jst-guard`), every other key kept |
| `.github/workflows/` | `card-line.yml` when the project has `cards` or `changes`; `release.yml` when it has `release` |

Run `jst adopt --apply` again each time you add a section to `jackstay.json`: the block then tells
agents about the new tools, and a workflow is written when its section appears. A second
`--apply` with nothing new leaves the files unchanged. If an apply stops partway, rerun it with the
same options: it checks the previous attempt against the files on disk and applies the rest.

When Claude Code's sandbox is on and may not yet write what jst needs in this project, `--apply` ends
by naming `jst setup`, which grants it in your own `.claude/settings.local.json`
([the sandbox](claude-code.md#the-sandbox)); adopt never writes that file.

Every flag and exit status: `jst adopt --help`.

## The AGENTS block

The block lists, one line per task, the `jst` commands this project has enabled: run tests, wait,
background, branches, discard, the guard, GitHub, review, cards, numbers, changelog, releases, what
happened, healthy here. It names only commands the installed jackstay has and sections the
project's `jackstay.json` has. Claude Code reads it through the `CLAUDE.md` that holds
`@AGENTS.md`, or through a `CLAUDE.md` that is a symbolic link to `AGENTS.md`. A `CLAUDE.md` that
links to another file of the repository is read through; one that links out of the repository, or
to nothing, gets a note, since `jst adopt` cannot see whether it reads `AGENTS.md`.

```sh
jst adopt --block
```

prints the block this project gets. Never edit inside the `jackstay-adopt` markers: `jst adopt`
finds a hand edit by its hash and stops with the conflict `agents:edited`. To change the block,
change `jackstay.json` or the profile: a profile adds lines (`agents.rules`) or leaves items out
(`agents.leave_out`).

## The questions

Some of how jackstay behaves in a project is the project's choice, so adopt asks rather than
assumes. With `--apply` on a terminal it asks each question `jackstay.json` does not answer yet,
recommended answer first, and offers this machine's answer from `jst setup` when there is one:

| Question | Answers, recommended first | Written to |
|---|---|---|
| `reviewer`: who runs `jst review` | `codex`, `claude-code`, `codex,claude-code` | `review.use` |
| `chat`: the agent chat in this repository | `off`, `on` | `chat.enabled` (asked once `jackstay.json` is schema 3) |

A value the project already sets is never asked again (an empty `review.use` counts: each run then
names its reviewer). Without a terminal adopt writes no answer, and the plan's `choices` say what
applies and how to choose. `--reviewer` and `--chat` answer without a question and are written over
the project's value:

```sh
jst adopt --apply --reviewer codex,claude-code --chat off
```

Who merges (`land.autonomy`) is asked the same way, with `--autonomy`. Which test scopes CI runs is
not asked yet.

## Conflicts

A conflict is a difference `jst adopt` must not decide. With any conflict left, `--apply` writes
nothing at all. Each conflict has a stable ID:

| ID | When | Settled by |
|---|---|---|
| `agents:edited` | the text between the markers was edited by hand | move your lines outside the markers, then `--accept agents:edited` |
| `agents:markers` | the markers are malformed | fixing the file by hand |
| `agents:link` | `AGENTS.md` is a symbolic link (jackstay writes only the repository's own files) | making it a file; a `CLAUDE.md` linking to `AGENTS.md` is fine |
| `link:<path>` | a file adopt would write has a symbolic link on its path (for example `.claude` linked elsewhere, for `.claude/settings.json`) | making the linked folder a real one, then running adopt again |
| `workflow:<name>:unmarked` | a workflow of that name exists and is not jackstay's | `--accept`, or an exception |
| `workflow:<name>:edited` | a jackstay workflow was edited | `--accept`, or an exception |
| `file:<path>:missing`, `file:<path>:present` | the profile requires or forbids a path | the change the profile names, or an exception |
| `jackstay.json:<key>:missing` | the profile requires a key | adding it, or an exception |
| `scope:<name>:missing`, `scope:<name>:runner` | the profile requires a test scope, or how scopes are run | changing the scope, or an exception |
| `jackstay.json:invalid` | the file with the profile's defaults would not pass `jst check` | changing your value |
| `hook:settings-unreadable` | `.claude/settings.json` is not a JSON object | fixing the file by hand |

`--plan` also shows the conflicts only `--apply --pin` would meet, each beginning with that command.

`--accept ID` lets `--apply` overwrite the one thing that conflict protects, for this run only. An
exception keeps a conflict on purpose, with a reason, in `jackstay.json`:

```json
"adopt": {
  "exceptions": {
    "file:Makefile:present": "moving to a justfile after the 2.0 release"
  }
}
```

## Bring a project up to date

After you install a newer jackstay, `jst doctor` reports a project that has drifted from it. The
workflows download the jackstay release pinned in `adopt.pin`; `--pin` moves the pin to the running
version, and without it the pin never moves.

`jst adopt --apply --pin` moves the pin and writes the workflows that download it, in one pull
request. Keys the new version adds to `jackstay.json` come after it: until that pull request lands,
CI still runs the old release, which rejects a key it does not know.

The upgrade from 0.5.x to 0.6.0 takes two stages, each a pull request; the plan holds only the one
that is due, and a blocker names what waits on you:
[Upgrading from 0.5.x](upgrading.md#2-each-project-one-pull-request-at-a-time). The exception
`upgrade:workflows` takes your own words, such as
`"release.yml downloads v0.6.0; build.yml downloads none"`. Record a profile's digest
(`--profile-sha256`) in the schema-3 step or after it: before, it is refused.

The generated `card-line.yml` and `release.yml` download the pinned Linux archive and check
`checksums.txt`. For releases with build attestations, set the repository variable
`JACKSTAY_PROVENANCE=attestation`; the workflow then requires a GitHub attestation for the pinned
tag, source repository and jackstay release workflow before unpacking. For older releases, an
independently recorded archive digest can be set as `JACKSTAY_LINUX_AMD64_SHA256` (64 lowercase
hex digits). Update that digest when moving the pin. When both variables are set, both checks must
pass. With neither variable, the workflow warns that the checksum is an integrity check only.

A session can do the update with this prompt:

> Bring this project up to date with jackstay. Run `jst adopt --plan` (with `--profile <path>` the
> first time, if there is one). Settle each conflict it lists: do the migration as the project's
> own work, or add an exception with its reason to `jackstay.json`'s `adopt.exceptions`. Look at
> each workflow the plan lists as the project's own: keep it, or remove from it what jackstay's
> workflows now do. Before
> `--accept …:edited`, move the project's own lines out of the text the plan shows will be
> replaced; never edit inside the `jackstay-adopt` markers. Then run `jst adopt --apply` with the
> accepted IDs (and `--pin` if the pin is to move). Then `jst adopt --plan` must exit 0. Run `jst doctor` and the project's gate, and
> list in each pull request each conflict and how it was settled.

## `jackstay.json`

The nearest `jackstay.json` at or above the folder a command runs in is the project's file. It is
read strictly: one JSON object, no key twice, an unknown key is an error, so a misspelt safety
setting is never silently off. Every section is optional; a command is stopped only by a broken
section it reads.

```sh
jst check
jst patterns
```

`jst check` names every problem in the file (exit 2) and warns about the test section; put it in
your project's own gate. `jst patterns` lists the patterns that are not RE2, Go's dialect (no
lookaround, no backreferences).

### Versions of the file

`jackstay_schema` says which jackstay a file was written for, so an older jackstay refuses a
newer file with "upgrade jackstay" rather than half-reading it:

| `jackstay_schema` | Needed for |
|---|---|
| 1 | `guard`, `test`, `receipts`, `lock`, `baseline`, `trash`, `telemetry` |
| 2 | `cards`, `ids`, `records`, `changes`, `procs`, `release`, `github`, `review`, `adopt` |
| 3 (jackstay 0.6.0 and later) | `$schema`, `land`, `chat`, `brief`, `status`, `adopt.profile_sha256`, `test.selection`, `review.reviewers.<name>.mcp_servers`; a scope's or step's `deps`, `selector`, `report`, `reports`, `empty_exit`, `xcresult_bundles`, and a scope's `ci` and `systems`; a receipts command's `judge`, `report`, `reports`, `empty_exit`, `xcresult_bundles` |
| 4 (jackstay 0.7.0 and later) | `lock.scope`; the `guard.rules` entries `sleep-wait`, `poll-loop`, `test-runner` and `gh-watch`, and `git-worktree`, which has no effect since 0.8.0 and which schema 6 dropped; a scope's or step's `inputs`, `exclude`, `refs`, `merge_bases`, `env_unset`, `umask`, `run_tmpdir` and `"kind": "setup"`, and a scope's `focus` and `{files}` in its `run` |
| 5 (jackstay 0.7.2 and later) | `extends`, `paths`, `worktrees`; schema 5 no longer reads `guard.regenerable` (give those names `"disposable"` in `paths.classes`) |
| 6 (jackstay 0.8.0 and later) | `paths.sets`, which `test.selection.rules` (`{"set": NAME, "scope": S}`), `land.human_paths` and `guard.rules.<id>.paths` name in place of globs; `land.alone`; `test.checks`; `test.pre_pr`; `cards.series` and `cards.template` (`jst cards new --from-review`); `cards.exclusive` (whether `jst cards assign` and `jst start --card` refuse a held card); `cards.binding_defaults` (whether `jst land` and `jst batch add` take the cards a branch is bound to); `guard.output`; the `guard.rules` entry `large-output`. Schema 6 refuses the `guard.rules` entry `git-worktree` (delete it; `jst adopt` does when it moves the file) |

A project whose workflows download a pinned jackstay (`adopt.pin`) must keep to what that release
reads. **Do not add `$schema` or another schema-3 key while the pin is older than 0.6.0**: the
pinned jackstay would refuse the whole file. `jst adopt` keeps to this: it writes `$schema` and
schema 3 only for jackstay 0.6.0 or later, and refuses to add a schema-3 key while the project is
pinned to an older release. Schema 4 is the same one release on: **do not add a schema-4 key
while the pin is older than 0.7.0**; `jst adopt` refuses to, and moves the file to 4 only when it
adds one, so a file without them keeps its number. Schema 5 is the same with 0.7.2, and more: with
a jackstay of 0.7.2 or later a new file is written at 5, and `jst adopt --apply --pin` moves a file
whose pin then reads 5. Moving, adopt writes an `extends` of the presets it detects (build tools'
files, agents' folders, a Mac; in a linked worktree, also those in the main checkout), leaving out
one that clashes with the file's own classes, and turns `guard.regenerable` into disposable
`paths.classes` entries; `--plan` on a file that stays below 5 says what it would write
([Upgrading to 0.7.2](upgrading.md#upgrading-to-072)). When you move the pin, land the workflows that
download it before a change that adds keys of the newer schema: until then, CI still runs the older
release.

From 0.6.0, `$schema` names the [JSON Schema](https://github.com/zima-oss/jackstay/tree/main/schemas)
of one release, at its tag, for example
`https://raw.githubusercontent.com/zima-oss/jackstay/v0.7.3/schemas/jackstay.schema.json`, so your
editor completes keys and flags wrong types and values. Move the tag in the URL when you move the
pin. The schema cannot express rules about paths, other fields or Go regular expressions:
`jst check` remains the authoritative check.

| Section | What it configures | Guide page |
|---|---|---|
| `$schema`, `jackstay_schema` (required), `project` | the editor schema, the file's version (1 to 6, see above) and the project's name | here |
| `guard` | `regenerable` folder names, your own `deny` rules, each rule's level | [guard](guard.md) |
| `test` | scopes, steps, judges, timeouts, leftovers | [tests](tests.md) |
| `receipts` | what goes into a tree's key, which commands may reuse a receipt | [tests](tests.md#receipts) |
| `lock` | the machine-wide lock for heavy runs (off by default) | [tests](tests.md#the-machine-wide-lock-jst-lock) |
| `baseline` | the kinds of test run `jst baseline` counts | [tests](tests.md#measuring-jst-baseline) |
| `procs` | `jst bg`'s default and maximum deadline | [background](background.md) |
| `trash` | whether `jst trash` and `jst discard` keep what they delete, and for how long | [guard](guard.md#delete-with-a-log-jst-trash) |
| `github` | the account jackstay acts as, the remote, wait defaults | [branches and GitHub](branches-and-github.md) |
| `land` | who merges (`autonomy`), the merge method, extra required checks, paths only a person lands | [branches and GitHub](branches-and-github.md#the-land-section) |
| `review` | reviewers, brief, severities, round limit; present (even `{}`), the AGENTS block tells agents about `jst review` | [reviews](review.md) |
| `cards`, `ids`, `records` | the `Card:` line, number series, one-file records | [records](records.md) |
| `changes`, `release` | changelog entries, versions and the release workflow | [releases](releases.md) |
| `adopt` | the workflows' pin, the profile, kept exceptions | here |
| `brief` | `max_age_hours`: how long a saved brief stays fresh (default 168, 1 to 720) | `jst brief save --help` |
| `status` | `repos`: the repositories `jst status` reads when none are named | `jst status --help` |
| `chat` | session chat | [session chat](session-chat.md) |
| `telemetry` | the journal's retention and how command text is recorded | [observability](observability.md) |

### A real example

This is close to jackstay's own `jackstay.json`: a Go project whose checks are `just` recipes.

```json
{
  "jackstay_schema": 2,
  "project": "jackstay",
  "receipts": {
    "inputs": ["."],
    "exclude": [".claude/**", ".idea/**"],
    "toolchain": [["git", "--version"], ["go", "version"]],
    "env": ["JACKSTAY_*", "GO*"]
  },
  "test": {
    "judge": "steps",
    "timeout": 1800,
    "scopes": {
      "gate": {
        "run": ["just", "gate"],
        "when": "before a finished step is pushed, and before an install",
        "evidence": "Ran ([0-9]+) tests?",
        "veto": "^FAILED"
      },
      "x-go": {
        "run": ["just", "go"],
        "when": "after any change to cmd/, internal/ or go.mod",
        "evidence": "Ran ([0-9]+) tests?",
        "veto": "^FAILED"
      },
      "x-docs": {
        "run": ["just", "docs"],
        "when": "after a change to documents",
        "judge": "exit"
      }
    }
  },
  "ids": {
    "W": {"files": "docs/decisions/W-{n}-*.md", "width": 3}
  },
  "procs": {"default_minutes": 30, "max_minutes": 240}
}
```

### Keep policy and local credentials separate

Configure project policy in `jackstay.json` so linked worktrees can share it. Keep machine-specific
authority and transient identities in the relevant launcher, credential store or invocation.

| Capability | Project configuration | Local or per-run input |
|---|---|---|
| Session chat | `chat.enabled` and bounded message, pending, session and retention settings | MCP host registration, session label, optional reconnect token |
| Landing | `land.autonomy`, `land.method`, `land.checks`, `land.human_paths` | The GitHub account's sign-in, `--prepare` or `--confirm` for one run |
| Structured tests | `test.scopes`, judge, report names, selector and duration settings, path selection | Test ID, revision or base to test |
| Review | Reviewer commands, options, selected reviewers and limits | Local provider authentication and optional invocation override |
| Installation and adoption | Profile and pin when a project needs them | Installer arguments, local permissions and external trust credentials |

The editor schema describes keys, types, ranges and selected choices. Runtime checking still
validates Git refs, RE2 syntax, file relationships and other rules that use local state.

## Profiles

A profile carries an organisation's rules, so that many projects adopt jackstay the same way. It is
one JSON file of data, kept outside jackstay (in a repository of your organisation, say), passed
once with `--profile`.

| Key | What it does |
|---|---|
| `files.required`, `files.forbidden` | paths that must or must not exist (with what replaces a forbidden one) |
| `scopes.required`, `scopes.run_with` | test scopes every project declares, and the commands scopes may start with |
| `jackstay_json.required`, `jackstay_json.defaults` | keys a project must set; sections and keys added where missing |
| `workflows.<name>` | the organisation's own workflow templates, replacing jackstay's of the same name |
| `values` | names its templates use as `@@name@@` |
| `agents.rules`, `agents.leave_out` | lines added to the AGENTS block; block items left out |

The example profile, with every capability: [docs/profiles/example/profile.json](../profiles/example/profile.json),
with its own [card-line workflow](../profiles/example/workflows/card-line.yml), which runs on
self-hosted runners.

```sh
jst adopt --profile ../org-profile/profile.json            # the plan with the profile
jst adopt --apply --profile ../org-profile/profile.json    # recorded in jackstay.json's adopt.profile
jst adopt                                                   # later runs need no flag
```

For a reviewed organisation profile, adopt a portable bundle pinned by its SHA-256. Get the
expected digest through a trusted channel, not from where you downloaded the bundle:

```sh
jst profile verify --sha256 "$expected" policy.bundle.json
jst adopt --plan --profile policy.bundle.json --profile-sha256 "$expected"
jst adopt --apply --profile policy.bundle.json --profile-sha256 "$expected"
```

The apply records `adopt.profile` and `adopt.profile_sha256`; later runs reread the same bundle and
refuse a changed digest, a loose profile or a missing bundle. Keep the bundle at the recorded path
in linked worktrees too. Your own settings outside the profile's defaults stay in `jackstay.json`.

To upgrade or roll back, keep each released bundle at its own path (`policy-v1.bundle.json`,
`policy-v2.bundle.json`) and run the same verify and apply with that bundle and its digest:

```sh
jst profile verify --sha256 "$v2_digest" policy-v2.bundle.json
jst adopt --apply --profile policy-v2.bundle.json --profile-sha256 "$v2_digest"
```

A profile is refused as a whole (exit 2) when a key is unknown, a path leaves its folder, a
workflow's `uses:` is not pinned to a full commit hash, a template uses an undefined `@@name@@`, or a
default would not pass `jst check`.

## What can go wrong

- **`jst check` exit 2 after an edit**: the message names the key.
- **A newer schema**: a file written for a newer jackstay is refused with the advice to upgrade.
- **The workflows download a release you have not published**: they download `adopt.pin` from
  jackstay's public releases. Move the pin after installing a new version
  ([Bring a project up to date](#bring-a-project-up-to-date)).
- **A block fitted by hand without markers** is not recognised: remove it, and let `--apply` append
  the generated one.

The design: [adopt.md](../design/adopt.md), [the AGENTS block](../design/adopt.md#8-the-agents-block).
