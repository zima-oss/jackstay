# Branches and GitHub

Six commands for the fetches, merges, worktrees, clean-ups, CI polling loops and merges
that sessions otherwise write by hand: `jst start`, `jst sync`, `jst batch`, `jst tidy`,
`jst checks` and `jst land`.

All six use one remote: `github.remote` from `jackstay.json`, else `origin`, else the remote your
local `main` (then `master`) tracks, else the only remote. The default branch is that remote's as
fetched (`<remote>/HEAD`, else `main`, `master`).

## Start a task: `jst start`

```sh
jst start fix-parser
jst start fix-parser-2 --path ../fix-parser-2
cd ../fix-parser-2
```

`jst start` fetches, then makes the branch on the default branch as fetched (not a stale local
`main`), in a worktree of its own, and prints its folder: `WORKTREES/NAME` when `jackstay.json` sets
`worktrees.dir` (relative to the main checkout; `../trees` leaves it), else `.claude/worktrees/NAME`
when git ignores that folder, else `<checkout>-worktrees/NAME` beside the checkout. `jst tidy` finds
worktrees through git, wherever they are. `--path` chooses the folder;
`--from REF` starts from another commit. Every flag and exit status: `jst start --help`.

`--card ID` (repeatable) says which cards the branch is work for. Each card needs a file in
`cards.dir`, at the commit the branch starts from or on `cards.branch` (else exit 2). `cards.dir`
and `cards.id` are those of the committed `jackstay.json` on `cards.branch`, never of the checkout
or of `--from`. `cards.branch` is read as last fetched: the remote's copy (`github.remote`'s when it
is set, else `origin`'s), or the local branch when that is ahead of it. `jst start` fetches first,
unless given `--no-fetch`.

`jst cards assign ID...` binds a branch that is there, one a harness made with its worktree for
example: the checked-out branch, or `--branch NAME`'s (a detached HEAD needs `--branch`). The cards
join those the branch is bound to already, by the same rules, and nothing is fetched.
`jst cards unassign` takes the cards it is given, or all, off the branch; it works after the branch is
deleted, so whoever ends a branch's work can clear its name. `cards.branch` and `release.base` are
bound to no card. `git branch -m` leaves the binding on the old name: `jst cards assign ID --branch NEW`
sets it on the new one.

The binding is one small file per branch in the clone's jackstay folder, `.git/jackstay/bindings` of
the main checkout, written whole right after the branch is made. It is never in git's
configuration, which the sandbox of an agent harness often may not write. `jst start` must be able
to write that folder, `.git/jackstay`: when it cannot, it says so and makes no branch (exit 1).

`jst tidy --fix` removes the binding with the branch. A branch deleted by hand keeps it, so a branch
made again under the name is bound as before, until `jst start` takes the name or a `jst tidy --fix`
without `--branch` and `--worktree` removes every binding whose branch is gone. (That sweep looks for
the branch again right before each removal; one that git makes at that moment, without `jst`,
can still lose its binding.)

A start and a tidy of one name wait for each other (a tidy finds a branch being started
checked out, and keeps it, with its worktree, for that sweep), and a binding a deleted branch of the name left is cleared, with or
without `--card`. A start stopped between the branch and its binding leaves the branch with no
binding, never part of one: run `jst tidy --fix --branch NAME` and start again. When the worktree
fails after them (a `post-checkout` hook, say), the branch and its binding stay, and `jst start`
says what is left.

A branch holds a card while it is bound to it and checked out in a worktree of the clone (the main
checkout included); `jst cards held` (`--json`) lists the holders. By default a held card is a fact,
not a lock: `jst start --card` and `jst cards assign` bind it all the same and print a line for each
branch that already holds it: `card held`, the card, the branch and its worktree, separated by tabs.
Nothing is stored: once a branch's worktree is gone, it no longer holds the card. Two starts of one
card at once take turns, so the second names the first. Other clones of the repository are not seen.

