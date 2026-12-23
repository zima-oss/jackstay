package branch

// syncHelp is `jst sync --help`.
const syncHelp = syncUsage + `

A fast-forward or a merge, never a rebase. DIR defaults to the working folder.
  --no-fetch   use the remote-tracking branch as it is; do not fetch first
  --push       push the branch after the merge
  --rebase     refused: jst sync merges only

exit: 0 done or nothing to do; 1 a conflict (the files are named, the merge is left to resolve or
abort), or git refused; 2 the request (uncommitted work, a detached HEAD, a merge under way).

example: jst sync --push
`

// batchNewHelp is `jst batch new --help`.
const batchNewHelp = batchNewUsage + `

jst start NAME whose branch begins with one empty commit, "Batch: NAME", the mark jst batch add and
jst batch show look for. The flags are jst start's.
  --from REF    start from REF instead of the default branch
  --path DIR    the worktree's folder (jst start's default)
  --no-fetch    do not fetch the remote first

exit: 0 made; 1 git refused; 2 the request (a taken name or folder, a REF that is not a commit);
4 another command held the name's lock too long, and nothing was made; 5 git answered in an
unexpected shape.

example: jst batch new r2-int
`

// batchAddHelp is `jst batch add --help`.
const batchAddHelp = batchAddUsage + `

Run in the batch's checkout, clean, with nothing under way. The first add of SLICE squashes it into
one commit (git merge --squash, never a rebase) whose message is --subject (or, for a slice of one
commit, that commit's subject), one
Card line naming every card the slice's commits name and the cards SLICE is bound to (jst start
--card, jst cards assign; not when cards.binding_defaults is false), the slice's revert lines, and
"Batch-member: SLICE@TIP". Adding SLICE again, after review fixes, applies only what it gained since
the tip the batch holds (git merge-tree --merge-base, git 2.40 or later), as one commit
"Batch: update SLICE" with the new commits' Card lines and the new Batch-member line; when the slice
has merged the batch since (to resolve a conflict), from that
merge, so the slice's resolution goes in. One add of a batch runs at a time: a second waits.
jst land copies every Batch-member line into the description.
  --closes        write the bound cards "(closes)": the batch finishes them; a warning when the
                  card file at SLICE's tip does not say done or verified (jst land would refuse)
  --binding-defaults, --no-binding-defaults
                  take the cards SLICE is bound to, or leave them, whatever cards.binding_defaults
                  says (default true; read from the committed jackstay.json on cards.branch, as last
                  fetched). With the bound cards left, --closes is refused
  --subject TEXT  the first add's subject; needed unless the slice has exactly one commit of its
                  own, merges (a jst sync) aside: one commit's subject would name only part of
                  several

When SLICE is bound to cards, or one of the two flags is given, standard output says which bound
cards the commit takes: "bound cards: ID, ID (policy at COMMIT)", or "bound cards: none (…)". When the
policy cannot be read there is no line: a bound SLICE is refused, unless --no-binding-defaults leaves
its cards. jst land on the batch keeps every card a member commit names, whatever its own flags.

A slice whose own commits (not those it took from the batch or the default branch) touch a path
of a set land.alone names is refused: it lands by itself. After a conflict on a first add, resolve,
git add, and commit with git commit --no-edit --cleanup=strip (it drops the "# Conflicts:" lines
git adds). A slice rewritten since the tip the batch holds is refused:
its new commits cannot be told apart.

exit: 0 added, or nothing new to add; 1 refused (land.alone, a rewritten slice, nothing of its own)
or a conflict (a first add leaves it to resolve, the message ready; a re-add changes nothing), or git
refused; 2 the request (not a batch, uncommitted work, no such branch, --closes with no bound card to take,
a slice of several commits without --subject);
5 git answered in an unexpected shape.

example: jst batch add fix-parser --closes
`

// batchShowHelp is `jst batch show --help`.
const batchShowHelp = batchShowUsage + `

The batch NAME (default: this checkout's branch) over the default branch as it is here: commits
ahead and behind, each member at the tip the batch holds and how many newer commits its branch has,
the cards its commits name (each "(closes)" when one closes it), its commits, and its open pull
request (best effort: when the host cannot be asked, a line says why).
  --json   the same as one JSON object

exit: 0 shown; 1 git refused (a member's recorded tip is not in this clone, say); 2 the request (no
such branch, or a branch with no "Batch: NAME" commit); 5 git answered in an unexpected shape (a
Batch-member line that is not BRANCH@COMMIT).

example: jst batch show r2-int --json
`

// batchBlameHelp is `jst batch blame --help`.
const batchBlameHelp = batchBlameUsage + `

For a CI check that failed on batch NAME (default: this checkout's branch), the members whose own
diff touches a path of the sets test.checks maps CHECK to (schema 6), each with the paths by set.
A member's own diff is that of every commit of the slice the batch holds, up to the tip its newest
Batch-member line names, re-adds included; commits it took from the batch or the default branch, and
merges, are not its own. The answer is as fine as the map: with one umbrella check that runs
everything (mapped to every set), most members are named. A member's slice commits must be in this
clone.
  --json   as one JSON object: {"check", "batch", "members": [{"branch", "tip",
           "sets": [{"set", "paths"}]}]}

exit: 0 members named; 1 git refused (a member's tip is not in this clone, say); 2 the request (a
check test.checks does not map, naming the key; no such branch, or one with no "Batch: NAME"
commit); 3 no member touches those sets (said on stdout: the failure lies in how the members meet,
or on the default branch); 5 git answered in an unexpected shape.

example: jst batch blame "jst test ci (linux)" r2-int
`

