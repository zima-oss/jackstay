# Changelog

What changed in each jackstay release, newest first. The form follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/). Releases before 0.6.0 are on the
[releases page](https://github.com/zima-oss/jackstay/releases).

## Unreleased

### Added

- `jst tidy --projects` lists the project folders of `~/.jackstay` with what each holds, and `--fix`
  deletes (logged, `jst trash list`) those with only journals, outputs and the like that no checkout uses:
  no checkout or clone the folder names is there and nothing in it changed for 30 days. A folder with
  receipts, reviews or number counters is never deleted, only named (#183).
- A branch holds a card while it is bound to it (`jst start --card`, `jst cards assign`) and checked
  out in a worktree of the clone. `jst cards held` (`--json`) lists the holders, and `jst start --card`
  of a held card makes and binds the new branch and prints a line for each holder: `card held`, the
  card, the branch and its worktree, separated by tabs. Nothing is stored: once a branch's worktree
  is gone, it no longer holds the card. Two starts of one card at
  once take turns on a clone-wide lock of the card, so the second names the first. Other clones
  are not seen (W-157).
- Release candidates: a tag `vX.Y.Z-rc.N` publishes a GitHub prerelease, signed, notarised and
  attested as a release, never the latest release and without the documentation site;
  `install.sh` installs one only when `JACKSTAY_VERSION` names it. A candidate counts as its
  release wherever a version decides a schema: its binary proposes the release's adopt step, and a
  pin to it reads the release's schema.
- `jackstay.json` has schema 6, read by 0.8.0 and later; files at 1 to 5 are read as before. A
  schema-5 file moves to 6 unchanged: `jst adopt --plan` says when it can, and
  `jst adopt --apply --pin` moves it with the pin. A new file that adopt writes is schema 6.
- The clone folder: `.git/jackstay` of a clone's main checkout, shared by every worktree of the
  clone, for what belongs to the clone (the locks of branch names and cards, and the card bindings of
  branches). `jst start`,
  `jst adopt --apply` and an applied `jst setup` sandbox repair add the clone they run in to the
  project's known clones (`~/.jackstay/<project>/clones`); `jst setup`, run in a clone, lets Claude Code's
  sandbox write its folder and the list, `jst doctor` there reports `sandbox-blocks-clone-state` while
  it may not, and `jst start` says that `jst setup` grants the folder when it adds a clone whose folder
  is not granted yet.
- A `Card:` item can say the change finishes the card: `Card: T-140 (closes)`. `jst land`,
  `jst lint pr` and, for `cards.unit` `commit`, `jst lint range` refuse it while the card's file in
  the tree judged does not say `done` or `verified` (`card-closes-open`); `jst land --closes` writes
  the `--card` cards so. `jst cards` marks closing landings (`"closes": true`), a revert
  (`This reverts commit H` or `Reverts OWNER/REPO#N`) cancels one, and `jst cards --check` adds
  `open-after-closing-landing`: a card moved back to `active`, `blocked` or `dropped` without a
  revert. A description `jst land` builds from several commits keeps their revert lines.
- A card's front matter can say `depends_on`, `blocked_on` (a question to the owner, a card or a
  link, with `since`), `decides`, `dropped_by` and `stage`. `jst lint tree` checks each where it is
  written (`card-depends-unknown`, `card-depends-cycle`, `card-blocked-shape`,
  `card-decides-unknown-series`, `card-dropped-without-decision`, `card-stage-shape`), and a new card `blocked` or
  `dropped` needs the field that says why. `jst cards --stage S`, with or without `--check`, keeps
  the stage's cards. A suffix id (`T-171a`, split from T-171) counts as its number for `first_new`
  and is no duplicate of the card it came from.
- `jst test pre-pr` runs before a pull request what CI covers on no system (#234): on a Mac with
  CI on Linux, the checks no CI runs and the macOS-only tests, never what Linux CI covers. It
  starts from the scopes `jst test uncovered` starts from, less those `test.pre_pr.skip` names
  (schema 6; absent, nothing is skipped; a skipped scope that a scope with `run` needs is refused).
  `jst test list` names what it would run; `pre-pr`, like `ci` and `uncovered`, is no scope's name.
  The agents block names it where CI covers some scope. `jst test uncovered` is unchanged.
- `jst start NAME --card ID` (repeatable) binds the new branch to the cards it is work for: one file
  per bound branch in the clone folder (`.git/jackstay/bindings`), never git's configuration, so a
  session whose sandbox denies writing `.git/config` can bind (W-158). A card with no file at the
  start commit or on `cards.branch` is refused; `cards.dir` and `cards.id` are read from the
  committed `jackstay.json` on `cards.branch`. A clone folder that cannot be written stops the start
  (exit 1) before it makes a branch. When a binding of another branch cannot be read, the start goes
  on and names the file and the `jst cards unassign` that removes it, and an exclusive one is refused
  (exit 1); `jst cards held` fails on it. `jst start`
  now makes the branch first and its worktree last, holding a lock of the name that `jst tidy --fix`
  holds while it deletes a branch, so neither undoes the other's binding; a second `jst tidy --fix`
  of a clone waits for the first; a worktree that fails (a
  `post-checkout` hook, say) keeps the branch and says what is left. Without `--card`, `jst land` names the bound cards in a new change request's description beside the
  commits' lines; `--closes` finishes them all and `--closes ID` one of them (also with `--card`).
  An open change request or a `--body-file` keeps its description unless `--closes` is given.
  `jst tidy --fix` removes the binding with the branch. A branch deleted without it and made again
  keeps its binding until a `jst tidy --fix` without `--branch` and `--worktree`, which also removes
  the bindings of branches the clone no longer has (a plain `jst tidy` notes them).
- `jst cards assign ID... [--branch NAME]` binds a branch that is there to cards, beside those it is
  bound to, and `jst cards unassign [ID...] [--branch NAME]` takes cards, or all, off a branch, one
  that is deleted too. `--json` gives one object, an error as `{"error": {"code", "message"}}`. Both
  wait at most 30 seconds for their locks (exit 4). `cards.branch` and `release.base` are bound to no
  card, by `jst start --card` too (W-158).
- `cards.exclusive` (schema 6, default false) has `jst cards assign` and `jst start --card` refuse a
  card another branch holds: exit 3, the holders on stdout, the `jst cards unassign` that ends each hold on
  stderr, nothing made or written. `--exclusive` and `--shared` say it for one call and go before the
  key, which is read from the committed `jackstay.json` on `cards.branch` (W-158).
- `jst start` and `jst batch new` end with exit 4, having made nothing, when another command holds the
  lock of the name, or of a card, for five minutes (W-158).
- `jst cards show ID`, `jst cards next` and `jst stage show STAGE` (each with `--json`) answer what is
  known of the cards (W-158). `show` gives a card's fields, the branches bound to it and those that
  hold it, its batches and what landed for it. `next` lists the ready cards whose `depends_on` are all
  closed, held ones with their holder (`--free` leaves those out, `--stage` keeps one stage).
  `stage show` has a row for each card of a stage, with its wave along `depends_on`, then `next:` and
  `blocked:`. `next` and `stage show` read cards from `cards.branch` as last fetched, never from a
  checkout or a work branch; `show` falls back to a branch bound to the card when `cards.branch` has no
  file of it, and names that branch in `source`. They fetch nothing, in a partial clone too, and change
  nothing in the repository; a shallow clone, whose history may lack a landing, is refused (exit 2), and
  a `depends_on` cycle exits 1. `jst status` has a line for
  each stage with open cards, which never changes its exit status.
- `cards.binding_defaults` (schema 6, default true) says whether `jst land` and `jst batch add` take
  the cards a branch is bound to for its `Card:` line; `--binding-defaults` and
  `--no-binding-defaults` say it for one call, and `--card` wins over both (W-158). The key is read
  from the committed `jackstay.json` on `cards.branch`: by `jst land` after it fetches the base, by
  `jst batch add` as last fetched. With the bound cards off, `--closes` without `--card` is refused
  (exit 2). Both commands say on standard output what they took, `bound cards: ID, ID (policy at
  COMMIT)` or `bound cards: none (policy at COMMIT)`, when the branch is bound or a flag is given;
  `jst land` says it with its plan and, when a change request is open, again at its end, naming then only
  the cards its description holds. No line is said when the policy cannot be read; only a call that
  would take the bound cards is then refused. `jst land` takes no bound card where the
  base has no `cards` section or its `cards.unit` is `commit`. `jst batch add` reads `cards.id` and
  `cards.dir` from `cards.branch` too, and refuses a bound card `cards.id` does not match (exit 2).
- `card-line-incomplete`: where `cards.unit` is `pr`, `jst land` and `jst lint pr` refuse a
  description that lacks a card, a `(closes)` or a `Batch-member:` line one of the change's commits
  gives, naming the commit that brought each and the full lines to paste. `jst lint pr` judges it
  with an event, `--pr`, or `--base` and `--head`; with `--body-file` alone it notes that it
  does not.
- Named path sets: `paths.sets` (schema 6) names lists of path globs that other keys refer to by
  name. A glob is written from the project's root (`**` whole segments, other wildcards within
  one) or begins `~/`; a bad name, an empty set or a glob with `..`, a leading `/` or a bad pattern
  is refused. Layers of `extends` merge sets by name.
- `land.alone` (schema 6) names path sets whose paths land by themselves: `jst land` refuses a
  batch (a change whose commits carry a `Batch-member:` line) whose own diff, from the merge base,
  touches a path of one, naming the set and the paths. An unknown set name is refused listing the
  known sets, and so is a set with a `~/` glob. Default: none.
- `jst batch`: slices gathered on one branch, one commit each, landing through one change request.
  `jst batch new NAME` is `jst start NAME` whose branch begins with the commit `Batch: NAME`.
  `jst batch add SLICE`, in the batch's checkout, squashes the slice into one commit: its subject
  is `--subject`, which a slice of several commits needs (one commit's subject, merges aside, stands in for a
  slice of one), and it carries the slice's Card lines, its bound cards (`--closes` writes them `(closes)`, with a warning when a card's file
  does not say `done` or `verified`) and `Batch-member: SLICE@TIP`; adding it again after review
  fixes brings only its new commits, as `Batch: update SLICE` (git 2.40 or later), and a
  rewritten slice is refused. A slice whose own commits touch a path of a set `land.alone`
  names is refused. One add of a batch runs at a time.
  `jst batch show [NAME] [--json]` lists the members, cards, commits and open pull request. Never a
  rebase; nothing is stored but git's branches and commits. Once the batch lands, `jst tidy` finds
  its slices finished, overlapping ones too: a slice is `batch-landed` when the batch holds its
  member commits, none reverted, and the newest names its tip. A squash-landed batch's slices are
  recognised while the batch branch is still here (through its merged pull request once the
  default branch has moved on, its squash found and not reverted; when that cannot be told they are
  kept, `batch-landing-unknown`, and so is a batch whose landing was reverted), so sweep
  with `jst tidy --fix` before deleting it by hand; a batch merged with a merge commit is read from the default branch, and a reverted
  merge or squash leaves its slices kept.