With `"exclusive": true` in the `cards` section (schema 6) both refuse a held card: exit 3, the same
lines, and on stderr the `jst cards unassign` that ends each hold; nothing is made or written.
`--exclusive` asks for that in one call, and `--shared` lifts it for one; a flag goes before the key.
The key is read with `cards.dir`, from the committed file on `cards.branch`. Only checked-out
branches count, so two branches bound before either has a worktree do not see each other.

When a binding of another checked-out branch cannot be read (its file is broken), a holder may be
hidden: the command says so, naming the file, and goes on; an exclusive one is refused (exit 1), and
`jst cards held` fails (exit 2). `jst cards unassign --branch NAME` removes such a file.

A script reads both commands with `--json`. `jst cards assign` prints `branch`, `cards` (all it is
bound to now) and `held` (each `card`, `branch` and `worktree`), and `unreadable`, a list of files,
only when a binding that cannot be read may hide a holder: `held` is then not known to be complete.
`jst cards unassign` prints `branch`, `cards` (what is left) and `removed`. An error is
`{"error": {"code", "message"}}`, the code one of `failed` (exit 1), `invalid` (2), `held` (3, with
`branch`, `held` and any `unreadable` beside `error`), `busy` (4) and `unexpected` (5). `busy` is a lock another command held for 30 seconds (five minutes for `jst start`,
which waits for a start still checking out): nothing was written, and the call can be made again.

```sh
jst start fix-parser --card T-140
jst cards assign T-141 --branch fix-parser
jst cards unassign --branch fix-parser
```

### Cards a branch is bound to

`jst land` without `--card` names the bound cards in a new change request's description, beside the
commits' own `Card:` lines; `--closes` finishes them all, `--closes ID` one of them. An open change
request, or a `--body-file`, keeps its description unless `--closes` is given. `jst batch add`
writes a slice's bound cards into its commit's `Card:` line. Reviews and briefs do not read the
binding.

What decides, first to last: `--card` (`jst land` only), which leaves the bound cards out;
`--binding-defaults` or `--no-binding-defaults`; `cards.binding_defaults` in `jackstay.json`
(default true). The key is that of the committed file on `cards.branch`, whatever the checkout or the
work branch says. `jst land` reads it after it fetches the base; when `cards.branch` is another
branch, it is read as last fetched, as `jst batch add` always reads it. With the bound cards left out,
`--closes` without `--card` is refused (exit 2). `jst land` takes no bound card where the base has no
`cards` section, or where its `cards.unit` is `commit`: the lines are then the commits'.

Both commands say on standard output which bound cards they took:

```
bound cards: T-140 (policy at 3f2a91c04d)
```

`none` stands for the IDs when none was taken, and the commit is the one the key was read at. The
line is there when the branch is bound to a card or one of the two flags was given. `jst land` says it
with its plan, and again at the end when a change request is open, after the checks' output; that last
line names only the cards the description of the change request then holds. No line is printed when
the policy on `cards.branch` cannot be read: a call that would take the bound cards is refused (exit
2), and any other goes on without them. A
branch made again under the name of a deleted one is bound as that one was, and this line is where a
landing shows it.

`jst land` on a batch keeps every card its member commits name, whatever its own flags: a bound card
is left out at `jst batch add`.

## Bring a branch up to date: `jst sync`

```sh
jst sync
jst sync --push
```

`jst sync` fast-forwards the default branch, and merges the default branch into any other. It
never rebases (`--rebase` is refused). Before merging it checks, in memory, that the merge would
not write over an untracked or ignored file. `--push` then pushes exactly this branch to its own
upstream.

It stops with exit 1 on a conflict, naming the files: resolve or abort the merge yourself. It
refuses (exit 2) uncommitted work, a detached HEAD, or a merge already under way. Every flag:
`jst sync --help`.

## Land several slices together: `jst batch`

