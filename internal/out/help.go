package out

const usage = "usage: jst out -- COMMAND [ARG ...]"

const help = usage + `

Runs the command (output shortening, experimental): both its streams are kept whole in the
project's outputs folder, and at most the project's output limit (` + "`guard.output.limit_kb`" + `,
default 8 KiB) is printed: the first lines and the last, and between them the line
` + "`jst out: N lines cut (A to B of T); jst out show ID --lines A-B`" + `, ID being the run's. The
newest 30 outputs are kept, as jst test keeps its own (one still being written is never removed). An
output counts only once the command ended and all of it was read: one that was not is not printed,
only a warning on standard error says so, and jst out show refuses it. With ` + "`guard.output`" + `
mode rewrite the guard's hook runs a command likely to print much this way.

exit: the command's own status (128 and the signal when a signal ended it); 2 the request is
wrong; 127 the command could not be started.

example: jst out -- git log
`

const showUsage = "usage: jst out show ID [--lines A-B]"

const showHelp = showUsage + `

Prints the output jst out kept for run ID (named on the line that says what was cut): all of it, or
lines A to B (from 1; a B past the end stops at the end), with their line ends as they were.

exit: 1 no complete output of that run is kept (none at all, the run is still going or was stopped,
or its output was not read to the end); 2 the request is wrong.

example: jst out show 18f31b0d76c40310-24998 --lines 120-180
`

const lastUsage = "usage: jst out last [--lines A-B]"

const lastHelp = lastUsage + `

Prints the newest complete output jst out kept for this project, as jst out show does, and names its
run on standard error. Another session's run may be newer than yours: to reread a cut output, use
the jst out show line it printed.

exit: 1 jst out has kept no complete output for this project; 2 the request is wrong.

example: jst out last --lines 120-180
`
