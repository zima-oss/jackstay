# What jackstay did

You can find out afterwards what jackstay did: every command, guard decision, test run, lock wait,
background process and review round is written to a local journal, and `jst log` and `jst stats`
read it. [`jst status`](status.md) relates recent sessions and delivery stages to this repository's
worktrees.
`jst doctor` says whether jackstay is healthy on this machine; `jst owner` reads what you said
in a Claude Code session.

## The journal

One file per project and day, `~/.jackstay/<project>/telemetry/<date>.otlp.jsonl`, as
OpenTelemetry spans in the standard OTLP JSON encoding, so any OTLP file reader can open it.
Nothing is sent anywhere. Secrets in command text are masked; `"commands": "skeleton"` records only
the shape of commands.

```json
"telemetry": {"keep_days": 180, "compress_after_days": 14, "commands": "masked"}
```

`JACKSTAY_TELEMETRY=off` turns the journal off for a process. A span that cannot be written is
lost; no command fails for it.

## Read the journal: `jst log`

```sh
jst log
jst log --command guard --outcome refused --since 7d
jst log --session "$CLAUDE_CODE_SESSION_ID" --tree
```

- No option: this project's commands of the last day, one line each.
- `--session ID`: everything a Claude Code session did through jackstay, across projects
  (`$CLAUDE_CODE_SESSION_ID` is the current one).
- `--trace ID`: one run's tree: phases, waits, children with exit codes and signals.
- `--tool-call ID`: the guard's decision on one tool call, and what it led to.
- `--command NAME`, `--outcome WORD` (`refused`, `failed`, …, or `error` for every span that ended
  in one).
- `--json`: one JSON object per span, for `jq`.

Every flag: `jst log --help`.

## Count over the journal: `jst stats`

```sh
jst stats refusals --by project --since 7d
jst stats flaky
jst stats guard --by version
```

The first counts the guard's refusals per rule and project over 7 days, with how often each was
retried within 2 minutes or given up. The second lists test runs of one key and head with both a
pass and a failure. The third shows the guard's answers and latency per jackstay version, so you
see whether a version made things better or worse. Other reports: `tests`, `phases`, `reviews`,
`background`, `sessions` (`--claude` adds each Claude session's tokens and cost), `load` and
`saved`. The default range is 30 days. Every report and flag: `jst stats --help`.

### What the cache saved: `jst stats saved`

```sh
jst stats saved --all-projects --since 2026-11-01
```

One row per project and a total: the graph nodes the test cache stood in for and the seconds they
saved, the scopes a receipt stood in for and theirs, their sum, the runs that did run and their
time, the gate steps that missed the cache with the three most frequent reasons, and the steps
that did not look it up (`no lookups`: `--no-reuse`, or a branch where every command runs). It
reads the run log, not the journal: every hit is a `cached` line and every reuse a `reused` line,
each with `saved_seconds`. The seconds are recorded estimates: each is how long the stored pass took, not a
measurement of the run that did not happen. A gate's line repeats its hits in its steps; they are
counted once. A `would-hit` saved nothing and is not counted. `--json`, `--by day` and
`--by project` work as for the other reports; `--session` does not apply.

## Check the machine: `jst doctor`

```sh
jst doctor
jst doctor --expect my-service
jst doctor --json | jq .problems
```

`jst doctor` names each problem with a fixed kind, and the line after it, `fix:`, says what fixes
it: the command to run, or what to change and where.

```text
PROBLEM: /home/you/.local/bin/jst-guard is missing: hooks that name it do not block anything.
  fix: `jst install --prefix /home/you/.local` from a release or checkout, or the quick install again (docs/guide/install.md)
```

It checks:

- the installed layout (launchers, the live version, leftovers);
- that the installed `jst-guard` refuses a probe;
- the guard's failures in the last 7 days, per project (`failed-open` should be zero);
- which projects' guards were heard from: a project you `--expect` that never called is a problem,
  so a missing hook is noticed;
- Claude Code's sandbox: whether it may write the folders jst needs there, and only those (no evidence);
- the lock's folder;
- inside a project, whether it is up to date with this jackstay (`jst adopt --plan`);
- with a `land` section, the landing policy against the host's branch rules: the account, the
  required checks (the `jst test ci (SYSTEM)` jobs among them), the merge method, and that the guard
  refuses `gh pr merge`. Only this part asks the host;
- on macOS, the signing setting and the live binary's signature.

On a new machine `guard-never-called` is expected until a session with the hook makes its first
shell call. A project quiet for more than three days is a note, not a problem. It exits 1 when it
found a problem.

## Find what you said: `jst owner`

```sh
jst owner --session all --grep 'force-push'
jst owner --kind widget --since 2026-11-01
```

`jst owner` reads what the person running a Claude Code session said, from its transcript: typed
messages, messages queued while the agent worked, and answers to the agent's questions. Use it to
find a ruling to quote word for word. `--stats` says where the session's tool calls went instead.
It reads Claude Code's transcripts only (from `CLAUDE_CONFIG_DIR`, else `~/.claude/projects`), for
the checkout it runs in. Every flag and exit status: `jst owner --help`.

## What can go wrong

- **`jst log` shows nothing for a session**: the session ran inside a sandbox that cannot write
  the journal's folder, so its spans were lost. `jst doctor` says so (`sandbox-blocks-state`), and
  `jst setup`, run in the project, adds the folder ([Claude Code](claude-code.md#the-sandbox)).
- **Unreadable lines**: `jst log` and `jst stats` count lines they could not decode and say so on
  standard error.
- **The journal holds command text.** Masked, local and 0600, but check what you paste from it.

The design: [observability.md](../design/observability.md);
[doctor](../design/implementation.md#77-jst-doctor).
