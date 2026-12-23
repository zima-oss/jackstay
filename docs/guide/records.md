# Numbers, records and cards

Parallel sessions stop colliding on numbers and shared files: jackstay hands out the next free
number from one counter per project on the machine, keeps each record (a decision, a task) as a
file of its own instead of a row in a shared ledger, and reads which task card a change was for
from a `Card:` line in its message instead of hashes typed into cards.

## Take the next number: `jst id`

Declare a series in `jackstay.json`:

```json
"ids": {
  "D": {"files": "docs/decisions/D-{n}-*.md", "width": 3},
  "T": {"files": "docs/tasks/T-{n}-*.md", "width": 3, "also_in": ["docs/task-ledger.md"]}
}
```

```sh
jst id next D
jst id next T --count 3
jst id list D
```

`next` takes the highest number it can see, adds one, records it and prints it: `D-007`. It sees
every number it handed out before, every matching file in every worktree, every local branch and
remote-tracking ref, and the `also_in` files. So a number is never handed out twice on this
machine, whatever branch or worktree asks; a number never used is a gap, and gaps are fine.

`list` shows what was handed out, when, and by which session; `jst id peek D` shows what `next`
would hand out without recording it. It cannot see other machines, cloud sessions, or a number someone typed without asking until a
file with it exists. `jst lint tree` catches two files with one number before they land.

## Keep one file per record: `jst new` and `jst view`

A series listed under `records` is one file per record: a front matter of one JSON object between
`---` lines, then a body. `jst new` takes a number, copies the template, fills `id` (and `card`, and
each `--set`), and prints the path. `jst view` prints the table, and writes nothing: a committed
table would be the shared file again.

```json
"records": {
  "D": {"dir": "docs/decisions", "template": "docs/templates/decision.md",
        "columns": ["id", "status"], "before": "docs/decision-ledger.md"}
}
```

The template:

```markdown
---
{"id": "", "status": "open"}
---
# Title
```

```sh
jst new D --slug use-a-justfile --set status=open
jst view D --where status=open
```

The first prints `docs/decisions/D-008-use-a-justfile.md`.

`before` names an old ledger that stays frozen: `jst view` names it under the table, and
`jst lint tree` refuses a new row in it.

## Say which card a change is for: the `Card:` line

With a `cards` section, every change that reaches the cards branch says which task cards it is work
for, on lines of their own in its message:

```text
Card: T-140
Card: T-140, T-141
Card: T-140 (closes)
Card: none (dependency update)
```

```json
"cards": {
  "dir": "docs/tasks", "id": "T-[0-9]{3,}",
  "unit": "pr", "branch": "main",
  "since": "2026-11-20", "first_new": "T-170",
  "exempt_branches": ["bot/updates"], "snapshots": "docs/landed"
}
```

- `unit: "pr"`: the lines are in the pull request's description; a squash merge carries them to the
  branch. `unit: "commit"`: in each commit's message.
- Each ID must have a card file in `cards.dir`. `none` needs a reason in brackets and stands alone.
- A bare ID says the change is work for the card. `T-140 (closes)` says the change finishes it: set
  the card's `state` to `done` or `verified` in the same change. `jst land`, `jst lint pr` and (for
  `unit: "commit"`) `jst lint range` refuse a `(closes)` card whose file is not finished
  (`card-closes-open`). `jst land --card T-140 --closes` writes the line.
- With `unit: "pr"`, the description carries what the commits say: every card a commit's `Card:`
  line names, `(closes)` where a commit closes it, and every `Batch-member:` line. `jst land`
  builds such a description from the commits when given neither `--card` nor `--body-file`; a
  description that lacks one is refused by `jst land` and `jst lint pr` with the lines to paste
  (`card-line-incomplete`). What the base has landed since the commit left it is not asked for: in
  stacked branches, once the lower one is squash-merged, the upper description names only its own
  cards. A landing that was reverted does not count. So when other work of the same card lands while
  your branch is open, a description that leaves the card out is not refused: name it yourself, or
  let `jst land` write the line.
- `since`: commits before it are read loosely. `first_new`: cards from this number on keep
  `"commits": []`; nothing writes hashes into them.

```sh
jst cards T-140 T-141
jst cards --check
```

`jst cards` shows each card's state and what landed for it; `--check` lists only disagreements
between cards and history (exit 1 for one), and `--stale` the hashes in cards' `commits` fields
that are not on the branch. Every flag: `jst cards --help`.

A card written `active`, `blocked` or `dropped` after a change that closed it landed is
`open-after-closing-landing`. To reopen a card, revert the closing change: a commit that says
`This reverts commit H` (what `git revert` writes) or `Reverts OWNER/REPO#N` (what GitHub's revert
button writes) cancels the closing landing. Moving the state back by hand without a revert is the
disagreement.

A card can say more in its front matter. Each field is optional, and `jst lint tree` checks it only
where it is written:

```json
{"id": "T-171", "state": "blocked", "commits": [], "stage": "R2",
 "depends_on": ["T-170"], "decides": "D-012",
 "blocked_on": {"owner": "Keep the old format?", "options": ["yes", "no"], "since": "2026-12-01"}}
```

- `depends_on`: cards that come first; each has a card file, and no cycle.
- `blocked_on`: what the card waits for, one of `owner` (a question, with `options` if it has them),
  `card` (an ID) or `external` (a link), and `since`, a date. A new card in state `blocked` needs it.
- `decides`: the record this card decides (`D-012`, a series in `ids`); `dropped_by`: the record
  that dropped it, which exists. A new card in state `dropped` needs `dropped_by`.
