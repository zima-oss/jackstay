package receipts

// testHelp is `jst test --help`: a scope's run and the raw form.
const testHelp = `usage: jst test SCOPE [ARGS...] [--no-reuse] [--wait S] [--base REF] [--lock | --no-lock]
                [--keep-going] [--commit REV] [--failed] [--filter PATTERN ...]
       jst test [--no-reuse] [--lock | --no-lock] [--project NAME] [--wait SECONDS] -- COMMAND [ARG ...]

Runs a scope (` + "`jst test list`" + `) or, after --, any command. Only the outcome passed is a pass: read
the last ` + "`jst test:`" + ` line. A scope with deps runs them first, each once, in declared order. With
test.selection, ` + "`jst test changed [BASE..REV]`" + ` picks the scope from the changed paths; when a scope
has ` + "`ci`" + ` or ` + "`systems`" + `, it runs only what CI does not cover and this machine can run.
` + "`jst test uncovered`" + `, ` + "`jst test pre-pr`" + ` and ` + "`jst test ci`" + `: their own --help.

Names after SCOPE: a scope whose words hold {tests} (focused, for swift test --filter) takes one
literal name per argument, never a pattern: Target.Class/test is that test, Class/test that test of
the class in any target, Target.Class or Class a whole class (` + "`A|B`" + ` is one name; give two
arguments). A scope with the go-test or jest-test selector takes exactly one ID, matched whole:
PACKAGE::TestName[/subtest] or FILE::full test name. Other scopes take no names.
  --no-reuse      run even when a receipt of this tree could be reused
  --wait S        give up waiting for the lock after S seconds
  --lock          take the lock (lock.scope's); --no-lock: do not (default: the scope's lock)
  --project NAME  the project's name in the record (default jackstay.json's)
  --base REF      the scope's {base} or the base for automatic selection
  --keep-going    a scope with deps: after a failure, run the steps that do not depend on it
  --commit REV    run on a clean copy of REV that jackstay makes and then removes
  --failed        rerun only the files that failed in the scope's last run here (below)
  --filter P      run only the tests the runner's own filter P selects (below); repeatable

--failed: a scope judged junit whose words hold {files} (a word of its own, among the arguments)
gets there the files of the failed cases of its last run in this checkout (a case's file
attribute, else its classname), one word per file; a whole run gets none. It names the run it
uses and refuses when that run passed, ended otherwise than failed, has no report naming every
failed file, or was on a commit outside HEAD's history (commits and edits since are the fix being
tried). The rerun is partial: its line holds partial, files and failed_from, it is narrowed, it
writes no receipt and no cache entry, and it is never the scope's pass for ` + "`jst test passed`" + `
or ` + "`jst land`" + `. Its last line says so and names the next step, the whole scope. Not for gate, a
scope with deps, --commit, --base or test names.

--filter PATTERN (or --filter=PATTERN): a scope that runs one command and declares "focus", the
words one pattern becomes for its runner (for swift test, ["--filter", "{pattern}"]; for pytest,
["-k", "{pattern}"]), gets those words at the end of its own, once per --filter, the pattern as
given: ` + "`jst test x-unit --filter ParserTests`" + ` runs what ` + "`swift test --filter ParserTests`" + ` would,
through the scope's judge, environment and lock. The run is focused: its line holds partial
"focused" and focus (the patterns), it is narrowed, it writes no receipt, no cache entry and no
{slow} durations, and it is never the scope's pass for ` + "`jst test passed`" + ` or ` + "`jst land`" + `. Its last line
says so and names the next step, the whole scope. A filter that selects no test ends nothing-run where the judge counts tests (judge exit
counts none: exited-0 at best).
Not for gate, a scope with deps, --failed, --base or test names, nor for judge go-json (a -run
pattern naming no subtest still passes its parent: use the go-test selector).

A scope or step shapes its command's environment: "env" sets variables, "env_unset" (a list of
names) takes them out of what jackstay passes on, "umask" (octal, such as "022") is the command's
file mode mask, and "run_tmpdir": true makes TMPDIR the run's own folder (mode 0700, the one
$JACKSTAY_RUN_TMP and {run_tmp} in leftover globs name, and $TMPDIR in them then; removed after the
run unless a leftover is found in it). Each is recorded on the run's log line and, when set, enters the scope's key.

A run on a clean copy (--commit, or changed BASE..REV) gives its commands $JACKSTAY_RUN_STATE: a
folder kept per project and commit, outside the copy and the same on every copy of that commit, for a
script's own resume state. jackstay writes only owner files in it, keeps the 20 newest commit
folders of a project that have no live owner, and records the path as run_state on the run's log
lines. It is never set in a checkout or the pinned gate. A script that resumes from it should compare
its steps' commands with the checkout root removed, include the toolchain in its proof, and reuse
only on the exact commit and a clean tree.

The test cache stands in for a node of a run with deps whose hash passed before: its step keeps
the stored outcome and adds cached (the run that passed) and saved_seconds. The hash covers the
node's words and settings, receipts.inputs at HEAD (blob ids; a scope's own inputs replace them,
its exclude adds to receipts.exclude), receipts.extra_files, the machine, receipts.toolchain and
receipts.env, refs and merge bases (receipts', the command's and the scope's own), {base}'s tip,
the scope's own toolchain commands and its deps' hashes; never the checkout's path, so every copy
of a commit shares it. It is opted into through the receipts section: it needs inputs, toolchain and env
written out, and a clean tree (no change, no untracked file); otherwise the run says cache=off
(why). A node that runs says why (not in the cache, and the reason). "cache": false keeps a scope
and its dependants out. A "kind": "setup" step is never cached and gives its dependants' keys
nothing of its own; it runs immediately before the first dependant that is not in the cache, and is
not-needed when all of them are. A failure keeps its hash out of the cache for max_age_hours and a day. --no-reuse,
JACKSTAY_NO_REUSE and a head on receipts.no_reuse_branches skip the lookups; passes are still
written. The cache is JACKSTAY_CACHE, else ~/.jackstay/cache. A toolchain changed during a run is
seen only by the next one. A scope run alone, without deps, is not cached. --resume was removed
in 0.6.0.

exit: 0 passed (or exited 0 uncounted); 1 failed; 2 not started or refused, nothing ran;
75 gave up waiting for the lock; 76 no test ran (the last line says
"nothing matched the filter" when the runner found no test for the names given: not a pass); 77 unjudged (output not read to its end, or
leftovers that cannot be attributed); 78 passed only on retry (not a clean pass); 124 timed out;
79 the scope cannot run on this system (its systems); 80 a test of the change needs another system;
127 the command cannot start. A command that ran and failed passes its own status on, so 2 or 77
may be its own: the last jst test: line names the outcome.

example: jst test gate --commit HEAD
`