// startHelp is `jst start --help`.
const startHelp = startUsage + `

  --card ID     the card the branch is work for (repeatable): the binding is a file in the clone
                folder, .git/jackstay/bindings, written by the start that made the branch; jst land
                names the bound cards in the Card: line. The card needs a file in cards.dir, at the
                start commit or on cards.branch; cards.dir and cards.id are those of the committed
                jackstay.json on cards.branch. A card another branch holds (bound to it and checked
                out in a worktree of this clone: jst cards held) is bound too, and stdout has a line
                "card held", the card, the branch and its worktree, separated by tabs, or says that
                the holders could not be read; jst tidy --fix removes the binding with the branch
  --exclusive   with --card: refuse a card another branch holds (exit 3, those lines on stdout,
                nothing made), whatever cards.exclusive of that jackstay.json says
  --shared      with --card: bind a held card even where cards.exclusive is true
  --from REF    start from REF instead of the default branch
  --path DIR    the worktree's folder (default worktrees.dir/NAME when jackstay.json sets it,
                relative to the main checkout; else .claude/worktrees/NAME when git ignores it
                there, else a folder beside the checkout, CHECKOUT-worktrees/NAME)
  --no-fetch    do not fetch the remote first

exit: 0 made; 1 git refused, the clone folder cannot be written, or an exclusive start cannot read
who holds a card; 2 the request (a taken name or folder, a REF that is not a commit, a card with no
card file, cards for cards.branch or release.base); 3 a card is held, and the start is exclusive;
4 another command held the lock of the name or of a card for five minutes. After 3 and 4 nothing was
made.

example: jst start fix-parser --card T-140
`

// heldHelp is `jst cards held --help`.
const heldHelp = heldUsage + `

The cards held in this clone, one line each: card, branch, worktree. A card is held while a branch
bound to it (jst start --card, jst cards assign) is checked out in a worktree of this clone, the
main checkout included. jst start --card and jst cards assign of a held card bind it and name the
branch and the worktree holding it; with --exclusive or cards.exclusive they refuse it (exit 3).
Nothing is stored: once the worktree is gone, or has another branch checked out, that branch no
longer holds the card. Other clones of the repository are not seen.
  --json   as JSON: a list of {"card", "branch", "worktree"}

exit: 0 listed (none too); 2 the request, git, or a binding that cannot be read, its file named.

example: jst cards held --json
`

// assignHelp is `jst cards assign --help`.
const assignHelp = assignUsage + `

Bind the branch to the cards, beside those it is bound to already; jst land names bound cards in the
Card: line. Each card needs a file in cards.dir, at the branch's tip or on cards.branch as last
fetched (nothing is fetched); cards.dir, cards.id and cards.exclusive are those of the committed
jackstay.json on cards.branch. A card another branch holds (bound to it and checked out in a
worktree of this clone: jst cards held) is bound too, and stdout has a line "card held", the card,
the branch and its worktree, separated by tabs. Two assigns made before either branch is checked out
do not see each other.
  --branch NAME  the branch (default: the checked-out one; a detached HEAD needs it)
  --exclusive    refuse a card another branch holds (exit 3, those lines on stdout, nothing written),
                 whatever cards.exclusive says
  --shared       bind a held card even where cards.exclusive is true
  --json         one JSON object on stdout and no such lines: {"branch", "cards", "held": [{"card",
                 "branch", "worktree"}]}, cards being all the branch is bound to now, and
                 "unreadable": [FILE] beside them when bindings that cannot be read may hide a
                 holder; at exit 3 {"error": {"code": "held", "message"}, "branch", "held"}, and
                 "unreadable" as at 0; at any other exit
                 {"error": {"code", "message"}}, the code failed, invalid, busy or unexpected.
                 Errors and warnings are on stderr too

exit: 0 bound, or bound already; 1 git refused, the clone folder cannot be written, or a binding
cannot be read; 2 the request (no such branch, a detached HEAD without --branch, cards.branch or
release.base, a card with no card file, a project with no cards section); 3 a card is held, and the
binding is exclusive; 4 another command held the lock of the branch or of a card for 30 seconds;
5 git answered in an unexpected shape. Except at 0, nothing was written.

example: jst cards assign T-140 --branch fix-parser
`

// unassignHelp is `jst cards unassign --help`.
const unassignHelp = unassignUsage + `

Unbind the branch from the cards; with no ID, remove its whole binding, one that cannot be read
included. A card the branch is not bound to is said, no failure.
  --branch NAME  the branch, there or deleted (default: the checked-out one; a detached HEAD needs it)
  --json         one JSON object on stdout: {"branch", "cards", "removed"}, cards being those the
                 branch is still bound to; at any other exit than 0 {"error": {"code", "message"}},
                 the code failed, invalid, busy or unexpected. Errors and notes are on stderr too

exit: 0 unbound, or not bound; 1 git refused, the clone folder cannot be written, or an ID is given
and the binding cannot be read; 2 the request (a detached HEAD without --branch, a project with no
cards section); 4 another command held the lock of the branch for 30 seconds; 5 git answered in an
unexpected shape.

example: jst cards unassign T-140 --branch fix-parser
`