- `stage`: a name of your choosing; `jst cards --stage R2` lists the stage's cards, and
  `jst cards --check --stage R2` their disagreements.
- A card split from another may take its id and one lower-case letter (`T-171a`) when `cards.id`
  allows it (`T-[0-9]{3,}[a-z]?`): it is new where T-171 is, and no duplicate of it.
- `from_review`: the review finding the card was made from, `{"task", "round", "finding"}`;
  `jst cards new --from-review` writes it.

## What is known of the cards: `jst cards show`, `jst cards next`, `jst stage show`

Three commands answer questions about the cards. They read local git alone, fetch nothing and
change nothing in the repository:

```sh
jst cards show T-171
jst cards next --stage R2
jst stage show R2
```

- `jst cards show ID` is one card: its fields, the branches bound to it (`jst start --card`, `jst cards assign`),
  those that hold it (checked out in a worktree of this clone), the batches that take it in, and each
  change that landed for it.
- `jst cards next` lists the ready cards: their state is `ready`, no landing closed them, they have no `blocked_on`, and
  every card of their `depends_on` is `done`, `verified` or closed by a landing. A held card is in the
  list, with the branch and the worktree that hold it; `--free` leaves the held ones out. `--stage`
  keeps one stage's.
- `jst stage show STAGE` has a row for each card of the stage: its state, its wave (how many of the
  stage's cards stand in line before it along `depends_on`, counting itself), who holds it, its
  batches and what landed for it. Under the rows, `next:` names the ready cards, as
  `jst cards next` judges them, and `blocked:` the open cards that wait for something.

All three read `cards.dir`, `cards.id` and the landings from `cards.branch` as last fetched: the
copy `jst cards` reads the history of, never the checkout. The two lists read the card files there
too, never on a work branch, so a card that is `done` only on a branch that has not landed is not
done here. `jst cards show` does the same, and falls back to a branch bound to the card when
`cards.branch` has no file of it: `source` is then `branch B`, and `ref` and `commit` are that
branch's. Such a card is in neither list. In a partial clone, a file git has not downloaded is an
error that names it. A shallow clone is refused (exit 2), as its history may lack a landing;
`git fetch --unshallow` completes it.

`--json` gives every field. A `depends_on` cycle among the cards asked about ends the two lists with
exit 1, naming it. Every flag and exit status: `jst cards show --help`, `jst cards next --help`,
`jst stage show --help`. `jst status` has a line for each stage with open cards.

## A card from a review's finding

A finding a review leaves for later (a rare one, say) can become a card. Name the series the card
takes its number from and the file it starts as (schema 6; while either is unset the command is
refused):

```json
"cards": {..., "series": "T", "template": "docs/tasks/template.md"},
"ids": {"T": {"files": "docs/tasks/T-{n}-*.md", "width": 3}}
```

```sh
jst cards new --from-review fix-login 2 --finding r2-codex-F3
```

Every finding's id is in `jst review show fix-login 2 --json`, as `outcome.ledger[].id` (the
report leaves out the id of a rare finding that is not severe). The command takes the next number
from `jst id next T`, copies the template into `cards.dir` with `id` and `from_review` set, quotes
the finding (its place, ratings, title and detail) after the template's text, and prints the
file's path. The counter must count the cards: `ids.T.files` is `<cards.dir>/T-{n}-*.md` and
`cards.id` reads `T-` and the number, or the file is refused at load.
The file name's words come from the finding's title unless `--slug` names them. A file name the
card readers would not read as the card's ID (by `cards.id`) is refused before a number is taken.

Before a history rewrite that collapses commits, `jst cards snapshot --write` and commit the file;
after it, `jst cards compare` lists what was lost.

## Check the history and the tree: `jst lint range` and `jst lint tree`

`lint range` checks that every commit in a range has valid `Card:` lines. It is for what is pushed
straight to the cards branch:

```sh
jst lint range origin/main..HEAD
```

In a `pr` project a branch's own commits carry no line, so `lint range` on a branch is red by
design; such a project checks the description with `jst lint pr` ([releases](releases.md#jst-lint-pr)).

`jst lint tree` refuses two files of one series with the same number, a new card with hashes in
`commits`, a card field of another shape (above), a changed or deleted snapshot, a record file
outside its series' folder, and a new row in a frozen ledger.

Both exit 1 with each problem named by its rule id. Every flag and exit status:
`jst lint range --help`, `jst lint tree --help`.

## Where the `Card:` check runs

- On every pull request: the `card-line` workflow that `jst adopt` writes when the project has
  `cards`, `changes` or `land`. It downloads the pinned jackstay release and runs `jst lint pr --event`.
- Before a merge: `jst land` judges the description it sends, on the merge with the base; the
  required `card-line` check (`jst lint pr` in CI) judges the description and the merged tree.
- Before a push to the cards branch: the guard's `cards-push` rule (with the Claude Code hook).

## What can go wrong

- **`jst id next` exit 2**: a worktree folder is gone, a ref cannot be read, or the series is not
  declared. It never prints a number it could not record.
- **Two pull requests add the same number at the same moment**: both may pass; `jst lint tree` on
  the branch then fails, naming both files. Renumber one by hand.
- **A wrong card**: `Card: T-140` on work for T-141 passes. The line is as true as its writer.
- **A merge made with a message of its own** (a local `git merge --squash`) can lose the lines;
  `jst cards --check` lists such commits afterwards.

The design: [implementation.md, section 4](../design/implementation.md#4-git-and-files-jst-cards-jst-lint-jst-id-jst-new-jst-view-jst-changes-jst-check).