const lastHelp = lastUsage + `

Runs nothing.
  --project NAME   that project's last run (default this project's)
  --scope S        the last run of scope S
  --json           as JSON

exit: 0 shown, whatever the run's outcome; 1 no run of that project (or scope) is in the record;
2 a bad request, or (without --project) jackstay.json cannot be used.

example: jst test last --scope quick
`

const receiptsHelp = receiptsUsage + `

exit: 2 always: runs nothing and prints this usage on standard error; each command under it names
its own.

example: jst receipts stats --json
`

const keyHelp = `usage: jst receipts key -- COMMAND [ARG ...]

Also says whether a receipt would be reused. Runs nothing.

exit: 0 the key; 1 no key could be made (the reason named); 2 a bad request, or jackstay.json or
its receipts section cannot be used.

example: jst receipts key -- go test ./...
`

const statsHelp = `usage: jst receipts stats [--project NAME] [--json]

  --project NAME   only that project
  --json           as JSON

exit: 0 the counts (an empty log included); 1 the counts could not be written as JSON; 2 a bad
request.

example: jst receipts stats --project widgets
`

const listHelp = `usage: jst receipts list [--project NAME]

Lists project, end, seconds, command, head, key.
  --project NAME   only that project's

exit: 0 the list (a receipt that cannot be read is left out); 2 a bad request, or jackstay's home
folder cannot be found.

example: jst receipts list
`
