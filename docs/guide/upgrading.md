# Upgrading from 0.5.x

jackstay 0.6.0 reads a 0.5.x project's `jackstay.json` as it is, except a `resume` key under
`test.scopes` or `test.steps`, which `jst check` names for you to delete. Upgrade the machine
first, then each project in two stages, so a project's CI, still pinned to 0.5.x, never meets a
key it cannot read.

## 1. The machine

Update as in [Install](install.md#update); `jst version` then prints `jackstay 0.6.0`. Then:

```sh
jst setup --plan
jst setup
jst doctor
```

`jst setup --plan` shows what setup would change, and `jst setup` applies it at a terminal. It asks,
once per machine, who merges a change and who reviews; adopt offers those answers
first. Run in a project, it also narrows what Claude Code's sandbox may write there: the folders `jst`
writes from inside
it, and no longer receipts, gate marks or review rounds, so run `jst test` and `jst review` outside
the sandbox ([Claude Code](claude-code.md)). `jst doctor` names anything left to fix.

## 2. Each project, one pull request at a time

A file with `"jackstay_schema": 3` is refused by 0.5.10 and 0.5.11, and the project's CI downloads
the jackstay its `adopt.pin` names. So adopt moves a project in two steps, each a pull request
merged before the next: the pin with the workflows that download 0.6.0, then schema 3 with the
`land` section and the other files. You do not sequence them; the plan does:

```sh
jst adopt --plan
```

Repeat, on the merged base each time, until the plan finds nothing to change:

1. `jst adopt --plan` names the step that is due, and any blocker that waits on you.
2. `jst adopt --apply` (with `--pin` when the step is the pin) writes what the step needs: the pin
   and the workflows, or schema 3 with the `land` section, adopt's answers and the AGENTS block.
   Land it.

Adopt asks, at a terminal, who merges and who reviews, and, in the schema-3 step, whether the agent
chat is on; each answer goes to `jackstay.json`. Without a terminal, the plan names the flag for
each: `--autonomy`, `--reviewer`, `--chat`. If the project keeps a workflow adopt does not
manage, the plan waits until a person confirms, with the exception `upgrade:workflows`, that none
of them still downloads an older jackstay.

[Adopting a project](adopt.md) explains the plan and its conflicts; every new key is in the
[configuration reference](../reference/configuration.md).

## Upgrading to 0.8.0

0.8.0 reads `"jackstay_schema": 6`, and files at 1 to 5 as before. `jst adopt --plan` with 0.8.0
says when the file can move (its pin, if any, is 0.8.0 or later), and `jst adopt --apply --pin`
moves it with the pin. A new `jackstay.json` that adopt writes is schema 6.

In schema 6 three keys name path sets (`paths.sets`) where schema 5 wrote globs, and the move
rewrites them in the same step, so each judges the same paths as before:

- `test.selection.rules`: the rules are grouped by scope; each scope S gets a set `scope-S` (S in
  the syntax of a set's name) holding that scope's globs in their order, and the rules become one
  `{"set": "scope-S", "scope": S}` per scope, in the order of each scope's first rule.
- `land.human_paths`: its globs go into the set `human`, and the key becomes `["human"]`; an empty
  list stays empty.
- `guard.rules.<id>.paths`: its globs go into the set `guard-<id>`, and the key names it.

An entry the project's own schema-5 file lists is a glob; an entry a profile brings stays a set's
name when a set of that name is in effect, and is a glob otherwise, so a profile's land defaults in
the old form become the set `human` too. A set of the generated name that holds the same globs is
used as it is (and written into the file when only a layer below holds it); one that holds other globs
stops the move (exit 2), naming both, and `--plan` shows it as a conflict: rename that set first. Other path lists (a scope's `inputs`
and `exclude`, the receipts keys, `paths.classes`) stay as they are. A schema-6 file with a
`{"glob": …}` rule is refused, naming `set`.

```json
"paths": {"sets": {"scope-quick": ["docs/**", "*.md"], "human": [".claude/settings.json"]}},
"test": {"selection": {"order": ["quick", "gate"], "rules": [{"set": "scope-quick", "scope": "quick"}]}},
"land": {"human_paths": ["human"]}
```

**The guard rule `git-worktree` is gone.** The guard no longer warns of `git worktree add` and
`git worktree remove`: a harness may make its own worktrees. (`git-worktree-force`, which refuses a
forced remove of a worktree with changes, stays.) A file at schema 4 or 5 that sets
`guard.rules.git-worktree` still loads, and the entry has no effect; schema 6 refuses it, and the
move to 6 drops it with a note. In a file you move by hand, delete the entry.

**Folder classes have one rule.** At schema 5 and 6 a path's class is the first with an entry that
covers it, in the order `disposable`, `keep`, `salvage`; before, the more specific entry won, then the
safer class. **A disposable entry always wins, so do not write one that can cover what you keep.**
Look at your `keep` and `salvage` entries for these changes:

- A disposable name inside a kept or salvage folder is now disposable: `vault/node_modules` under
  `"vault/**": "keep"`, `dist/.DS_Store` under `"dist/**": "keep"`. `jst tidy` deletes it with a landed
  worktree. If something there must stay, take the name out of the disposable ones and write the
  folders that can go (`"web/node_modules": "disposable"`).
- Where a disposable glob and a `keep` or `salvage` one overlap through wildcards, the overlap is now
  disposable: `web/cache/secret` under `"web/cache": "disposable"` and `"web/*/secret": "keep"`. Write
  the folders of `web/cache` that can go instead.
- A kept path in a more specific salvage folder is now kept: `.omc/plans/x.p8` under
  `".omc/plans": "salvage"` and `"*.p8": "keep"`.

Files at schema 4 and below keep every class; the move to 5 or 6 brings the rule.

**Card bindings and Claude Code's sandbox.** `jst start` keeps its locks, and the cards a branch is
bound to (`--card`), in the clone's `.git/jackstay`, and makes no branch while it cannot write there.
In a sandboxed Claude Code session, `jst setup`, run in the clone outside the sandbox, grants the folder.

### Sandbox grants move to the project

`jst setup` no longer writes `~/.claude/settings.json`. What Claude Code's sandbox may write for jst
is in each clone's own `.claude/settings.local.json`, for that project and clone alone
([why](claude-code.md#the-sandbox)).

1. In each clone you open sandboxed sessions in, outside the sandbox: `jst setup --plan`, then
   `jst setup --yes --select sandbox`. `jst doctor` there reports `sandbox-blocks-state` until you
   have, also while the old entries still work.
2. Then clean the account's file by hand; no jst command does. In `~/.claude/settings.json`, under
   `sandbox.filesystem.allowWrite`, remove the entries under `~/.jackstay/` and those ending in
   `.git/jackstay`, and keep the rest. While they stay, every project's sessions may write those folders,
   and `jst doctor` notes it. An entry for `~/.jackstay` itself lets the sandbox write evidence:
   remove it too.
3. Open a new Claude Code session.

A sandboxed session can then no longer run `jst` commands that write for another project: open the
session in that project, or run the command outside the sandbox.


**New exits of `jst start`.** Exit 4 is a lock of the branch name, or of a card, that another command
held for five minutes; exit 3 a held card, only with `--exclusive` or `cards.exclusive`. Nothing was
made after either.

**`jst status` has stages.** For a project whose cards name a `stage`, `jst status` shows a line for
each stage with open cards, and `--json` a `stages` member for each repository. Neither changes its
exit status.

**Bound cards in the `Card:` line.** `jst land` without `--card`, and `jst batch add`, take the cards
a branch is bound to; a branch nobody bound lands as before. `"binding_defaults": false` in `cards`
turns that off for the project, and `--no-binding-defaults` for one call
([how](branches-and-github.md#cards-a-branch-is-bound-to)).

**Which copy of `cards.branch` is read.** `jst cards` and `jst lint range` read the copy of the remote
`github.remote` names, when it is set, before `origin`'s. So they refuse (exit 2) a `github` section
that cannot be used, one without `account` for example, as `jst start` does; `jst check` names the
problem.

## Upgrading to 0.7.2

0.7.2 reads `"jackstay_schema": 5`, and files at 1 to 4 as before. Schema 5 says which ignored
files and folders are made again, which are worth keeping, and which must stay, in `paths.classes`,
usually through presets in `extends` ([configuration](configuration.md#folder-classes-paths)).
The guard, `jst tidy` and the test cache's clean check read these classes; no list of names is held
in code any more.

**What a file of schema 4 or below gets.** Its classes are those of `jackstay:legacy@1`, the union
of the lists earlier releases held in code, and its `guard.regenerable` names are disposable too.
Against 0.7.1 that changes a few things: the guard also lets `rm -r` delete `target`, `.gradle`,
`.cc-writes`, `.DS_Store` and the agents' runtime state; the agents' folders are salvage; and
`jst tidy` no longer keeps a landed worktree for an ignored file it cannot class: it moves the file
into the trash first, restorable with `jst trash restore`, and removes the worktree.

**Moving a project to schema 5.** Move the pin first, as for every schema:

```sh
jst adopt --plan
jst adopt --apply --pin
```

With a jackstay of 0.7.2 or later, `jst adopt --plan` on a file below 5 says what schema 5 would
hold, and `--apply --pin` writes it once the pin is 0.7.2 or later: `"jackstay_schema": 5`, an
`extends` of the presets the project shows, and its `guard.regenerable` names as `"disposable"`
entries of `paths.classes` (schema 5 refuses `guard.regenerable`). When `jst check` would refuse
the file the move writes, the plan shows it as the conflict `jackstay.json:invalid`. Adopt looks at
the project's top folder:

| it finds | `extends` gets |
|---|---|
| `package.json` or `node_modules` | `jackstay:build/node@1` |
| `Package.swift` | `jackstay:build/swift@1` |
| `pyproject.toml`, `requirements.txt` or `setup.py` | `jackstay:build/python@1` |
| `build.gradle`, `build.gradle.kts` or `pom.xml` | `jackstay:build/jvm@1` |
| `Cargo.toml` | `jackstay:build/rust@1` |
| a Mac (adopt runs on one) | `jackstay:os/macos@1` |
| `.claude`, or the Claude Code hook adopt writes in the same plan | `jackstay:agents/claude@1` |
| `.omc`, `.omx`, `.codex`, `.cursor` | `jackstay:agents/omc@1`, `…/omx@1`, `…/codex@1`, `…/cursor@1` |

Your file's own classes come first. A preset with an entry `jst check` refuses beside them stays out
of `extends`, and its entries that can stand are written into your file; the plan's notes name it.
So `guard.regenerable: [".omc"]` becomes `".omc": "disposable"` without `jackstay:agents/omc@1`:
the guard still lets the folder be deleted. `jst tidy` then deletes a landed worktree's `.omc` too,
where below schema 5 it moved the folder's files, except `state`, `logs` and `sessions`, to
`jst trash` first. To keep that, take `.omc` out of `guard.regenerable` before the move: the preset
is then listed, and the guard refuses `rm -r .omc`.

A new `jackstay.json` that adopt writes is schema 5 the same way. Check the result with
`jst check --effective --origins`, and add what your project makes beyond the presets, such as
`"dist": "disposable"`. What schema 5 leaves unclassified is salvaged by `jst tidy` and makes the
checkout unclean for the test cache when a rule outside the committed `.gitignore` files hides it,
so class what your tools write. Outside the checkout of a schema-5 project the guard deletes nothing
by name: only temporary and cache folders. `worktrees.dir` chooses where `jst start` puts worktrees.

## Upgrading to 0.7.0

0.7.0 reads `"jackstay_schema": 4`, and files at 1 to 3 as before. The keys 0.7.0 adds need 4
(`lock.scope`, a scope's or step's `inputs`, `exclude`, `refs`, `merge_bases`, `env_unset`,
`umask`, `run_tmpdir`, `"kind": "setup"`, a scope's `focus`, `{files}` in a scope's `run`, and
`guard.rules` entries for the new hints; the [table](adopt.md#versions-of-the-file) lists them),
so 0.6.x refuses such a file with "upgrade jackstay" rather than an unknown key or placeholder.
Move a project's pin to 0.7.0 and land the workflows that download it before you add one;
`jst adopt` then moves the file to 4.

## Upgrading to 0.6.3

Test passes recorded by an older jackstay do not count for `jst land` or `jst test passed`: their
run lines lack `clean_at_end`, `narrowed` and `graph`. Let runs in flight finish before you
install 0.6.3, or rerun them after upgrading.

## What was removed

A removed command runs nothing; its error names the replacement.

**Which checks stop a merge changed.** 0.5.x's `pr-land` stopped on any failed check; `jst land`
waits only for the checks the base's rules require and those `land.checks` lists; any
other check is reported and never stops the merge. Make a check that must block required on the
host, or list it in `land.checks`, before you land with `jst land`.

| 0.5.x | 0.6.0 |
|---|---|
| `jst gh pr-land` | `jst land` (`--pr` is `--change`, `--dry-run` is `--plan`, `--no-merge` is `--prepare`) |
| `jst gh pr-status`, `jst gh pr-find` | `jst land status`, `jst land find` |
| `jst gh ci-wait`, `ci-status`, `run-wait` | `jst checks wait`, `jst checks status`, `jst checks run-wait`, same flags |
| `jst test gate --resume`, a `resume` key in `test.scopes` or `test.steps` | removed: a gate runs every scope it needs each time. `jst check` names the key to delete |
| `gh pr merge`, `glab mr merge` | refused by the guard: land with `jst land` |

There is no test cache in 0.6.0: a scope that passed is not skipped, except where a receipt of the
same tree is reused ([Tests](tests.md)).

The agent chat has a new store: 0.6.0 neither reads nor imports the 0.5.x chat's messages, so
answer pending requests and read pending messages before you switch a machine. The chat's 0.5.x
tool names keep working through 0.6.x: `chat.self` is `chat.whoami`, `chat.reply` is `chat.send`
with `reply_to`, `chat.send` takes `body` for `message` and `kind: request` for a request, and
`chat.ack` marks a message `acted` ([Session chat](session-chat.md)). The hook
is now `jst hook claude`; `jst chat claude-hook` is its old name.

## What is new

- **Landing** with [`jst land`](branches-and-github.md#jst-land): push, open the change request,
  wait for the required checks, merge, or stop for a person, as `land.autonomy` says.
- **Tests as a graph** of scopes, with `deps`, and a split between what runs here and what CI runs
  ([Tests](tests.md)).
- **One overview**, [`jst status`](status.md), of this repository or of several.
- **Reviews** by Codex, Claude Code or both, in the background if you like, with only the missing
  reviewers run again after an interruption ([Reviews](review.md)).
- **Agent chat** between sessions, which rings Claude Code when a message waits
  ([Session chat](session-chat.md)).
- **Compaction briefs**, portable receipts, adoption profiles as bundles, and an editor schema for
  `jackstay.json`.

Why 0.6.0 works this way: [W-090](../decisions/W-090-the-shape-of-0-6-0.md#compatibility).
