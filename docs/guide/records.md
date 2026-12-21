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
  (`card-line-incomplete`).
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
- `touches`: what the work will change, `["docs", "internal/parser/**"]`: a name in `paths.sets` is
  that set, anything else a glob. `jst cards brief` selects the tests from it until the branch has
  a commit.

`jst stage show R2` is the stage's board: each card of stage R2 with its state, wave, the branch
that holds it, the batches that take it in, what landed for it and its title, then `next:` (the
cards to start) and `blocked:`. A card's copy is `cards.branch`'s, unless a branch bound to it
(`jst start --card`) changed the card and has not landed: then the branch's copy is shown, so a
card an agent marked `blocked` on its branch is blocked on the board before anything lands. A
card's wave counts the stage's cards before it along `depends_on`; `next:` lists the cards `ready`,
not `blocked_on` anything, not held, whose `depends_on` are all done, verified or closed by a
landing. `--json` gives every field. `jst status` shows a line for each stage with open cards.

```sh
jst stage show R2
jst stage show R2 --json
```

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

## Brief an agent on a card: `jst cards brief` and `jst cards report`

When an agent works on a card on a branch bound to it (`jst start NAME --card ID`), give it a brief
and judge what it reports:

```sh
jst cards brief T-140    # prints .git/jackstay/briefs/T-140.md
jst cards report T-140   # T-140 1a2b3c4 scopes: x-docs passed (required), gate missing (advised); report …
```

The brief, in the clone folder every worktree of the clone shares, holds the card, the state and
landings of each card it `depends_on`, the tests, and where the report goes
(`.git/jackstay/reports/T-140.md`). The tests are the scope `jst test auto` selects for the branch's
diff from the default branch (`--base REF` for another); before the first commit, for the card's
`touches`; without either, the top scope (the last of `test.selection.order`, else `gate`). A
selected scope below the top is **required**, and the top scope is named **advised**; without
`test.selection` nothing is required.

The agent writes its report there, runs the scopes (`jst test SCOPE --commit HEAD`, outside the
sandbox) and runs `jst cards report T-140`. The report is the agent's claim; what counts is the run
log: a scope counts only with a pass at the branch's tip on a clean tree (a run, a cached step or a
gate step; `gate` also when each of its scopes passed). It exits 1 while a required scope has no
pass, 0 otherwise, naming an advised scope that is missing. Every flag: `jst cards brief --help`.
If the sandbox may not write the clone folder yet, run `jst setup` once outside it.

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
