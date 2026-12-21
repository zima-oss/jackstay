package landed

const cardsHelp = `usage: jst cards [ID... | --stage S] [--json] [--ref REF]
       jst cards --check [--stage S] [--json]
       jst cards --stale [--commit-map FILE]
       jst cards snapshot [--write]
       jst cards compare FILE

Each card's state and its commits, read from the history of cards.branch.
  ID...               only these cards
  --stage S           only the cards whose file says "stage": "S" (with --check, their disagreements)
  --json              as JSON
  --ref REF           read REF's history instead of cards.branch
  --check             only the disagreements between cards and history
  --stale             hashes in cards' commits fields that are not on the branch
  --commit-map FILE   with --stale: a file of old and new hashes, to print both
  snapshot            print what landed, as a snapshot
  --write             with snapshot: write it to <cards.snapshots>/landed-<date>.json
  compare FILE        after a history rewrite: the entries of snapshot FILE that history lost

exit: 0 shown (--stale too, whatever it lists); 1 --check found a disagreement, or compare found
an entry history no longer has or commits that landed after the snapshot; 2 the request,
jackstay.json, the cards folder, git or a file cannot be used; 5 git log gave a record of another
shape.

example: jst cards W-012 W-013
`

const rangeHelp = `usage: jst lint range A..B

A merge commit whose second parent is on cards.branch (what jst sync makes) is not judged. Where
cards.unit is commit, a card a commit writes ID (closes) must say state done or verified in that
commit's tree (card-closes-open).

exit: 0 every commit is valid; 1 problems, each named; 2 the request, jackstay.json, the card
files or git cannot be used; 5 git log gave a record of another shape.

example: jst lint range origin/main..HEAD
`

const briefHelp = briefUsage + `

Writes the brief of card ID for the agent that works on it to the clone folder,
<git common dir>/jackstay/briefs/ID.md, and prints its path. The brief holds:
- the card file, verbatim;
- each depends_on card's state and what landed for it on cards.branch (subject, pull request, hash);
- the tests: the scope jst test auto selects for the work, with the jst test command for each. The
  work is the diff of the branch bound to ID (jst start --card) since the base; before its first
  commit, the card's touches (path-set names of paths.sets, or globs; a glob that matches no file
  at the base, unless it is a plain path, selects the top scope); without either, the top scope.
  The selected scope is required when it is below the top scope (the last of
  test.selection.order); the top scope is advised. Without test.selection nothing is required;
- where the report goes, <clone folder>/reports/ID.md, and jst cards report ID.
  --base REF   the diff's base (default: the default branch, as jst start finds it)
  --json       the brief's path, the branch, its tip, the base and the scopes as JSON

exit: 0 written; 2 the request, jackstay.json, the card file, a binding, git or the clone folder
cannot be used (a sandbox that may not write the clone folder: run jst setup once outside it).

example: jst cards brief T-140
`

const reportHelp = reportUsage + `

Judges the report of card ID: reads <clone folder>/reports/ID.md where the agent wrote it (at most
256 KiB) and, for each scope the brief names, whether the run log holds a pass at the bound branch's
tip. A scope passes there with a record of this project whose head is the tip, on a tree clean at
its start (and not changed by the run), whole (not narrowed to some tests): a run or cached record
of it with outcome passed, or a gate record of it, or one whose steps list it, passed. A composite
(a scope with no run, such as gate) passes with a record of its own, or when every one of its deps
passes so. One line: ID, the tip, each scope passed or missing (and which of its deps lack a pass),
required or advised, and the report's path.
  --base REF   the diff's base (default: the default branch, as jst start finds it)
  --json       the card, branch, tip, base, report and each scope's passed and missing as JSON

exit: 0 every required scope passed (an advised one may be missing: the line names it); 1 a
required scope has no pass at the tip; 2 the request, jackstay.json, the card file, no or several
bound branches, git, or the report (missing, not a file, larger than 256 KiB) cannot be used.

example: jst cards report T-140
`
