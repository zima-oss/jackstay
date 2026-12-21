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
  --no-fetch    do not fetch the remote first

exit: 0 made; 1 git refused, or a card is held (the branch and worktree holding it named); 2 the
request (a taken name or folder, a REF that is not a commit, a card with no card file).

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