- `jst batch blame CHECK [NAME]`: for a CI check that failed on a batch, the members whose own diff
  touches a path of the sets the new `test.checks` (schema 6, `{"CHECK": ["SET", ...]}`) maps the
  check to, with the paths, or with `--json` as one object (`check`, `batch`, `members` with their
  `branch`, `tip` and `sets`); exit 3 when no member does, exit 1 when git refused (a member's tip is
  not in this clone, say), exit 2 for a check with no entry (W-158). A set named there must exist
  and hold no `~/` glob, refused when the file is read. With one umbrella check mapped to every set
  the answer is coarse.
- `jst cards new --from-review TASK ROUND --finding ID` makes a card of a review's finding (a
  deferred one, say): the number from `jst id next` of `cards.series`, the file a copy of
  `cards.template` with `id` and `from_review` (`task`, `round`, `finding`) set and the finding
  quoted after the template's text. Both keys are schema 6 with no default; while either is unset
  the command is refused (exit 2).
- `jst mcp`, a stdio MCP server that gives an agent jackstay's commands as operations with typed
  inputs and structured results: `status.repository`, `status.doctor`, `test.list`, `test.last`,
  `test.run`, `checks.status`, `checks.wait`, `review.run`, `review.check`, `branch.start`,
  `cards.new_from_review`, `cards.held`, `cards.assign`, `cards.unassign`, `cards.show`, `cards.next`,
  `stage.show`, `batch.new`, `batch.add`, `batch.show`, `batch.blame`,
  `land.status`, `land.plan`, `land.run`, `land.confirm`, `runs.status` and `runs.list`. Each runs the `jst`
  command in the checkout, and `outcome` has a word for each exit status the command can end with:
  `land.plan` is `planned` once the plan is printed, `land.status` `reported` when nothing is
  against the change or none is open (W-158). `branch.start` is
  `jst start NAME --card ID` and answers with the branch, its worktree and the cards bound;
  a held card is bound too, and `start.held` names its holder; with `exclusive`, or where the project
  sets `cards.exclusive` and `shared` is not given, it is refused (`held`), `start.held` naming the
  holder there too; `cards.assign` and `cards.unassign` bind any branch of the clone, and `cards.show`,
  `cards.next` and `stage.show` answer with what the commands print with `--json` (W-158);
  `cards.held` lists the held cards (`card`, `branch`, `worktree`); `batch.new` is a run like
  `branch.start`; `batch.add` is a run too, one per batch at a time, and `runs.status` of an ended
  add gives `batch_add`: its outcome (`added`, `nothing to add`, `not added`, `refused`, or
  `conflict` with the files still unmerged and what to run when a first add left the checkout
  mid-squash); `batch.show` gives `jst batch show --json`, and `batch.blame`
  `jst batch blame CHECK --json`, `none` when no member is named and `failed` when git refused;
  `cards.new_from_review` answers with the new card's id and path; `land.plan` and `land.run` take
  `closes_all` (every card) or `closes`, the cards finished (`--closes ID`) (W-154); they and
  `batch.add` take `binding_defaults`, and answer with `bound_cards`, the cards taken from the
  branch's binding: absent when the command said nothing of them, `[]` when it took none. What a
  command refuses is a result with its exit status and message; `invalid_argument` is only a
  malformed call, `closes` naming a card that is not in `cards`, say (W-158). Each call is an `mcp.call` span in the
  journal with its operation, outcome, refusal code, exit status or run id and its arguments that
  are names or numbers, masked; the commands it runs are recorded under it. No span of a call
  holds free text: the journal keeps only the size of the value of `--title`, `--body`, `--reason`,
  `--focus` and `--subject` in every `jst` command's words, run from MCP or a shell. A long one answers with a run id at once and runs under `jst bg`;
  `runs.status` reads its lines and, at the end, the line the command ended with. Runs are kept in
  `~/.jackstay/PROJECT/mcp-runs/` (the newest 50 of a project, for 7 days). `land.confirm` is
  `jst land --confirm` with a person's approval of the change and its head in the client in place
  of the number typed at a terminal; it never pushes, refuses another head, and is marked as a merge
  that needs that approval (W-153). `jst land`'s hand-over to a person and `jst land status` now
  print the change's head. `jst land --confirm` in a
  terminal is unchanged. `jst chat serve` now shares its MCP transport with it.
- `jst mcp` starts and serves while `jackstay.json` cannot be used. Each call reads the file as it is
  then: one that needs the settings is refused with `invalid_settings` and the problems `jst check`
  names, the others work, and once the file is repaired the next call works without a restart.
- `jst mcp`: every operation that is not read-only takes a `request_key`, so a call whose answer was
  lost with the connection can be made again and runs once. The repeat gives the run the first call
  started, or its answer. The same key with other arguments is refused (`request_key_reused`), as is a
  repeat while the first call is under way (`request_in_progress`); after a server that died before it
  recorded the end, the repeat says the outcome is unknown (a `lost` run, `outcome_unknown`). A key is
  remembered as long as a run: the newest 50 of the project, for 7 days.
