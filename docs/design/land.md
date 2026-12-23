# `jst land`: a thin landing behind a small hosting adapter; where tests run

Status: for 0.6.0; sections 1 to 7 are built, except the CI workflow adopt writes for section 7.4.
The input-hash cache of section 7.3 is built in 0.6.2. It follows
[W-090](../decisions/W-090-the-shape-of-0-6-0.md#landing) (one forge-neutral `jst land`, hosting adapters, two autonomy
modes chosen explicitly) and [W-092](../decisions/W-092-thin-land-and-where-tests-run.md) (the
landing stays thin; where tests run is the project's declared split between local and CI) and
[W-096](../decisions/W-096-clear-limits-and-the-task-graph.md#task-graph) (scopes as a task graph; the cache by their
inputs comes later). It keeps
[W-047](../decisions/W-047-release-redesign-fixed-settings-no-one-off-imports.md) (`jackstay.json`
changes alone and is a person's to merge) and
[W-019](../decisions/W-019-repeated-findings-mean-redesign.md) (a landing never switches, pulls or
rebases this checkout).

## What it is, and what it is not

`jst land` pushes the branch, opens the change request, waits for the checks the host's branch
rules require, and merges with the head that was checked. CI is the gate: what CI runs is what
blocks a merge. Tests that CI cannot run are run locally, as the project declares (section 7).

Not in it: a local gate on the tree's rules, landing-evidence records and a reconcile after the
merge, carrying a review across base merges, publishing jackstay's statuses to the host, provenance
as a landing condition (provenance stays in release and install), and jackstay's own merge queue.
The agent never puts a change in the host's native merge queue: the queue merges later, on a base
jackstay has not judged, which is an auto-merge. A person queues it (section 3.3).

`jst gh pr-land`, the other `jst gh` commands and the unreleased `jst queue` are removed in 0.6.0,
with no aliases (section 6).

## 1. The `land` section of `jackstay.json`

It needs `jackstay_schema: 3`. `jst adopt` writes it in full, so a project's behaviour is read in
its file.

```json
"land": {
  "host": "github",
  "autonomy": "merge-when-green",
  "method": "squash",
  "checks": [],
  "human_paths": []
}
```

| key | values | default | meaning |
|---|---|---|---|
| `host` | `github` (0.6.0) | the push remote's host | the adapter; its connection stays in `github` (`account`, `remote`, `repository`, `wait`) |
| `autonomy` | `merge-when-green`, `prepare` | none: adopt asks | the agent merges when the required checks pass, except for human paths; or it stops before every merge |
| `method` | `squash`, `merge`, `rebase` | `squash` | the merge method asked of the host |
| `checks` | list of names | `[]` | checks required in addition to the base's branch rules (section 4); never fewer |
| `human_paths` | names of `paths.sets` (schema 6; a glob list below 6) | `[]`; adopt writes `["human"]` with the set `human: [".claude/settings.json"]` | paths only a person lands; `jackstay.json` and workflows are ordinary paths unless listed |
| `alone` | names of `paths.sets` (schema 6) | `[]` | sets whose paths land by themselves: a batch whose own diff touches one is refused (step 2) |
| `changed_pass` | boolean | on when the base's `test` has `selection` or a `changed` scope | a merge needs a local `jst test changed` pass for the exact head and merge base, and the base's tip where a scope reads `{base}` (section 3.4) |

`autonomy` and `checks` are always read from the base's file, never the change's, so a branch
cannot keep a permission the base has withdrawn. `--prepare` lowers autonomy for one run. Nothing lets the agent merge in a `prepare` project; a
person may (section 3.3). A project without a `land` section has no policy: `jst land` refuses and
names `jst adopt`.

## 2. The hosting adapter

```go
type Host interface {
    Name() string
    DefaultBranch(ctx context.Context) (string, error)
    Change(ctx context.Context, ref ChangeRef) (Change, bool, error) // by number, or the open one from a head branch
    OpenChanges(ctx context.Context, head string) ([]Change, error)
    Open(ctx context.Context, request NewChange) (Change, error)
    Checks(ctx context.Context, change Change) ([]Check, error)        // head and test merge
    Rules(ctx context.Context, branch string) (Rules, error)
    BranchTip(ctx context.Context, branch string) (string, error)     // the base's tip, for the recheck
    UpdateBranch(ctx context.Context, change Change, expectedHead string) error // merges the base in
    Merge(ctx context.Context, change Change, request MergeRequest) (Merged, error) // method, head, message
    Enqueue(ctx context.Context, change Change, expectedHead string) error     // native queue, a person's
}
```

`Rules` gives the required checks (name, and the app that must report one where the host says),
whether the base must be up to date, whether a merge queue is required, and the methods allowed,
each with whether it could be read. An operation a host lacks returns `ErrUnsupported`, and
`jst land` says which one and stops; it never falls back silently. The code in `internal/gh` and
`internal/githubapi` that does this today becomes the GitHub adapter.

| operation | GitHub | GitLab | Bitbucket Cloud |
|---|---|---|---|
| change, open | pull request | merge request | pull request |
| checks | check runs and commit statuses on the head and the test merge | pipelines and commit statuses | build statuses |
| rules | rulesets and branch protection | protected branches, "pipelines must succeed" | branch restrictions, merge checks |
| update branch | `update-branch` with `expected_head_sha` | none that merges: unsupported | none: unsupported |
| merge, expected head | merge with `sha` | accept with `sha` | merge; no expected head: unsupported in `merge-when-green` |
| native queue | merge queue (`enqueuePullRequest`) | merge trains | none |

GitHub ships in 0.6.0; the GitLab and Bitbucket columns show the interface fits, not their design.

## 3. `jst land`

```
jst land [--change N|URL] [--title T] [--body-file F] [--card ID]... [--closes [ID]]... [--reason TEXT]
         [--binding-defaults | --no-binding-defaults] [--prepare | --confirm] [--plan]
         [--timeout S] [--interval S] [--lines N]
jst land status [--change N|URL]
jst land find (--head BRANCH | --search TEXT) [--repo URL] [--state STATE] [--wait S]
```

The plan is printed first; `--plan` stops there. The steps are `pr-land`'s, kept with its safety
checks.

### 3.1 Steps

1. **Push and open.** The work tree is clean and not on the base; this checkout's branch has
   nothing the head lacks. New commits are pushed (every push destination verified); a change is
   opened when none is, with `--title` and the card line. A draft is not merged. After a push to
   an open change, the host is read until it shows the pushed head: its head before the push is
   not a move yet, any other head is. From then on the landing is bound to one head (the pushed
   one, else the one read when the change was selected); only its own update of the branch
   (step 4: the merge of that head with the base it was asked against) moves it, and after `--confirm` it is judged
   again at the head the person was shown.
2. **Policy.** The paths the change touches (merge base to head; a moved submodule counts
   whatever `diff.ignoreSubmodules` or `.gitmodules` says; every git call of a landing ignores
   `git replace` refs, so the commits judged are those the host merges), against `human_paths` read from
   the base's file and from the change's, so a change that adds or
   edits the `land` section is judged by both. Any match makes the change a person's (section
   3.3). The decision is bound to that base and head. A batch (a commit in base..head carries a
   `Batch-member:` line) whose diff touches a path of a set `alone` names, from either file, is
   refused, naming the set and the paths. Globs are matched by `config.PathMatches`, the matcher
   `test.selection` and the guard's path exceptions share, in any case here
   (`config.PathMatchesAnyCase`): on a file system that folds case `.GitHub/x` is `.github/x`, and
   the policy judges more, never less.
3. **Checks.** Wait for the required checks, judged by section 4.
4. **Freshness.** When the base's rules require the branch to be up to date and it is behind,
   update it on the host and go back to step 2.
5. **Recheck.** After the local checks of the description (below), read the rules and the checks
   afresh, the base's tip on the host, and last the change. A moved head, base, test merge or
   description, a retarget, changed rules, or a required check no longer passing stops with
   `moved`; the next run starts at step 2. Every read of the change is bound to the base the plan
   named.
6. **Merge.** Ask the host to merge with the head and the description from step 5 as the merge
   commit's message; with `--confirm` on a base that requires a queue, enqueue it instead. A lost
   answer is settled by reading the change, never by a second request.

The description is the merge commit's message, and a check read by commit cannot vouch for one
version of it. So where the base's file has `cards` with `unit` `pr`, `jst land` judges the Card
line of the exact description it sends, and where it has `changes`, the changelog rule (D1), on the
in-memory merge of the head with the judged base (pr-land's safety check, kept): at the opening and
before the recheck. A base whose Card line is in the description refuses `method: rebase`, which
lands no description.
7. **Clean up.** Delete the remote branch only under today's lease and checks (merged at that head,
   no other open change on it, push destinations verified). `jst tidy` removes the local branch.

Without `--card` and `--body-file`, a new change's description comes from the branch's commits,
one path for one commit or several: the prose (one commit's body, or the list of the commits'
subjects) with its metadata lines taken out, then one block read from the commits' whole messages,
never from the prose: every line that says what a commit reverts (`This reverts commit H`,
`Reverts OWNER/REPO#N`), the newest `Changes:` line, the union of their Card lines (one line
naming every card any of them names, `ID (closes)` where any closes it; a `Card: none (…)` line
only when none names a card) and every `Batch-member:` line. Metadata lines are read at the first
column wherever a message holds them, its subject line included; an indented line is prose. With `--card` and no `--body-file`, the description is those revert lines, the given Card
line and the `Batch-member:` lines. Whatever its source, a description that lacks a card, a
`(closes)` or a `Batch-member:` line one of the branch's commits gives is refused with the lines
to paste (`card-line-incomplete`, [implementation.md](implementation.md) section 4.1), unless the
base has landed it since that commit left it. `--closes` writes the `--card` cards `ID (closes)`, `--closes ID` (repeatable) only that
one; each card's file in the merge must then say `done` or `verified` (`card-closes-open`).
Without `--card`, the cards the branch is bound to (written by
`jst start --card` or `jst cards assign`, [implementation.md](implementation.md) section 8.5) stand in for it: their line
is read first in the union of the commits' lines, so a card or a `(closes)` a commit gives is kept
(on an open change, the union replaces its Card line), and with `--body-file` it is added as
`--card`'s is. Without `--closes`, an open change or a `--body-file` keeps its description, so a
second call after a pending wait does not undo a `(closes)` the first one wrote. `--closes` with no
`--card` and no binding, or naming a card that is not among them, is invalid. So is a bound card
whose ID the base's `cards.id` does not match: the union would drop it, and a closure with it.

Whether the bound cards stand in is decided after the plan's fetch of the base: `--card` leaves them
out, then `--binding-defaults` or `--no-binding-defaults` says, then `cards.binding_defaults` of the
card policy ([implementation.md](implementation.md) section 8.5), read once for the call. When
`cards.branch` is the base, its copy on the remote just fetched is read, not an older one on another
remote (the local branch where that is ahead); when it is another branch, it is read as last fetched. A base with no `cards` section takes none,
nor does one whose `cards.unit` is `commit`, where the lines are the commits'. With the bound cards
left out for any of these, `--closes` without `--card` is invalid. A binding or a policy that cannot
be read is invalid only for a call that would take the bound cards.

`bound cards: ID, ID (policy at COMMIT)`, or `bound cards: none (…)`, names the cards this call takes
from the binding into the description. It is said when the base has a `cards` section and the branch
is bound or one of the two flags was given: after the plan, and again as the last line of standard
output when a change request is open, however the call ends, so that the end of a long run's log
holds it. The last line names only the cards the change request's description then holds as asked:
none after an update the host refused, or where a request someone else opened meanwhile lacks them
(the landing goes on). No line is said when the policy cannot be read and the call takes no bound card
anyway: there is no commit to name. It is never on standard error, whose last line stays `jst land: STATE`. A program reads
from it that cards came from a binding, one inherited from a deleted branch of the name included.

Where the base asks for a Card line, it is judged like one given by a flag, and the change is
refused only when neither the flags nor the commits give one.

`--card` on a change that is open already replaces the `Card:` lines of its description with the
new one, judged as at the opening, before anything is pushed; the description is then judged again
before the merge like any other.

### 3.2 Exit status and the last line

`jst land` ends with `jst land: STATE` on stderr, so `status` output stays clean. Only `landed`
exits 0 with the change merged, so `jst land && jst tidy …` never runs on an unmerged change.

| state | exit | when |
|---|---|---|
| `landed` | 0 | merged; with `--confirm` on a base with a queue, merged by the queue within the wait |
| `ready for a person` | 6 | `prepare`, `--prepare`, a human path, a base that requires a merge queue, a base that requires no check or whose rules cannot be read |
| `planned` | 0 | `--plan` |
| `refused` | 1 | a required check failed or was cancelled; a draft; a conflict; an unsupported operation |
| `invalid` | 2 | usage, configuration, no account |
| `pending` | 3 | checks or the queue still pending at the deadline |
| `moved` | 4 | head, base, test merge or description moved, or the change was retargeted |
| `unexpected` | 5 | a host answer jackstay does not expect |

### 3.3 Who may merge

The agent merges only in `merge-when-green`, only a change that touches no human path, and only on
a base that does not require the host's merge queue (a queued change merges later, without
jackstay's policy: no auto-merge). For any other change `jst land` stops ready for a person, who
either merges or queues it on the host's page or runs `jst land --confirm` at a terminal and types
the change's number. A person's change still goes through steps 1 to 5 before the stop, so it is
handed over with its checks passed and its description judged (a failing one is refused, not
handed over); `--confirm` always asks for the number, repeats steps 2 to 5
after it is typed, then merges (or queues). `--confirm` is refused without a terminal and with
`--prepare`. `jst mcp`'s `land.confirm` is the same step run inside the server, with the number a
person approved in the MCP client in place of the number typed
([W-153](../decisions/W-153-mcp-server.md)), bound to the head the person saw (the `head` line of
the hand-over and of `jst land status`). It takes its own path, which changes nothing before the
merge: another head, commits not pushed, or a branch behind a base that must be up to date are
refused (no push, no branch update, no description rewritten), the policy and the required checks
are judged at that head, and the merge names it as the expected head. It is offered to every client, and the client decides
who may call it.

Both are refused, before the host is asked anything, in a process started under `jst test`,
`jst review`, `jst land` or `jst batch`: those run the project's own code or a reviewer, and neither
is a person. `jst` looks at its ancestors when the merge is asked for: their ids and starts in the
kernel's process table, and their command lines, which a child cannot change. The variable a run
sets (`JACKSTAY_RUN_ID`) is enough to refuse too. When this cannot be read the merge is refused, and the
host's page is left to the person. `land.confirm` answers with the code `inside_run`, `--confirm`
with exit 1. A server or a terminal under `jst bg` is not refused.

This is no security boundary. A process that detached and lost its ancestry is not recognised, nor
is a git hook of a merge `land.confirm` itself makes, which runs under `jst mcp`; and code outside the agent sandbox that has the user's host login can merge through the host's API
without jackstay. What closes that is a rule on the host (a required review by a person), or running
the tests without the login.

Three things keep that true for an agent:
- **`jst lint pr`** judges a pull request by the base's file and checks that a changed
  `jackstay.json` is usable. Adopt writes the workflow that runs it for every project with a `land`
  section, also one without `cards` or `changes`. Doctor reports that workflow missing, or base
  rules that require no `card-line` check; that it is enforced, a person confirms in the host's
  branch rules (section 5).
- **`jst land`** reads human paths from the base and the change (step 2), and autonomy from the
  base only. A change that introduces the first `land` section cannot authorise its own merge: the
  base it lands on has no policy yet, so it is a person's.
- **The guard** refuses `gh pr merge` and `glab mr merge`, naming `jst land`. The rule is on in
  every project the 0.6.0 guard runs in, whether or not a `land` section exists, so the first policy
  cannot be merged that way either. It is configurable like every guard rule
  ([W-055](../decisions/W-055-every-guard-rule-configurable-now.md)).

The guard is against accidents ([W-017](../decisions/W-017-review-fixes-and-threat-model.md)): an
agent calling the host's API directly is outside it.

### 3.4 A local pass for the head and base

The host's checks say nothing of the scopes that run only on a person's machine, so a commit pushed
after a `jst test changed` could land untested. Where `land.changed_pass` is on (read from the
base's file; unset, on when its `test` section has `selection` or a `changed` scope, where
`jst test changed` is how a change is tested before a pull request), a merge by the agent or with
`--confirm` needs a record in the run log (implementation.md section 9.5) that:

- is the last line of a whole run of the project (a `run` outside any gate, or a `gate`), not
  nested in another run;
- asked for a whole `changed` (`asked`: no `--base`, range or test names, which narrow it to part
  of the change; a split run's `scope` is `changed` either way, so it alone never counts), or ran
  `gate`, the stricter scope;
- ended `passed`, `reused` or `left-to-ci`;
- began with a clean tree (`clean`) at exactly the change's head (`head`), and ended on one
  (`clean_at_end`: still at that head, `git status --porcelain` empty);
- knew the default branch at a commit with the same merge base with the head (`merge_base`) as
  the commit the change merges onto has; where a step or scope of the head's `test` section holds
  `{base}`, at that very commit (`base`).

`jst test changed` selects by the paths from the merge base to the head (`base...HEAD`), so with
the same head and merge base the selection and the tested tree are those of what is merged: the
base's tip moving on alone changes neither, and a rerun for it would repeat a test of the same
commit. A command given the base by name (`{base}`) can read the tip, a two-dot diff or a
linter's new-from-revision, so a test section that has one keeps the exact tip; one that cannot be
read is taken to have one. A command that reads the default branch without the `{base}` word (a
hard-coded `origin/main`, say) is not seen: such a project writes `{base}` there, or sets
`land.changed_pass` to what it needs. Merging what moved the tip is CI's to test, on the merge.

It is looked for before the push (at the local head and the fetched base) and again in the local
checks before the recheck (at the head and base the merge is bound to). Any other pass at the head
is refused as "base moved, rerun jst test changed", never re-checked silently. Every refusal names
what it looked for. A hand-over to a person needs no pass, so the check before the push is skipped for a change that
touches a human path.
Nothing is stored for it and nothing is posted to the host: no token, no status, no ordering of a
push before a post.

## 4. Required checks

- **Required** (by the base's rules, plus any listed in `checks`): each must pass or be skipped on
  the commit the host judges: the test merge once it has results, else the head (as
  `withMergeCommitRows` does today). Pending and not yet registered are waited for; a failure or a
  cancellation stops.
- **Not required**: never waited for, never blocking; a failure is reported. This changes 0.5.11,
  where any failing check stopped `pr-land`.
- **Superseded** ([#13](https://github.com/zima-oss/jackstay/issues/13)): a cancelled run with a
  newer run of the same workflow, commit, event and change is judged by the newer run's own job of
  the same name. While that job has no result it is pending; a newer run that finished without it
  leaves the check cancelled. A run's overall conclusion never decides a check.
- **Rules unread** (a plan or permission refuses them): which checks are required cannot be known.
  With `checks` listed, those are required and every other check is reported only. With none
  listed, `jst land` waits for the checks to settle, reports them, and stops ready for a person
  (exit 6), saying the rules could not be read. It never turns an optional check into a blocker.
- **Rules read and requiring none**, `checks` empty: CI is not a gate for this base, so
  `merge-when-green` stops ready for a person, saying so in the plan; doctor reports it as an
  error. This is the GitHub default for a new repository. The checks that do register are waited
  for and reported; when none registers within 120 seconds there is nothing to wait for, and it
  stops ready for a person then rather than at the deadline.

## 5. Adopt, setup and doctor

`jst adopt` asks one question, recommended answer first: "The agent merges when the required
checks pass; the paths `land.human_paths` lists need a person (recommended)" or "The agent
prepares; a person merges." Without a terminal, `--apply` needs `--autonomy` or an existing
`land.autonomy`. `jst setup` asks the same once per machine and keeps it as the answer adopt offers
first; the project's file decides.

The upgrade from 0.5.x is two pull requests, planned by adopt: the pin with the workflows that
download 0.6.0 (schema 2), then schema 3 with the `land` section. 0.6.0 reads schema 2 without a
`land` section. Whether the upgrade is due is read from the project's file, and a schema-3 key
waits for the second step. The first step is done when adopt's plan writes no workflow, and, when the project keeps any workflow adopt does not manage, a person has confirmed
with the exception `upgrade:workflows` that none still downloads an older jackstay, directly or
through a script or an action; until then the plan, the apply and doctor name the blocker.

`jst doctor` reports: the `land` section valid; a note when `human_paths` does not list
`.claude/settings.json` (adopt's plan notes it too); the account connects; the rules readable, with the
checks they require (none: a note); a missing lint workflow (`.github/workflows/card-line.yml` in
the checkout; adopt writes it) and readable rules that require no check named `card-line`, both
problems; whether `jst lint pr` is enforced is the person's to confirm, in one standing note, since jackstay
does not verify that a required check runs `jst lint pr` on the base and fails with it (and pull
requests from forks skip the adopted job); `method` allowed; a required queue; `gh pr merge` refused by the guard. From section 7, for any
project with a scope whose `ci` names a system, with or without a `land` section: a system whose
`jst test ci (SYSTEM)` job the rules do not require.

## 6. What is removed

| 0.5.x | 0.6.0 |
|---|---|
| `jst gh pr-land` | `jst land` (`--pr` is `--change`, `--dry-run` is `--plan`, `--no-merge` is `--prepare`) |
| `jst gh pr-status`, `pr-find` | `jst land status`, `jst land find` |
| `jst gh ci-wait`, `ci-status`, `run-wait` | `jst checks wait`, `jst checks status`, `jst checks run-wait` (same flags) |
| `jst queue …`, the `queue` key (never released) | removed; the host's queue through `jst land` |
| `jst receipts attest-ci`, `verify-ci` (never released) | removed; provenance stays in release and install |

A removed command is unknown: the error names its replacement and runs nothing. The upgrade page
lists them and the change of section 4.

The AGENTS block: the `github`, `queue` and `ci-evidence` items go; a `land` item comes, its text
following `land.autonomy` ("`jst land` … stops at `jst land: ready for a person` for the paths
`land.human_paths` lists: say so and stop; never merge on the host, never run `--confirm`"); the
`checks` item names `jst checks wait`/`status`/`run-wait`.

## 7. Where tests run: one graph of scopes

A run of `jst test` runs each scope at most once, after the scopes it depends on. The project
declares which scopes CI runs and on which systems; CI is the gate for those, and a person's
machine runs the rest. This follows [W-096](../decisions/W-096-clear-limits-and-the-task-graph.md#task-graph): a
task graph on the model of monorepo task runners, with simple behaviour and written limits. It
replaces the ordered lists of `steps` (section 7.7). The cache by input hash that W-096 also names
came in 0.6.2 (section 7.3); 0.6.0 removed `--resume`, the gate's step marks and bars (section
7.7), so before the cache a gate ran every node each time.

**Prior art.** Nx runs a target after the targets named in its `dependsOn` and hashes a task from
its `inputs`, its command, the runtime and the hashes of what it depends on
([run tasks](https://nx.dev/docs/features/run-tasks),
[inputs](https://nx.dev/docs/reference/inputs),
[cache task results](https://nx.dev/docs/features/cache-task-results)). Turborepo builds a task
graph from `dependsOn` and keys each task by its `inputs`, its `env`, a global hash and the hashes
of its dependencies, replaying the logs on a hit
([configuring tasks](https://turborepo.dev/docs/crafting-your-repository/configuring-tasks),
[caching](https://turborepo.dev/docs/crafting-your-repository/caching)). Bazel keys an action by its
command line, the digests of its inputs, its environment and its platform
([remote caching](https://bazel.build/remote/caching)). jackstay 0.6.0 takes the graph; the key is
of 0.6.2 (section 7.3). Both leave out what a test runner does not need: outputs, named inputs, parallel runs and a remote
store.

### 7.1 The keys of a scope

| key | value | default | meaning |
|---|---|---|---|
| `deps` | scope or step names | `[]` | what must pass first, in the order given |
| `ci` | systems | `[]`: not in CI | the systems whose CI job runs this scope (section 7.4) |
| `systems` | systems | any | the systems the scope runs on at all |
| `kind` | `test`, `check` or `setup` | undeclared | a scope with `run`: `test` must count tests to pass, `check` and `setup` pass on exit 0 (below) |

A system is Go's name for it: `darwin`, `linux`. The four keys need `"jackstay_schema": 3`
([W-090](../decisions/W-090-the-shape-of-0-6-0.md#compatibility)). The cache's keys of a scope,
`cache` and `toolchain` (section 7.3), come with 0.6.2; `inputs`, `exclude`, `refs`,
`merge_bases` and the kind `setup` with 0.7.0. Those 0.7.0 keys, like a scope's or step's
`env_unset`, `umask` and `run_tmpdir`, a scope's `focus` and `{files}` in its `run`, need
`"jackstay_schema": 4` ([W-136](../decisions/W-136-schema-4.md)).

```json
"scopes": {
  "x-build": {"run": ["just", "build"], "judge": "exit", "kind": "check"},
  "x-go":    {"run": ["just", "go"], "deps": ["x-build"], "ci": ["linux"]},
  "x-docs":  {"run": ["just", "docs"], "judge": "exit", "kind": "check", "ci": ["linux"]},
  "x-ios":   {"run": ["just", "ios"], "deps": ["x-build"], "systems": ["darwin"]},
  "gate":    {"deps": ["x-docs", "x-go", "x-ios"]}
}
```

**A scope with no `run`** (a composite, such as `gate`) carries only its `deps`, with `ci`,
`systems` and `when`. It runs nothing and checks nothing of its own: `requires` and every other run
setting (`judge`, `timeout`, `lock_wait`, `lock`, `env`) belong to scopes with
`run`. It passes when every dep eligible on this system (section 7.2) passed, and at least one
did; a dep that ended `exited-0` makes it `exited-0`, not a pass.

**Step kinds** ([W-107](../decisions/W-107-trash-and-step-kinds.md#step-kinds), after Bazel's test and build targets and Nx's targets). A scope with `run`
may say `kind`:

- `test`: it must count tests to pass, so its judge cannot be `exit` (`jst check` refuses it).
- `check` (a linter, an audit, a build): it passes on exit 0. Its judge can only be `exit`; its
  node is `passed`, with no receipt: there is no count to record.
- `setup` (an install, a package restore): judged as a `check`, and kept out of the cache in a way
  of its own (section 7.3). It takes none of the cache's keys (`cache`, `inputs`, `exclude`,
  `refs`, `merge_bases`, `toolchain`).

A scope that does not say `kind` and counts no tests ends `exited-0`, not a pass, as before. So a
gate passes when every `test` scope passed and every `check` scope exited 0. `kind` needs schema 3.

**`steps` is read as `deps`.** A scope's `steps` list is its `deps` in the same order, in schema 2
and 3, so a schema-2 project keeps working unchanged; a scope with both is an error in
`jackstay.json`. A name in the `steps` section is a node of the graph like a scope. A list of steps
with no deps between its members runs in its declared order and stops at the first failure, as in
0.5.x; what changes is that a step two lists share runs once, and that `--resume`, its marks and
bars, and the `resume` key are gone (section 7.7). A schema-2 list's own `requires` keep
one meaning: when the list is in the run's graph, they run once, before any node of the run
starts, and gate the whole run (one that fails makes the run `not-started`, 2, with nothing run);
a run whose graph does not contain the list does not run them. In schema 3 a composite's `requires` are refused (below).

`jst check` refuses an unknown name in `deps`, a cycle (naming it), `steps` and `deps` together,
`ci: [S]` on a scope that is not S-eligible (section 7.2; naming the first dep on the path that
breaks it), a dep that needs test arguments (`{tests}` or a typed selector), and, in schema 3,
`requires` or another run setting on a composite (naming the scope, and telling the person to move
the check to the dep that needs it). Each refusal is also `not-started` (2) before anything runs.

A scope with `run` and deps whose words take test arguments (`{tests}`, `{test_args}` or a typed
selector) is given those of `jst test SCOPE ARGS…` and `jst test plan SCOPE ARGS…`; its deps are
given none. A scope with deps that takes none, or a composite, refuses test arguments (2), in the
run and in `jst test plan` alike, before the walk.

### 7.2 The run

1. **The walk.** From the scopes asked for, descend into deps, but only into deps eligible on
   this system (below). A dep that is not eligible is a node, `skipped`, and its own deps are not
   visited through it: they enter only when another eligible path reaches them. Each name is one
   node, however many scopes depend on it. This is the one walk: section 7.4 uses it, for a system
   S, with S-eligible in place of eligible on this system.
2. **The order.** A depth-first walk from the scopes asked for, in the order given, visiting each
   node's deps in their declared order and listing a node after its deps; a node already listed is
   not visited again. So the order follows the declarations wherever the graph allows, and `steps`
   lists keep their 0.5.x order. With the example above, `jst test gate` on a Mac runs `x-docs`,
   `x-build`, `x-go`, `x-ios`, then judges `gate`.
3. **One at a time.** Nodes run one after another, in that order, each under its own `timeout`,
   lock and leftovers (testing.md sections 3 and 6). No two run at once in 0.6.0.
4. **Each node, in turn**, is settled by the first of these that applies:
   1. **Not on this system**: it is not eligible on this machine's system (below). It is
      `skipped`. A `skipped` dep is not a failed one: a composite ignores it (section 7.1), and
      nothing else is stopped by it.
   2. **A dep did not pass**: a dep ended other than `passed`, `exited-0` or `skipped`.
      It is `not-run`.
   3. **`requires`**: its checks run, every time. One that fails makes the node `not-started`.
   4. Otherwise it **runs**, unless the cache holds a pass of its hash (section 7.3): then it is
      settled by that pass and nothing runs. A gate that was stopped or failed runs again only the
      nodes the cache does not hold.
5. **After a failure.** A node that did not pass (anything but `passed`, `exited-0` or
   `skipped`) is a failure. Without `--keep-going`, the first failure ends the run and every
   node after it is `not-run`. With `--keep-going`, the walk goes on and step 4 settles each node as
   usual, so work that does not depend on the failure still runs. Either way the run keeps the
   failure as its outcome. `--keep-going` changes nothing else.

A node's outcome is one of `jst test`'s outcomes (testing.md and implementation.md section 9.3),
or one of two that only a graph has:

| outcome | when | a pass? |
|---|---|---|
| `skipped` | not on this system (step 4.1): ignored by a composite, not a failure | no |
| `not-run` | a dep did not pass (step 4.2), or an earlier failure ended the run (step 5) | no |

**Eligible on a system.** The one rule for where a scope can run, used by the walk (step 1), by
step 4.1, by `jst check` (section 7.1) and by coverage (section 7.4). For a system S:

- a scope with `run` is **S-eligible** when its `systems` (absent: any) include S and every one of
  its deps is S-eligible;
- a composite is **S-eligible** when its `systems` (absent: any) include S and at least one of its
  deps is S-eligible; a dep that is not S-eligible is one it ignores.

On this machine's system, a node that is not eligible is exactly a `skipped` one, so a composite
passes when every eligible dep passed and at least one did (section 7.1). Where a scope is not
S-eligible, the first dep on the path that breaks it is the first not-S-eligible dep in declared
order of a scope with `run`, or the first dep of a composite none of whose deps is S-eligible,
followed down to a scope whose own `systems` leave S out.

**The run's outcome** is the first in this order that the run has, with or without
`--keep-going`; the last `jst test:` line names it and the node it comes from, and `jst test` exits
with its status:

| order | outcome | from | exit status |
|---|---|---|---|
| 1 | `failed` | a node | the node's own (1 for a veto line, 127 for a command that cannot start) |
| 2 | `passed-on-retry` | a node | 78 |
| 3 | `timed-out` | a node | 124 |
| 4 | `stopped` | a node, or the run asked to stop | ends by that signal |
| 5 | `stopped-waiting` | a node waiting for the lock | ends by that signal |
| 6 | `unjudged` | a node | 77 |
| 7 | `nothing-run` | a node | 76 |
| 8 | `gave-up` | a node that did not get the lock | 75 |
| 9 | `not-started` | a node's `requires`, a schema-2 list's `requires`, or an unusable configuration (also `--resume`, removed) | 2 |
| 10 | `needs-other-system` | `jst test changed` (section 7.4) | 80 |
| 11 | `skipped` | a scope asked for that is not eligible here | 79 |
| 12 | `left-to-ci` | `jst test changed` or `jst test uncovered` with nothing to run here (section 7.4) | 0 |
| 13 | `exited-0` | no failure, and a node that ran ended `exited-0` (a scope without `kind: check` that counted no tests), also a dep under a scope that passed | 0; 77 for `jst test ci`, whose job is green only on a pass |
| 14 | `passed` | every scope asked for passed (a `check` that exited 0 is `passed`) | 0 |

`not-run` is never the run's outcome: a node is `not-run` only after a failure higher in the order.
Only `passed` is a pass, as before; its detail names each node's outcome, with the `skipped` deps
of a composite: `jst test: outcome=passed (gate, 41 s: x-docs=passed, x-build=passed,
x-go=passed, x-ios=passed)`, where `x-docs` and `x-build` are checks. A failure names its node: `outcome=failed (gate failed at x-go)`.

`jst test plan SCOPE` prints the order and whether each node would be skipped or run; it runs
nothing. `jst test plan changed` plans what `jst test changed` runs (section 7.4): the **here**
nodes with their deps, then the groups, as `here:`, `left to CI:` and `elsewhere:` lines.

### 7.3 The cache

Built in 0.6.2 for the nodes of a graph run (a scope with deps, a list of steps, `jst test changed`
with a split, `jst test uncovered`, `jst test ci` and the pinned gate). A scope run alone, with no
deps, is not cached; it keeps receipts reuse (section 7.7). Two keys of a scope with `run` belong
to it: `cache` and `toolchain` (below); 0.7.0 adds `inputs`, `exclude`, `refs` and `merge_bases`.

A node with `run` has a **hash**: SHA-256 over

- its definition with only path-free tokens: its words with the placeholders filled in (so a new
  `{slow}` list is a new hash), except `{report}` and `{report_dir}`, which are filled in only as
  the command starts and stay as tokens; `cwd` relative to the checkout; `env` names and values;
  `kind`; the judge with its `evidence`, `veto`, report settings and adapter version; `timeout`;
  `leftovers` of the section; `requires`; and its `toolchain` commands;
- its inputs at HEAD: each tracked file under `receipts.inputs`, less `receipts.exclude`, by path,
  mode and blob id, from one `git ls-tree` per run, so no file is read; plus the content of
  `receipts.extra_files`. A scope's own `inputs` (paths or globs such as `docs/**`) replace
  `receipts.inputs` for it, and its own `exclude` adds to `receipts.exclude`; both then enter its
  definition. A scope with neither has the hash it had before they existed;
- what the receipts key reads of the machine (implementation.md section 9.2): the output of each
  `receipts.toolchain` command, the variables matching `receipts.env`, the system's version and
  build, the machine kind; and jackstay's version;
- the output of each of the node's own `toolchain` commands (`"toolchain": [["xcrun", "swift",
  "--version"]]`): a key that only this node and its dependants take. A project-declared key is a
  command that prints it;
- the commits of `receipts.refs`, the command's `refs` and the scope's own `refs`, HEAD's merge
  bases with `receipts.merge_bases`, the command's `merge_bases` and the scope's own
  `merge_bases`, and, for a `{base}` in its words, the
  base's tip and its merge base with HEAD;
- the hash of each dep, in declared order. A composite dep contributes the hashes of its own deps
  that are eligible here. So a node's key includes its deps' keys, chained: a dep that changes
  changes every key after it, transitively.

HEAD's commit is not in the hash, and no absolute path is: two copies of one commit at different
places share a hash, and two commits whose inputs are the same share an entry, so a scope that
passed on a branch is cached on the merge commit with the same tree. A definition that names the
checkout's own path has no hash. Toolchain commands, the project's and the nodes', run once per
command, folder and environment in one `jst test`: a toolchain changed in the middle of a run goes
unnoticed until the next run.

**Only a cache-clean checkout reads or writes the cache.** Cache-clean means: `git status
--porcelain --untracked-files=all` is empty; no entry is marked skip-worktree or assume-unchanged;
and no untracked file is hidden only by a rule outside the committed `.gitignore` files
(`.git/info/exclude`, a global excludes file), except a path the checkout's `paths.classes`
calls `disposable` or `salvage` (implementation.md section 3.2; `jackstay:legacy@1` for schema 4
and below: agents' folders, build folders, `.DS_Store`); a keep or unclassified path makes the
checkout unclean. It is checked before each node and again after
it. A copy made by `--commit` is clean. This is stricter than the run log's `clean` and
`clean_at_end` (`git status --porcelain` empty), which `land.changed_pass` reads; the two are kept
apart. Hashing the working
files instead would let uncommitted work enter the cache under a commit's name; jackstay does not
do that.

**No hash**, so no cache for the node and every node that depends on it, said as `cache=off (why)`
once for the run or on the node's `step` line, and kept as the step's `cache` field: no `receipts`
section (the cache is opted into through it); no `receipts.inputs`; `receipts.toolchain` or `receipts.env` not written out (each may be `[]`); a checkout that
is not cache-clean; a toolchain command that fails; a ref that cannot be resolved; git failing; a
cache folder that cannot be named; `"cache": false` on the node or a dep.

**A hit.** Looked up only after the node's `requires` passed (section 7.2, step 4), before the lock
and again under it. An entry of this hash with outcome `passed` (or `exited-0` for an exit-judged
node), written by this jackstay version, at most `receipts.max_age_hours` old (default 72), and
older than no living failure marker of the hash: the node is not run. Its step keeps the stored
outcome and adds `cached` (the run that stored the entry) and `saved_seconds`; the run log gets one
`cached` line, which `jst baseline` counts. So a graph run whose nodes were all cached passes, and
its `gate` line counts for `land.changed_pass` and as the pinned gate's verdict as any pass does.
No log is replayed. A hit that cannot be logged is not used: the node runs. `--no-reuse` or
`JACKSTAY_NO_REUSE` skips the lookups, as does HEAD on, or at the tip of, a branch of
`receipts.no_reuse_branches` (default `main` and `master`), said once; the run still writes. A
range run's head and the pinned gate's candidate are not such tips, so they read the cache.

**An entry is written** the moment a node ends `passed` or `exited-0`, so it survives a later
failure of another node in the same run, when: the checkout is still cache-clean, at the same HEAD;
no input file was rewritten while it ran, even to the same content (identity, size and times
compared); the hash recomputed after the run is the same; and no living failure marker of the hash
exists. Otherwise the step says `cache: not written (why)`, and its `cache` field says so; the
run's outcome does not change. A cache folder that cannot be written (the agent sandbox, say)
still serves hits; a write that fails is said on one line.

**A failure is never cached.** A node that ends `failed` or `passed-on-retry` removes its hash's
entry and writes a failure marker; while the marker lives (`receipts.max_age_hours` and one more
day), the hash gets no entry and every older entry of it is unused. So the node runs every time
until its inputs change, and a rerun that passes is reported `passed` but cached on no hash that
failed ([W-013](../decisions/W-013-quality-testing-declarative.md)). A node that ends `timed-out`,
`unjudged`, `stopped` or `nothing-run` writes neither.

**Verdicts only.** An entry records that a scope passed, never what it made: no output, no build
product. So a scope whose files other scopes use, such as a build, sets `"cache": false`: a hit
would skip it and leave the scopes after it without its files.

**Not cached.** A scope with `"cache": false`, and every scope that depends on one, directly or
through others, is neither read from nor written to the cache: it runs every time. A composite
takes neither key.

**Setup steps** (`"kind": "setup"`, after the always-run setup tasks of Bazel, Nx and Turborepo).
An install or a restore is cheap and idempotent and makes what its dependants use, so it is never
read from nor written to the cache, and it gives its dependants' hashes nothing of its own: their
own inputs cover what it reads (a lockfile under `receipts.inputs`). Its deps' hashes, or their
lack of one, pass through it as through a composite, so a `"cache": false` build under it still
keeps its dependants out. In a run that looks the cache up, it waits at its place in the walk. When
a node with `run` that depends on it, directly or through others, has passed its `requires` and is
about to look its hash up, it is looked up first; the first one with no entry (or no hash) has the
setup step run immediately before its command, its line saying `why` (`x-unit runs: not in the cache: no
entry`), and its hash taken again. When every such node comes from the cache, the setup step does not run: its line is
`not-needed`, which counts as a pass, with `why` (`every dependant came from the cache: x-unit,
x-docs`). A setup step that fails fails the run, and its dependants are `not-run`. With no lookups
(`--no-reuse`, a no-reuse branch, a cache that is off), or when no node with `run` depends on it (a
list that names it beside the others), it runs at its place. A dependant's `requires` run before the
setup step: they must not need what it makes. Between that lookup and the node's own an entry can
go (a prune by another process, the age limit passed): the node then runs without its setup step,
a stated limit.

**The store.** No key of `jackstay.json` names it: it is `JACKSTAY_CACHE` (an absolute path), else
`<jackstay home>/cache`, so `~/.jackstay/cache`, the same folder for every checkout and clean copy
of the machine. Entries are `test/<hash>.json`, written whole or not at all, beside the failure
markers `test/<hash>.failed`; an entry is about a kilobyte. A hit touches the entry; a write that
finds more than 10,000 entries removes the oldest down to 9,000. The cache is a plain `jst test`
mechanism: it knows the hash and the folder, and nothing of CI jobs, workflows, tags or
concurrency.

**Not in the hash**, written down as limits: files ignored by a committed `.gitignore` (unless in
`receipts.extra_files`); anything outside the checkout (another package by path, a simulator, the
keychain); the network; variables not declared in `env` or matched by `receipts.env`; the date and
time; flakiness. A scope that depends on one of these declares it (`receipts.inputs`,
`receipts.env`, `receipts.extra_files`, `toolchain`) or sets `"cache": false`. A scope that reads
the network or a database outside the repository (a vulnerability database, a package index) sets
`"cache": false`. An entry is unsigned: any session of the account can write one, as it can a
receipt ([W-017](../decisions/W-017-review-fixes-and-threat-model.md)).

**No crossing between machines.** A local run reuses only passes counted on this machine; a CI
run reuses only passes counted in CI. `jst test` makes no network call to read or write the cache,
and in 0.6.2 CI has no cache steps. There are no signed entries and no trust root. So a person who
runs a CI-covered scope on a Mac by name (`jst test x-go`) does run it, even when CI passed the same
hash: that costs local minutes, not rented CI minutes, and is a stated limit, not a defect.

### 7.4 Local and CI

A scope is **covered on a system** S when the walk of section 7.2 for S, from a scope whose own
`ci` lists S, reaches it and it is S-eligible. A scope is **covered** when it is covered on some system.
`jst check` refuses `ci: [S]` on a scope that is not S-eligible (section 7.1).

**Three groups.** `jst test changed` and `jst test uncovered` take the walk of section 7.2 from
their selected scopes on this machine's system and put every node with `run` in exactly one group, the first that fits; a composite only
leads to its deps:

1. **here**: it is eligible on this system and is not covered in the command's sense;
2. **ci**: it is covered on some system;
3. **elsewhere**: neither; it is not covered, and it is not eligible on this system.

The same walk from the selected scopes on each other system adds to **elsewhere**, with that
system, every node with `run` it reaches that is eligible there, covered on no system and not
reached by this system's walk, even one that could run here: the selection runs it there only. So
a selected scope that cannot run here (a composite over a `darwin`-only test, changed on Linux)
still leads to its tests: `needs-other-system`, never `left-to-ci`, when no CI covers them.
`jst test auto` does not split: it runs the scope it selects, as before.

| command | selected scopes | not covered, for **here**, means |
|---|---|---|
| `jst test changed` | the scopes matched by the changed paths | covered on no system |
| `jst test uncovered` | every scope that needs no test arguments and no `--base`; a node that needs a `--base` is not eligible for it, also as a dep | not covered on this system |

The **here** nodes run now through the graph (section 7.2), each with its deps from any group. The
last line names the three groups:
`jst test: outcome=passed (changed, 40 s; here: x-build=passed, x-ios=passed; ci: x-docs, x-go;
elsewhere: none)`. Its outcome, the first that applies:

| outcome | when | exit | a pass? |
|---|---|---|---|
| a failure | a **here** node or a dep of one did not pass (section 7.2) | its own | no |
| `needs-other-system` | `jst test changed`: **elsewhere** is not empty; the line names each system and its scopes | 80 | no |
| `exited-0` | **here** is not empty, and a node that ran counted no tests and is no `check` | 0 | no |
| `passed` | **here** is not empty and passed | 0 | yes |
| `left-to-ci` | `jst test changed`: **here** and **elsewhere** are empty. `jst test uncovered`: **here** is empty | 0 | no |

`needs-other-system` before a pull request tells the person that a test of the change runs on no CI
system and not on this machine: it needs another machine (`needs-other-system (darwin: x-ios)`).
`jst test uncovered` lists **elsewhere** and is never held by it: an install vouches for this system
only.

Examples with the scopes of section 7.1 (`x-go` and `x-docs` have `ci: ["linux"]`, `x-ios` runs
only on `darwin`), for a path no rule matches, which selects `gate`:

- **`jst test changed` on a Mac**: **here** is `x-ios`, which runs after `x-build`; **ci** is
  `x-build`, `x-docs`, `x-go`; the outcome is `passed` when they pass.
- **`jst test changed` on Linux**: **here** is empty; **elsewhere** is `x-ios`; the outcome is
  `needs-other-system (darwin: x-ios)`. A change only to `docs/` selects `x-docs`, which is in
  **ci**: `left-to-ci`.
- **`jst test uncovered` on a Mac**: nothing is covered on `darwin`, so **here** is every node:
  the whole gate.
- **`jst test uncovered` on Linux**: **here** is empty, since CI covers the rest on Linux;
  **elsewhere** is `x-ios`, listed; the outcome is `left-to-ci`.

Where each command is used:

- **Before a pull request**: `jst test changed` matches and ranks scopes by the changed paths as
  today (`test.selection.order`, its last entry, the top scope, for a path no rule matches).
- **Before an install or a tag**: `jst test uncovered`, on a clean copy of the commit
  (`--commit REV`, default HEAD). Its `passed` or `left-to-ci` record, for that commit, the project
  named by that commit's `jackstay.json` and this system, is what `jst install` from a checkout
  needs: without it, the install is refused and names `jst test uncovered`. Only the install
  refuses; `jst release` does not read this record. For jackstay on a Mac that is the whole gate
  and `x-harness`: CI covers Linux only ([W-083](../decisions/W-083-no-macos-job-in-ci.md)). Before a tag, a full
  gate on a Mac, including `jst test uncovered`, runs on the version-bump commit.
- **In CI**: one job per system, below.
- **The AGENTS block** states the split, generated from the scopes: "CI runs x-check, x-docs,
  x-go, x-sec on Linux and is the gate. Before a pull request: `jst test changed`. Before an
  install or a tag: `jst test uncovered`." It names every node with `run` that CI covers, through
  its own `ci` or as a dep. It names `jst test changed` only for a project with `test.selection`,
  which that command needs; without it, the block keeps its gate line before a pull request.

**One CI job per system.** Each system on which some scope is covered gets one CI job,
`jst test ci (SYSTEM)`, which runs `jst test ci`: the graph of every scope covered on that system,
once, in graph order (section 7.2). `jst doctor` reports, for any project with a scope whose `ci`
names a system, a system with covered scopes whose job the base's rules do not require. In 0.6.0
the job has no cache steps (section 7.3): each job starts with an empty cache and runs every covered
scope. Written limits:

- Two jobs on one commit that run at once (a push and a pull request, say) both run every scope.
- A release, a manual dispatch or a rerun runs the same job, in full. Nothing couples one workflow
  to another's result.

### 7.5 What it does not do

- Run two nodes at once, or split one scope into shards: one node at a time.
- Skip a scope run alone (with no deps) whose inputs passed before: the cache is for the nodes of a
  graph run (section 7.3); receipts reuse covers a scope run alone.
- Find overlap between scopes: `quick` inside `full` both run when both are asked for; the graph
  removes repeats of a scope, not of a test.
- Keep a test from running twice in CI. jackstay schedules each scope once, but cannot see inside
  its command. Scopes that CI runs on one system must test disjoint sets: one scope must not rerun
  another's tests, as an integration scope that also runs the unit tests would. That is the
  project's duty; jackstay does not check it.
- Take a pass across machines: a local run never reads CI's passes, nor CI a local one.

### 7.6 jackstay's own scopes

The configuration jackstay moves to once the graph's code has landed, so that no test runs twice
on one commit in Linux CI. Its `jackstay.json` and workflows move in a pull request after the
code; until then they keep the 0.5.x gate. Each scope with `ci` tests a set no other one does:

```json
"scopes": {
  "x-go":    {"run": ["go", "test", "-race", "-tags", "integration", "-json", "-count=1", "./..."],
              "judge": "go-json", "ci": ["linux"]},
  "x-check": {"run": ["just", "check"], "judge": "exit", "kind": "check", "ci": ["linux"]},
  "x-sec":   {"run": ["just", "security"], "judge": "exit", "kind": "check", "ci": ["linux"]},
  "x-docs":  {"run": ["just", "docs"], "judge": "exit", "kind": "check", "ci": ["linux"]},
  "gate":    {"deps": ["x-check", "x-go", "x-sec", "x-docs"]}
}
```

- `x-go`: the unit and the integration tests, each once, with the race detector; the
  `internal/docs` Go tests are among them.
- `x-check`: `gofmt`, `go vet` and the linter; no test.
- `x-sec`: `govulncheck` and `gosec`; no test.
- `x-docs`: the site build and its link check only; the `docs` recipe no longer runs `go test`.
- `gate`: the local composite, with no `ci`. On a Mac it runs `x-go` too, which tests the
  `*_darwin.go` code no CI job reaches; that is what `jst test uncovered` runs there.

Since 0.8.0 there is also `x-harness` (`"systems": ["darwin"]`, no `ci`, not in `gate`): the built
`jst` under a sandbox like an agent harness's ([implementation.md](implementation.md) section 10).
On a Mac `jst test uncovered` and `jst test pre-pr` run it; on Linux it is **elsewhere**.

Linux CI has one job, `jst test ci (linux)`, running `x-go`, `x-check`, `x-sec` and `x-docs`. The
release workflow runs the same job before publishing; a failure stops the release.

### 7.7 What changes, and what is removed until the cache

| 0.5.x | 0.6.0 |
|---|---|
| `steps`: a list run in order, expanded into its leaves, a shared step run each time it appears | read as `deps`; each node once |
| `jst test gate --resume` and the step mark of a leaf (`gate-marks/`) | removed: `--resume` is refused (2); since 0.6.2 the cache of section 7.3 stands in for nodes that passed |
| bars (`gate-bars/`) and the `refused` outcome | removed |
| the gate's `resumed` outcome | removed |
| the `resume` key | removed: `jst check` refuses it, in schema 2 and 3, naming the removal |
| `receipts.toolchain` written out for a scope with steps or deps (part of a mark's key) | no longer needed for the graph; reuse still needs it |
| receipts reuse for a scope whose words match a `receipts.commands` entry with `"reuse": true` | kept, never inside the run of a scope with deps |

The marks could not say, simply and for certain, that a pass still spoke for the tree and for the
deps a node ran after; so 0.6.0 removes them with no replacement, and with them `--resume`, the
bars, `resumed`, `refused` and the `resume` key, with no shim. Since the cache of section 7.3
(0.6.2), an interrupted gate on a clean tree runs again only what it does not hold. Receipts reuse for a scope stays.

## 8. Tests

- **Fake adapter**: scripted answers for each operation, `ErrUnsupported`, and failures.
- **Checks**: required pass, fail, cancelled, superseded (newer job pending, passed, absent),
  missing; not required failing; rules unread; rules requiring none.
- **Policy**: `jackstay.json` alone, a human path, a change adding the first `land` section, the
  base with and without `land`, a branch whose file says `merge-when-green` on a `prepare` base;
  `prepare`, `--prepare`, `--confirm` without a terminal; rules unread with and without `checks`;
  rules requiring none.
- **Races**, deterministic: head moved before the merge, base moved during the wait, a check rerun
  red before the recheck, a lost merge answer with the change merged, a queue that holds it, a
  retarget, a description edited after the checks.
- **Guard**: `gh pr merge` and `glab mr merge` refused with and without a `land` section.
- **The graph**: a dep shared by two scopes runs once; the order of section 7.2 for a diamond, for
  `steps` lists (0.5.x order kept) and for several scopes asked for; a cycle, an unknown dep,
  `steps` with `deps`, and `ci` on a scope that is not eligible refused by `jst check` and
  `not-started` (2); a
  failure stops the run and leaves the rest `not-run`, and `--keep-going` runs only the nodes whose
  deps passed; a composite passes when its deps passed, with a `skipped` dep named, and is `skipped`
  (79) when all are; a node with `run` after a `skipped` dep is `skipped`; a dep `skipped` for
  `systems` neither stopping the run nor failing a composite; `--keep-going` running the nodes that
  do not depend on a failure and nothing else changed; `requires` checked before every run, a
  failing check making the node `not-started`; `--resume` refused (2) naming its removal, a gate
  that failed and runs again running every node again, and neither `resumed` nor `refused` in its
  lines; the `resume` key refused by name in schema 2 and 3;
  `requires` or another run setting on a schema-3 composite refused, naming the scope; a schema-2
  list's `requires` run once before any node when the list is in the graph, a failing one making
  the run `not-started` (2) with nothing run, and not run when a scope whose graph lacks the list is
  asked for, also for a step listed directly in one list and through a nested checked list; the
  walk on Linux for a gate over a `darwin`-only test whose build could run on either: the test
  `skipped`, the build not run unless an eligible scope needs it; the run's outcome and exit status
  for each row of the order in section 7.2, under `--keep-going` the first failure in that order; a
  schema-2 file with `steps` read unchanged.
- **The cache** (section 7.3): a new copy of the same commit runs nothing and its gate line passes;
  moving the base reruns only the nodes with `{base}`; a failure marker keeps a rerun that passes
  out of the cache until it expires; `cache: false` and a dirty checkout; `--no-reuse` and
  `no_reuse_branches` skip lookups and still write; an input rewritten while a node ran; a scope's
  `toolchain` rekeying only its node and dependants; a read-only cache; the pinned gate.
- **Where tests run**: covered through `ci` and through a dependent, only where the scope is
  eligible (section 7.2); every node in exactly one of **here**, **ci** and **elsewhere**, for
  `jst test changed` and `jst test uncovered`, with the four examples of section 7.4 as tests;
  **here** running with deps from any group; `needs-other-system` (80) only from `jst test changed`
  and only after **here** passed; `left-to-ci` from `jst test changed` only when **here** and
  **elsewhere** are empty, and from `jst test uncovered` whenever **here** is empty, **elsewhere**
  listed and never holding it; a selected composite that cannot run here leading, through the walk
  on another system, to a test only that system runs and no CI covers, or to a portable test only
  that walk reaches: `needs-other-system`;
  `jst test auto` running its selected scope without the split;
  `jst test uncovered` leaving out selector scopes, on a clean copy; `jst check` refusing a dep
  that needs test arguments, and a scope with `run` and deps given the test arguments, in the run
  and the plan, while its deps get none; `jst test ci` running every scope covered on this system once, in
  graph order; S-eligibility: an unrestricted composite over a `darwin`-only composite is eligible on Linux
  through its other deps and `ci: ["linux"]` on it is accepted, while `ci: ["linux"]` on the
  `darwin`-only composite is refused naming the `darwin`-only scope with `run` beneath it, and a
  scope with `run` over that composite is not Linux-eligible; install accepting a `passed` or
  `left-to-ci` record of `jst test uncovered` for the commit, project and system, and refusing
  without one; doctor reporting a system with covered scopes whose `jst test ci (SYSTEM)` job the
  rules do not require, with and without a `land` section.
- **GitHub pilot**, by hand in a disposable repository with synthetic content: required checks,
  a private repository whose rules cannot be read, update-branch, the native merge queue, and the
  concurrency cancellation of #13.
- **Adopt**: golden files for both modes; the three-step upgrade from 0.5.11.
