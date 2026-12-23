# The MCP server

`jst mcp` gives an agent, or the harness that runs it, jackstay's commands as MCP tools: start a
branch for its cards, bind a branch that is there, ask what is known of the cards, gather slices in a
batch, run a test scope, read the checks, ask for a review, make a card of a review finding, read the
repository's status and land a change, each with a typed input and a structured result. The tools run
the same `jst` commands you run in a terminal, in the same checkout, so every rule of the project holds as it does there. Every operation, its inputs, results
and error codes: [MCP operations](../reference/mcp.md).

## Connect a client

Register `jst mcp` as a local stdio MCP server from the project:

```sh
claude mcp add --scope local jackstay -- jst mcp
codex mcp add jackstay -- jst mcp
```

The client starts one `jst mcp` process per session, in the folder it starts it in; that folder is
the checkout a call uses when it names none. `--repo PATH` names another. A call can name its own
with `repo`, an absolute path. A path that is not a folder of a git checkout with a `jackstay.json`
inside it is refused with `not_a_checkout`, and nothing runs.

Every call reads that `jackstay.json` as it is then, so a file you break or repair needs no restart.
While it cannot be used, the server still starts and lists its tools, and a call that needs the
project's settings is refused with `invalid_settings` and what is wrong, as `jst check` says it.
`status.doctor` and `cards.held` work, and so do `runs.status` and `runs.list` while the file is JSON
that still says the project's name (that is where its runs are kept). A mistake in the server's own
command line, a `--repo` that is no such checkout, say, ends it at once with exit 2.

## What it offers

| Group | Operations |
|---|---|
| Status | `status.repository` (`jst status`), `status.doctor` (`jst doctor`) |
| Branches | `branch.start` (`jst start NAME --card ID`) |
| Batches | `batch.new`, `batch.add`, `batch.show`, `batch.blame` (`jst batch`) |
| Cards | `cards.new_from_review` (`jst cards new --from-review`), `cards.held`, `cards.assign`, `cards.unassign`, `cards.show`, `cards.next` (`jst cards`) |
| Stages | `stage.show` (`jst stage show`) |
| Tests | `test.list`, `test.last`, `test.run` (a scope, `changed` or `uncovered`) |
| Checks | `checks.status`, `checks.wait` |
| Review | `review.run`, `review.check` |
| Landing | `land.status`, `land.plan`, `land.run`, `land.confirm` |
| Runs | `runs.status`, `runs.list` |

A command that runs and fails is a result: its `exit_status`, its `outcome` (`passed`, `pending`,
`ready for a person`) and the end of its output. `outcome` is a word for every exit status the
command can end with, so a program can branch on it: `land.plan` answers `planned` when the plan is
printed, `land.status` `reported` when nothing is against the change or none is open. `exit N`
stands for a status that is not the command's own (it was stopped, say). What a command refuses is
such a result, with its message in `stderr` or the run's lines.