- The preset `jackstay:files/secrets@1`, for a project to list in `extends`: `.env`, `.env.*`, `*.p8`,
  `*.p12`, `*.pfx`, `*.pem`, `*.key`, `*.mobileprovision` and `*.provisionprofile` are `keep`, so
  `jst tidy` keeps a landed worktree that holds one, except inside a disposable folder. Nothing lists
  it by itself, and an unclassified ignored file is salvaged as before (#272).

### Changed

- `jst setup` writes what Claude Code's sandbox may write for jst into the project, not into
  `~/.claude/settings.json`, which jackstay no longer writes: run it once in each clone, and it changes
  `.claude/settings.local.json` of the main checkout, for this project's folders and this clone's
  `.git/jackstay` alone. So a session may no longer write the ids, journal and card bindings of
  every other project. It adds the file to `.git/info/exclude` when git does not ignore it, and
  refuses one git tracks. `jst doctor` reads the project's settings files as well as the account's, so it
  sees a sandbox turned on, or off, for one project; it judges only the project it runs in, counts
  only the local file's entries, and notes those an earlier setup left there.
  `jst adopt --apply` names `jst setup` while the sandbox may not write what the project needs. After an
  upgrade, see [the guide](docs/guide/upgrading.md#sandbox-grants-move-to-the-project) (#273).
- The block `jst adopt` writes into `AGENTS.md` lists what the branch, batch and card commands do,
  with no order of work, and says a harness may make its own worktrees (W-157, W-158). Run
  `jst adopt --apply` to bring a project's block up to date. The cards item names the check that
  fits `cards.unit`: `jst lint pr` for `pr`, `jst lint range` for `commit`.
- In schema 6, `test.selection`'s rules, `land.human_paths` and `guard.rules.<id>.paths` name path
  sets (`paths.sets`) where schema 5 wrote globs: a rule is `{"set": NAME, "scope": S}`. An
  unknown set is refused listing the known ones; a set with a `~/` glob is refused for selection
  and `human_paths`; every glob of a set the guard names must be one it can apply. `jst test plan
  auto` reports a match by its set's name. A schema-6 file with a `{"glob": …}` rule is refused,
  naming `set`; schema-5 files load as before. `jst adopt` moving a file to schema 6 rewrites its
  globs into sets: `scope-S` per selection scope (one rule per scope, in the order of its first
  rule), `human` for `land.human_paths`, `guard-<id>` per guard rule, so each key judges the same
  paths; a generated name that a set of other globs has stops the plan (exit 2), one of the same
  globs is reused. An entry a profile brings that names a set in effect stays a reference. When
  `paths` cannot be used, `test`, `land` and `guard` sections that name its sets cannot be used
  either, and say so. A new file's `land.human_paths` is `["human"]`, with
  `paths.sets.human: [".claude/settings.json"]`.

- `jst cards` and `jst lint range` read the copy of `cards.branch` of the remote `github.remote`
  names, when it is set, before `origin`'s, as `jst start` and `jst land` choose their remote. A
  `github` section that cannot be used is refused (exit 2), no longer passed over.
- `jst mcp`'s `branch.start` is a run, like `land.run`: it answers with the run's id, and once it
  ended with exit status 0 `runs.status` gives `start` (`branch`, `worktree` and `cards`, an empty
  list for a branch bound to none). A fetch, a wait for the name's lock or a `post-checkout` hook no
  longer ends it at the 50 seconds of a call, with the branch made and nothing said.
- `test.selection`, `land.human_paths` and the guard's `guard.rules.<id>.paths` match paths with one
  shared matcher, the one `test.selection` used: the same meaning as before (`**` whole segments,
  other wildcards within one), and linear in the path's length however many `**` a glob has.
- The top scope of `test.selection` is the last entry of its `order`, whatever its name: no scope
  named `gate` is required, and an unmatched path or an empty range selects the top. Without
  `test.selection` the top is still `gate`. `jst land`'s local pass counts a pass of the base's top
  scope beside `jst test changed`.
- `jst test` keeps the outputs of the newest 30 runs that ended; an output whose run has no end (one
  still going, or one that died) no longer counts toward the 30, so it no longer pushes an ended
  run's output out. It is still removed once it has had no end for a week.
- On a Mac where `git` on PATH is Apple's stub (`/usr/bin/git`), jackstay starts the git of the
  active developer folder (`DEVELOPER_DIR`, else the one `xcode-select` chose) without the stub's
  lookup at each start: `jst test list` takes about half the time. Hooks and helpers that
  jackstay's git runs no longer get the `SDKROOT`, `CPATH`, `LIBRARY_PATH` and `MANPATH` the stub
  adds. Any other git on PATH is used as before.
- Every release and candidate on GitHub has a description: its page in `docs/releases`, this
  changelog's section and links to what changed.
- `paths.classes` has one rule: a path's class is the first with an entry that covers it, in the order
  `disposable`, `keep`, `salvage`. How specific an entry is no longer counts. So a `keep` or `salvage`
  name stands beside disposable names (`"*.p8": "keep"` with `jackstay:os/macos@1`), and a kept name
  is kept in a salvage folder too. `jst check` refuses only a `keep` or `salvage` entry that a
  disposable one covers as written (`web/node_modules` beside `node_modules`). **Paths can change
  class in a file of schema 5 or 6**: a disposable name inside a kept or salvage folder
  (`vault/node_modules` under `"vault/**": "keep"`) is now disposable, as is what a disposable glob
  covers beside a wildcard one (`web/cache` and `web/*/secret`), and a kept path in a more specific
  salvage folder is now kept: see [upgrading](docs/guide/upgrading.md#upgrading-to-080). Files at
  schema 4 and below keep every class (#272).

### Removed

- The guard rule `git-worktree`: a plain `git worktree add` or `git worktree remove` is no longer
  warned of (W-158). `git-worktree-force` stays. A schema 4 or 5 file that sets
  `guard.rules.git-worktree` still loads, and the entry has no effect; schema 6 refuses it, and
  `jst adopt` drops it, with a note, when it moves a file to 6.

### Fixed

- The journal's upkeep no longer leaves old day files uncompressed: a command gave it 0.2 seconds and
  then ended in the middle of a large file, which was begun again the next day and held up the others. It is now
  tried again an hour after a try that did not finish, takes the smallest files first, and the command
  that does it waits up to 2 seconds (#279).
- The run record, `~/.jackstay/.all/runs.jsonl`, no longer grows without end: at 16 MiB it becomes
  `runs.1.jsonl`, in place of the one before. Reports read both, so runs older than the newest
  16 to 32 MiB of the record leave `jst receipts stats`, `jst stats` and `jst baseline`. A kept output
  no longer needs the record to tell whether its run ended; the output of a run that died under an
  earlier version counts as ended, so it may take one of the 30 places (#279).
- The guard hook ends as soon as its answer is written; its marks and its journal entry are written by a
  separate process that Claude Code does not wait for. On a loaded machine that work could stall after
  the answer, Claude Code gave up on the hook at 10 s, and the command ran unchecked, a refused one
  too. `jst bg`, `jst procs`, `jst id next` and the chat take the session from the variables Claude Code
  (2.1.214 or later) gives each command, since the guard's note of it can now come after the command
  starts. Settings and journal are unchanged; a call whose recorder cannot start or stalls for 30 s is
  not in the journal (#276).
- `jst land --confirm` and `jst mcp`'s `land.confirm` are refused in a process started under
  `jst test`, `jst review`, `jst land` or `jst batch`: exit 1, and the error code `inside_run`. The
  merge is a person's, and what those run is none.
- `jst test -- COMMAND` and `jst out` outside any project keep their output in
  `~/.jackstay/.all/outputs`, and a clean copy of a commit with no `jackstay.json` goes to
  `.all/clean-copies`: no folder is made for the directory's name (#183).
- `card-line-incomplete` does not ask for a card, a `(closes)` or a `Batch-member:` line that the base
  has landed since the commit that gives it left the base: after a lower stacked branch is
  squash-merged, the upper description names only its own. It demanded the lower branch's lines, which
  would have credited the upper change. A landing that was reverted does not count, and a shallow
  clone asks for every line (#264).
- `jst adopt --apply --pin` moves a file below schema 5 whose `guard.regenerable` names a folder a
  detected preset salvages from (`.omc` with an `.omc` folder there). It listed the preset beside
  the folder as `disposable`, which `jst check` refuses, and wrote nothing. The file's own classes
  now come first: such a preset stays out of `extends`, its entries that can stand beside them are
  written into the file, and a note names the preset and what `jst tidy` will delete that it moved
  to `jst trash` until then.
- `jst adopt --plan` shows the conflicts that only `jst adopt --apply --pin` would meet, such as a file
  `jst check` would refuse or a workflow the project wrote itself, and exits 1; it showed none until
  the move was tried.
- The journal masks a token-shaped review task and checkout path: `jackstay.review.task`,
  `jackstay.review.store` and `jackstay.mcp.repo` are masked part by part, as free text, where they
  were written as given.
- `jst mcp`'s `review.run`, `review.check` and `cards.new_from_review` take a task named like a
  branch (`feat/parser`), as `jst review` files a branch's rounds; a name starting with `-`
  or holding a control character is still refused.
- The journal masks the free text of a command `jst mcp` runs (`--title`, `--body`, `--reason`,
  `--focus`) whatever jst's file is called: a call's exec span keeps it as `jst …`, and `jst bg`
  traces and lists its own executable as `jst`.
- `land.alone` sets and `land.human_paths` match a path in any case: on a file system that folds
  case, a change touching `.GitHub/workflows/x.yml` is the same change as `.github/...`, and it
  escaped both. Test selection matches as before.
- `jst start` whose branch is deleted by hand before its worktree is made says the branch is gone
  and unsets the binding it wrote, instead of saying the branch is kept.
- `jst start --card` refuses an ID with a comma or a space (exit 2) before it makes the branch; it
  made the branch and then could not bind it.
- `jst tidy --fix` keeps, for that sweep, a worktree whose branch's lock it had to wait for: a
  sweep that surveyed a worktree `jst start` had just checked out, while the start still held the
  name, removed it with its branch and binding.
- `jst tidy` no longer keeps a finished worktree because an unrelated process was ending while it
  looked: on Linux `lsof` leaves out a process whose main thread has ended while its others are
  still going, and tidy took it for one it cannot see (`process-view-partial`). When it
  found nobody in the worktree it now looks again, for about a second at most; a process still not
  seen then keeps the worktree, as before.
- `jst land --closes true` and `--closes false` (also `--closes=ID`) name the card with that ID;
  they were read as a bare `--closes` (every card) and as no `--closes`.
- `jst cards new --from-review` refuses, before a number is taken and again for the number taken,
  a file name the card readers would not read as the card's ID by `cards.id` (a pattern whose
  prefix match differs from its whole match); it wrote a card no card tool found.
- `jst land` runs git with `git replace` refs ignored: a replacement of the head no longer hides
  from `land.alone`, `human_paths` or the Card line the commits the host merges.
- A branch that shares its name with a tag keeps its card binding and its review task: `jst land`,
  `jst review` and the MCP server read the branch from its full ref, not git's short name
  (`heads/NAME`).
- `jst land` refuses a bound card whose ID the base's `cards.id` does not match (exit 2), naming
  the card and the rule; it was dropped from the description's Card line, with a `--closes` asked
  for it.
- `jst land` judges a moved submodule against `land.alone` and `land.human_paths` whatever Git's
  `diff.ignoreSubmodules` or a committed `.gitmodules` (`ignore = all`) says; with either, a batch
  moving such a gitlink was not refused and a person's path landed without one.
- A description `jst land` builds from several commits names every card their `Card:` lines name
  (`(closes)` where any closes it) and keeps their `Batch-member:` lines, not only the last
  commit's Card line. `jst land --card` on an open change replaces only the `Card:` lines at the
  first column; an indented line is prose and stays. The commits' lines are read from their whole
  messages, as `card-line-incomplete` reads them, the subject line included, also for a branch of
  one commit; an indented body line is never taken for one. The description is the prose (one
  commit's body or the list of subjects) without those lines, then one block of them.
- The guard refuses deleting the configured default branch (`cards.branch`, `release.base`) of the
  project a push runs in (`git -C`, a `cd` before it) on the remote, not only `main` and `master`.
- The AGENTS block's advice before a pull request names the top scope (`jst test x-all --commit
  HEAD`), also in a project with no scope named `gate`.
- `jst lint` fetches a missing commit of a pull request from the project's remote
  (`github.remote`, as other commands pick it), not from `origin` by name.
- Output shortening, an experiment off by default: `guard.output` (`mode` `hint` or `rewrite`,
  `limit_kb`, default 8; schema 6) makes the guard judge one plain command likely to print more
  than the limit (`cat` of a larger file, a recursive `grep` or `rg` over the whole project, `git
  log`, `show` or `diff` without a count, a summary or a path). In mode `hint` the rule
  `large-output` warns and names the narrower form; in mode `rewrite` the hook runs the command as
  `jst out -- COMMAND`, with no permission decision. `jst out` keeps the whole output, prints its
  head and tail within the limit with their line ends, and ends with the command's status; the line
  that says what was cut names `jst out show ID --lines A-B`, which prints it, and `jst out last`
  prints the newest. An output that was not read to its end is not printed, only warned of. The
  journal records hints, rewrites and re-reads; `jst check` says the key is experimental.
## 0.7.3 — 2026-12-16

### Fixed

- `jst adopt` no longer refuses a repository whose `CLAUDE.md` is a symbolic link (#226). A link to
  `AGENTS.md` is that file; a link to another file of the repository is read through; a link leaving
  the repository or dangling is a note. `AGENTS.md` as a link is the conflict `agents:link`, and an
  extended file of `jackstay.json` is read through a link inside the repository.
- `jst adopt` in a linked worktree detects presets also by the main checkout's folders, where the
  git-ignored agent folders are (#227).
- `jst adopt` no longer stops the whole plan when a symbolic link is on the path of a file it writes
  (#230): that change is the conflict `link:<path>`, the rest of the plan is shown, and nothing is
  written through the link.

## 0.7.2 — 2026-12-16

### Added

- `jackstay.json` has schema 5. `extends` lays the file over presets that jackstay ships
  (`jackstay:GROUP/NAME@N`) and over local files inside the project's folder, in order, then the
  file itself, as tsconfig does: objects merge key by key, lists and values replace. `$schema`,
  `jackstay_schema` and `project` are never taken from an extended file. A preset never changes
  once released; a change ships as the next number. Every command reads the merged file; one that
  reads a commit's `jackstay.json` (`jst land`, `jst lint`, `jst test --commit`, `jst release`)
  reads its extended files from that commit, and a missing or unusable layer refuses.
- A disposable entry is refused when its last part, as a glob, can match any name of the family
  `.env`, `.env.<anything>` (an exact check, not a sample of names). The presets write
  `[!.]*.egg-info`, since `*.egg-info` matches `.env.egg-info`.
- `paths.classes` gives each path entry a class: `disposable` (deleted without a word), `salvage`
  (kept in the trash) or `keep` (the worktree is kept), with `paths.salvage_limit_mb`. An entry is
  a name matched at any depth or a glob anchored at the project's root; the most specific entry
  wins, then the safer class. `jst check` refuses malformed globs, ones that would cover nearly
  everything, a disposable entry that can match an `.env` file, and a `keep` or `salvage` entry
  that can match a path at or below a `disposable` one (`dist` disposable with `dist/keep-me` or
  `*/notes` kept, or any kept name beside a disposable name), so a disposable path is disposable
  throughout; a disposable entry inside a salvage or keep one (`.omc/state` in
  `.omc/**`) is fine. Schema 5 no longer reads `guard.regenerable`.
- `worktrees.dir`: where `jst start` puts a worktree when not given `--path`, relative to the main
  checkout (`../trees` leaves it). `jst baseline` also reads the transcripts of worktrees there.
- `jst adopt` with a jackstay of 0.7.2 or later writes a new `jackstay.json` at schema 5, and
  `jst adopt --apply --pin` moves a file whose pin then reads 5. Moving, it writes an `extends` of
  the presets it detects (a build tool's file, an agent's folder, a Mac) and turns
  `guard.regenerable` into disposable `paths.classes` entries; `--plan` on a file that stays below 5
  says what it would write. `docs/guide/upgrading.md` has a section for 0.7.2. The first step of
  the two-step upgrade from 0.5.x (the pin and the workflows) keeps the file's schema, whatever
  would change it; the move to 5 comes in a later apply.
- `jst adopt` reads only the effective configuration, its `extends` applied, and writes only a
  minimal local overlay: a value inherited from a layer is never replaced by a default (an
  inherited `land.checks` or `land.human_paths` survives a local `land.autonomy`, and a layer a
  profile adds keeps its land protections), an inherited `adopt.pin` stays inherited unless
  `--pin` asks, an inherited `adopt.profile` is loaded and an inherited `adopt.profile_sha256`
  checked, defaults go only where the merged file lacks a key, and a layer that cannot be applied
  refuses the plan. A file the plan moves to schema 5 has its new layers in effect before anything
  is judged; `--chat off` turns off every chat integration enabled in effect; an answer or
  `--autonomy` that gives back what the layers give drops the local override.
- `jst check --effective` prints the merged file, and `--effective --origins` where each value came
  from; `jst check --preset NAME` prints a preset and `jst check --preset list` names them.

### Changed

- A file of schema 4 or below gets the folder classes of the preset `jackstay:legacy@1`, the union
  of the lists that were in code, so for such a file:
  - the guard lets `rm -r` delete `target`, `.gradle`, `.cc-writes` and `.DS_Store` beside its
    earlier regenerable names, and matches `[!.]*.egg-info` where it matched `*.egg-info` (a name
    starting with a dot no longer counts);
  - `jst tidy` removes a landed worktree whose ignored files are only `target` or `.gradle`, as it
    did for the guard's names;
  - the test cache's clean check also passes over `.mypy_cache`, `.ruff_cache`, `.tox`, `.venv`,
    `venv`, `htmlcov`, `*.egg-info` and `.cc-writes` at any depth, as it did for its own list;
  - the agents' folders (`.claude`, `.omc`, `.omx`, `.codex`, `.cursor`) are salvage: `jst tidy`
    moves what is in them, apart from the runtime state above, to the trash before removing a
    landed worktree, where it kept the worktree.
- The guard, `jst tidy` and the test cache's clean check read the folder classes and hold no list
  of names of their own:
  - the guard's regenerable names come from the disposable names of `paths.classes`: the
    entries without `/`, matched at any depth as before, `extends` applied; inside the checkout
    only below its root, so a checkout under a folder of such a name is not deletable by it. Entries with `/` are
    read only by `jst tidy` and the test cache. A file of schema 4 or below, and a repository
    without a `jackstay.json`, has `jackstay:legacy@1`'s names and its `guard.regenerable`; a
    `jackstay.json` whose classes cannot be established gives none until `jst check` passes. The
    guard's rules are otherwise as before;
  - `jst tidy` removes a landed worktree's disposable ignored files with it, and moves its salvage
    and unclassified ignored files (an `.env`, say) into one kept `jst trash` entry first, a folder
    of the worktree's name that `jst trash restore` puts back, kept for `trash.keep_days` whatever
    `trash.keep` says. Before, an unclassified ignored file kept the worktree. When the main
    checkout's `jackstay.json` gives no classes (an `extends` that cannot be applied, say), every
    finished worktree is kept with the error named; without a `jackstay.json`, legacy@1 applies. A `keep` file, more
    than `paths.salvage_limit_mb` to salvage, or a move into the trash that fails keeps it. Without
    `--fix` the report says what would be removed and salvaged, with sizes. The main checkout's
    classes decide, not a worktree's own `jackstay.json`;
  - the clean check allows a path hidden by an ignore rule outside the committed `.gitignore` files
    when its class is `disposable` or `salvage`; a keep or unclassified one makes the checkout
    unclean.

### Fixed

- `jst tidy` said only "ignored and not regenerable" when it kept a worktree for its ignored files.
  Each line that keeps one now names the entry or key that decided, where it came from, and what
  to change: `X is keep (paths.classes."E" from ORIGIN)`, or `N MB to salvage over
  paths.salvage_limit_mb L (the largest paths): classify them in paths.classes`.

## 0.7.1 — 2026-12-16

### Fixed

- `jst checks wait` and `jst checks status` no longer say GREEN while a check the pull request's
  base requires has not registered yet, or while a workflow run of its own events is still queued
  or running on the head. Before, one check attached early (Dependabot's, say) and settled was
  enough. The required checks are those `jst land` waits for: the base's rules and `land.checks`
  in the base's `jackstay.json`; a missing one is shown as `NAME (not registered yet)`, a run as
  `workflow NAME (in progress)`. Runs of other events, such as Dependabot's updates, are not
  waited for. When the rules cannot be read and `land.checks` lists none, or the token cannot list
  workflow runs, one line says so and the attached checks are judged as before. The timeout and
  the exit codes are unchanged. [#218](https://github.com/zima-oss/jackstay/issues/218)

## 0.7.0 — 2026-12-15

### Added

- `jst test SCOPE --failed` reruns only the files that failed in the scope's last run in this
  checkout, for a `junit` scope whose words hold `{files}` (none on a whole run). It names the run
  it reruns and refuses when that run passed, did not end `failed`, named no file for a failed case
  or lies outside HEAD's history. The rerun is recorded as `partial: failed-rerun`, writes no
  receipt, and `jst test passed` and `jst land` never count it; its last line names the full run to
  make next. [#188](https://github.com/zima-oss/jackstay/issues/188)
- `jst stats saved` sums, per project and in total, the seconds the test cache and receipts saved
  (their `cached` and `reused` lines' recorded estimates), beside the runs that did run, and lists
  the gate steps that missed the cache with their most frequent reasons. It reads the run log;
  `--json`, `--by day` and `--by project` work as for the other reports.
  [#192](https://github.com/zima-oss/jackstay/issues/192)
- `jst test SCOPE --filter PATTERN` runs some of a scope's tests through its runner's own filter:
  a scope's `focus` names the words one pattern becomes (`["--filter", "{pattern}"]` for
  `swift test`), added at the end of its words once per `--filter`. The run goes through the
  scope's judge, is recorded as `partial: focused` with the patterns, and is never the scope's
  pass: no receipt, no cache entry, and `jst test passed` stays false. The guard's `test-runner`
  hint and the AGENTS block name it. [#193](https://github.com/zima-oss/jackstay/issues/193)
- Test runs record the machine's load: the 1-, 5- and 15-minute load averages at the start, at the
  end and at a scope's timeout, with the logical CPU count, in the run log (`load`) and on the
  run's span. A run that did not pass says it before its outcome line, `jst test last` shows it,
  and `jst stats tests` counts the runs that failed or timed out while the 1-minute load was at
  least the CPU count. [#189](https://github.com/zima-oss/jackstay/issues/189)
- Guard hint `gh-watch`: `gh run watch` and `gh pr checks --watch` warn by default and name
  `jst checks run-wait WORKFLOW` and `jst checks wait [PR]`, which wait with a deadline. It takes a
  level in `guard.rules`; an older jst rejects `guard.rules.gh-watch`.
  [#79](https://github.com/zima-oss/jackstay/issues/79)
- Guard hints: four rules that warn by default and name the jst command to use instead.
  `sleep-wait` (a plain `sleep N`: `jst wait … --timeout S`), `poll-loop` (a `while`/`until` loop
  that sleeps, or that runs `jst wait`/`jst procs` and throws its status away: one `jst wait`),
  `test-runner` (a raw `go test`, `swift test`, `pytest`, `npm test`, `xcodebuild test`, `mvn test`,
  `gradle test`, `cargo test`, `dotnet test` and the like, found from the parsed line:
  `jst test SCOPE` or `jst test -- COMMAND`) and `git-worktree` (`git worktree add`/`remove`:
  `jst start`, `jst tidy --fix`). A command handed to jst is never warned of. Each takes a level in
  `guard.rules`; an older jst rejects these ids there. [#79](https://github.com/zima-oss/jackstay/issues/79)
- A test scope or step may be `"kind": "setup"` (an install, a package restore). It passes on exit
  0, is never cached and gives its dependants' cache keys nothing of its own. In a run with deps it
  runs immediately before the first dependant that is not in the cache, and its line says which
  and why; when every dependant comes from the cache it does not run and its line is
  `not-needed`, with the reason. A setup step that fails fails the run.
  [#184](https://github.com/zima-oss/jackstay/issues/184)
- A test scope or step may name its own `inputs` (paths or globs such as `docs/**`), which replace
  `receipts.inputs` for its cache key, and its own `exclude`, which adds to `receipts.exclude`. Its
  step line and record name the narrowed set. A scope with neither keeps its key, so its stored
  entries stay valid. [#185](https://github.com/zima-oss/jackstay/issues/185)
- A test scope or step may name `refs` whose commits, and `merge_bases` whose merge bases with
  HEAD, enter its cache key, and `jst check` warns about a scope whose words read the default
  branch (`origin/main`, `main...`) without `{base}` and without that ref in its key. [#165](https://github.com/zima-oss/jackstay/issues/165)
- `"lock": {"scope": "repository"}` makes `jst test` and `jst lock` take a lock of the repository,
  a file in its common git folder that all its worktrees share, instead of the machine's: runs of
  one repository take turns and other repositories do not wait. The waiting run says so and who
  holds the lock. [#186](https://github.com/zima-oss/jackstay/issues/186)
- A test scope or step may name `env_unset` (variables taken out of its command's environment),
  `umask` (an octal string such as `"022"`) and `"run_tmpdir": true` (TMPDIR is the run's own
  folder, mode 0700, the one `{run_tmp}` names, removed after the run). Each is recorded on the
  run's line and, when set, enters the scope's key; a scope without them keeps its key.
  [#187](https://github.com/zima-oss/jackstay/issues/187)
- A node that runs in a graph says why it was not served from the cache, and its record line keeps
  it as `cache_miss`; the run's last line marks cached nodes `(cached)`.

### Changed

- `jackstay.json` has schema 4. The keys this release adds need `"jackstay_schema": 4`:
  `lock.scope`; a test scope's or step's `inputs`, `exclude`, `refs`, `merge_bases`, `env_unset`,
  `umask`, `run_tmpdir` and `"kind": "setup"`; a scope's `focus` and `{files}` in a scope's `run`;
  and the `guard.rules` entries `sleep-wait`, `poll-loop`, `test-runner`, `git-worktree` and
  `gh-watch`. `jst check` names them in a file at 1 to 3, which 0.6.x would refuse as an unknown
  key, placeholder or rule id; with 4, 0.6.x refuses the file with "upgrade jackstay" instead.
  Files at 1 to 3 without those keys keep working unchanged. `jst adopt` writes 4 into a
  new file from 0.7.0, moves a file to 4 only when it adds such a key, and refuses to add one while
  `adopt.pin` is older than 0.7.0. [#55](https://github.com/zima-oss/jackstay/issues/55)
- A run's own folder (`$JACKSTAY_RUN_TMP`, `{run_tmp}`) is `$TMPDIR/jst-NUMBER`, about 35
  characters shorter than `jackstay-run-<run id>.NUMBER`, so a socket under it fits.
  [#187](https://github.com/zima-oss/jackstay/issues/187)
- The JUnit judge counts a test name repeated inside one `<testsuite>` (a Vitest `it.each` title
  without placeholders, a truncated parameter) once for each time it appears, each with its own
  result; before, the report was `unjudged`. The same name in two suites of a report, or in two
  reports of a scope, is still `unjudged`. A TestNG retry analyzer's skipped first attempt is now
  counted as a skipped case, so such a run can be `passed`; a name that repeats with both a
  skipped and a run occurrence is said in the output (`… may have failed`) and counted as
  `repeats_with_skip` in the run record and the receipt.
  [#190](https://github.com/zima-oss/jackstay/issues/190)
- `jst wait` slows a loop that sends it the same wrong request: past 5 in a row from one caller,
  each within a minute of the last, it says a loop is calling, records the outcome `looping`, and
  answers after a 10-second pause, instead of ending at once thousands of times unnoticed. An
  option it does not have but knows a spelling for (`--log`, `--match`, …) is answered with the one
  to give instead (`--in`, `--line`).
  [#194](https://github.com/zima-oss/jackstay/issues/194)
- The documentation site is published only with a release, so it always matches the latest
  released version: `release.yml` ends by calling `pages.yml`, which builds the release's tag, not
  `main`. A push to `main` no longer publishes it, and `pages.yml` run by hand redeploys only the
  latest release's tag. The site's `/install.sh` is the latest release's copy.

### Fixed

- The guard no longer makes a folder in `~/.jackstay` for a directory that is no adopted project
  (a temporary folder, a session's notes folder, a one-off clone): such a call journals under
  `.all`. `jst doctor` and `jst setup` count a project folder only when the project is expected or
  its guard was called in a checkout that still has a `jackstay.json`, so folders an older jst made
  for other directories, and the test cache's folder, no longer add sandbox grants or doctor
  problems. An adopted project counts again once its guard is next called.
  [#183](https://github.com/zima-oss/jackstay/issues/183)
- `jst land` no longer stops with `moved` after it pushed new commits to an open change itself: it
  waits for the host to show the head it pushed, and goes on from there. A head that is neither the
  one before the push nor the pushed one is someone else's push and still stops with `moved`. When
  the base moved after the change was judged, the message says what to do: merge the base in
  (`jst sync` for the default branch), the gate again, then `jst land` again.
  [#182](https://github.com/zima-oss/jackstay/issues/182)
- A description `jst land` builds from several commits keeps their newest `Changes:` line, as it
  keeps their `Card:` line, so the changelog rule judges what the commits say.
  [#181](https://github.com/zima-oss/jackstay/issues/181)

### Security

- Raised `golang.org/x/net` to v0.65.0 and the Go toolchain to go1.27.5, which fix GO-2026-7052
  (HTTP/2 in `golang.org/x/net` and in the standard library).

## 0.6.3 — 2026-12-01

### Added

- `jst test passed --scope SCOPE [--commit REV] [--system OS] [--json]` says from the run log
  whether a whole run of the scope passed on the commit (exit 0) or not (1), running nothing. It
  counts only `jst test SCOPE` itself (no test names, `--base` or range, not chosen by `changed`
  or `auto`), passed on a tree clean at start and end, over the graph jackstay.json defines now,
  and, where the run skipped nodes for its system, only with `--system` naming that system.
  [#174](https://github.com/zima-oss/jackstay/issues/174)
- A run's last line (`gate`, or a scope's `run` outside a gate) carries `clean_at_end`, `tree`
  (the tree id of its head), `graph` (a digest of the scopes and steps it walked: words, deps,
  judges and their adapter versions, checks), `narrowed`, `system` and `skipped`.
  [#174](https://github.com/zima-oss/jackstay/issues/174)

### Changed

- A run on a clean copy (`jst test SCOPE --commit REV`, `jst test changed BASE..REV`,
  `jst test uncovered`) checks the copy after each node: HEAD, tracked files, the index and
  untracked files (what `.gitignore` hides aside). A step that changed any of them makes the run
  `unjudged` (77), naming the step and the first path; before, the run could still pass.
  `jst test uncovered` now refuses untracked files too. A step that builds a submodule in place
  or clones into a folder no ignore rule covers now fails such a run. The copy takes the
  checkout's `.git/info/exclude`.
  [#173](https://github.com/zima-oss/jackstay/issues/173)
- `land.changed_pass` counts only a pass whose tree was also clean when it ended (`clean_at_end`).
  A pass recorded by an older jackstay has no such field: run `jst test changed` again.
  [#173](https://github.com/zima-oss/jackstay/issues/173)

- The guard lets `rm -r` and `find -delete` remove a named folder in a temporary folder (`/tmp`,
  `$TMPDIR`, `/var/folders/*/*/T`) whoever made it, a named folder in `~/.cache` or
  `~/Library/Caches`, and Go's `GOCACHE` and `GOMODCACHE`. A pattern entered with a trailing
  slash, a folder holding a git checkout that is not the session's own throwaway, and the folder
  the call runs in or the project are still refused.
- `git-stash-drop` warns by default; a dropped stash stays reachable to `git fsck`.
  `git-stash-clear` still refuses.
- Where `git branch -D` or `git worktree remove --force` would be refused, the guard asks GitHub
  once (as `github.account`, at most 1.5 s) whether a pull request from the branch was merged
  with its current tip, and warns instead if so. A worktree qualifies only when it holds no edits
  to tracked files. A project that sets the rule to `refuse` keeps the refusal; without an
  account, a sign-in or the network the refusal stands.
- `jst land` counts a `jst test changed` pass at the head when its merge base with the base is
  the same, even if the base's tip moved on since: the selection runs from the merge base, so the
  same tests ran on the same tree. Where a step or scope of the head's `test` section holds
  `{base}`, which may read the tip, the pass must still have run on the tip the change merges
  onto. [#140](https://github.com/zima-oss/jackstay/issues/140)
- `jst land` without `--card` or `--body-file` takes the `Card:` line from the branch's commits
  (the newest one their bodies hold, after the subjects of several commits) and refuses only
  when neither the flags nor the commits give one.
- `jst install` into `~/.local` takes a build of the live version from another commit when that
  commit descends from the live one's in the checkout it is built from, so main can be tried between
  releases. `--older` installs a lower version, or the live version from an unrelated commit, over
  the live one in one step, with no uninstall first. A checkout with uncommitted changes and a
  commit without a passed `jst test uncovered` are still refused.
- A pull request may change `jackstay.json` together with other files. `jst lint pr` still checks
  that the settings it would land are usable, now under the rule `invalid-settings`. Rules that
  forced extra pull requests without catching mistakes are gone.
- `land.human_paths` is the only list of paths a person lands: `jackstay.json`,
  `.github/workflows/**` and `.claude/settings.json` are no longer fixed human paths. `jst adopt`
  writes `[".claude/settings.json"]` as the default when it writes a `land` section; list
  `jackstay.json` or workflows there if a person must land them. `jst adopt --plan` and
  `jst doctor` note a list without `.claude/settings.json`.
- `jst adopt --apply --pin` moves the pin and writes the workflows that download it in one apply,
  and the upgrade from 0.5.x takes two pull requests instead of three: the pin with its workflows,
  then schema 3 with the `land` section, the other files and the chat question.
- `jst adopt --autonomy` writes the given value over an existing `land.autonomy` and says so,
  instead of refusing.
- `jst lint pr`: a pull request that adds a changelog entry and also says `Changes: none` gets a
  note, not a failure. A head in another repository is red only where the release rules apply
  (a base with `changes`); elsewhere it gets a note.

### Removed

- `jst adopt --settings-only`, and rule D0 of `jst lint pr` (a change of `jackstay.json` alone in
  its pull request).

## 0.6.2 — 2026-11-30

### Changed

- `jst test changed BASE..HEAD` counts for `jst land` when BASE is the default branch's commit
  the change merges onto and HEAD is the checkout's head: the run log line gets `asked:
  changed`, `base` and `merge_base` as a plain `jst test changed` run records them. A range with
  any other base stays narrowed. [#153](https://github.com/zima-oss/jackstay/issues/153)
- `jst check` and `jst doctor` note when the installed release differs from the project's
  `adopt.pin`: behaviour follows the installed release, and the pin governs what `jst adopt`
  writes. It is a note, not a failure. [#155](https://github.com/zima-oss/jackstay/issues/155)

### Added

- The test cache's store: a node's hash over path-free material
  (inputs as blob ids at HEAD, extra files, the machine and toolchain, refs, the `{base}` tip,
  deps' hashes), so two copies of one commit share it; entries stored as one file per hash under
  `JACKSTAY_CACHE` (default `~/.jackstay/cache`), written whole or not at all, at most 10,000;
  failure markers that block a hash's passes for `max_age_hours` and a day; the cache-clean check
  of a checkout; toolchain commands run once per command, folder and environment in a run.
  [#147](https://github.com/zima-oss/jackstay/issues/147)
- `jst cache show` prints the test cache's files and bytes by kind and each project's run-state
  folders; `jst cache show HASH` prints what is stored for a hash, the material it covered
  included; `jst cache prune` removes `test/` entries untouched for 30 days and run-state folders
  untouched for 30 days, then the oldest folders of a project over 2 GiB, keeping any folder with
  a live owner. `jst doctor --fix` runs the same prune, and `jst doctor` reports a sandbox that
  may write the cache's `test/` folder, since an agent could then forge a pass.
  [#147](https://github.com/zima-oss/jackstay/issues/147)
- A run on a clean copy (`jst test SCOPE --commit REV`, `jst test changed BASE..REV`) sets
  `JACKSTAY_RUN_STATE` for its commands: a folder under the cache root (`JACKSTAY_CACHE`, default
  `~/.jackstay/cache`) kept per project and commit, outside the copy, so a script that restarts on
  the same commit can resume. It is never set in a checkout or in the pinned gate. Each run owns an
  `owners/<run id>` file in it; a folder with a live owner is kept, and a project keeps at most 20
  commit folders. The run log's lines of such a run carry `run_state`.
  [#147](https://github.com/zima-oss/jackstay/issues/147)
- `jst test` uses the test cache for the nodes of a run with deps (a gate, `jst test changed`,
  `jst test uncovered`, `jst test ci`, the pinned gate), on a clean tree, in a checkout or a clean
  copy: a node whose hash passed before is not run; its step keeps the stored outcome and adds
  `cached` and `saved_seconds`, and the run log gets a `cached` line, which `jst baseline` counts.
  A run whose nodes were cached passes as any run does, for `land.changed_pass` and the pinned
  gate. A scope may say `"cache": false` (itself and its dependants always run) and `"toolchain"`:
  commands whose output keys only it and its dependants. A failure marks its hash, so a rerun that
  passes is not cached until the marker expires. `--no-reuse`, `JACKSTAY_NO_REUSE` and a head on
  `receipts.no_reuse_branches` skip lookups but still write. The cache is opt-in through the
  `receipts` section: a project without one, or without `receipts.inputs`, `receipts.toolchain`
  and `receipts.env` written out, has none; so does a tree that is not clean, or a node whose
  toolchain command fails. Each says `cache=off (why)`. [#147](https://github.com/zima-oss/jackstay/issues/147)

### Fixed

- `jst test -- COMMAND` judges a command by the first `swift test` found anywhere in its words
  (after a wrapper's `--` too) with the `swift-test` judge, which adds up the final `Executed N
  tests` line of every test bundle: a filtered run over several bundles, most at 0 tests, is
  `passed` with the real count instead of `exited-0 (no test count)`; a failure in any bundle
  fails it, and a run where every bundle ran 0 tests stays `nothing-run`. A package that uses only Swift Testing is counted
  from its `Test run with N tests` summary. Output that judge cannot read (`--parallel`,
  `swift test list`) stays `exited-0`. A command with a `receipts.commands` `judge` or `evidence`
  keeps its own. [#154](https://github.com/zima-oss/jackstay/issues/154)

## 0.6.1 — 2026-11-30

### Changed

- `jst land` merges only after a passing `jst test changed` from a clean tree for exactly the
  change's head and the base it merges onto, read from the run log; a pass on an older base is
  refused as "base moved, rerun jst test changed". `land.changed_pass` sets it; unset, it is on
  for a project whose `test` section has `selection` or a `changed` scope. The run log's lines
  gain `clean`, `base`, `merge_base` and `asked`. [#140](https://github.com/zima-oss/jackstay/issues/140)
- `jst lint --help` and `jst lint tree --help` state the new-card rule (a new card keeps
  `"commits": []`; its commits are its `Card:` lines), and so does the adopted AGENTS block: run
  `jst adopt --plan` to see the change in a project that has taken up the `Card:` line.
  [#141](https://github.com/zima-oss/jackstay/issues/141)

### Fixed

- `jst land --card` on an open change request replaces the `Card:` line of its description
  instead of being refused. [#145](https://github.com/zima-oss/jackstay/issues/145)
- `jst review` follows a base the branch merged in: after `jst sync`, a round given the default
  branch as `BASE` continues its chain and reviews only the branch's own new changes, instead of
  refusing or reporting the default branch's newer commits as reverts; a base that was not merged
  still refuses, now naming the `--fresh` command. [#144](https://github.com/zima-oss/jackstay/issues/144)
- `TestStoppedBySignal` always ends its child, even after a failed run.
  [#132](https://github.com/zima-oss/jackstay/issues/132)
- `jst lint range` no longer flags the merge commits `jst sync` makes from the default branch: a
  merge whose second parent is on `cards.branch` is not judged.
  [#146](https://github.com/zima-oss/jackstay/issues/146)
- `jst tidy` recognises a branch whose pull request was merged after its head moved on the host
  (a conflict fixed there): the head is fetched from `refs/pull/N/head` when it is not here, and the
  branch counts as finished when it holds the local tip. Nothing unmerged is removed.
  [#83](https://github.com/zima-oss/jackstay/issues/83)
- `jst test focused Class/test` matches that test of the class in any target; before, the name
  was anchored whole and, as the runner prints names with their module, matched nothing. `jst test
  --help` says what the names after a scope are: one literal name per argument, never a pattern.
  [#142](https://github.com/zima-oss/jackstay/issues/142)
- When a runner's filter selects no test (SwiftPM "No matching test cases", `go test` "no tests to
  run", Jest "No tests found"), `jst test` ends `nothing-run` (76) saying "nothing matched the
  filter", not `failed`. [#143](https://github.com/zima-oss/jackstay/issues/143)
- `jst install` orders versions by Semantic Versioning precedence: a release installs over its own
  pre-release (`0.6.0` over `0.6.0-dev.4`), which it refused as older.
  [#137](https://github.com/zima-oss/jackstay/pull/137)

## 0.6.0 — 2026-11-23

0.6.0 lands changes with one thin command, runs a project's test scopes as a graph split between
this machine and CI, folds the review pool into `jst review`, gives parallel agent sessions a chat
that rings Claude Code, and puts what is going on in one `jst status`. Upgrading from 0.5.x is
[at the end](#upgrading-from-05x).

### Added

**Landing**
- `jst land` pushes the branch, opens the change request, waits for the checks the base's rules
  require, and merges at the head that was checked. The `land` section says who merges:
  `merge-when-green` lets the agent merge, `prepare` stops ready for a person; `jackstay.json`, CI
  workflows, `.claude/settings.json` and `land.human_paths` always need a person. The host is
  reached through an adapter, GitHub first. [#88](https://github.com/zima-oss/jackstay/pull/88)
- `jst checks wait`, `status` and `run-wait` wait on a change request's checks and a workflow's
  runs. [#88](https://github.com/zima-oss/jackstay/pull/88)
- `jst setup` asks once per machine who merges and who reviews (Codex recommended); `--autonomy`
  and `--reviewer` answer without a terminal. `jst adopt` offers those answers and also asks whether
  the agent chat is on; its `--autonomy`, `--reviewer` and `--chat on|off` answer without a
  terminal, and its plan shows where each value came from. [#104](https://github.com/zima-oss/jackstay/pull/104),
  [#112](https://github.com/zima-oss/jackstay/pull/112)

**Tests**
- Scopes run as a task graph: a scope's `deps` run first, each node once. `ci` and `systems` say
  where a scope runs: `jst test ci` is the CI job of a system, `jst test uncovered` runs on a clean
  copy what CI does not cover, and `jst test changed` picks the scopes for the changed paths. When a
  project's committed configuration leaves a scope to CI, `jst install` from its checkout needs a
  passed `jst test uncovered` for that commit.
  [#108](https://github.com/zima-oss/jackstay/pull/108),
  [#117](https://github.com/zima-oss/jackstay/pull/117)
- Structured judges for Go JSON, JUnit XML (Vitest, Maven Surefire), Jest JSON, VSTest TRX and
  verified Xcode XCResult reports, with test durations and typed Go and Jest selectors.
  [#25](https://github.com/zima-oss/jackstay/pull/25)
- A test that passes only on retry gets its own outcome, `passed only on retry` (exit 78), not a
  clean pass. [#71](https://github.com/zima-oss/jackstay/pull/71)
- `jst receipts export` and `jst receipts verify` share a counted pass as a portable record, checked
  against a digest, revision and key from a trusted source.
  [#26](https://github.com/zima-oss/jackstay/pull/26)

**Review**
- Choose Codex, Claude Code (2.1.248 or newer) or both with `--reviewer`, or `review.use`; Codex
  stays the default. Reviewers read pinned snapshots of the base and head on demand.
  [#52](https://github.com/zima-oss/jackstay/pull/52),
  [#72](https://github.com/zima-oss/jackstay/pull/72)
- `jst review --background` returns at once; the result arrives as a chat event. At most
  `review.max_concurrent` rounds run at a time. [#94](https://github.com/zima-oss/jackstay/pull/94)
- After an interrupted round, only the reviewers whose answer is missing run again.
  [#95](https://github.com/zima-oss/jackstay/pull/95)
- One access profile for both reviewers: they read the whole tree, cannot read the known credential
  paths (the other reviewer's login included), and write only their temporary folder. On macOS they
  also cannot read `.env` files; on Linux Codex still can
  ([#101](https://github.com/zima-oss/jackstay/issues/101)), so keep secrets out of a `.env` in the
  tree you review there.
  [#96](https://github.com/zima-oss/jackstay/pull/96)
- A finding carries `ordinary_path`: an `unusual` and `severe` finding blocks only when it names
  the ordinary-work path that leads to it, and one that only asks to cover more exotic cases never
  blocks. [#102](https://github.com/zima-oss/jackstay/pull/102),
  [#106](https://github.com/zima-oss/jackstay/pull/106)
- `just review-bench`, a harness that measures the review wrapper against direct calls (results
  below). [#97](https://github.com/zima-oss/jackstay/pull/97)

**Several agents**
- The agent chat: `jst chat serve` serves one session over MCP, with an account-wide store,
  threads, structured requests, receipts and notices to senders. Claude Code's messaging socket is a
  doorbell: it rings with no message text, and a message counts as delivered when the recipient
  reads it from its inbox. `jst hook claude` tells of unread messages and holds a turn for an
  urgent one. Review results arrive as events.
  [#100](https://github.com/zima-oss/jackstay/pull/100),
  [#103](https://github.com/zima-oss/jackstay/pull/103),
  [#107](https://github.com/zima-oss/jackstay/pull/107),
  [#111](https://github.com/zima-oss/jackstay/pull/111),
  [#114](https://github.com/zima-oss/jackstay/pull/114),
  [#116](https://github.com/zima-oss/jackstay/pull/116)
- `jst status` shows this repository's worktrees, agent sessions, recent events, chat, the brief,
  background jobs, the last gate and receipt; with several paths, or `status.repos`, one row per
  repository. [#89](https://github.com/zima-oss/jackstay/pull/89)
- `jst brief save` and `jst brief show` keep a short task note per worktree, restored after a
  Claude Code compaction. [#27](https://github.com/zima-oss/jackstay/pull/27)

**Setup and adoption**
- `jst setup` plans and applies machine repairs: PATH, and Claude Code's sandbox, which may now
  write only the folders `jst` writes from inside it.
  [#24](https://github.com/zima-oss/jackstay/pull/24),
  [#105](https://github.com/zima-oss/jackstay/pull/105)
- `install.sh` says before it starts setup that a terminal is there and what setup will ask, and
  says so when it does not start it. [#113](https://github.com/zima-oss/jackstay/pull/113)
- `jst profile export` and `jst profile verify`: an organisation's adoption profile as a bundle,
  pinned by its digest. [#26](https://github.com/zima-oss/jackstay/pull/26)
- An editor schema for `jackstay.json` (`$schema`), and the `brief`, `status`, `land` and `chat`
  sections, with config schema 3. [#75](https://github.com/zima-oss/jackstay/pull/75)

**Documentation**
- A style guide checked by `just docs`; command and configuration references generated from the
  code; `jst help` grouped by task; the site organised by task, with `llms.txt` and
  `llms-full.txt`. [#77](https://github.com/zima-oss/jackstay/pull/77),
  [#82](https://github.com/zima-oss/jackstay/pull/82),
  [#86](https://github.com/zima-oss/jackstay/pull/86),
  [#91](https://github.com/zima-oss/jackstay/pull/91)

### Changed

- Step kinds: a scope may say `"kind": "test"` (it must count tests to pass) or `"kind": "check"`
  (a linter, an audit, a build: it passes on exit 0). A gate passes when every test scope passed and
  every check exited 0; a scope that says neither and counts no tests is `exited-0`, and so is a
  gate or `jst test changed` that runs it. Mark exit-judged linters and builds `check`.
  [#126](https://github.com/zima-oss/jackstay/pull/126)

- The AGENTS block opens with "instead of X, run Y" lines for what agents most often do by hand:
  raw test runners, `gh` waits, `sleep`, `git worktree`.
  [#99](https://github.com/zima-oss/jackstay/pull/99)
- `jst test` and `jst review` run outside the agent sandbox: they write evidence the sandbox may
  only read. `jst test` first checks that it can write and undo its evidence, and runs nothing
  otherwise. [#105](https://github.com/zima-oss/jackstay/pull/105)
- The guard refuses `gh pr merge` and `glab mr merge`: a change is merged through `jst land`, under
  the project's landing policy.
  [#88](https://github.com/zima-oss/jackstay/pull/88)
- State files go through one durable store: atomic writes, folders synced.
  [#74](https://github.com/zima-oss/jackstay/pull/74)

- `jst trash` and `jst discard` delete at once and log each deletion (path, kind, size, SHA-256,
  project, session, command); `jst trash list` shows the log. `"trash": {"keep": "on"}` keeps a copy
  to restore for `keep_days`, as before, and is experimental. `jst trash list --json` is now
  `{"kept": [...], "deleted": [...]}`. ([W-107](docs/decisions/W-107-trash-and-step-kinds.md#trash))
  [#125](https://github.com/zima-oss/jackstay/pull/125)
- `jst trash` and `jst discard` read a path as the system walks it: `link/../x` is the `x` beside the
  link's target, as `ls` sees it, and a final link is the link itself.
  [#127](https://github.com/zima-oss/jackstay/pull/127)

### Removed

- `jst gh`: use `jst land` and `jst checks` (the table below).
  [#88](https://github.com/zima-oss/jackstay/pull/88)
- `jst test gate --resume` and a scope's `resume` key: a gate runs every scope it needs each time.
  There is no test cache in 0.6.0. [#117](https://github.com/zima-oss/jackstay/pull/117)
- The Codex bridge's push into a running turn: a Codex session reads its inbox through
  `jst chat serve`. [#116](https://github.com/zima-oss/jackstay/pull/116)

### Fixed

- A cached `go test -cover` result, and `attr` and `artifacts` events, are judged correctly.
  [#64](https://github.com/zima-oss/jackstay/pull/64),
  [#65](https://github.com/zima-oss/jackstay/pull/65)
- `jst test changed` counts working-tree paths. [#67](https://github.com/zima-oss/jackstay/pull/67)
- Reviewer isolation refuses attached short flags it owns (`-sVALUE`).
  [#68](https://github.com/zima-oss/jackstay/pull/68)
- `jst discard` restores a missing tracked file through the prepared replacement.
  [#62](https://github.com/zima-oss/jackstay/pull/62)
- `jst procs stop` no longer says a running job "had ended already" when its supervisor answers
  between two checks. [#115](https://github.com/zima-oss/jackstay/pull/115)
- The guard says an unusable `jackstay.json` in one short line that names `jst check`, about every
  10 minutes in a session and again when the file changes, not its whole reason on every call.
  [#123](https://github.com/zima-oss/jackstay/pull/123)
- `jst adopt --plan` names `jst adopt --apply --settings-only` when the changes touch
  `jackstay.json` and other files, and the upgrade's schema-3 step names it too, so nobody splits a
  mixed write by hand. [#124](https://github.com/zima-oss/jackstay/pull/124)
- GitHub check results and pull request identities, interrupted installs and deliveries, trash
  recovery and setup planning, from the release-range audit.
  [#53](https://github.com/zima-oss/jackstay/pull/53),
  [#54](https://github.com/zima-oss/jackstay/pull/54)

### Measured

The review wrapper against direct calls to the same reviewers, on one machine (macOS), a small
fixture with seeded defects and five runs per arm; every finding labelled by a person, none false
([#97](https://github.com/zima-oss/jackstay/pull/97)):

| | Codex through `jst review` | Codex direct | Claude Code through `jst review` | Claude Code direct |
|---|---|---|---|---|
| seeded defects found | all | all | all | all |
| wall time | 35 ± 5 s | 77 ± 49 s | 28 ± 4 s | 27 ± 8 s |
| tokens | 116k | 326k | 39k | 172k |
| cost | not reported | not reported | $0.092 | $0.293 |

Through `jst review`, Codex finished in under half the time with about a third of the tokens, and
Claude Code cost 69 % less at the same speed. The direct calls reported 2.5 to 4 times more real
issues outside the seeded ones, because they read the code freely; on a larger codebase the
difference in what is found may matter more than on this fixture.

### Upgrading from 0.5.x

0.6.0 reads a 0.5.x `jackstay.json` as it is, except a `resume` key under `test.scopes` or
`test.steps`: `jst check` names it, and you delete it. Install it on the machine, run `jst setup`
and `jst doctor`, then move each project the way `jst adopt --plan` plans it: the pin, the
workflows that download 0.6.0, then config schema 3 with the `land` section, each a pull request a
person merges. A step that changes `jackstay.json` is applied with `--settings-only` and lands
alone (rule D0). The [upgrading guide](docs/guide/upgrading.md) has the steps.

Keep that order: `jst adopt` refuses a key that needs schema 3 (`$schema`, `land`,
`adopt.profile_sha256` …) until the workflows that download 0.6.0 are written, so CI's 0.5.x never
reads a schema-3 file. Don't add such a key by hand before then, and don't carry `jackstay.json`
onto a branch without the new workflows. Install 0.6.0 on every machine whose agents work in the
project before step 3 merges: an older jst cannot use the schema-3 file, and its guard then
applies only its built-in rules.

`jst land` waits only for the checks the base's rules require and those `land.checks` lists, where
`jst gh pr-land` stopped on any failed check: make a check that must block required on the host, or
list it in `land.checks`.

| 0.5.x | 0.6.0 |
|---|---|
| `jst gh pr-land` | `jst land` (`--pr` is `--change`, `--dry-run` is `--plan`, `--no-merge` is `--prepare`) |
| `jst gh pr-status`, `jst gh pr-find` | `jst land status`, `jst land find` |
| `jst gh ci-wait`, `ci-status`, `run-wait` | `jst checks wait`, `status`, `run-wait`, same flags |
| `jst test gate --resume`, the `resume` key in `test.scopes` and `test.steps` | removed; `jst check` names the key to delete |
| `jst trash`, `jst discard` keep what they remove for `trash.keep_days` | they delete it and log it; `"trash": {"keep": "on"}` (schema 3, experimental) keeps it |
| `"jackstay_schema": 2` | 3 for the new keys; 0.5.10 and 0.5.11 refuse a schema-3 file |
| chat tools `chat.self`, `chat.reply`, `chat.ack` | `chat.whoami`, `chat.send` with `reply_to`, `chat.ack` marks `acted`; the old names keep working through 0.6.x |

A removed command runs nothing, and its error names the replacement.

The agent chat has a new store: 0.6.0 neither reads nor imports the 0.5.x chat's messages. Answer
pending requests and read pending messages before you switch a machine to 0.6.0.