```sh
jst batch new r2-int
cd ../r2-int                       # the folder jst batch new printed
jst batch add fix-parser
jst batch add parser-docs --closes
jst batch show --json
```

A batch is a branch that gathers slices, each as one commit, and lands through one change request
with `jst land`. Its state is git's: the branch, its first commit `Batch: NAME`, and the lines of
its commits; nothing else is stored.

- `jst batch new NAME` is `jst start NAME` (the same flags) whose branch begins with the empty
  commit `Batch: NAME`.
- `jst batch add SLICE`, run in the batch's checkout (clean, nothing under way), squashes the
  slice into one commit (`git merge --squash`, never a rebase). Its message is `--subject` (for a
  slice of one commit, merges aside, that commit's subject may stand in; a slice of several needs `--subject`,
  else exit 2), one `Card:` line naming every card the slice's commits name
  and the cards the slice is bound to (`jst start --card`, `jst cards assign`,
  [above](#cards-a-branch-is-bound-to); `--closes` writes them `(closes)`), the slice's revert lines,
  and `Batch-member: SLICE@TIP`. `jst land` copies every `Batch-member:`
  line into the description, so they reach the default branch. `--closes` warns when the card's
  file at the slice's tip does not say `done` or `verified`: `jst land` would refuse the batch.
- Adding a slice again, after review fixes, brings only what it gained since the tip the batch
  holds, as one commit `Batch: update SLICE`. This needs git 2.40 or later
  (`git merge-tree --merge-base`). A slice rewritten since then (its new tip does not descend from
  the one the batch holds) is refused: revert its commit on the batch and add the new work under
  another branch name. A conflict on a re-add changes nothing: merge the batch into the slice,
  resolve there, and add it again; the re-add then starts from that merge, so your resolution goes
  in. A conflict on a first add is left in place with the message
  ready: resolve, `git add`, then `git commit --no-edit --cleanup=strip` (without
  `--cleanup=strip` the commit keeps the `# Conflicts:` lines git adds).
- A slice whose own commits touch a path of a set `land.alone` names is refused (exit 1): it
  lands by itself. Commits it took from the default branch or the batch are not its own.
- One add of a batch runs at a time; a second waits for the first to finish.
- `jst batch show [NAME]` lists the members at the tips the batch holds (and how many newer
  commits each slice has), the cards and whether the batch closes them, its commits, how far it is
  ahead of and behind the default branch, and its open pull request when the host can be asked.
- `jst batch blame CHECK [NAME]`, when CI check CHECK fails on the batch, names the members whose
  own diff touches a path of the sets `test.checks` maps CHECK to (schema 6), with the paths. A
  member's own diff is every commit of the slice the batch holds, up to the tip its newest
  `Batch-member:` line names, re-adds included; commits it took from the batch or the default
  branch, and merges, are not its own. Exit 3 when no member touches those sets (the failure lies
  in how the members meet, or on the default branch), exit 1 when git refused (a member's tip is
  not in this clone, say), exit 2 for a check `test.checks` does not map. `--json` gives the same
  as one object: `check`, `batch` and `members`, each with its `branch`, `tip` and `sets` (`set`,
  `paths`); `members` is empty with exit 3. The answer is only as fine as the map: a project whose
  CI reports one umbrella check that runs everything maps it to every set, and then most members
  are named.

```json
"paths": {"sets": {"ci": [".github/**"], "go": ["**/*.go", "go.mod", "go.sum"]}},
"test": {"checks": {"lint": ["go"], "workflows": ["ci"], "jst test ci (linux)": ["go", "ci"]}}
```

A check's name is the one the host shows. A set named there must exist and hold no `~/` glob,
checked when the file is read.

Once the batch's change request is squashed into the default branch, `jst tidy` removes the slice
branches. A slice that does not overlap another adds nothing to the default branch. Slices that
changed the same lines, resolved in the batch, would not merge cleanly, so tidy reads the batch's
commits: a slice is finished when the batch holds its member commits, none of them reverted, and
the newest names the slice's tip. After a squash, tidy knows the batch by its branch only, so run
`jst tidy --fix` before deleting the batch branch by hand: one sweep removes the batch and its
slices together. Once the default branch changes the lines the batch resolved, the batch branch no
longer adds nothing, and tidy asks GitHub whether its pull request was merged (and that its squash
was not reverted since). If that squash cannot be found (a rebase landing, an edited title), the
slices are kept, and the plan names the pull request. With `--no-github` or offline, the slices of
a batch the default branch names are kept, and the plan says GitHub could not be asked. A batch
whose landing was reverted, or cannot be told, is kept with its slices. A batch merged with a merge commit is read from the default branch; if that merge was reverted
there, its slices are kept. A slice with
commits after the tip the batch took is kept, and so is one reverted out of the batch (until a
revert of that revert puts it back).
Every flag and exit status: `jst batch add --help`.

## Remove what is finished: `jst tidy`

```sh
jst tidy
jst tidy --fix --branch fix-parser
jst tidy --no-github
```

The first reports the branches and worktrees whose work is done. The second removes only that
branch and its worktree. The third asks git alone; branches only GitHub could show finished are
kept.

- A branch is finished when its commits are on the default branch, when merging it would change
  nothing, or when GitHub lists a merged pull request at its tip. It is kept when a pull request
  from it is open, or when nothing shows it finished.
- A worktree is removed only with nothing modified, staged or untracked, not locked, and no
  process working in it. Its ignored files go by their class in `paths.classes` (the main
  checkout's `jackstay.json`; see [configuration](configuration.md)):
  - `disposable` files are removed with the worktree, and so is all a disposable folder holds;
  - `salvage` files, and ignored files no entry classes, are moved first into one `jst trash` entry
    for the worktree, a folder of the worktree's name holding them with their layout. The entry is
    kept for `trash.keep_days` whatever `trash.keep` says; `jst trash restore ENTRY` puts them back
    where they were;
  - a `keep` file keeps the worktree, and so do more salvage bytes than `paths.salvage_limit_mb`
    (200 by default) or a move into the trash that fails.

  When the main checkout's `jackstay.json` gives no classes (its `extends` cannot be applied, say),
  every finished worktree is kept with a line naming the error; without a `jackstay.json`,
  `jackstay:legacy@1`'s classes apply. Each line that keeps a worktree names the entry or key that decided, where it came from, and what
  to change. Without `--fix`, the report says what each removal would delete and salvage, with
  sizes.
- With no `--branch` and no `--worktree`, `--fix` also removes the card bindings of branches the
  clone no longer has; the report notes them.
- `--fix` judges each item again right before removing it, runs `git worktree remove` without
  `--force`, and deletes the branch only at the tip it judged. Remote branches are never touched.
- Inside an agent sandbox `jst tidy` cannot see every process, so it keeps every worktree and says
  why: run `--fix` outside the sandbox.

### Project folders no checkout uses: `jst tidy --projects`

```sh
jst tidy --projects
jst tidy --projects --fix
```

`~/.jackstay` keeps a folder for each project. The first command lists them all, from any folder, with what
each holds and why it goes or stays; the second deletes those marked `REMOVE`. Each deletion is
logged (`jst trash list`) and cannot be undone.

- A folder with receipts, reviews or number counters is never deleted here: nothing in it proves the
  project gone. When nothing else keeps it, its line names `jst trash PATH`, which deletes it if you
  know the project is gone.
- Any other folder (journals, outputs, marks) goes when no checkout or clone it names is there and
  nothing in it has changed for 30 days.
- An expected project (`jst doctor --expect`), the project of the working folder, a held lock, a
  process working in the folder, and files jst does not write there each keep it. While the working
  folder's `jackstay.json` cannot be used, every folder is kept.
- `--fix` runs outside the agent sandbox; inside it the folder is read-only and it exits 2.

`jst tidy` exits 1 while something finished is listed and not removed. Every flag: `jst tidy --help`.

## `jst checks`

```text
jst checks wait [PR|URL] [--timeout S] [--interval S] [--lines N] [--any-head]
jst checks status [PR|URL]
jst checks run-wait WORKFLOW [--ref BRANCH|SHA] [--repo URL] [--timeout S] [--interval S] [--appear S]
```

- `wait` waits until every check on a pull request's current head settles (default: this
  branch's), and prints the failing step's log of each red check if time remains. Its timeout
  includes GitHub requests and retries. `--timeout 0` makes one look, with up to 10 seconds for
  its requests. A cancelled Actions check waits for a newer run's matching job only when GitHub
  confirms that the run has the same workflow and commit; otherwise it remains cancelled.
- GREEN needs more than the checks attached so far. A check the base requires (its rulesets and
  classic protection, and `land.checks` in the base's `jackstay.json`, as `jst land` judges them)
  that has not registered yet is pending, shown as `ci-ok (not registered yet)`. So is a workflow
  run of the pull request's own events (`pull_request`, `pull_request_target`, or a push to its
  head branch) on the head that is queued or running, shown as `workflow CI (in progress)`; other
  runs, such as Dependabot's updates, are not waited for. When the rules cannot be read and
  `land.checks` lists none, or the token cannot list workflow runs, one line says so and the
  attached checks are judged as before.
- `status` is one look, judged the same way.
- `run-wait` waits for one workflow run on a branch or commit.

Exit codes are a contract, because these run inside loops: 0 fine; 1 not fine (the reason
printed); 2 a bad request (also: no account configured, a wrong login); 3 still pending at the
deadline; 4 the head moved, or the base or its commit changed while the checks were read, and the
check results no longer apply; 5 GitHub answered in a shape jackstay does not know.

```sh
jst checks wait --timeout 1200
jst checks run-wait release --ref main
```

## `jst land`

```text
jst land [--change N|URL] [--title T] [--body-file F] [--card ID]... [--closes [ID]]... [--reason TEXT]
         [--binding-defaults | --no-binding-defaults] [--prepare | --confirm] [--plan]
         [--timeout S] [--interval S] [--lines N]
jst land status [--change N|URL]
jst land find (--head BRANCH | --search TEXT) [--repo URL] [--state STATE] [--wait S]
```

`jst land` pushes the branch, opens the change request (a pull request on GitHub), waits for the
checks the base branch's rules require, and merges at the head that was checked. It prints the plan
first; `--plan` stops there. It never switches, pulls or rebases your checkout; `jst tidy` removes
the local branch afterwards.

```sh
jst land --title 'Fix the parser' --plan
jst land --title 'Fix the parser' --body-file pr-body.md
jst land status
```

### The `land` section

`jst land` needs a `land` section in `jackstay.json` (`jackstay_schema: 3`); without one it exits 2
and names `jst adopt`, which writes the section in full:

```json
"land": {
  "host": "github",
  "autonomy": "merge-when-green",
  "method": "squash",
  "checks": [],
  "human_paths": []
}
```

`autonomy` says who merges:

| `autonomy` | Who merges |
|---|---|
| `merge-when-green` | the agent, when the required checks pass and the change touches no human path |
| `prepare` | a person, always; the agent pushes, opens the change request and waits for the checks |

Where `jst test changed` is how a project tests a change (its `test` section has `selection` or a
`changed` scope), `jst land` merges only after a passing `jst test changed` on a tree clean at its
start and its end, at exactly the head it merges, with the same merge base with the base. `jst test changed` selects the
paths from the merge base to the head, so other changes merged to the base since the pass need no
rerun. A step or scope whose words hold `{base}` is given the base by name and may read its tip;
where the head's `test` section has one, the pass must also have run while `origin/HEAD` was at
the base commit the change merges onto. Any other pass at the head is refused with "base moved,
rerun jst test changed", naming what it looked for: fetch, run `jst test changed` again, then
`jst land`. `changed_pass` turns this on or off for a project.

Where the base asks for a `Card:` line, `jst land` without `--card` or `--body-file` takes it from
the branch's commits: the description is one commit's body, or the commits' subjects followed by
the newest `Changes:` and `Card:` lines their bodies hold. It refuses only when neither gives one. `jst land --card
ID` on a change request that is open already replaces the `Card:` line of its description. `jst land
--card ID --closes` writes `Card: ID (closes)`: the change finishes the card, whose file must then
say `done` or `verified` in the merge; `--closes ID` finishes one of the cards and leaves the others
bare.

Without `--card`, the cards the branch is bound to (`jst start --card`, `jst cards assign`) stand in for
it. In a new change request's description they join the commits' lines, first, so a card or a `(closes)` a
commit gives is kept. An open change request or a `--body-file` keeps its description unless
`--closes` is given: a second `jst land` after a pending wait does not undo a `(closes)` the first
one wrote. A bound card whose ID the base's `cards.id` does not match is refused (exit 2), naming
it: give `--card`, or change the binding with `jst cards unassign` and `jst cards assign`.

The human paths are those of the path sets `human_paths` names (schema 6; a schema-5 file lists
the globs themselves); `jst adopt` proposes the set `human` holding `.claude/settings.json`, and
`jackstay.json` and workflows are ordinary paths unless you list them. A set with a `~/` glob
cannot be named here. `jst adopt --plan` and
`jst doctor` note a list without `.claude/settings.json`: without it the agent can land changes to
its own permissions and hooks. `method` is `squash`, `merge` or `rebase`; a project whose Card line is in the
description (`cards.unit` `pr`) cannot use `rebase`, which lands no description. `checks` names
checks required in addition to the base's rules. `--prepare` stops before the merge for one run,
whatever `autonomy` says. `autonomy` and `checks` are read from the base's `jackstay.json`, never
the change's.

`alone` (schema 6) names path sets from `paths.sets` whose paths land by themselves, never in a
batch: `jst land` refuses a change with a `Batch-member:` line in its commits whose own diff, from
the merge base to the head, touches a path of one, naming the set and the paths (exit 1).
`alone` sets and `human_paths` match a path in any case (`.GitHub/x` matches `.github/**`). A batch
that merged the base in is judged on its own diff, so what the base changed does not count. It
reads the base's file and the change's, as `human_paths` does; a set with a `~/` glob cannot be
named here. Default: none, so nothing lands alone.

```json
"paths": {"sets": {"ci": [".github/**"]}},
"land": {"autonomy": "merge-when-green", "alone": ["ci"]}
```

`jst adopt` asks who merges before it writes the section, the recommended answer first (at a
terminal; elsewhere `--apply` needs `--autonomy merge-when-green|prepare`); it changes an
`autonomy` the file has only when given `--autonomy`. `jst setup` asks the same once per machine and keeps the answer adopt
offers first.

### Ready for a person

When the agent may not merge, `jst land` still pushes, opens the change request and waits for the
checks, then ends with `jst land: ready for a person` (exit 6). A person then either merges on the
host's page, or runs `jst land --confirm` at a terminal and types the change's number; `jst land`
judges the policy and the checks again before it merges. `--confirm` is refused without a terminal.

### Which checks count

A check the base's rules require, or one listed in `land.checks`, must pass or be skipped; a failed
or cancelled one stops the landing. Any other check is reported and never waited for: a red
optional check does not block. When the rules require no check and `land.checks` is empty, CI is
not a gate for that base, so `jst land` stops ready for a person. When the rules cannot be read, the
checks in `land.checks` are required; with none listed, it stops ready for a person.

Where the base requires a merge queue, the agent does not queue the change: the host's queue merges
later, on a base jackstay has not judged, so `jst land` stops ready for a person. A person queues it
on the host's page, or with `jst land --confirm`, which puts it in the queue at the head that was
checked and waits for it to merge.

### The last line

`jst land` ends with `jst land: STATE` on standard error:

| State | Exit | When |
|---|---|---|
| `landed` | 0 | merged, or merged by the host's queue within the wait |
| `planned` | 0 | `--plan` |
| `refused` | 1 | a required check failed or was cancelled; a draft; a conflict; an operation the host does not offer |
| `invalid` | 2 | usage, configuration, no account, no `land` section |
| `pending` | 3 | checks or the queue still pending at the deadline |
| `moved` | 4 | the head, the base, the test merge or the description moved: run it again |
| `unexpected` | 5 | a host answer jackstay does not expect |
| `ready for a person` | 6 | a person merges (above) |

Only `landed` exits 0 with the change merged, so `jst land && jst tidy` never runs on an unmerged
change. Defaults: `--timeout` 1800 s, `--interval` 20 s, `--lines` 25, or the `github.wait` values.

### The guard

The guard refuses `gh pr merge` (rule `gh-pr-merge`) and `glab mr merge` (rule `glab-mr-merge`)
and names `jst land`: a merge on the host from an agent's shell would skip the project's landing
policy. Like every guard rule, they can be set in `jackstay.json` ([the guard](guard.md)).

### The account

Outside GitHub Actions, jackstay acts as the account `jackstay.json` names, so that with several
accounts signed in to the GitHub CLI it never depends on, or changes, the active one:

```json
"github": {
  "account": "your-login",
  "remote": "origin",
  "repository": "your-org/your-repo",
  "wait": {"timeout_seconds": 900, "interval_seconds": 20, "log_lines": 80}
}
```

- The token comes from `gh auth token --user <account>`: install the
  [GitHub CLI](https://cli.github.com/) and sign that account in
  (`gh auth login --hostname github.com`). Only github.com is supported.
- `JACKSTAY_GITHUB_ACCOUNT` overrides the account for one call.
- Outside Actions a `GH_TOKEN` in your environment is ignored, since it could belong to any
  account; inside Actions, `GH_TOKEN` is the only token used.

The account covers jackstay's API calls only. `jst land`'s push and the remote branch delete go
through git, with git's own credentials. Every effective push URL of the selected remote must
name the GitHub repository of the pull request, including URLs set by `pushurl` or URL rewrites.
After merging, `jst land` skips deletion if it cannot verify the destination or if another open
pull request in the repository still uses the branch.

Without `github.account`: `jst checks` and `jst land` exit 2, `jst tidy` does not ask GitHub, and
`jst lint pr --pr` exits 2. Everything else keeps working.

## Upgrading from 0.5.x

The 0.5.x GitHub commands are gone in 0.6.0; each one and the `jst land` or `jst checks` command
that replaces it: [Upgrading from 0.5.x](upgrading.md#what-was-removed).

## What can go wrong

| What you see | Why |
|---|---|
| `jst checks`: set github.account in jackstay.json | No account configured. |
| Exit 2: the login is not the account | `gh` holds a token under a stale name; sign in again. |
| `jst land` refuses before pushing | You are on the default branch, the tree is dirty, or a new change request has no `--title`. Where the base asks for a `Card:` line, neither the flags nor the commits give one, or it fails its rules on the merge with the base ([records](records.md)). |
| `jst land: ready for a person` | The change touches a human path, the project is `prepare`, or the base requires no check. A person merges it on the host or with `jst land --confirm`. |
| `jst land: pending` after `--confirm` queued it | The host's merge queue holds the change; the branch is kept. |
| `jst checks wait` exit 4 | Someone pushed while you waited. Wait again, or use `--any-head`. |
| `jst sync` exit 1 naming an ignored file | The merge would write over it. Move the file, then sync. |

The design: [landing](../design/land.md) and
[implementation.md, section 8](../design/implementation.md#8-github-and-branches-jst-checks-the-github-section-jst-tidy-jst-start-jst-sync-jst-owner).
