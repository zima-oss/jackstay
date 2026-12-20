package out

const usage = "usage: jst out -- COMMAND [ARG ...]"

const help = usage + `

Runs the command (output shortening, experimental): both its streams are kept whole in the
project's outputs folder, and at most the project's output limit (` + "`guard.output.limit_kb`" + `,
default 8 KiB) is printed: the first lines and the last, and between them the line
` + "`jst out: N lines cut (A to B of T); jst out last [--lines A-B]`" + `. The newest 30 outputs are
kept. With ` + "`guard.output`" + ` mode rewrite the guard's hook runs a command likely to print
much this way.

exit: the command's own status (128 and the signal when a signal ended it); 2 the request is
wrong; 127 the command could not be started.

example: jst out -- git log
`

const lastUsage = "usage: jst out last [--lines A-B]"

const lastHelp = lastUsage + `

Prints the output jst out kept last for this project: all of it, or lines A to B (from 1; a B past
the end stops at the end).

exit: 1 jst out has kept no output for this project; 2 the request is wrong.

example: jst out last --lines 120-180
`
