# MCP operations

Every operation `jst mcp` offers, with its inputs, result, error codes and annotations. This page
is generated from the code by `just reference`; [The MCP server](../guide/mcp-server.md) says how
to connect a client and run a long operation.

Each operation runs the `jst` command named in its description, in the checkout `repo` names
(default: the server's `--repo`, else its working folder). A command that runs and exits
non-zero is a result, not an error: read its `exit_status` and `outcome`. An error has
`isError` true and a code below; `invalid_argument` is only a malformed call, never a command's own
refusal. With most codes nothing ran. Four differ: after `timeout` the command was stopped and may have
done part of its work, and after `failed` it may have begun; `request_in_progress` and
`outcome_unknown` start nothing themselves, and speak of the first call with the same
`request_key`, which is running, or may have made its change.

`busy` has two meanings. The error `busy` is the server refusing to start a run, because one of the
same kind is running or it runs 8 already. The outcome `busy` is a command's exit 4: it ran, and the lock
of a branch or a card was not free in time.

Every operation that is not read-only takes a `request_key`, so that a call whose answer was lost can
be repeated and runs once: [the rules](../guide/mcp-server.md#repeat-a-call-whose-answer-was-lost).

| Operation | Answers | Read-only | Destructive | Idempotent | Open world |
|---|---|---|---|---|---|
| `status.repository` | in the call | yes | no | yes | no |
| `status.doctor` | in the call | yes | no | yes | yes |
| `test.list` | in the call | yes | no | yes | no |
| `test.last` | in the call | yes | no | yes | no |
| `test.run` | a run id | no | no | no | yes |
| `checks.status` | in the call | yes | no | yes | yes |
| `checks.wait` | a run id | no | no | no | yes |
| `review.run` | a run id | no | no | no | yes |
| `review.check` | in the call | yes | no | yes | no |
| `branch.start` | a run id | no | no | no | yes |
| `cards.new_from_review` | in the call | no | no | no | no |
| `cards.held` | in the call | yes | no | yes | no |
| `cards.assign` | in the call | no | no | yes | no |
| `cards.unassign` | in the call | no | yes | yes | no |
| `cards.show` | in the call | yes | no | yes | no |
| `cards.next` | in the call | yes | no | yes | no |
| `stage.show` | in the call | yes | no | yes | no |
| `batch.new` | a run id | no | no | no | yes |
| `batch.add` | a run id | no | no | no | no |
| `batch.show` | in the call | yes | no | yes | yes |
| `batch.blame` | in the call | yes | no | yes | no |
| `land.status` | in the call | yes | no | yes | yes |
| `land.plan` | in the call | yes | no | yes | yes |
| `land.run` | a run id | no | yes | no | yes |
| `land.confirm` | a run id | no | yes | no | yes |
| `runs.status` | in the call | yes | no | yes | no |
| `runs.list` | in the call | yes | no | yes | no |

## status.repository

`jst status --json`: this repository's worktrees, agent sessions, recent events, chat counts, brief, background jobs, last gate and receipt. Reads local state only.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `limit` | integer, 1 to 1000 | no | the newest events kept (default 20) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `since` | string | no | the window, back from now, as a Go duration (default 24h, at most 720h) |

Result: [a command's result](#a-commands-result).

## status.doctor

`jst doctor --json`: is jackstay alive on this machine and in this project; with a land section it asks the host for the branch rules. Never fixes anything.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |

Result: [a command's result](#a-commands-result).

## test.list

`jst test list`: the project's test scopes, what each runs and when it is due; scopes holds their names.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |

Result: [a command's result](#a-commands-result), with `scopes`, the scopes' names.

## test.last

`jst test last --json`: the project's last run (or scope's): its outcome, what went wrong, where its output is. Runs nothing.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `scope` | string | no | only this scope's last run |

Result: [a command's result](#a-commands-result).

## test.run

Start `jst test SCOPE` (or `jst test changed [RANGE]`, `jst test uncovered`) as a run and answer with its id at once; runs.status gives its lines and, at the end, the `jst test: outcome=...` line. Only outcome passed is a pass.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `base` | string | no | the scope's {base}, or the base for automatic selection |
| `commit` | string | no | run on a clean copy of this commit |
| `range` | string | no | BASE..REV |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `request_key` | string | no | a new name of your own for this one call (a UUID, say; no secret): when its answer was lost, the same call with the same key runs nothing again and gives the first one's run or answer |
| `scope` | string | yes | a scope test.list names, changed, or uncovered |

Result: `run`, [a run](#a-run).

## checks.status

`jst checks status`: a pull request's checks as they are now on the host (default: this branch's); nothing is waited for.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `change` | integer, 1 to 2147483647 | no | the change request's number (default: the one open from this branch) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |

Result: [a command's result](#a-commands-result).

## checks.wait

Start `jst checks wait` as a run: wait until a pull request's checks settle (default: this branch's). Answers with the run's id at once; runs.status reads it.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `change` | integer, 1 to 2147483647 | no | the change request's number (default: the one open from this branch) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `request_key` | string | no | a new name of your own for this one call (a UUID, say; no secret): when its answer was lost, the same call with the same key runs nothing again and gives the first one's run or answer |
| `timeout` | integer, 1 to 21600 | no | seconds to wait for the checks (default github.wait.timeout_seconds, else 1800) |

Result: `run`, [a run](#a-run).

## review.run

Start `jst review BASE..REV --task TASK` as a run: a cold review round by the project's reviewers (or those named), recorded. Answers with the run's id at once; runs.status gives the outcome (clear, blocks, ...).

| Input | Type | Required | Meaning |
|---|---|---|---|
| `focus` | string, at most 500 characters | no | where to look hardest (it never narrows the round) |
| `range` | string | yes | BASE..REV |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `request_key` | string | no | a new name of your own for this one call (a UUID, say; no secret): when its answer was lost, the same call with the same key runs nothing again and gives the first one's run or answer |
| `reviewers` | list of one of codex, claude-code, at most 2 | no | the reviewers (default: review.use) |
| `task` | string | yes | the task the review rounds belong to (a card id, or a branch's name) |

Result: `run`, [a run](#a-run).

## review.check

`jst review check --task TASK BASE..REV`: is this change reviewed and clear; each reason named when not.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `range` | string | yes | BASE..REV |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `task` | string | yes | the task the review rounds belong to (a card id, or a branch's name) |

Result: [a command's result](#a-commands-result).

## branch.start

Start `jst start NAME` as a run: a new branch from the default branch as fetched (or from), bound to the cards it is work for, in a worktree of its own. Answers with the run's id at once (a fetch, a wait for the name's lock or a post-checkout hook may take long); once it ended with exit status 0, runs.status gives `start`: the branch, its worktree's path and the cards bound. A call whose repo is that path runs in the new worktree. A branch that is already there is refused (exit 2), and so is a card with no file. A held card (bound to a branch checked out in a worktree of this clone; cards.held lists them) is bound all the same, and `start.held` names the branch and the worktree that hold it; with exclusive, or where the project sets `cards.exclusive` and shared is not given, it is refused instead: exit 3 (`held`), nothing is made, and `start.held` names the holders. Exit 4 (`busy`): another command held the lock of the name or of a card for five minutes, and nothing was made.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `cards` | list of string, at most 16 | no | the cards the branch is work for (jst land reads them) |
| `exclusive` | boolean | no | refuse a card another branch holds (exit 3), whatever cards.exclusive says (not with shared) |
| `from` | string | no | the commit or branch to start from (default: the default branch as fetched) |
| `name` | string | yes | the new branch's name |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `request_key` | string | no | a new name of your own for this one call (a UUID, say; no secret): when its answer was lost, the same call with the same key runs nothing again and gives the first one's run or answer |
| `shared` | boolean | no | bind a held card and name its holders, whatever cards.exclusive says (not with exclusive) |

Result: `run`, [a run](#a-run).

## cards.new_from_review

`jst cards new --from-review TASK ROUND --finding ID --json`: a card made of a finding of a review's round (a finding left for later, say), its number from cards.series and its file from cards.template. Answers with the card's id and path (from the repository's root). Each call spends a number.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `finding` | string | yes | the finding's id in that round (r2-codex-F1) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `request_key` | string | no | a new name of your own for this one call (a UUID, say; no secret): when its answer was lost, the same call with the same key runs nothing again and gives the first one's run or answer |
| `round` | integer, 1 to 100000 | yes | the review's round |
| `slug` | string | no | the file name's words after the number (default: from the finding's title) |
| `task` | string | yes | the task the review rounds belong to (a card id, or a branch's name) |

Result: [a command's result](#a-commands-result), with the new card's `id` and `path` (from the repository's root), once it is written.

## cards.held

`jst cards held --json`: the cards held in this clone, each bound to a branch checked out in a worktree of it (branch.start and cards.assign of a held card bind it and name the holder, or refuse it when exclusive); held lists them as card, branch and worktree. Reads local git state only.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |

Result: [a command's result](#a-commands-result), with `held`, the held cards (`card`, `branch`, `worktree`; empty: none), once listed.

## cards.assign

`jst cards assign ID... --json`: bind a branch of this clone to cards, beside those it is bound to already; land.plan, land.run and batch.add take the bound cards. Exit 0 (`bound`, bound already too): report gives `branch`, `cards` (all it is bound to now) and `held`, the other branches that hold a card asked for. With exclusive, or where the project sets `cards.exclusive` and shared is not given, a held card is refused: exit 3 (`held`), nothing is written, and report gives `error`, `branch` and `held`. `unreadable`, beside held, lists binding files that could not be read and may hide a holder. At any other exit report gives `error`, and nothing was written: `failed` (1), `invalid` (2: no such branch, a detached HEAD without branch, `cards.branch` or `release.base`, a card with no file, a project with no `cards` section), `busy` (4: a lock not free in 30 seconds), `unexpected` (5). Local git only; nothing is fetched.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `branch` | string | no | the branch (default: the one checked out in repo; a detached HEAD needs it) |
| `cards` | list of string, at most 16 | yes | the cards the branch is work for |
| `exclusive` | boolean | no | refuse a card another branch holds (exit 3), whatever cards.exclusive says (not with shared) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `request_key` | string | no | a new name of your own for this one call (a UUID, say; no secret): when its answer was lost, the same call with the same key runs nothing again and gives the first one's run or answer |
| `shared` | boolean | no | bind a held card and name its holders, whatever cards.exclusive says (not with exclusive) |

Result: [a command's result](#a-commands-result), whose `report` has:

| Member of `report` | Meaning |
|---|---|
| `branch` | the branch |
| `cards` | all the branch is bound to now |
| `error` | why the command did not do it: `code` (`failed`, `invalid`, `held`, `busy`, `unexpected`) and `message`; absent at exit 0 |
| `held` | the other branches that hold a card asked for (empty: none) |
| `unreadable` | binding files that could not be read and may hide a holder |

## cards.unassign

`jst cards unassign [ID...] --json`: take cards, or without cards all, out of a branch's binding; the branch may be deleted already. Exit 0 (`unbound`, a card it was not bound to included): report gives `branch`, `cards` (those it is still bound to) and `removed`. At any other exit report gives `error`, and nothing was written: `failed` (1), `invalid` (2: a detached HEAD without branch, a project with no `cards` section), `busy` (4: a lock not free in 30 seconds), `unexpected` (5). Local git only.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `branch` | string | no | the branch (default: the one checked out in repo; a detached HEAD needs it) |
| `cards` | list of string, at most 16 | no | the cards to take out (default: all) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `request_key` | string | no | a new name of your own for this one call (a UUID, say; no secret): when its answer was lost, the same call with the same key runs nothing again and gives the first one's run or answer |

Result: [a command's result](#a-commands-result), whose `report` has:

| Member of `report` | Meaning |
|---|---|
| `branch` | the branch |
| `cards` | those the branch is still bound to |
| `error` | why the command did not do it: `code` (`failed`, `invalid`, `busy`, `unexpected`) and `message`; absent at exit 0 |
| `removed` | those taken out |

## cards.show

`jst cards show ID --json`: report gives one card: `state`, `stage`, `depends_on`, `blocked_on`, `bound_branches`, `held_by`, `batches`, `landings` (a list, each with `closes`), `front_matter`, and `source`: `cards.branch` as last fetched, or `branch B` for a card whose file is only on a branch bound to it. `depends_on_unreadable`, items of `depends_on` that are no text, is there only when there are any. Exit 2 (`invalid`): no such card, a project with no `cards` section, or a shallow clone. Local git only; the host is not asked.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `card` | string | yes | a card id |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |

Result: [a command's result](#a-commands-result).

## cards.next

`jst cards next --json`: report gives `cards`, the cards whose state is ready, that no landing closed, with no `blocked_on` and every card of `depends_on` closed, by wave and id, each as in stage.show, with its `held_by` (free leaves the held ones out), and the `ref` and `commit` they were read at: `cards.branch` as last fetched. An empty list is exit 0. Exit 1 (`cycle`): the `depends_on` go round, `cycle` names the cards and none is listed. Exit 2 (`invalid`): no card names stage, a project with no `cards` section, or a shallow clone. Local git only.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `free` | boolean | no | leave out the cards a branch holds |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `stage` | string | no | the stage, as the cards' files name it |

Result: [a command's result](#a-commands-result).

## stage.show

`jst stage show STAGE --json`: report gives the stage's `cards` (each with `state`, `wave`, `depends_on`, `bound_branches`, `held_by`, `batches`, `landings` as a count, `closed_by`, and `depends_on_unreadable` only when an item of `depends_on` is no text), `next` (the ids of the ready ones), `blocked`, and the `ref` and `commit` they were read at: `cards.branch` as last fetched. Exit 1 (`cycle`): the `depends_on` go round, `cycle` names the cards, and `next` is empty. Exit 2 (`invalid`): no card names stage, a project with no `cards` section, or a shallow clone. Local git only.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `stage` | string | yes | the stage, as the cards' files name it |

Result: [a command's result](#a-commands-result).

## batch.new

Start `jst batch new NAME` as a run: `jst start NAME` whose branch begins with the empty commit `Batch: NAME`, in a worktree of its own, from the default branch as fetched (or from). A batch gathers slices, one commit each, and lands through one change request. Answers with the run's id at once; once it ended with exit status 0, runs.status gives `start`: the branch and its worktree's path (cards empty). batch.add, with that worktree as its repo, adds a slice. A branch or folder that is already there is refused (exit 2).

| Input | Type | Required | Meaning |
|---|---|---|---|
| `from` | string | no | the commit or branch to start from (default: the default branch as fetched) |
| `name` | string | yes | the batch's branch name |
| `no_fetch` | boolean | no | do not fetch the remote first |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `request_key` | string | no | a new name of your own for this one call (a UUID, say; no secret): when its answer was lost, the same call with the same key runs nothing again and gives the first one's run or answer |

Result: `run`, [a run](#a-run).

## batch.add

`jst batch add SLICE`, in the batch's checkout (repo), clean: the slice's first add squashes it into one commit (never a rebase) with its Card lines and `Batch-member: SLICE@TIP`; an add after review fixes applies only its new commits, as `Batch: update SLICE`. Local git only, but it runs the commit hooks and waits for the batch's lock, so it is a run: it answers with the run's id at once; one add of a batch runs at a time (busy). Once it ended, runs.status gives `batch_add`: its outcome, `added`, `nothing to add` (the batch holds the slice at its tip), `conflict` (a first add stopped at a conflict: the checkout is mid-squash, conflict names the files still unmerged and what to run), `not added` (exit 1: a slice touching land.alone paths, a rewritten slice, nothing of its own, a re-add's conflict, which changes nothing, or git refused), `refused` (exit 2: not a batch, uncommitted work, no such branch, closes_all with no bound card, or whose bound cards are not taken, a slice of several commits without subject) or `unexpected` (exit 5). `bound_cards` are the slice's bound cards the command took for the member commit.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `binding_defaults` | boolean | no | whether the cards the slice is bound to are taken (default: the project's cards.binding_defaults) |
| `closes_all` | boolean | no | write the cards the slice is bound to as (closes): the batch finishes them (`--closes`) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `request_key` | string | no | a new name of your own for this one call (a UUID, say; no secret): when its answer was lost, the same call with the same key runs nothing again and gives the first one's run or answer |
| `slice` | string | yes | the slice's branch |
| `subject` | string, at most 200 characters | no | the first add's subject, one line; needed unless the slice has one commit of its own (never recorded in the journal) |

Result: `run`, [a run](#a-run).

## batch.show

`jst batch show [NAME] --json`: the batch NAME (default: the checkout's branch) over the default branch as it is here: commits ahead and behind, each member at the tip the batch holds and how many newer commits its branch has, the cards its commits name (closes marked), its commits, and its open pull request (best effort: the host is asked; pull_request_note says why it is not known). A branch with no `Batch: NAME` commit is refused (exit 2).

| Input | Type | Required | Meaning |
|---|---|---|---|
| `name` | string | no | the batch's branch (default: the checkout's) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |

Result: [a command's result](#a-commands-result).

## batch.blame

`jst batch blame CHECK [NAME] --json`: the members of batch NAME (default: the checkout's branch) whose own diff touches a path of the sets `test.checks` maps CHECK to: report gives `check`, `batch` and `members`, each with its `branch`, `tip` and `sets` (`set`, `paths`). Its outcome is `named`, `none` (exit 3: no member touches those sets, `members` empty; the failure lies in how the members meet, or on the default branch), `failed` (exit 1: git refused, a member's tip is not in this clone, say, so nothing is known), `refused` (exit 2: a check `test.checks` does not map, no such branch, not a batch) or `unexpected` (exit 5). Reads local git only.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `check` | string, at most 200 characters | yes | the CI check that failed, as the host names it (a key of test.checks) |
| `name` | string | no | the batch's branch (default: the checkout's) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |

Result: [a command's result](#a-commands-result).

## land.status

`jst land status`: where this branch and its change request stand on the host, with the change's `head` commit.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `change` | integer, 1 to 2147483647 | no | the change request's number (default: the one open from this branch) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |

Result: [a command's result](#a-commands-result).

## land.plan

`jst land --plan`: what land.run would do with these arguments (push, open, wait, merge or stop for a person), printed and stopped before any push. `bound_cards` are the cards of the branch's binding the plan writes into the description.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `binding_defaults` | boolean | no | without cards, whether those the branch is bound to are taken (default: the project's cards.binding_defaults); cards go before it |
| `body` | string, at most 65536 characters | no | its description (default: one from the branch's commits) |
| `cards` | list of string, at most 16 | no | the cards the change is for |
| `change` | integer, 1 to 2147483647 | no | an existing open change request from this branch |
| `closes` | list of string, at most 16 | no | the cards, among cards (else those the branch is bound to), the change finishes (not with closes_all) |
| `closes_all` | boolean | no | the change finishes every card: cards, else those the branch is bound to (not with closes) |
| `prepare` | boolean | no | stop ready for a person, whatever land.autonomy says |
| `reason` | string, at most 500 characters | no | why the change is no card's work (with cards [none]) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `timeout` | integer, 1 to 21600 | no | seconds to wait for the checks (default github.wait.timeout_seconds, else 1800) |
| `title` | string, at most 200 characters | no | the new change request's title |

Result: [a command's result](#a-commands-result), with `bound_cards`, the cards taken from the branch's binding: absent when the command printed no `bound cards:` line, `[]` when it said none.

## land.run

Start `jst land` as a run: push the branch, open the change request, wait for its required checks, and merge only when the project's policy lets the agent (land.autonomy, no land.human_paths touched); otherwise it stops at `jst land: ready for a person`, which is where an agent stops, with the `head SHA` line a person approves land.confirm at. Answers with the run's id at once; runs.status gives the `jst land: STATE` line and `bound_cards`, the cards taken from the branch's binding.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `binding_defaults` | boolean | no | without cards, whether those the branch is bound to are taken (default: the project's cards.binding_defaults); cards go before it |
| `body` | string, at most 65536 characters | no | its description (default: one from the branch's commits) |
| `cards` | list of string, at most 16 | no | the cards the change is for |
| `change` | integer, 1 to 2147483647 | no | an existing open change request from this branch |
| `closes` | list of string, at most 16 | no | the cards, among cards (else those the branch is bound to), the change finishes (not with closes_all) |
| `closes_all` | boolean | no | the change finishes every card: cards, else those the branch is bound to (not with closes) |
| `prepare` | boolean | no | stop ready for a person, whatever land.autonomy says |
| `reason` | string, at most 500 characters | no | why the change is no card's work (with cards [none]) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `request_key` | string | no | a new name of your own for this one call (a UUID, say; no secret): when its answer was lost, the same call with the same key runs nothing again and gives the first one's run or answer |
| `timeout` | integer, 1 to 21600 | no | seconds to wait for the checks (default github.wait.timeout_seconds, else 1800) |
| `title` | string, at most 200 characters | no | the new change request's title |

Result: `run`, [a run](#a-run).

## land.confirm

MERGES THE CHANGE REQUEST ON THE HOST. This is `jst land --confirm`: the merge a person makes for a change that stopped ready for a person (land.human_paths, land.autonomy). Call it only after a person approved merging this change at this head: show them the change number and the head commit that land.run's hand-over (`head SHA`) or land.status (`head    SHA`) reported. The client's approval stands for the number typed at a terminal. jackstay refuses a server started under a test, a review, a landing or a batch (inside_run), and unless the change is open at exactly that head and this branch is at it (it never pushes), judges the policy and checks again, merges at that head and deletes the remote branch. Answers with a run id at once; runs.status gives the `jst land: STATE` line. It runs inside this server: closing the connection stops it.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `change` | integer, 1 to 2147483647 | yes | the number of the change request the person approved merging |
| `head` | string | yes | the full commit id of the head the person approved |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |
| `request_key` | string | no | a new name of your own for this one call (a UUID, say; no secret): when its answer was lost, the same call with the same key runs nothing again and gives the first one's run or answer |
| `timeout` | integer, 1 to 21600 | no | seconds to wait for the checks (default github.wait.timeout_seconds, else 1800) |

Result: `run`, [a run](#a-run).

## runs.status

A run's state (running, ended, lost), its last output lines and, once it ended, its exit status, outcome and the outcome line its command ended with. running: its kind's lock is held for it; lost: no end was recorded and the lock is no longer held for it.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `id` | string, at most 64 characters | yes | the run's id |
| `lines` | integer, 0 to 200 | no | how many of its last lines (default 40) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |

Result: `run`, [a run](#a-run).

## runs.list

The project's recent runs, newest first, without their lines.

| Input | Type | Required | Meaning |
|---|---|---|---|
| `limit` | integer, 1 to 50 | no | how many (default 20) |
| `repo` | string, at most 4096 characters | no | the checkout's absolute path (default: the server's --repo, else its working folder) |

Result: `runs`, a list of [runs](#a-run), newest first.

## A command's result

| Field | Meaning |
|---|---|
| `command` | the jst command that ran |
| `exit_status` | its exit status, as the CLI documents it |
| `outcome` | the exit status as a word (`exit N` for one that is not the command's own) |
| `report` | its --json report |
| `stderr` | the end of its standard error |
| `stdout` | the end of its standard output (when it is no report) |
| `truncated` | some output was left out |

## A run

A long operation answers at once with its run. Read it with `runs.status` until `state` is not
`running`. A run is kept in `~/.jackstay/PROJECT/mcp-runs/` (under `JACKSTAY_HOME` when set): the
newest 50 of a project, for 7 days; a running one is never removed.

| Field | Meaning |
|---|---|
| `id` | the run's id, for `runs.status` |
| `operation`, `command` | the operation and the jst command it runs |
| `worktree` | the checkout it runs in |
| `state` | `running`; `ended`; `lost`: no end was recorded and its lock is no longer held for it |
| `started`, `ended` | when, in UTC |
| `exit_status` | the command's exit status, once ended |
| `outcome_line` | the line the command ended with (`jst test: outcome=…`, `jst land: STATE`), once not running |
| `outcome` | that line's outcome word, or the exit status as a word |
| `lines` | the last lines of its output (`runs.status`'s `lines`, default 40) |
| `log` | the file its whole output is in |
| `start` | a `branch.start` or `batch.new` run's `branch`, `worktree` (its absolute path), `cards` (the cards it is bound to; empty: none) and `held` (the other branches that hold a card asked for, each as `card`, `branch` and `worktree`; empty: none found), once it ended with exit status 0. After a `branch.start` refused for a held card (exit status 3) only `held` and an empty `cards`: nothing was made |
| `bound_cards` | the cards an ended `land.run` or `batch.add` said it takes from the branch's binding, as its last `bound cards:` line says; for a landing that opened or found a change request, those its description holds. Absent when the command printed no such line (an unbound branch, or a stop before the plan), `[]` when it said none |
| `batch_add` | a `batch.add` run's `outcome` (`added`, `nothing to add`, `conflict`, `not added`, `refused`, `unexpected`), once it ended; on a `conflict`, `conflict`: the `files` still unmerged in the mid-squash checkout and `next`, what to run |

## Error codes

| Code | Given when |
|---|---|
| `invalid_argument` | an argument is not the operation's, is missing, has the wrong type, or would read as a flag |
| `unknown_operation` | no operation of that name |
| `not_a_checkout` | the repository is not an absolute path to a folder in a git checkout with a `jackstay.json` inside it |
| `invalid_settings` | the checkout's `jackstay.json` cannot be used; the message says why, as `jst check` does. The file is read at each call: once it is repaired, the next call works |
| `unknown_scope` | the scope is not one of the project's (`test.list`), nor `changed` (nor `uncovered`, for `test.run`) |
| `run_not_found` | no run of that id in the project's runs (removed past the newest 50 or 7 days, or never made) |
| `busy` | a run of the same kind runs in this worktree (the same scope, task, change, branch to start or batch to add to; any landing), or the server runs 8, or other calls with a `request_key` took 10 seconds to start. Not the outcome `busy`, which is a command's exit 4: it ran, and a lock it needs was not free in time |
| `timeout` | an operation that answers in the call did not end within 50 seconds; its command was stopped |
| `inside_run` | `land.confirm` was called on a server started under `jst test`, `jst review`, `jst land` or `jst batch`, or where that cannot be told; nothing was merged |
| `failed` | the command could not start, or the run store cannot be written or read |
| `request_key_reused` | the `request_key` was used for a call that asked something else: another operation, other arguments or another checkout |
| `request_in_progress` | the first call with this `request_key` is still under way; nothing was started now. The same call gives its answer once it ended |
| `outcome_unknown` | the first call with this `request_key` began, and its server died before it recorded the answer: the change may have been made whole, in part or not at all. Nothing was started now |
