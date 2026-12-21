package records

// newHelp is `jst new --help`.
const newHelp = newUsage + `

SERIES is one of jackstay.json's records. Takes the next number from ` + "`jst id next`" + `, fills id
(and card) into the series' template, and prints the file's path.
  --slug SLUG        the file name's words after the number (required)
  --card ID          the card the record is for (needs a cards section)
  --set KEY=VALUE    a field of the template set to VALUE (repeatable; not id)

exit: 0 written, its path printed; 2 the request, jackstay.json, the counter, the template or the
records folder cannot be used, or the file exists (its number is spent, a gap); no file is written.

example: jst new W --slug rename-the-lock
`

// cardsNewHelp is `jst cards new --help`.
const cardsNewHelp = cardsNewUsage + `

Makes a card of a finding of a review's round (every finding's id is in
` + "`jst review show TASK ROUND --json`" + `, outcome.ledger[].id): takes
the next number of cards.series from ` + "`jst id next`" + `, copies cards.template into cards.dir with id and
from_review ({"task", "round", "finding"}) set, quotes the finding after the template's text, and
prints the file's path.
  --from-review TASK ROUND   the review's task and round
  --finding ID               the finding's id in that round (r2-codex-F1)
  --slug SLUG                the file name's words after the number (default: from the finding's title)
  --json                     the card's id, path and from_review as JSON

exit: 0 written, its path printed; 2 the request, jackstay.json (cards.series or cards.template
unset, schema 6), the review, the finding, the counter, the template or the cards folder cannot
be used, or the file exists (its number is spent, a gap); no file is written.

example: jst cards new --from-review fix-login 2 --finding r2-codex-F3
`

// viewHelp is `jst view --help`.
const viewHelp = viewUsage + `

  --where KEY=VALUE   only records whose field KEY is VALUE (repeatable; all must hold)
  --format FORMAT     table (default), list or json

exit: 0 printed; 1 a record file could not be read (named on standard error; the other rows are
printed); 2 the request, jackstay.json or the records folder cannot be used.

example: jst view W --where status=open
`