An error has a stable code such as `unknown_scope`. With most codes nothing ran; `timeout`, `failed`,
`request_in_progress` and `outcome_unknown` are the exceptions
([what each says](../reference/mcp.md#error-codes)).
`invalid_argument` means the call itself is malformed: a missing or misshapen argument, or two that
contradict each other. `busy` is said in both places: as an error, the server did not start a run (one
of its kind is running, or 8 are); as an `outcome`, the command ran and ended with exit 4, because the
lock of a branch or a card was not free in time.

## Long operations

`test.run`, `checks.wait`, `review.run`, `branch.start`, `batch.new`, `batch.add`, `land.run` and
`land.confirm` answer at once with a run:

```json
{"run": {"id": "20261221T101500-3fa9c2", "command": "jst test gate", "state": "running", "...": "..."}}
```

Call `runs.status` with that `id` until `state` is no longer `running`. While it runs, `lines`
holds the end of its output. Once it ended, `exit_status` is the command's exit status and
`outcome_line` the line the command ended with, the one you would read in a terminal:

```text
jst test: outcome=passed scope=gate ...
```

A run does not depend on the call that started it: a client's 60-second call timeout ends the
call, never the run. It runs under `jst bg`, so it is listed in `jst procs --all` and
`jst status`, ends at its deadline (`procs.default_minutes`; a wait for checks gets its timeout and
five minutes, a review its reviewers' budget), and is stopped when the client's session is gone.
Its record and output stay in `~/.jackstay/PROJECT/mcp-runs/`, the newest 50 of a project for 7
days, so another connection can read it by id. A run is `running` while its kind's lock (below)
is held for it; once the lock is free and no end was recorded, it is `lost`, and its
`outcome_line` is still read from its output.

One run of a kind runs in a worktree at a time: the same scope, the same review task, the same
change's checks, the same branch to start, the same batch to add to, or any landing. Each run lives in a small holder process that takes the kind's
lock (a file lock under `mcp-runs/locks/`) before anything runs. The locked file is inherited by
`jst bg` and the command, so the lock is held until the command and everything it started have
ended, even when the holder is gone; `land.confirm` holds the landing's lock inside the server. A second run of the kind is
refused with `busy` and runs nothing, whichever client or server asks. The system gives the lock
back however its holder ends, so a crashed run never keeps its kind busy. `runs.list` names the
run that is still going. One server runs at most 8 runs at once.

## Repeat a call whose answer was lost

Give a call that changes something a `request_key`, and when the connection is lost before the answer
comes, make the same call again with the same key: it runs once. Every operation that is not
read-only takes the key, those that are safe to repeat too, since a repeat of `cards.unassign` could
undo what someone did in between.

```json
{"name": "branch.start", "arguments": {"name": "feat/parser", "request_key": "6f1c0f0e-3b0e-4a53-9d0a-0d9b1c5f7a11"}}
```

A key is 1 to 128 letters, digits and `. _ : -`, starting with a letter or a digit. Make a new one, a
UUID, say, for each call you mean, and put no secret in it. Without a key each call is a call of its
own.

| The repeat comes | It answers |
|---|---|
| after a run started | that run, as it stands now (`running`, `ended`, `lost`) |
| after an operation that answers in the call ended | the first answer |
| while such an operation is still under way | the error `request_in_progress`; ask again with the same key |
| after the server died before it could record the end | the run as `lost`, or the error `outcome_unknown`: the change may have been made whole, in part or not at all. Look at what is there, then call with a new key if you still want it |
| with another operation, other arguments or another checkout | the error `request_key_reused` |

None of these starts anything. A key belongs to one project, by its name in `jackstay.json`, and is
good through any `jst mcp` of it.

**What is remembered.** From the moment a run or a command starts, the key is used, however it ends: a
command that failed, refused or found a lock busy (the outcome `busy`), and the error `timeout`, are
answers, and a repeat gives them again. To try again after one, use a new key. A call refused before
that leaves its key free: `invalid_argument`, `unknown_scope`, `invalid_settings`, the error `busy`.

**For how long.** As long as the project's run store keeps the call's record: the newest 50 runs and
such calls together, for at most 7 days. After that the same key starts anew.

## Cards: start, bind, ask, land

`branch.start` is `jst start`: it makes the branch, binds it to the cards given in `cards` (a
file in the clone's `.git/jackstay/bindings`) and checks it out in a worktree of its own. It is a run: a fetch, a
wait for the name's lock or a `post-checkout` hook may take longer than a call. Once it ended with
exit status 0, `runs.status` gives `start`: `branch`, `worktree` (an absolute path), `cards` (an
empty list for a branch bound to none) and `held`. A call whose `repo` is that worktree runs there.
A name already taken, or a card with no file at the start commit or on `cards.branch`, ends the command
with exit 2 (`outcome` `refused`), and nothing is made. A held card, one bound to a branch checked out in a worktree of
this clone, is bound all the same, and `start.held` names that branch and worktree. With `exclusive`,
or where the project sets `cards.exclusive`, it is refused instead: exit 3 (`held`), nothing made, and
`start` holds only `held` and an empty `cards`. `shared` binds it whatever the project says. Exit 4
(`busy`) is a lock another command held for five minutes; nothing was made.
`cards.held` lists the held cards (`card`, `branch`, `worktree`).

`cards.assign` binds a branch that is already there, one a harness made with `git worktree add`, say:
`branch` names it (default: the one checked out in `repo`). It judges a held card as `branch.start`
does and answers in the call: `report` gives `branch`, `cards` (all it is bound to now) and `held`, and
on exit 3 `error`, `branch` and `held`. `unreadable` beside `held` names binding files that may hide a
holder. `cards.unassign` takes out the
`cards` given, or all without them, and works after the branch is deleted.

`cards.show`, `cards.next` and `stage.show` give in `report` what `jst cards show`, `jst cards next` and
`jst stage show` print with `--json` ([records](records.md)): facts read from local git, with nothing
fetched. A `depends_on` that goes round in a cycle is exit 1 (`cycle`) of the last two.

`cards.new_from_review` is `jst cards new --from-review TASK ROUND --finding ID`: a card made of a
review finding left for later. It answers with the card's `id` and `path`; each call spends a
number of `cards.series`.

`land.plan` and `land.run` take the cards the change finishes one of two ways: `closes_all`
finishes every card (those in `cards`, else those the branch is bound to), `closes` names the ones
it finishes (`--closes ID`, repeated). Giving both, or `closes` naming a card that is not among the
`cards` given, is refused with `invalid_argument` before anything runs. With no `cards`, `jst land`
judges them by the binding, and its refusal is a result: exit 2 (`invalid`) with its message.

Without `cards`, a bound branch's cards go into a new description where the project's
`cards.binding_defaults` lets them; `binding_defaults`, true or false, says it for one call, and
`batch.add` takes it too. `bound_cards` says which were taken: in `land.plan`'s result, and in
`runs.status` for an ended `land.run` or `batch.add`. It is absent when the command said nothing of
bound cards (an unbound branch, or a stop before the plan), and `[]` when it took none.

## Batches

Several slices can land in one change request. `batch.new` is `jst batch new NAME`, a run like
`branch.start`: its `start` names the batch's branch and worktree. `batch.add`, with that
worktree as `repo`, adds a `slice`; adding it again after review fixes takes only its new commits.
`batch.show` lists the members, cards, commits and open pull request. `land.run` with the batch's
worktree as `repo` lands it.

`batch.add` is local git, but it waits for the batch's lock and runs the commit hooks, either of
which may outlast a call, so it is a run: stopping it mid-commit would leave the slice staged. One
add of a batch runs at a time; a second is `busy`. `closes_all` writes the cards the slice is
bound to as finished (`--closes`); `subject` is the first add's one-line subject, needed for a
slice of several commits of its own. Once the run ended, `runs.status` gives `batch_add`, whose
`outcome` says what happened: `added`, `nothing to add`, `refused` (exit 2: not a batch,
uncommitted work, no such branch, no subject where one is needed), `not added` (exit 1 with nothing
changed: a slice that lands alone, a rewritten slice, a re-add that conflicts), or `conflict`: a
first add stopped at a conflict and left the checkout mid-squash. Then `batch_add.conflict` names
the `files` still unmerged and `next`, what to run: resolve them, `git add` them and
`git commit --no-edit --cleanup=strip` (the message is ready), or `git reset --merge`.

`batch.blame` is `jst batch blame CHECK --json`: for a `check` that failed on the batch, `report`
lists the `members` whose own diff touches what the check judges (`test.checks`), each with its
`branch`, `tip` and `sets`. Its `outcome` is `named`, `none` (exit 3: no member touches those sets)
or `failed` (exit 1: git refused, so nothing is known: a member's tip is not in this clone, say).

## Landing and the person's merge

`land.run` is `jst land`: it pushes, opens the change request, waits for the required checks and
merges only where the project's policy lets the agent (`land.autonomy` is `merge-when-green` and no
path `land.human_paths` lists is touched). Any other change ends with
`jst land: ready for a person`. That is where an agent stops.

`land.confirm` is `jst land --confirm`, the merge a person makes. It takes the change's number and
its head commit, and merges that change request on the host. The head is the one `land.run`
reported with `jst land: ready for a person` (its `head SHA` line) or `land.status` shows: the
client shows the person that number and that head, and the person approves merging exactly them.
The person's approval in the client stands for the number typed at a terminal: jackstay offers the operation to every client and does not decide who calls
it. Its annotations mark it destructive, not read-only, not idempotent and open-world, and its
description says it merges and needs a person's approval. Give each call to a person to approve:
in Claude Code, leave `land.confirm` out of the tools you allow without asking.

jackstay still judges the change before the merge: it refuses a number that is not this branch's
change request, a change whose head is not the approved one, and a branch with commits not pushed
(an approved merge never pushes), and a branch behind a base that must be up to date (it is never
updated: update it with `land.run`, then ask the person again). It judges the policy and the
required checks at the approved head, asks the host to merge with that head as the expected one, so
a head that moves in between is refused by the host, and deletes the remote branch. It refuses a
dirty work tree and the default branch, as every landing does, before it asks the host anything.
`land.confirm` runs inside the server process, so closing the connection stops it. In a terminal
nothing changes: `jst land --confirm` needs a person typing at a terminal, and an agent's shell is
refused.

When the host updated the branch after the approval (someone merged the base in on the host's
page), this checkout is behind the approved head, and `land.confirm` refuses with a fast-forward
step: run `git merge --ff-only SHA` on the branch, with the approved head's full commit id that
the refusal names (jackstay has fetched it), then call `land.confirm` again with the same change
and head. When this checkout has commits after the approved head, they are not pushed: land them
with `land.run`, and ask the person to approve the new head.

A server started under `jst test`, `jst review`, `jst land` or `jst batch` refuses `land.confirm`
with `inside_run`, and `jst land --confirm` is refused there too (exit 1): what runs there is no
person. This is no security boundary: a process that detached from its run is not recognised, and code
that has your host login can merge without jackstay. A review by a person that the host requires, or
tests run without the login, closes that.

## Limits

| What | Limit |
|---|---|
| a request | 128 KiB |
| an answer | 1 MiB; a structured result 512 KiB |
| a command's output in an answer | the last 32 KiB of each stream; a `--json` report up to 256 KiB |
| an operation that answers in the call | 50 seconds, then its command is stopped (`timeout`) |
| runs kept | the newest 50 of a project, for 7 days, with the calls remembered by a `request_key` among them; a running one is never removed |

Each call is recorded in jackstay's journal as an `mcp.call` span (`jst log`, `jst stats`): the
operation, its outcome (`ok`, `refused` with its code, `failed`), the exit status of a command it
ran or the id of the run it started, the checkout once it is one, and only the arguments that are
names or numbers (the scope, the change, the task, the card ids), masked like any free text. The
commands a call runs, and a run's processes, are recorded under its span. No span of a call holds
a title, a description, a reason, a focus or a subject: the journal keeps only their size, in every `jst`
command's words, run from MCP or from a shell.

No operation prints the environment, a token or a Keychain value; a command's output is what that
command prints in a terminal. The server passes its environment to the commands, less the chat
session's token.

## Why one stdio process per client

A `jst mcp` process serves one client in that client's checkout, as `jst chat serve` does. It
needs no port, no daemon and no login of its own: the commands run as the account that started the
client, with its files, its `gh` login and its sandbox, as they would in its terminal. Runs are
kept in files, so they outlive a connection without a server between sessions.
