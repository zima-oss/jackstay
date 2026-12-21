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

exit: 0 made; 1 git refused; 2 the request (a taken name or folder, a REF that is not a commit).

example: jst batch new r2-int
`

// batchAddHelp is `jst batch add --help`.
const batchAddHelp = batchAddUsage + `

Run in the batch's checkout, clean, with nothing under way. The first add of SLICE squashes it into
one commit (git merge --squash, never a rebase) whose message is --subject (or, for a slice of one
commit, that commit's subject), one
Card line naming every card the slice's commits name and the cards SLICE is bound to (jst start
--card), the slice's revert lines, and "Batch-member: SLICE@TIP". Adding SLICE again, after review
fixes, applies only what it gained since the tip the batch holds (git merge-tree --merge-base,
git 2.40 or later), as one commit "Batch: update SLICE" with the new commits' Card lines and the new
Batch-member line; when the slice has merged the batch since (to resolve a conflict), from that
merge, so the slice's resolution goes in. One add of a batch runs at a time: a second waits.
jst land copies every Batch-member line into the description.
  --closes        write the bound cards "(closes)": the batch finishes them; a warning when the
                  card file at SLICE's tip does not say done or verified (jst land would refuse)
  --subject TEXT  the first add's subject; needed unless the slice has exactly one commit of its
                  own, merges (a jst sync) aside: one commit's subject would name only part of
                  several

A slice whose own commits (not those it took from the batch or the default branch) touch a path
of a set land.alone names is refused: it lands by itself. After a conflict on a first add, resolve,
git add, and commit with git commit --no-edit --cleanup=strip (it drops the "# Conflicts:" lines
git adds). A slice rewritten since the tip the batch holds is refused:
its new commits cannot be told apart.

exit: 0 added, or nothing new to add; 1 refused (land.alone, a rewritten slice, nothing of its own)
or a conflict (a first add leaves it to resolve, the message ready; a re-add changes nothing), or git
refused; 2 the request (not a batch, uncommitted work, no such branch, --closes with no bound card, a slice
of several commits without --subject);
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

exit: 0 members named; 1 no member touches those sets (said on stdout: the failure lies in how the
members meet, or on the default branch), or git refused (a member's tip is not in this clone, say);
2 the request (a check test.checks does not map, naming the key; no such branch, or one with no
"Batch: NAME" commit); 5 git answered in an unexpected shape.

example: jst batch blame "jst test ci (linux)" r2-int
`

// startHelp is `jst start --help`.
const startHelp = startUsage + `

  --card ID     the card the branch is work for (repeatable): written to git config as
                branch.NAME.jstCard (the IDs joined by commas, in one write, by the start that
                made the branch); jst land, jst review and jst brief take it as their default. The card
                needs a file in cards.dir at the start commit, by jackstay.json there, and must not
                be held: bound to a branch checked out in a worktree of this clone (jst cards
                held); jst tidy --fix removes the binding with the branch
  --from REF    start from REF instead of the default branch
  --path DIR    the worktree's folder (default worktrees.dir/NAME when jackstay.json sets it,
                relative to the main checkout; else .claude/worktrees/NAME when git ignores it
                there, else a folder beside the checkout, CHECKOUT-worktrees/NAME)
  --here        no new worktree: switch the checkout the command runs in to the new branch, made
                and bound as above. Allowed only when the checkout is clean (nothing uncommitted,
                no untracked file git does not ignore) and its branch is finished as jst tidy
                judges it by git (every commit on the default branch, or merging it would change
                no file) or has no commit since it was made; never from the default branch or a
                detached HEAD. The old branch keeps its binding, is checked out nowhere (so its
                card is free), and jst tidy --fix removes it. A card held only by the old branch
                may be bound again. Takes no --path
  --no-fetch    do not fetch the remote first

exit: 0 made; 1 git refused, a card is held (the branch and worktree holding it named), or --here
refused (uncommitted work, an unlanded branch, the default branch, a detached HEAD: jst start NAME
without --here is named instead); 2 the request (a taken name or folder, a REF that is not a commit,
a card with no card file, --here with --path).

example: jst start fix-parser --card T-140
`

// heldHelp is `jst cards held --help`.
const heldHelp = heldUsage + `

The cards held in this clone, one line each: card, branch, worktree. A card is held while a branch
bound to it (jst start --card) is checked out in a worktree of this clone, the main checkout
included; jst start --card refuses a held card. Nothing is stored: once jst tidy --fix removes the
worktree, the card is free. Other clones of the repository are not seen.
  --json   as JSON: a list of {"card", "branch", "worktree"}

exit: 0 listed (none too); 2 the request, git, or a binding jst start did not write.

example: jst cards held --json
`
