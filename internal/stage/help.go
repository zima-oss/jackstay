package stage

const (
	stageUsage = "usage: jst stage show STAGE [--json]"
	nextUsage  = "usage: jst cards next [--stage STAGE] [--free] [--json]"
	showUsage  = "usage: jst cards show ID [--json]"
)

const stageHelp = stageUsage + `

The cards whose file says "stage": "STAGE", one row each: ID, state, wave, the branches that hold
it, the batches that take it in, what landed for it and its title; then next: and blocked:. Local
git only: nothing is fetched, and nothing in the repository is written.

Card files, cards.dir and cards.id are read from cards.branch as last fetched (the copy jst cards
reads: the remote's, or the local branch when it is ahead), never from the checkout or a work
branch. A card is held while a branch bound to it is checked out in a worktree of this clone (jst
cards held). Its wave is 1, or one more than the highest wave of the stage's cards in its
depends_on. next: are the cards whose state is ready, with no blocked_on, and whose depends_on are
all done, verified or closed by a landing (a card a landing closed is itself no longer ready); a
held one is listed with the branches that hold it.
blocked: are the open cards whose state is blocked or that have a blocked_on.

What landed is read from the history, so a shallow clone is refused; git fetch --unshallow
completes one.

  --json   as JSON: stage, ref, commit, cards (each with state, wave, depends_on, bound_branches,
           held_by, batches, landings and closed_by; depends_on_unreadable, the items of
           depends_on that are no text, when there are any), next, blocked, and cycle when there is one

exit: 0 shown; 1 the stage's depends_on go round in a cycle, which is named (the cards are shown
without waves or next:); 2 the request, jackstay.json (no cards section on cards.branch), a card
file, a binding or git cannot be used, the clone is shallow, or no card names STAGE (the stages
there are named); 5 git gave output of an unexpected shape.

example: jst stage show R2
`

const nextHelp = nextUsage + `

The ready cards, by wave and then ID: their state is ready, no landing closed them, they have no
blocked_on, and every card of their depends_on is done, verified or closed by a landing. A card held
by a branch checked out in a worktree of this clone is listed too, with that branch and its
worktree. Read as jst stage show reads them: from cards.branch as last fetched, never from the
checkout or a work branch; nothing is fetched, and nothing in the repository is written. A shallow
clone is refused, as its history may lack a landing; git fetch --unshallow completes one.

  --stage STAGE   only the cards whose file says "stage": "STAGE"; waves count these alone
  --free          leave out the held cards
  --json          as JSON: ref, commit, stage when given, cards (each as in jst stage show, with
                  held_by), and cycle when there is one

exit: 0 shown (none too); 1 the depends_on of the cards asked about go round in a cycle, which is
named (no card is listed); 2 the request, jackstay.json (no cards section on cards.branch), a card
file, a binding or git cannot be used, the clone is shallow, or no card names STAGE; 5 git gave
output of an unexpected shape.

example: jst cards next --stage R2 --free
`

const showHelp = showUsage + `

One card: its state, stage, depends_on and blocked_on, the branches bound to it, those of them that
hold it (checked out in a worktree of this clone), the batches that take it in, and each change
that landed for it, with whether it closed the card. Local git only: nothing is fetched, nothing
in the repository is written, and the host is not asked.

source says where its file was read: cards.branch as last fetched, or, for a card whose file is not
there, branch B, a branch bound to it (jst stage show and jst cards next leave such a card out). ref
and commit are those of the file read. Landings are those on cards.branch either way; a shallow
clone, whose history may lack one, is refused, and git fetch --unshallow completes it.

  --json   as JSON: id, title, state, stage, depends_on, blocked_on, file, source, ref, commit,
           bound_branches, held_by, batches, landings (as in jst cards --json, with closes and
           reverted), closed_by, and front_matter, the file's own; depends_on_unreadable, the
           items of depends_on that are no text, when there are any

exit: 0 shown; 2 the request, jackstay.json (no cards section on cards.branch), the card file, a
binding or git cannot be used, the clone is shallow, or no card file of ID is there; 5 git gave
output of an unexpected shape.

example: jst cards show T-140
`
