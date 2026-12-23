# Command reference

Every `jst` command, as its `--help` prints it, under the headings of `jst help`. This page is
generated from the binary by `just reference`; change a command's help in its package, not here.

## Tests and processes

| Command | What it does |
|---|---|
| [`jst test`](#jst-test) | run a test scope or command, judged, recorded and keyed by the tree |
| [`jst test ci`](#jst-test-ci) | every scope CI covers on this system, once, in graph order (the CI job) |
| [`jst test last`](#jst-test-last) | the last run of this project: outcome, what went wrong, where its output is |
| [`jst test list`](#jst-test-list) | the project's test scopes: what each runs, and when the project runs it |
| [`jst test passed`](#jst-test-passed) | whether a scope passed on a commit, from the run log; nothing is run |
| [`jst test plan`](#jst-test-plan) | the words a scope would run, step by step; nothing is run |
| [`jst test pre-pr`](#jst-test-pre-pr) | before a pull request: what CI covers on no system, less test.pre_pr.skip |
| [`jst test uncovered`](#jst-test-uncovered) | what CI does not cover on this system, on a clean copy of the commit |
| [`jst receipts`](#jst-receipts) | the receipts: key, stats, list, export and verify |
| [`jst receipts export`](#jst-receipts-export) | write a portable record of a stored test pass |
| [`jst receipts key`](#jst-receipts-key) | the key of a command here and what went into it; nothing is run |
| [`jst receipts list`](#jst-receipts-list) | the stored receipts |
| [`jst receipts stats`](#jst-receipts-stats) | runs, reuses and seconds saved, from the run log |
| [`jst receipts verify`](#jst-receipts-verify) | verify a portable test record against expected digests and revision |
| [`jst cache`](#jst-cache) | what the test cache and the run-state folders hold: show a pass's material, prune by age and size |
| [`jst baseline`](#jst-baseline) | test runs by kind, their time, merges and destructive commands, from transcripts, git and the log |
| [`jst lock`](#jst-lock) | run a heavy command holding the machine's or the repository's lock, in its turn |
| [`jst lock status`](#jst-lock-status) | who runs under the lock and who waits |
| [`jst bg`](#jst-bg) | run a long-lived command with a deadline, stopped when its session is gone |
| [`jst procs`](#jst-procs) | what jst bg supervises: this session's, or --all |
| [`jst procs stop`](#jst-procs-stop) | stop what jst bg supervises, by ID or by this session's NAME |
| [`jst wait`](#jst-wait) | wait for a process, a file, a line or quiet, with a deadline |
| [`jst out`](#jst-out) | run a command, print at most the output limit of what it prints, keep it whole |
| [`jst out last`](#jst-out-last) | the newest output jst out kept: whole, or some of its lines |
| [`jst out show`](#jst-out-show) | an output jst out kept, by its run id: whole, or some of its lines |

### jst test

Run a test scope or command, judged, recorded and keyed by the tree.

```text
usage: jst test SCOPE [ARGS...] [--no-reuse] [--wait S] [--base REF] [--lock | --no-lock]
                [--keep-going] [--commit REV] [--failed] [--filter PATTERN ...]
       jst test [--no-reuse] [--lock | --no-lock] [--project NAME] [--wait SECONDS] -- COMMAND [ARG ...]

Runs a scope (`jst test list`) or, after --, any command. Only the outcome passed is a pass: read
the last `jst test:` line. A scope with deps runs them first, each once, in declared order. With
test.selection, `jst test changed [BASE..REV]` picks the scope from the changed paths; when a scope
has `ci` or `systems`, it runs only what CI does not cover and this machine can run.
`jst test uncovered`, `jst test pre-pr` and `jst test ci`: their own --help.

Names after SCOPE: a scope whose words hold {tests} (focused, for swift test --filter) takes one
literal name per argument, never a pattern: Target.Class/test is that test, Class/test that test of
the class in any target, Target.Class or Class a whole class (`A|B` is one name; give two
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
writes no receipt and no cache entry, and it is never the scope's pass for `jst test passed`
or `jst land`. Its last line says so and names the next step, the whole scope. Not for gate, a
scope with deps, --commit, --base or test names.

--filter PATTERN (or --filter=PATTERN): a scope that runs one command and declares "focus", the
words one pattern becomes for its runner (for swift test, ["--filter", "{pattern}"]; for pytest,
["-k", "{pattern}"]), gets those words at the end of its own, once per --filter, the pattern as
given: `jst test x-unit --filter ParserTests` runs what `swift test --filter ParserTests` would,
through the scope's judge, environment and lock. The run is focused: its line holds partial
"focused" and focus (the patterns), it is narrowed, it writes no receipt, no cache entry and no
{slow} durations, and it is never the scope's pass for `jst test passed` or `jst land`. Its last line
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
```

### jst test ci

Every scope CI covers on this system, once, in graph order (the CI job)

```text
usage: jst test ci [--keep-going] [--project NAME] [--lock | --no-lock]

Runs every scope whose `ci` names this system, with its deps, each once in graph order: the one
command of the CI job `jst test ci (SYSTEM)`, which the base's rules require.
  --keep-going     after a failure, run the nodes that do not depend on it

exit: 0 passed; 2 not started, or no scope names this system in its ci; otherwise the first
failure's own status, as `jst test SCOPE`.

example: jst test ci
```

### jst test last

The last run of this project: outcome, what went wrong, where its output is.

```text
usage: jst test last [--project NAME] [--scope S] [--json]

Runs nothing.
  --project NAME   that project's last run (default this project's)
  --scope S        the last run of scope S
  --json           as JSON

exit: 0 shown, whatever the run's outcome; 1 no run of that project (or scope) is in the record;
2 a bad request, or (without --project) jackstay.json cannot be used.

example: jst test last --scope quick
```

### jst test list

The project's test scopes: what each runs, and when the project runs it.

```text
usage: jst test list [--project NAME]

Also shows each scope's timeout. Takes the options of `jst test SCOPE`; only --project changes the
output.
  --project NAME   the project's name in the heading (default jackstay.json's)

exit: 0 listed; 2 the request, the working folder or jackstay.json's test section cannot be used.

example: jst test list
```

### jst test passed

Whether a scope passed on a commit, from the run log; nothing is run.

```text
usage: jst test passed --scope SCOPE [--commit REV] [--system OS] [--project NAME] [--json]

Says whether the run log holds a pass of SCOPE on REV (default HEAD), running nothing. What counts
is the newest run that:
- was `jst test SCOPE` itself, whole: no test names, no --base, no range, not chosen by
  `jst test changed` or `auto`, and not nested in another run;
- ended `passed` (not exited-0 or left-to-ci), on a tree clean at its start and at its end,
  at that commit;
- walked the same graph as jackstay.json here defines now: the nodes' words, deps, judges, checks
  and the judges' adapter versions, so a jackstay upgrade that changes an adapter needs a new run;
- skipped no node for its system, unless --system names the system it ran on.
The run log is a plain file of this account: evidence for its own tools, not an attestation.
  --scope SCOPE    a scope of jackstay.json (`gate`, `full`, `x-…`)
  --commit REV     the commit asked about (default HEAD)
  --system OS      also count a run on OS (darwin, linux) that skipped the nodes OS does not run
  --project NAME   the project's name (default jackstay.json's)
  --json           the answer and the run's line as JSON

exit: 0 a pass is in the record; 1 none is; 2 the request, the commit or jackstay.json cannot be used.

example: jst test passed --scope gate --commit HEAD
```

### jst test plan

The words a scope would run, step by step; nothing is run.

```text
usage: jst test plan SCOPE [ARGS...] [OPTIONS]

Each step with its judge, timeout, folder, environment, base and checks. Takes the options of
`jst test SCOPE`. SCOPE auto (or changed, with test.selection) picks a scope from the changed paths
and prints the matching rules; the base defaults to origin/HEAD (without it, pass --base). auto
takes no test names or --commit; `changed BASE..REV` plans on a temporary clean copy of REV.
  --base REF       the {base} the words are planned with
  --project NAME   the project's name (default jackstay.json's)

exit: 0 the plan (a step that cannot run as asked says so on its line); 2 refused: no scope, not a
scope of the project, or the request or jackstay.json's test section cannot be used.

example: jst test plan auto --base origin/main
```

### jst test pre-pr

Before a pull request: what CI covers on no system, less test.pre_pr.skip.

```text
usage: jst test pre-pr [--keep-going] [--project NAME] [--lock | --no-lock]

Runs, before a pull request, every scope that needs no test names and that CI covers on no system,
with its deps; a scope that lists others is replaced by the ones of them CI does not cover. Scopes
`test.pre_pr.skip` names (benchmarks, builds) are left out, and so is all they alone reach; a skipped scope that a
scope with run needs as a dep is refused at load. The
last line names three groups, as `jst test uncovered`: here (what ran), ci (covered by CI on some
system) and elsewhere (runs only on another system, listed, never holding the run).
  --keep-going     after a failure, run the nodes that do not depend on it

exit: 0 passed, or left-to-ci (nothing to run here); 2 not started; otherwise the first failure's
own status, as `jst test SCOPE`.

example: jst test pre-pr
```

### jst test uncovered

What CI does not cover on this system, on a clean copy of the commit.

```text
usage: jst test uncovered [--commit REV] [--keep-going] [--project NAME] [--lock | --no-lock]

Runs, on a clean copy of REV (default HEAD), every scope that needs no test names and that CI does
not cover on this system, with its deps. The last line names three groups: here (what ran), ci
(covered by CI) and elsewhere (runs only on another system, listed, never holding the run). Its
passed or left-to-ci line is the record `jst install` from a checkout needs when the commit's
jackstay.json gives some scope a `ci`.
  --commit REV     the commit to test (default HEAD)
  --keep-going     after a failure, run the nodes that do not depend on it

exit: 0 passed, or left-to-ci (nothing to run here); 2 not started; otherwise the first failure's
own status, as `jst test SCOPE`.

example: jst test uncovered
```

### jst receipts

The receipts: key, stats, list, export and verify.

```text
usage: jst receipts key -- COMMAND [ARG ...]
       jst receipts stats [--project NAME] [--json]
       jst receipts list [--project NAME]
       jst receipts export KEY
       jst receipts verify --sha256 DIGEST --head SHA --key KEY FILE

exit: 2 always: runs nothing and prints this usage on standard error; each command under it names
its own.

example: jst receipts stats --json
```

### jst receipts export

Write a portable record of a stored test pass.

```text
usage: jst receipts export KEY

Writes the record of a stored counted pass (with its HEAD and input manifest) to standard output,
and the SHA-256 of its exact bytes to standard error.

exit: 0 exported; 1 no usable export or a read/write failure; 2 bad request.

example: jst receipts export "$receipt_key" > evidence.json
```

### jst receipts key

The key of a command here and what went into it; nothing is run.

```text
usage: jst receipts key -- COMMAND [ARG ...]

Also says whether a receipt would be reused. Runs nothing.

exit: 0 the key; 1 no key could be made (the reason named); 2 a bad request, or jackstay.json or
its receipts section cannot be used.

example: jst receipts key -- go test ./...
```

### jst receipts list

The stored receipts.

```text
usage: jst receipts list [--project NAME]

Lists project, end, seconds, command, head, key.
  --project NAME   only that project's

exit: 0 the list (a receipt that cannot be read is left out); 2 a bad request, or jackstay's home
folder cannot be found.

example: jst receipts list
```

### jst receipts stats

Runs, reuses and seconds saved, from the run log.

```text
usage: jst receipts stats [--project NAME] [--json]

  --project NAME   only that project
  --json           as JSON

exit: 0 the counts (an empty log included); 1 the counts could not be written as JSON; 2 a bad
request.

example: jst receipts stats --project widgets
```

### jst receipts verify

Verify a portable test record against expected digests and revision.

```text
usage: jst receipts verify --sha256 DIGEST --head SHA --key KEY FILE

Take DIGEST, SHA and KEY from a source other than FILE. Needs no receipt store or Git repository.

exit: 0 verified; 1 unverified or unreadable evidence; 2 bad request.

example: jst receipts verify --sha256 "$expected_digest" --head "$expected_head" --key "$expected_key" evidence.json
```

### jst cache

What the test cache and the run-state folders hold: show a pass's material, prune by age and size.

```text
usage: jst cache show [HASH] [--json] | jst cache prune [--json]

What the test cache and the run-state folders under the cache root hold (JACKSTAY_CACHE, else
~/.jackstay/cache). A run never needs this command: the cache bounds itself on each write.
  show          the cache root, and the files and bytes of test/ by kind and of each project's
                run-state/ folders
  show HASH     what is stored for a hash: the entry (outcome, run, head, times and the material the
                hash covered, with its inputs summarised) and its failure marker
  prune         remove test/ entries untouched for 30 days, failure markers past their life and
                leftovers of unfinished writes; remove run-state/ folders untouched for 30 days, then
                the oldest of a project that holds over 2 GiB. A folder with a live owner is kept.
  --json        as JSON

exit: 0 done; 1 no entry or marker for HASH, or part of a prune or a size could not be done; 2 the
request or the cache root cannot be used.

example: jst cache show
```

### jst baseline

Test runs by kind, their time, merges and destructive commands, from transcripts, git and the log.

```text
usage: jst baseline --repo DIR --since YYYY-MM-DD --until YYYY-MM-DD [--project NAME] [--config FILE]
                   [--kind NAME=REGEX ...] [--gate NAME ...] [--merge-unit pr|commit] [--branch B]
                   [--transcripts GLOB ...] [--also NAME=DIR ...] [--projects-dir DIR] [--jackstay-log FILE]
                   [--examples FILE] [--json]

The kinds of run come from jackstay.json's `baseline` section (or --config); a flag replaces
what it names. Writes nothing but --examples.
  --repo DIR             the project's checkout (required)
  --since, --until DAY   the first and last UTC day, YYYY-MM-DD (required)
  --project NAME         the project's name (default: its jackstay.json's, else the folder's)
  --config FILE          read the baseline section from FILE instead of the project's jackstay.json
  --kind NAME=REGEX      a kind of test run: a command matching REGEX (repeatable)
  --gate NAME            a kind that is a gate, timed for overlap (repeatable)
  --merge-unit pr|commit a merge is a subject ending in (#N), or each commit (alias --per)
  --branch B             the branch merges are counted on (default main)
  --transcripts GLOB     the session folders to read, by name (repeatable)
  --also NAME=DIR        another project whose gate runs count for overlap (repeatable)
  --projects-dir DIR     where Claude Code keeps sessions (default ~/.claude/projects)
  --jackstay-log FILE    read this run log instead of jackstay's own
  --examples FILE        write each command the guard would refuse to FILE (may hold private text)
  --json                 the report as one JSON object

exit: 0 the report; 1 the --examples file or the JSON report could not be written; 2 the request
(an option missing or wrong, a bad day, a jackstay.json, --config or --also that cannot be used).

example: jst baseline --repo . --since 2026-11-01 --until 2026-11-14
```

### jst lock

Run a heavy command holding the machine's or the repository's lock, in its turn.

```text
usage: jst lock [--project NAME] [--wait SECONDS] [--also-hold PATH=VARIABLE]... [--note-words WORDS] -- COMMAND [ARG ...]

The lock is the machine's; with jackstay.json's "lock": {"scope": "repository"} it is the
repository's, one file in its common git folder that every worktree of it shares.

  --project NAME            the project in the holder's note (default: jackstay.json's, else the
                            main checkout's folder name)
  --wait SECONDS            give up after that long, having run nothing (default: no limit)
  --also-hold PATH=VARIABLE also hold the older lock file PATH, setting VARIABLE as its script
                            reads it (repeatable)
  --note-words WORDS        the command's words in the holder's note (default JACKSTAY_LOCK_NOTE_WORDS)

exit: the command's own status (stopped by a signal, it ends by that signal); 2 a lock,
jackstay.json or the words cannot be used; 75 gave up waiting, nothing was run; 127 the command
cannot start.

example: jst lock -- xcodebuild test -scheme App
```

### jst lock status

Who runs under the lock and who waits.

```text
usage: jst lock status [--json]

In order, and the same for each older lock.
  --json   the report as one JSON object

exit: 0 the report; 2 the request, jackstay.json or a lock file cannot be used.

example: jst lock status
```

### jst bg

Run a long-lived command with a deadline, stopped when its session is gone.

```text
usage: jst bg [--for MINUTES] [--name NAME] [--keep] -- COMMAND ...

Runs COMMAND in a process group of its own. Start it with the tool's background flag.
  --for MINUTES       the deadline (default procs.default_minutes, 30; at most procs.max_minutes, 240)
  --name NAME         a name to stop it by (`jst procs stop NAME`)
  --keep              no deadline and no session check: stopped only by `jst procs stop`
  --watch PID, --check-every SECONDS   for jackstay's own tests only

exit: the command's own status (128+N for signal N); 2 a bad request; 126 the command could not
start; 127 it was not found; 1 when registration or cleanup fails and the command itself
succeeded. Stopped by a signal, jst bg ends by that signal.

example: jst bg --for 20 --name server -- npm run dev
```

### jst procs

What jst bg supervises: this session's, or --all.

```text
usage: jst procs [--all] [--json]

Lists id, name, age, deadline, session, folder, command. Stops orphans past their deadline on the
way; an incomplete cleanup stays listed.
  --all    every session's, not only this session's
  --json   as JSON

exit: 0 the list (an empty one included); 2 a bad request, or jst bg's records cannot be opened.

example: jst procs --all
```

### jst procs stop

Stop what jst bg supervises, by ID or by this session's NAME.

```text
usage: jst procs stop [--all] ID|NAME...

TERM, 5 seconds, then KILL. By ID whoever started it; by NAME this session's only.
  --all   with a NAME: every session's of that name

exit: 0 stopped; 1 a name or id not stopped or cleanup unconfirmed; 2 a bad request.

example: jst procs stop server
```

### jst wait

Wait for a process, a file, a line or quiet, with a deadline.

```text
usage: jst wait --pid PID                    until the process has ended
       jst wait --file PATH [--nonempty]       until the file exists (and holds something)
       jst wait --gone PATH                    until the file or folder is gone
       jst wait --line REGEX --in PATH         until a line of the file matches (printed)
       jst wait --quiet SECONDS --in PATH      until the file has not grown for that long
  common: [--fail REGEX] [--while-pid PID] [--new] [--timeout SECONDS] [--tail N]

A line longer than 1 MiB ends a pattern match with exit 1.
Exactly one condition:
  --pid PID          until that process has ended
  --file PATH        until the file exists
  --nonempty         with --file: until it exists and holds something
  --gone PATH        until the file or folder is gone
  --line REGEX       until a line of the --in file matches (the line is printed)
  --quiet SECONDS    until the --in file has not grown for that long
Common options:
  --in PATH          the regular file --line, --quiet and --fail read (it can start out missing)
  --fail REGEX       end with 1 as soon as a line of the --in file matches
  --while-pid PID    end with 1 when that process (the writer) ends first
  --new              count only lines written after jst wait started
  --timeout SECONDS  the deadline (default 540)
  --tail N           how many of the file's last lines to print on the way out (default 20)

The same wrong request from one caller more than 5 times in a row, each within a minute of the
last, is a loop: it is answered after a 10-second pause.

exit: 0 it happened; 1 it cannot happen any more, or the log ended the wait in failure;
2 the request is wrong; 3 the deadline came first.

example: jst wait --line 'listening on' --in server.log --fail 'error' --timeout 60
```

### jst out

Run a command, print at most the output limit of what it prints, keep it whole.

```text
usage: jst out -- COMMAND [ARG ...]

Runs the command (output shortening, experimental): both its streams are kept whole in the
project's outputs folder, and at most the project's output limit (`guard.output.limit_kb`,
default 8 KiB) is printed: the first lines and the last, and between them the line
`jst out: N lines cut (A to B of T); jst out show ID --lines A-B`, ID being the run's. The
newest 30 outputs are kept, as jst test keeps its own (one still being written is never removed). An
output counts only once the command ended and all of it was read: one that was not is not printed,
only a warning on standard error says so, and jst out show refuses it. With `guard.output`
mode rewrite the guard's hook runs a command likely to print much this way.

exit: the command's own status (128 and the signal when a signal ended it); 2 the request is
wrong; 127 the command could not be started.

example: jst out -- git log
```

### jst out last

The newest output jst out kept: whole, or some of its lines.

```text
usage: jst out last [--lines A-B]

Prints the newest complete output jst out kept for this project, as jst out show does, and names its
run on standard error. Another session's run may be newer than yours: to reread a cut output, use
the jst out show line it printed.

exit: 1 jst out has kept no complete output for this project; 2 the request is wrong.

example: jst out last --lines 120-180
```

### jst out show

An output jst out kept, by its run id: whole, or some of its lines.

```text
usage: jst out show ID [--lines A-B]

Prints the output jst out kept for run ID (named on the line that says what was cut): all of it, or
lines A to B (from 1; a B past the end stops at the end), with their line ends as they were.

exit: 1 no complete output of that run is kept (none at all, the run is still going or was stopped,
or its output was not read to the end); 2 the request is wrong.

example: jst out show 18f31b0d76c40310-24998 --lines 120-180
```

## Branches and landing

| Command | What it does |
|---|---|
| [`jst start`](#jst-start) | a new branch and its worktree on the default branch as fetched |
| [`jst sync`](#jst-sync) | bring this branch up to date with the default branch |
| [`jst batch add`](#jst-batch-add) | add a slice to this batch as one commit, or its new commits again |
| [`jst batch blame`](#jst-batch-blame) | the members of a batch whose own diff touches what a failing CI check judges |
| [`jst batch new`](#jst-batch-new) | a batch: a branch that gathers slices as one commit each |
| [`jst batch show`](#jst-batch-show) | a batch's members, cards, commits and pull request |
| [`jst tidy`](#jst-tidy) | report, or remove, the branches and worktrees whose work is done, or unused project folders |
| [`jst discard`](#jst-discard) | put paths back to HEAD; what that drops is deleted and logged, or kept with trash.keep on |
| [`jst trash`](#jst-trash) | delete files and folders with a log, or keep them to restore (trash.keep); list, restore, prune |
| [`jst land`](#jst-land) | push and open a change request, wait for its required checks, merge when the policy allows |
| [`jst checks`](#jst-checks) | wait on a pull request's checks and a workflow's runs on GitHub |

### jst start

A new branch and its worktree on the default branch as fetched.

```text
usage: jst start NAME [--card ID]... [--exclusive | --shared] [--from REF] [--path DIR] [--no-fetch]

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
```

### jst sync

Bring this branch up to date with the default branch.

```text
usage: jst sync [--no-fetch] [--push] [DIR]

A fast-forward or a merge, never a rebase. DIR defaults to the working folder.
  --no-fetch   use the remote-tracking branch as it is; do not fetch first
  --push       push the branch after the merge
  --rebase     refused: jst sync merges only

exit: 0 done or nothing to do; 1 a conflict (the files are named, the merge is left to resolve or
abort), or git refused; 2 the request (uncommitted work, a detached HEAD, a merge under way).

example: jst sync --push
```

### jst batch add

Add a slice to this batch as one commit, or its new commits again.

```text
usage: jst batch add SLICE [--closes] [--binding-defaults | --no-binding-defaults] [--subject TEXT]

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
```

### jst batch blame

The members of a batch whose own diff touches what a failing CI check judges.

```text
usage: jst batch blame CHECK [NAME] [--json]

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
```

### jst batch new

A batch: a branch that gathers slices as one commit each.

```text
usage: jst batch new NAME [--from REF] [--path DIR] [--no-fetch]

jst start NAME whose branch begins with one empty commit, "Batch: NAME", the mark jst batch add and
jst batch show look for. The flags are jst start's.
  --from REF    start from REF instead of the default branch
  --path DIR    the worktree's folder (jst start's default)
  --no-fetch    do not fetch the remote first

exit: 0 made; 1 git refused; 2 the request (a taken name or folder, a REF that is not a commit);
4 another command held the name's lock too long, and nothing was made; 5 git answered in an
unexpected shape.

example: jst batch new r2-int
```

### jst batch show

A batch's members, cards, commits and pull request.

```text
usage: jst batch show [NAME] [--json]

The batch NAME (default: this checkout's branch) over the default branch as it is here: commits
ahead and behind, each member at the tip the batch holds and how many newer commits its branch has,
the cards its commits name (each "(closes)" when one closes it), its commits, and its open pull
request (best effort: when the host cannot be asked, a line says why).
  --json   the same as one JSON object

exit: 0 shown; 1 git refused (a member's recorded tip is not in this clone, say); 2 the request (no
such branch, or a branch with no "Batch: NAME" commit); 5 git answered in an unexpected shape (a
Batch-member line that is not BRANCH@COMMIT).

example: jst batch show r2-int --json
```

### jst tidy

Report, or remove, the branches and worktrees whose work is done, or unused project folders.

```text
usage: jst tidy [--fix] [--branch NAME]... [--worktree PATH]... [--no-fetch] [--no-github] [--json] [DIR]
       jst tidy --projects [--fix] [--json]

  --fix          remove what is finished (default: only report); without --branch and --worktree
                 also the card bindings of branches this clone no longer has
  --branch NAME  only this branch (and its worktree); may repeat
  --worktree P   only this worktree (and its branch); may repeat
  --no-fetch     do not fetch the remote first
  --no-github    do not ask GitHub about pull requests
  --projects     instead, the project folders of the jackstay home that no checkout uses: what each
                 holds and why it goes or stays; --fix deletes them (logged: `jst trash list`), never
                 one with receipts, reviews or number counters
  --json         the report as JSON
  DIR            the checkout to look at (default the working folder)

exit: 0 nothing finished is left; 1 something finished is listed and not removed, or a removal
failed or was called off; 2 the request is wrong.

example: jst tidy --fix --branch fix-parser
```

### jst discard

Put paths back to HEAD; what that drops is deleted and logged, or kept with trash.keep on.

```text
usage: jst discard [--] PATH...

Each file or folder goes back to HEAD; the file on disk and a differing index version are then
deleted, each deletion logged (`jst trash list` shows it). With trash.keep on (experimental)
they are kept in jackstay's trash instead, and `jst trash restore ENTRY` puts them back. An
untracked file is left alone (`jst trash PATH` deletes it). Every path is checked before anything changes; -- lets a path
start with -.

exit: 0 done; 1 a path could not be put back (the message says which); 2 refused, nothing was
changed.

example: jst discard src/parser.go docs/draft.md
```

### jst trash

Delete files and folders with a log, or keep them to restore (trash.keep); list, restore, prune.

```text
usage: jst trash PATH...                      delete each and log it (kept, to restore, with trash.keep on)
       jst trash list [--json]                 the kept entries and the logged deletions, newest first
       jst trash restore ENTRY [--to PATH]     put a kept item back (refused when something is there)
       jst trash prune                         remove kept entries older than trash.keep_days

By default (trash.keep off) each item is deleted at once, and the deletion is logged: its path,
kind, size, SHA-256, project, session and command; `jst trash list` shows the log. With
trash.keep on (experimental), each item is kept as an entry for trash.keep_days (default 7), and
`jst trash restore` puts it back; older entries are removed on the way.
  PATH...        files or folders to delete; -- before them lets a path be named list, restore,
                 prune or start with -
  --json         with list: as JSON, {"kept": [...], "deleted": [...]}
  --to PATH      with restore: put the item back at PATH instead of where it was

exit: 0 done; 1 a path could not be deleted or kept, or no such entry; 2 a bad request.

example: jst trash build/old-output
```

### jst land

Push and open a change request, wait for its required checks, merge when the policy allows.

```text
usage:
  jst land [--change N|URL] [--title T] [--body-file F] [--card ID]... [--closes [ID]]... [--reason TEXT]
           [--binding-defaults | --no-binding-defaults] [--prepare | --confirm] [--plan]
           [--timeout S] [--interval S] [--lines N]
  jst land status [--change N|URL]
  jst land find (--head BRANCH | --search TEXT) [--repo URL] [--state STATE] [--wait S]

Push the branch, open the change request, wait for the checks the base's rules require (and those
land.checks lists), and merge at the head that was checked. The plan is printed first. The agent
merges only when land.autonomy is merge-when-green and the change touches no path
land.human_paths lists; any other change stops ready for a person, who merges it on the host's page or with --confirm. Checks that
are not required are reported, never waited for and never blocking. Autonomy and checks are read
from the base's jackstay.json; human paths from the base's and the change's. This checkout is
never switched, pulled or rebased.

Where land.changed_pass is on (unset: when the base's test section has selection or a changed
scope), a merge needs a passing `jst test changed` (or the base's top scope: the last of test.selection.order, else gate) on a tree clean at its start
and its end, for exactly the change's head and its merge base with the base, read from the run log:
the selection runs from the merge base, so the base's tip moving on needs no rerun. Where a step
or scope of the head's test section holds {base}, which may read the tip, the pass must also have
run on the base commit it merges onto. A step that reads the default branch without the {base} word (a hard-coded
origin/main) is not seen: write {base} there, or set land.changed_pass accordingly. It is looked
for before the push and again before the merge; any other pass at the head is refused as "base
moved", never re-checked, and the refusal names what it looked for.

  --change N|URL   an existing open change request from this branch
  --title T        the new change request's title
  --body-file F    its description, from a file (without it, one from the branch's commits: one
                   commit's body or the list of their subjects, without its metadata lines, then
                   one block read from their whole messages: every line that says what a commit
                   reverts, the newest Changes: line, one Card line naming every card their Card
                   lines name, ID (closes) where any closes it, and every Batch-member: line)
  --card ID        the card the change is for (repeatable), or none with --reason; needed only
                   where neither the commits nor --body-file give a Card line (without
                   --body-file, the commits' revert and Batch-member: lines are kept beside
                   it); on an open change request it replaces the Card line of the description
                   Where the base's cards.unit is pr, a description that lacks a card, an ID
                   (closes) or a Batch-member: line one of the branch's commits gives is refused,
                   with the lines to paste (card-line-incomplete), unless the base has landed it
                   since that commit left it (a lower stacked branch, squash-merged)
                   Without --card, the cards the branch is bound to (jst start --card, jst cards
                   assign) stand in for it, unless cards.binding_defaults is false: they join the
                   commits' lines in a new change request's description; an open one, or a
                   --body-file, is left as it is unless --closes is given. The base must have a
                   cards section; where its cards.unit is commit, none is taken
  --closes [ID]    the change finishes the cards (--card's, else the bound ones): all of them,
                   or the one named (repeatable); they are written ID (closes), and each card's
                   file in the merge must say state done or verified (card-closes-open)
  --binding-defaults, --no-binding-defaults
                   take the cards the branch is bound to, or leave them, whatever
                   cards.binding_defaults says (default true; read from the committed jackstay.json
                   on cards.branch, after the base is fetched; another cards.branch is read as last
                   fetched). --card wins over both. With the bound cards left, --closes needs --card
  --reason TEXT    why the change is no card's work (with --card none)
  --prepare        stop ready for a person, whatever land.autonomy says
  --confirm        a person at a terminal types the change's number to merge it; the policy and
                   checks are judged again after the number is typed. Refused in a process
                   started under jst test, jst review, jst land or jst batch
  --plan           print the plan and stop
  --timeout S      seconds to wait for the checks (github.wait.timeout_seconds, else 1800)
  --interval S     seconds between looks (github.wait.interval_seconds, else 20)
  --lines N        log lines shown per failed check (github.wait.log_lines, else 25)

  status           where this branch and its change request stand
  find             one change request by head branch or search text; none found is exit 1

When the branch is bound to cards, or one of the two flags is given, and the base has a cards
section, standard output says which bound cards this call takes into the description:
"bound cards: ID, ID (policy at COMMIT)", or "bound cards: none (policy at COMMIT)". The line comes
with the plan, and again at the end when a change request is open, naming then only the cards its
description holds. When the policy cannot be read there is no line: a call that would take the bound
cards is refused, and any other goes on.

The last line on standard error is "jst land: STATE".
exit: 0 landed (merged; with --confirm on a base with a merge queue, merged by the host's queue
within the wait), or planned (--plan); 1 refused (a required check failed or was cancelled, a draft,
a conflict, --confirm from inside a run, an operation the host does not offer, no passing jst test changed for the head and base); 2 invalid (usage, configuration, no account, no
land section); 3 pending (checks or the queue still pending at the deadline); 4 moved (the head, the
base, the test merge or the description moved: run it again); 5 unexpected (a host answer jackstay
does not expect); 6 ready for a person (also every change on a base that requires the host's merge
queue).

example: jst land --title 'Fix the parser' --card W-012
```

### jst checks

Wait on a pull request's checks and a workflow's runs on GitHub.

```text
usage:
  jst checks wait [PR|URL] [--timeout S] [--interval S] [--lines N] [--any-head]
  jst checks status [PR|URL]
  jst checks run-wait WORKFLOW [--ref BRANCH|SHA] [--repo URL] [--timeout S] [--interval S] [--appear S]

  wait [PR|URL]      wait until a pull request's checks settle (default: this branch's)
    --timeout S      seconds to wait for every check
    --interval S     seconds between looks
    --lines N        log lines shown per failed check
    --any-head       follow the head when it moves, instead of ending with 4
  status [PR|URL]    the checks as they are now; nothing is waited for
                     (both: a check the base requires that has not registered, or a workflow
                     run of the pull request still in flight, is pending, not GREEN)
  run-wait WORKFLOW  wait for a workflow run to complete
    --ref BRANCH|SHA the run's branch or commit (a SHA prefix of 7 or more); default the newest
    --repo URL       https://github.com/OWNER/REPO (default: this checkout's)
    --timeout S, --interval S  as for wait
    --appear S       seconds the run may take to be scheduled (default 120)

exit: 0 fine; 1 not fine, the reason printed; 2 a bad request (also no account, a wrong login, a
host that is not github.com); 3 still pending at the deadline (for status: pending, or no check
registered yet, at once); 4 the head moved while waiting or while the checks were read, or the
base or its commit changed while they were read; 5 an external format is not what jackstay assumes.

example: jst checks wait --timeout 1200
```

## Review

| Command | What it does |
|---|---|
| [`jst review`](#jst-review) | a cold review of a commit or a range, in rounds |
| [`jst review check`](#jst-review-check) | is this change reviewed and clear? |
| [`jst review last`](#jst-review-last) | the newest round's report, or the newest attempt's failure |
| [`jst review list`](#jst-review-list) | the reviews kept |
| [`jst review prune`](#jst-review-prune) | remove tasks past review.keep_days, now |
| [`jst review show`](#jst-review-show) | one round's report |

### jst review

A cold review of a commit or a range, in rounds.

```text
usage: jst review [REV | BASE..REV] [--task NAME] [--reviewer NAME,...] [--brief FILE] [--focus TEXT]
                 [--fresh] [--model M] [--effort E] [--timeout MIN] [--past-limit] [--json]
       jst review [REV | BASE..REV] --background [--task NAME] [--reviewer NAME,...] [--focus TEXT]
                 [--fresh] [--past-limit]

REV alone is reviewed against its first parent (default HEAD). An empty review.use needs
--reviewer. Give a revision named like a subcommand after --.
  --task NAME         the task the rounds belong to (default: the branch)
  --reviewer NAMES    codex, claude-code or both, comma-separated (default: review.use, else codex)
  --brief FILE        a brief file added to the prompt
  --focus TEXT        where to look hardest (it never narrows the round)
  --fresh             start a new chain: a full review from BASE
  --model M           the model, for this call
  --effort E          the reasoning effort, for this call
  --timeout MIN       minutes per run, for this call
  --past-limit        a round past review.round_limit, after the owner's word
  --json              the result as one JSON object instead of the summary
  --background        start the round under jst bg (pinned to the commits now) and return; the
                      result comes to this session as a review.finished chat event when chat is
                      on, else read it with jst review last. An equal review already running is
                      joined; a different one of the same task is refused until it ends

exit: 0 the round does not block; 1 it blocks; 2 usage or configuration; 3 a place is due for
redesign; 4 the round limit is reached, the owner decides; 5 a reviewer gave no usable answer;
6 the environment refuses (a sandbox, no login, reviewer unavailable). With --background: 0 started
or joined; 2 refused.

example: jst review origin/main..HEAD --task parser-fix --reviewer codex
```

### jst review check

Is this change reviewed and clear?

```text
usage: jst review check [--task NAME] BASE..REV

  --task NAME   the task (default: the branch)

exit: 0 reviewed and clear; 1 not clear, each reason named; 2 the request or configuration.

example: jst review check origin/main..HEAD --task parser-fix
```

### jst review last

The newest round's report, or the newest attempt's failure.

```text
usage: jst review last [--task NAME] [--json]

  --task NAME   the task (default: the branch)
  --json        as JSON

exit: 0 shown, whatever the round's outcome; 2 the request or configuration, a task with no review,
or a record that cannot be read.

example: jst review last
```

### jst review list

The reviews kept.

```text
usage: jst review list [--task NAME] [--rebuild] [--json]

  --task NAME   only this task
  --rebuild     write the index anew from the folders first
  --json        as JSON lines

exit: 0 the list; 2 the request or configuration, or the index cannot be read or written anew.

example: jst review list --task parser-fix
```

### jst review prune

Remove tasks past review.keep_days, now.

```text
usage: jst review prune

exit: 0 done (nothing to remove included); 2 the request or configuration, or a removal failed.

example: jst review prune
```

### jst review show

One round's report.

```text
usage: jst review show TASK ROUND [--json]

  --json   the round's record

exit: 0 shown; 2 the request or configuration, or no such round (its file cannot be read).

example: jst review show parser-fix 2
```

## Chat and agents

| Command | What it does |
|---|---|
| [`jst chat claude-hook`](#jst-chat-claude-hook) | the old name of jst hook claude |
| [`jst chat codex-bridge`](#jst-chat-codex-bridge) | not in jackstay 0.6: the Codex bridge returns in jackstay 1 |
| [`jst chat push`](#jst-chat-push) | ring the chat's native doorbells |
| [`jst chat serve`](#jst-chat-serve) | serve the agent chat to one session over MCP |
| [`jst mcp`](#jst-mcp) | serve jackstay's commands to an agent over MCP |
| [`jst hook claude`](#jst-hook-claude) | the Claude Code hook for the agent chat |
| [`jst brief claude-hook`](#jst-brief-claude-hook) | restore a brief after Claude Code compaction |
| [`jst brief clear`](#jst-brief-clear) | clear this worktree's brief while preserving its revision |
| [`jst brief save`](#jst-brief-save) | save a task brief for this worktree |
| [`jst brief show`](#jst-brief-show) | show this worktree's saved task brief |
| [`jst guard`](#jst-guard) | the Claude Code hook that refuses destructive commands |
| [`jst status`](#jst-status) | this repository's sessions, events, chat, brief and jobs; or one row per repository |
| [`jst owner`](#jst-owner) | what the owner said in a Claude Code session, or where its tool calls went |
| [`jst log`](#jst-log) | what jackstay did: commands, a run's tree, a Claude session, a tool call |
| [`jst stats`](#jst-stats) | reports over jackstay's journal |

### jst chat claude-hook

The old name of jst hook claude.

```text
usage: jst chat claude-hook [--name NAME] [--event EVENT]

The 0.5.x name of `jst hook claude`, kept through 0.6.x; its flags are ignored, and the event is read from stdin.

exit: 0 always.

example: jst chat claude-hook
```

### jst chat codex-bridge

Not in jackstay 0.6: the Codex bridge returns in jackstay 1.

```text
usage: jst chat codex-bridge

The Codex bridge's push waits for jackstay 1. A Codex session reaches the chat through `jst chat serve` and reads its inbox with chat.inbox.

exit: 2 always.

example: jst chat serve
```

### jst chat push

Ring the chat's native doorbells.

```text
usage: jst chat push

Ring the native doorbells of idle Claude Code sessions on their messaging sockets (docs/design/chat.md
section 8.3), one process per account. The hooks and jst chat serve start it, detached, when a
doorbell is due; it exits after ten minutes with nothing to ring.

exit: 0 stopped, or another pusher runs; 2 the store or its lock is unavailable.

example: jst chat push
```

### jst chat serve

Serve the agent chat to one session over MCP.

```text
usage: jst chat serve [--name NAME]

Serve the agent chat to one session over stdio MCP (docs/design/chat.md section 5). A Claude Code
session is found through the binding its jst hook claude wrote; JACKSTAY_CHAT_SESSION_TOKEN gives
a session of its own; without either the session is ephemeral. The project must enable chat in
jackstay.json.

exit: 0 end of input; 2 invalid configuration, arguments or transport.

example: jst chat serve
```

### jst mcp

Serve jackstay's commands to an agent over MCP.

```text
usage: jst mcp [--repo PATH]

Serve jackstay's commands to an agent over stdio MCP (docs/guide/mcp-server.md): tests, checks, review,
status, doctor, starting a branch, batches, what is known of cards and stages, binding a branch to its
cards, cards from review findings and landing, each run as the CLI runs it in the checkout. A command's
own refusal is a result with its exit status and an outcome word. A long operation returns a run id at
once and runs.status reads it. land.confirm merges on the host: the client must have a
person approve each call. Each call reads the checkout's jackstay.json as it is then: while the file
cannot be used, a call that needs it is refused with what is wrong in it.
  --repo PATH   the checkout a call uses when it names none (default: the working folder)

exit: 0 end of input; 2 invalid arguments, a --repo that is not a checkout, or a broken transport.

example: jst mcp --repo /home/you/src/my-service
```

### jst hook claude

The Claude Code hook for the agent chat.

```text
usage: jst hook claude

The Claude Code hook dispatcher for the agent chat (docs/design/chat.md section 8.2). Register it
for SessionStart, UserPromptSubmit, PostToolBatch, Stop, StopFailure and SessionEnd; it reads the
hook's JSON from stdin. It rings the chat's doorbell, holds a turn for an urgent message, and
records the session's state. It never fails a turn: an error is reported on stderr and it exits 0.
The project must enable chat in jackstay.json.

exit: 0 always.

example: jst hook claude
```

### jst brief claude-hook

Restore a brief after Claude Code compaction.

```text
usage: jst brief claude-hook

Use in an opt-in Claude Code SessionStart hook with matcher compact. Emits context only for a fresh brief in this exact worktree.

exit: 0 context or no context; 2 invalid arguments.

example: jst brief claude-hook
```

### jst brief clear

Clear this worktree's brief while preserving its revision.

```text
usage: jst brief clear --expect REV

Leave a revision tombstone, so stale writers cannot overwrite a later task.

exit: 0 cleared; 2 invalid arguments, conflict or unavailable state.

example: jst brief clear --expect 1
```

### jst brief save

Save a task brief for this worktree.

```text
usage: jst brief save --expect REV [--max-age DURATION] < brief.json

Save explicit JSON with task_id, task, next (1–12 strings), optional decisions (up to 12 strings). REV is the current revision from `brief show`, initially 0. Max age defaults to `brief.max_age_hours` in jackstay.json, else 168h, and must be 1h–720h. No transcript is read.

exit: 0 saved; 2 invalid input, conflict or unavailable state.

example: jst brief save --expect 0 < brief.json
```

### jst brief show

Show this worktree's saved task brief.

```text
usage: jst brief show

Print JSON with revision, freshness and brief (null after clear).

exit: 0 printed; 2 invalid arguments or unavailable state.

example: jst brief show
```

### jst guard

The Claude Code hook that refuses destructive commands.

```text
usage: jst guard                                the hook: a tool call on standard input
       jst guard check [--cwd DIR] -- 'COMMAND'

Also installed as jst-guard. A refusal names what to run instead; a project adds rules in
jackstay.json's guard section.
  check           judge COMMAND as the hook would, without a tool call
  --cwd DIR       with check: judge it as run in DIR (default the working folder)

exit: the hook 0 always (a refusal is in its answer); check: 0 allowed, 2 refused (the reason on
standard error); 64 the words are wrong.

example: jst guard check -- 'git push --force origin main'
```

### jst status

This repository's sessions, events, chat, brief and jobs; or one row per repository.

```text
usage: jst status [--json] [--since DURATION] [--limit N] [REPO...]

What is going on locally, read without writing anything and without contacting a remote service.

With no REPO it covers this repository, in detail: its worktrees, the agent sessions and delivery
events (pull requests, tests, reviews, background jobs) the journal recorded in the window, chat
counts, the brief, background jobs, the last gate and stored receipt (and whether they are for
HEAD), active cards and a line for each stage with open cards (as jst stage show reads them).
When this project's jackstay.json lists repositories in status.repos, no REPO means those instead.

With one REPO it is that repository in detail; with several, one row per repository (at most 32).
No message, receipt, card or brief text is shown, and events carry no arguments or prompts.

  --json            one versioned JSON envelope (schema, kind "repository" or "board", the
                    window, partial, and the repositories)
  --since DURATION  the window for sessions and events, back from now (default 24h, maximum 720h)
  --limit N         keep at most the N newest events (default 20, maximum 1000)

exit: 0 every source read; 1 at least one source unknown or partial (the report still printed), the
stages aside, whose failure or depends_on cycle is only shown; 2 the request is wrong (an option, a
path, more than 32 repositories, or an unusable status.repos).

example: jst status --since 4h
         jst status --json ~/src/app ~/src/service
```

### jst owner

What the owner said in a Claude Code session, or where its tool calls went.

```text
usage: jst owner [--session S|all] [--kind typed|queued|widget|declined] [--grep RE] [--since D] [--max-chars N]
       jst owner --stats [--session S]

  --session S|all  which session: a substring of its file's name, or all (default: the newest)
  --kind KIND      only typed, queued, widget (an answer to a question) or declined messages
  --grep RE        only messages matching RE (RE2, case-insensitive)
  --since D        only messages from that ISO time prefix on (2026-09-11)
  --max-chars N    only messages of at most N characters
  --stats          where the session's tool calls went, instead of the messages

exit: 0 read (also when the filters match nothing, said so); 1 nothing to read (no transcript
folder, no matching session file, an empty one) or a file that cannot be read; 2 a bad request;
5 the transcripts are in a shape jackstay does not know (also: no message of the owner's, or
--stats finding no tool call); 6 a widget answer in a spelling jackstay does not know.

example: jst owner --session all --grep 'force-push'
```

### jst log

What jackstay did: commands, a run's tree, a Claude session, a tool call.

```text
usage: jst log [--since DUR|TIME] [--until TIME] [--project P | --all-projects] [--session ID]
              [--trace ID] [--tool-call ID] [--command NAME] [--outcome WORD|error] [--tree] [--json] [--limit N]

Reads jackstay's journal: commands, the guard's decisions, test runs, lock waits, started processes,
review rounds.
  (no option)        this project's commands of the last day, one line each
  --session ID       a Claude session's (every project, 30 days; $CLAUDE_CODE_SESSION_ID is this one)
  --trace ID         one run's tree: phases, waits, children with exit codes and signals, stacks
  --tool-call ID     the guard's decision on a tool call and the jackstay command it ran
  --command NAME     one command (test, review, guard, ...)
  --outcome WORD     an outcome (refused, failed, ...); error: every span that ended in error
  --since DUR|TIME   2h, 7d, 2026-11-17 or RFC 3339 (default 24h; 30d with --session/--trace)
  --until TIME       the end of the range (default now)
  --project P        that project's; --all-projects: every project's
  --tree             show each run's tree
  --json             one JSON object per span
  --limit N          only the newest N

exit: 0 an answer (an empty one included); 1 no journal could be read; 2 the request is wrong.

example: jst log --session "$CLAUDE_CODE_SESSION_ID" --tree
```

### jst stats

Reports over jackstay's journal.

```text
usage: jst stats [REPORT] [--since DUR|TIME] [--until TIME] [--project P | --all-projects]
                [--session ID] [--by version|project|day] [--json] [--claude]

Computed from jackstay's journal when asked. A span counts at the moment it ended; its time is
clipped to the range. Without REPORT, the list of reports:
  guard        calls by outcome, answer latency by version, failures with caller and stack
  refusals     per rule: refusals, share, retried within 2 minutes, given up
  flaky        test runs of one key and head with both a pass and a failure
  tests        per project: runs by outcome, time in failed and stopped runs; under load: runs that
               failed or timed out while the 1-minute load average was at least the CPU count
  phases       each phase's and lock wait's count, median, p95, max
  reviews      per task: rounds, attempts, Codex runs and failures, tokens, minutes
  background   jst bg starts and ends; background asked for outside jst bg
  sessions     per Claude session: jackstay's time, refusals; --claude adds the session's tokens and cost
  load         per project and day: busy time, the most commands at once
  saved        per project: test-cache hits and receipt reuses with the seconds they saved, runs,
               cache misses and the top reasons, steps that did not look it up; from the run
               log. The seconds are recorded estimates: how long the stored pass took
  --since DUR|TIME   the start of the range (default 30d); --until TIME: its end
  --project P        that project's; --all-projects: every project's
  --session ID       one Claude session's
  --by WHAT          group by version, project or day
  --json             as JSON
  --claude           with sessions: add the session's tokens and cost

exit: 0 an answer; 1 no journal could be read; 2 the request is wrong.

example: jst stats refusals --by project --since 7d
```

## Setup and health

| Command | What it does |
|---|---|
| [`jst install`](#jst-install) | put a whole version into PREFIX/lib/jackstay-\<id\> and make it live in one rename |
| [`jst uninstall`](#jst-uninstall) | remove what install wrote (~/.jackstay is left) |
| [`jst setup`](#jst-setup) | plan and apply selected machine setup repairs |
| [`jst doctor`](#jst-doctor) | is jackstay alive on this machine: the layout, the guard, its calls, the sandbox |
| [`jst adopt`](#jst-adopt) | bring jackstay.json, the AGENTS block, the guard hook and workflows to jackstay's reference |
| [`jst check`](#jst-check) | is this project's jackstay.json usable? |
| [`jst profile export`](#jst-profile-export) | export an offline adoption profile bundle |
| [`jst profile verify`](#jst-profile-verify) | verify a portable adoption profile bundle |
| [`jst patterns`](#jst-patterns) | the patterns of a jackstay.json that are not RE2 |
| [`jst version`](#jst-version) | the version and the commit it was built from |
| [`jst help`](#jst-help) | the commands |

### jst install

Put a whole version into PREFIX/lib/jackstay-\<id\> and make it live in one rename.

```text
usage: jst install [--prefix DIR] [--checkout DIR | --binary FILE] [--older]

Without --checkout or --binary: the checkout around the working folder, else the running binary.
On macOS, when ~/.jackstay/.all/codesign-identity names a code-signing identity (as
`security find-identity -v -p codesigning` prints it), an unsigned or ad-hoc signed binary is
signed with it (identifier jst) and verified before it goes live; a release's notarised signature
is kept. A live install of the same version without that signature is replaced.
  --prefix DIR     install under DIR (default ~/.local)
  --checkout DIR   build the binary from that jackstay checkout
  --binary FILE    install that built binary
  --older          let an older build replace the live one: a lower version, or the live version
                   from a commit that does not descend from the live one's

A version only moves forward unless --older is given. Into ~/.local, a build of the live version
from another commit is taken when that commit descends from the live one's in the checkout it is
built from (a build of main between releases); a checkout with uncommitted changes is refused there.

exit: 0 installed; 1 a step failed half-way (the message says what is left); 2 refused, nothing
was changed.

example: jst install --checkout ~/repositories/jackstay
```

### jst uninstall

Remove what install wrote (~/.jackstay is left)

```text
usage: jst uninstall [--prefix DIR]

  --prefix DIR   remove what install wrote under DIR (default ~/.local); ~/.jackstay is left

exit: 0 removed, or nothing was installed there; 1 something could not be removed (each named); 2 a
bad request, a held install lock or a prefix that cannot be read: nothing changed.

example: jst uninstall
```

### jst setup

Plan and apply selected machine setup repairs.

```text
usage: jst setup [--plan] [--json] [--chat] [--prefix DIR] | jst setup --yes --select path|sandbox [--prefix DIR] | jst setup --autonomy MODE | jst setup --reviewer WHO

Plan repairs from doctor findings. Available repairs add the installed bin folder to a supported
POSIX shell profile, and let Claude Code's sandbox, where it is on, write only the folders jst
writes from it: of the jackstay home the journal, the lock, chat, jobs, the brief, the trash and
this project's ids and known clones, and this clone's .git/jackstay. Evidence (receipts, review
rounds, the run log) stays read-only to the sandbox; jst test and jst review run outside it.

The sandbox repair is per project: run it once in each clone, from any folder or worktree of it.
It writes .claude/settings.local.json of the clone's main checkout, replacing an entry there that
names the whole home, and adds that file to .git/info/exclude when git does not ignore it. It
refuses a file git tracks. It never writes ~/.claude/settings.json and never turns the sandbox on.
  --plan          print the plan without changing files (also the nonterminal default)
  --json          print the plan as JSON; implies --plan
  --prefix DIR    inspect an install under DIR (default: this binary's own prefix)
  --chat          show session chat and agent-engine setup steps
  --yes           apply only explicitly selected repair IDs; requires --select
  --select ID     select path or sandbox; repeat to select both
  --autonomy MODE keep merge-when-green or prepare as this machine's answer to who merges
  --reviewer WHO  keep codex, claude-code or codex,claude-code as this machine's reviewer

Once per machine, a terminal is also asked who merges a project's changes (the agent when the
required checks pass, or a person) and which reviewer runs jst review (Codex recommended).
`jst adopt` offers these answers first; the project's jackstay.json decides.

Mail steps report detected engines and their current integration limits. They are guidance only;
setup does not install an unverified bridge or claim active-turn delivery. Without options, a
terminal offers apply, show and skip. An existing profile is copied to a unique backup beside it
before replacement, an existing settings file to one in .git/info; it keeps its keys in order. A profile
or settings file that is a symbolic link is named and left for the owner, as are unsupported
shells and conflicting profiles. Open a new shell after applying a PATH repair.

exit: 0 planned or applied; 1 an applicable repair failed; 2 the request is wrong.

example: jst setup --plan --json
```

### jst doctor

Is jackstay alive on this machine: the layout, the guard, its calls, the sandbox.

```text
usage: jst doctor [--json] [--fix] [--prefix DIR] | jst doctor --expect NAME | jst doctor --forget NAME

Checks the installed layout, the jst on PATH, the guard refusing, its logs of the last 7 days, the
projects heard from and expected, Claude Code's sandbox settings (and that they leave the test cache read-only) and the lock; in a project, its
adoption and, with a land section, its landing policy against the host's branch rules (the
account, the required checks, the merge method). It reports a missing lint workflow and a base
whose rules require no `card-line` check, or no `jst test ci (SYSTEM)` job for a system some
scope's `ci` names; whether `jst lint pr` is enforced is the person's to confirm.
Only the landing part asks the host.
  --json          the report as one JSON object
  --fix           also prune the test cache and the run-state folders (`jst cache prune`)
  --prefix DIR    the install prefix to inspect (default: this binary's own)
  --expect NAME   add project NAME to the projects whose guard is expected to be heard from
  --forget NAME   take project NAME off that list

exit: 0 no problem; 1 problems, each named; 2 the request is wrong.

example: jst doctor
```

### jst adopt

Bring jackstay.json, the AGENTS block, the guard hook and workflows to jackstay's reference.

```text
usage: jst adopt [--plan] [--profile PATH] [--profile-sha256 DIGEST] [--json] [DIR]
       jst adopt --apply [--accept ID]... [--pin] [--autonomy MODE] [--reviewer WHO] [--chat on|off] [--profile PATH] [--profile-sha256 DIGEST] [DIR]
       jst adopt --block [--profile PATH] [--profile-sha256 DIGEST] [DIR]

Works on the project around DIR (default: here) and changes nothing else; what it must not decide
is a conflict.
  --plan           what would change and the conflicts left; writes nothing (the default)
  --apply          write the changes; with a conflict left, nothing is written
  --accept ID      with --apply: overwrite what conflict ID protects, when its settlement says
                   --accept (repeatable)
  --pin            with --apply: set adopt.pin, the jst release the workflows download, to this one
  --autonomy MODE  merge-when-green or prepare: who merges (land.autonomy); for a new land section
                   --apply asks at a terminal, and without one it needs this flag; written over
                   the project's value
  --reviewer WHO   codex (recommended), claude-code, or codex,claude-code: who runs jst review
                   (review.use); written over the project's value
  --chat on|off    the agent chat here (chat.enabled, once jackstay.json is schema 3; off
                   recommended); written over the project's value. Without these, --apply at a terminal asks what jackstay.json does not
                   answer, offering this machine's answer from jst setup; without a terminal it
                   writes none and the plan's choices say what applies
  --profile PATH   an organisation's profile; --apply records it in jackstay.json
  --profile-sha256 DIGEST  the exact bundle bytes to accept; recorded by --apply
  --json           the plan as one JSON object
  --block          print the AGENTS block this project gets; writes nothing

exit: 0 adopted (--plan: nothing to change, no conflict; --apply: written); 1 conflicts left;
2 usage, or jackstay.json or the profile cannot be read, or --apply needs --autonomy; 3 (--plan)
changes or an upgrade's blockers pending, no conflict.

example: jst adopt --plan --json
```

### jst check

Is this project's jackstay.json usable?

```text
usage: jst check [DIR]
       jst check --effective [--origins] [DIR]
       jst check --preset NAME|list

Names every problem of every section, and warnings for the test section. DIR defaults to the
working folder. The file is judged with its `extends` applied: the presets and local files it
names, in order, then the file itself.

  --effective    print the usable file with its extends applied, as JSON
  --origins      with --effective: each value's key and where it came from (a preset, a local
                 file, or jackstay.json), one per line
  --preset NAME  print the text of a preset jackstay ships (jackstay:build/node@1); list names them

exit: 0 usable (perhaps with warnings), or printed; 2 a problem, no jackstay.json, or no such preset.

example: jst check --effective --origins
```

### jst profile export

Export an offline adoption profile bundle.

```text
usage: jst profile export PROFILE

Writes the bundle (the profile and its workflow templates) to standard output, and the SHA-256 of
its exact bytes to standard error.

exit: 0 exported; 1 read, validation or write error; 2 bad arguments.

example: jst profile export profile.json > policy.bundle.json
```

### jst profile verify

Verify a portable adoption profile bundle.

```text
usage: jst profile verify --sha256 DIGEST BUNDLE

Take DIGEST from a source other than the bundle. Also checks that this jackstay can use the
bundled profile and templates offline.

exit: 0 verified; 1 digest, profile or template error; 2 bad arguments.

example: jst profile verify --sha256 "$expected" policy.bundle.json
```

### jst patterns

The patterns of a jackstay.json that are not RE2.

```text
usage: jst patterns [DIR...]

Lists the patterns RE2 (Go's dialect) does not take, in the jackstay.json at or above each DIR
(default the working folder).

exit: 0 every pattern is RE2; 1 some are not; 2 a jackstay.json is missing or is not JSON.

example: jst patterns .
```

### jst version

The version and the commit it was built from.

```text
usage: jst version
       jst --version (or -V), the same

It takes no options.

exit: 0 printed; 2 any word after it.

example: jst --version
```

### jst help

The commands.

```text
usage: jst help                  every command with its summary
       jst help COMMAND [WORD]   the same as `jst COMMAND [WORD] --help`

`jst COMMAND --help` (or -h), given as the only word after a command's name, prints
its summary and usage and runs nothing. For the first word of two-word commands
(`jst changes`), it lists those commands.

exit: 0 printed; 2 more than two words, or no command of that name (the usage on standard
error).

example: jst help test last
```

## Maintenance

| Command | What it does |
|---|---|
| [`jst changes check`](#jst-changes-check) | every changelog entry, valid or each problem named |
| [`jst changes collect`](#jst-changes-collect) | write the entries into the changelog (projects without `release`) |
| [`jst changes new`](#jst-changes-new) | a new changelog entry |
| [`jst changes view`](#jst-changes-view) | the next release's section, as it would be written |
| [`jst release notes`](#jst-release-notes) | a release's notes: markdown, text, TestFlight, Sparkle |
| [`jst release override`](#jst-release-override) | a version given by hand, with its reason, as a file for a pull request |
| [`jst release pr`](#jst-release-pr) | the release workflow's step: create, refresh or close the release pull request |
| [`jst release prepare`](#jst-release-prepare) | print the next release as the workflow would make it; writes nothing |
| [`jst release publish`](#jst-release-publish) | the release workflow's step: make, tag and publish a landed release |
| [`jst release yank`](#jst-release-yank) | mark a release yanked, as an entry for a pull request |
| [`jst cards`](#jst-cards) | what landed per card, read from history |
| [`jst cards assign`](#jst-cards-assign) | bind a branch to the cards it is work for |
| [`jst cards held`](#jst-cards-held) | the cards a branch checked out in this clone is bound to |
| [`jst cards new`](#jst-cards-new) | a card made from a review's finding |
| [`jst cards next`](#jst-cards-next) | the ready cards whose dependencies are closed, with who holds each |
| [`jst cards show`](#jst-cards-show) | one card: its fields, bound branches, holders, batches and landings |
| [`jst cards unassign`](#jst-cards-unassign) | take cards, or all, out of a branch's binding |
| [`jst stage show`](#jst-stage-show) | a stage's cards: state, wave, holders, batches and landings, with next and blocked |
| [`jst lint pr`](#jst-lint-pr) | a pull request's Card lines, its changelog entry and the tree's rules |
| [`jst lint range`](#jst-lint-range) | every commit in A..B has valid Card lines |
| [`jst lint tree`](#jst-lint-tree) | the tree's rules (numbers, new cards, snapshots, records) |
| [`jst id`](#jst-id) | hand out numbers from one counter per project on this machine |
| [`jst new`](#jst-new) | a numbered record as a file of its own |
| [`jst view`](#jst-view) | print a series' records as a table |

### jst changes check

Every changelog entry, valid or each problem named.

```text
usage: jst changes check [--json]

  --json   the result as one JSON object

exit: 0 every entry is valid; 1 problems, each named; 2 jackstay.json cannot be used.

example: jst changes check
```

### jst changes collect

Write the entries into the changelog (projects without `release`)

```text
usage: jst changes collect --version V [--date D] [--dry-run]

Writes the entries as version V's section and removes them. With a release section,
`jst release prepare` and its pull request do this instead.
  --version V   the section's version (required)
  --date D      the date in the heading (default today)
  --dry-run     print the section and change nothing

exit: 0 collected (or printed with --dry-run, or the section was already there); 1 nothing or not
all collected (the reason named: no entry, an invalid entry, uncommitted changes, a changed
changelog or entry, the heading there with other entries); 2 the request, jackstay.json, a project
with a release section, or a file that cannot be read or written.

example: jst changes collect --version 1.2.0 --dry-run
```

### jst changes new

A new changelog entry.

```text
usage: jst changes new --slug SLUG [--type TYPE] [--audience AUDIENCE] [--title TEXT] [--migration TEXT] [--card ID]

Prints the new file's path. With a release section, --type, --audience and --title are required.
  --slug SLUG        the entry's name: lower-case letters, digits and -, at most 80
  --type TYPE        breaking, feature, fix, deprecated, security or note
  --audience WHO     consumer or internal
  --title TEXT       the entry's title, one line
  --migration TEXT   what a consumer changes (required with --type breaking)
  --card ID          the card the change is for (needs a cards section)

exit: 0 written, its path printed; 1 the entry would not be valid; 2 the request (a bad or taken
slug, a missing option), jackstay.json, the template or the release state cannot be used.

example: jst changes new --slug faster-lock --type fix --audience consumer --title 'The lock waits less'
```

### jst changes view

The next release's section, as it would be written.

```text
usage: jst changes view [--version V] [--date D] [--audience AUDIENCE]

  --version V        the version in the heading
  --date D           the date in the heading (default today)
  --audience WHO     consumer (default), internal or all

exit: 0 printed (the section, or that there is no entry); 2 the request, jackstay.json or the
release state cannot be used, or (release section, no --version) no entry moves the version.

example: jst changes view --version 1.4.0
```

### jst release notes

A release's notes: markdown, text, TestFlight, Sparkle.

```text
usage: jst release notes [VERSION] [--format FORMAT] [--audience AUDIENCE]

Without VERSION, the next release's.
  --format FORMAT     markdown (default), text, testflight or sparkle-html
  --audience WHO      consumer (default), internal or all; testflight and sparkle-html are for
                      consumers only

exit: 0 printed; 1 VERSION is not a release on this branch, an entry is invalid, or the testflight
notes do not fit even as titles; 2 the request, jackstay.json or the release state cannot be used.

example: jst release notes 1.3.0 --format text
```

### jst release override

A version given by hand, with its reason, as a file for a pull request.

```text
usage: jst release override --version V --reason TEXT

  --version V      the version the next release gets (required)
  --reason TEXT    why; recorded in the release (required)

exit: 0 written (or already there, the same), its path printed; 1 V is not greater than the last
release, or another override is there; 2 the request, jackstay.json or the release state cannot be
used.

example: jst release override --version 2.0.0 --reason 'the new file format'
```

### jst release pr

The release workflow's step: create, refresh or close the release pull request.

```text
usage: jst release pr [--dry-run]

Outside GitHub Actions it is always a dry run.
  --dry-run   say what would be done; write nothing

exit: 0 done, or nothing to do; 1 a problem reported, the rest done (the base's entries cannot be
released or prepared, a pull request not closed, the pull request kept changing), or GitHub's rate
limit; 2 the request, jackstay.json, the release state, git or GitHub cannot be used.

example: jst release pr --dry-run
```

### jst release prepare

Print the next release as the workflow would make it; writes nothing.

```text
usage: jst release prepare [--json]

Shows version, notes and files.
  --json   the plan as one JSON object

exit: 0 the plan; 1 nothing to release (no entry bumps the version, no override), or an entry is
invalid; 2 the request, jackstay.json or the release state (the checkout, the history, the version
files) cannot be used.

example: jst release prepare
```

### jst release publish

The release workflow's step: make, tag and publish a landed release.

```text
usage: jst release publish [--dry-run]

Outside GitHub Actions it is always a dry run.
  --dry-run   say what would be done; write nothing

exit: 0 done, or nothing to do; 1 a problem reported, the rest done (a tag on another commit, a
trailer or tag on no release, a draft release, a tag or release not made, the base kept moving), or
GitHub's rate limit; 2 the request, jackstay.json, the release state, git or GitHub cannot be used,
or the release the request asks for could not be made.

example: jst release publish --dry-run
```

### jst release yank

Mark a release yanked, as an entry for a pull request.

```text
usage: jst release yank X.Y.Z --reason TEXT

  --reason TEXT   why the release is yanked (required)

exit: 0 written (or already there, the same), its path printed; 1 X.Y.Z is not a release on this
branch, or its entry file is there with other content; 2 the request, jackstay.json or the release
state cannot be used.

example: jst release yank 1.3.1 --reason 'it loses the settings file'
```

### jst cards

What landed per card, read from history.

```text
usage: jst cards [ID... | --stage S] [--json] [--ref REF]
       jst cards --check [--stage S] [--json]
       jst cards --stale [--commit-map FILE]
       jst cards snapshot [--write]
       jst cards compare FILE

Each card's state and its commits, read from the history of cards.branch as last fetched: the
remote's copy (github.remote's when it is set, else origin's), or the local branch when it is ahead.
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
```

### jst cards assign

Bind a branch to the cards it is work for.

```text
usage: jst cards assign ID... [--branch NAME] [--exclusive | --shared] [--json]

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
```

### jst cards held

The cards a branch checked out in this clone is bound to.

```text
usage: jst cards held [--json]

The cards held in this clone, one line each: card, branch, worktree. A card is held while a branch
bound to it (jst start --card, jst cards assign) is checked out in a worktree of this clone, the
main checkout included. jst start --card and jst cards assign of a held card bind it and name the
branch and the worktree holding it; with --exclusive or cards.exclusive they refuse it (exit 3).
Nothing is stored: once the worktree is gone, or has another branch checked out, that branch no
longer holds the card. Other clones of the repository are not seen.
  --json   as JSON: a list of {"card", "branch", "worktree"}

exit: 0 listed (none too); 2 the request, git, or a binding that cannot be read, its file named.

example: jst cards held --json
```

### jst cards new

A card made from a review's finding.

```text
usage: jst cards new --from-review TASK ROUND --finding ID [--slug SLUG] [--json]

Makes a card of a finding of a review's round (every finding's id is in
`jst review show TASK ROUND --json`, outcome.ledger[].id): takes
the next number of cards.series from `jst id next`, copies cards.template into cards.dir with id and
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
```

### jst cards next

The ready cards whose dependencies are closed, with who holds each.

```text
usage: jst cards next [--stage STAGE] [--free] [--json]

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
```

### jst cards show

One card: its fields, bound branches, holders, batches and landings.

```text
usage: jst cards show ID [--json]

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
```

### jst cards unassign

Take cards, or all, out of a branch's binding.

```text
usage: jst cards unassign [ID...] [--branch NAME] [--json]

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
```

### jst stage show

A stage's cards: state, wave, holders, batches and landings, with next and blocked.

```text
usage: jst stage show STAGE [--json]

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
```

### jst lint pr

A pull request's Card lines, its changelog entry and the tree's rules.

```text
usage: jst lint pr (--event FILE | --pr N | --body-file F) [--rev REV] [--base B] [--head H] [--head-branch NAME]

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
```

### jst lint range

Every commit in A..B has valid Card lines.

```text
usage: jst lint range A..B

A merge commit whose second parent is on cards.branch (what jst sync makes) is not judged. Where
cards.unit is commit, a card a commit writes ID (closes) must say state done or verified in that
commit's tree (card-closes-open).

exit: 0 every commit is valid; 1 problems, each named; 2 the request, jackstay.json, the card
files or git cannot be used; 5 git log gave a record of another shape.

example: jst lint range origin/main..HEAD
```

### jst lint tree

The tree's rules (numbers, new cards, snapshots, records)

```text
usage: jst lint tree [--rev REV]

  --rev REV   judge that commit's tree instead of the working tree

A new card (cards.first_new on) keeps "commits": []; its commits are found by its Card: lines.
A card's depends_on, blocked_on, decides, dropped_by and stage are checked where they are written; a new
card blocked needs blocked_on, a new card dropped needs dropped_by.

exit: 0 no problem; 1 problems, each named; 2 the request, jackstay.json or git cannot be used.

example: jst lint tree
```

### jst id

Hand out numbers from one counter per project on this machine.

```text
usage: jst id next SERIES [--count N] [--json]
       jst id list [SERIES] [--json]
       jst id peek SERIES

Series come from jackstay.json's ids. A number is never handed out twice, whatever branch or
worktree asks.
  next SERIES   hand out the next number of SERIES, recorded
  --count N     with next: hand out N numbers (1 to 100)
  list          the numbers handed out, of every series or of SERIES
  peek SERIES   the number next would hand out; nothing is recorded
  --json        as JSON

exit: 0 done; 2 the request, the series, jackstay.json, git or the record cannot be used (no
unrecorded number is printed; one recorded before the failure is named as a gap).

example: jst id next W
```

### jst new

A numbered record as a file of its own.

```text
usage: jst new SERIES --slug SLUG [--card ID] [--set KEY=VALUE]...

SERIES is one of jackstay.json's records. Takes the next number from `jst id next`, fills id
(and card) into the series' template, and prints the file's path.
  --slug SLUG        the file name's words after the number (required)
  --card ID          the card the record is for (needs a cards section)
  --set KEY=VALUE    a field of the template set to VALUE (repeatable; not id)

exit: 0 written, its path printed; 2 the request, jackstay.json, the counter, the template or the
records folder cannot be used, or the file exists (its number is spent, a gap); no file is written.

example: jst new W --slug rename-the-lock
```

### jst view

Print a series' records as a table.

```text
usage: jst view SERIES [--where KEY=VALUE]... [--format table|list|json]

  --where KEY=VALUE   only records whose field KEY is VALUE (repeatable; all must hold)
  --format FORMAT     table (default), list or json

exit: 0 printed; 1 a record file could not be read (named on standard error; the other rows are
printed); 2 the request, jackstay.json or the records folder cannot be used.

example: jst view W --where status=open
```
