package lint

// newCardNote is the rule about a new card's commits, in `jst lint --help`.
const newCardNote = `A new card (cards.first_new on) keeps "commits": []: its commits are the ones whose message or
pull request carries its Card: line, and nothing writes hashes into the card. A project that
requires commits on a done card must not require them of a new one.`

// pullRequestHelp is `jst lint pr --help`.
const pullRequestHelp = `usage: jst lint pr (--event FILE | --pr N | --body-file F) [--rev REV] [--base B] [--head H] [--head-branch NAME]

Exactly one of --event, --pr, --body-file gives the description.
  --event FILE        a GitHub pull_request event file
  --pr N              that pull request, read from GitHub
  --body-file F       a description in a file
  --rev REV           judge that commit's tree instead of the working tree
  --base B            the base commit
  --head H            the head commit
  --head-branch NAME  the head branch

Where the base's cards.unit is pr, the description must carry every card, ID (closes) and
Batch-member: line of the commits in merge-base(base, head)..head (card-line-incomplete), except
what the base has landed since the commit left it (a lower stacked branch, squash-merged). It is
judged with --event, --pr, or --body-file with both --base and --head; --body-file alone notes
that it is not.

exit: 0 no problem; 1 problems, each named, or (--pr) the head does not merge with the base
without conflicts; 2 the request, jackstay.json, git or GitHub cannot be used; 5 the --event file
is not JSON, or not a pull_request event as GitHub documents it.

example: jst lint pr --body-file pr-body.md --base origin/main --head HEAD
`

// treeHelp is `jst lint tree --help`.
const treeHelp = `usage: jst lint tree [--rev REV]

  --rev REV   judge that commit's tree instead of the working tree

A new card (cards.first_new on) keeps "commits": []; its commits are found by its Card: lines.
A card's depends_on, blocked_on, decides, dropped_by and stage are checked where they are written; a new
card blocked needs blocked_on, a new card dropped needs dropped_by.

exit: 0 no problem; 1 problems, each named; 2 the request, jackstay.json or git cannot be used.

example: jst lint tree
`
