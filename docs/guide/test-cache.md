# The test cache and restartable gates

A node of a test graph that passed on the same inputs is not run again, in this checkout, in a clean
copy or in the next restart of a gate. This page says when that helps, how to opt in, what a cached
node counts for, and what a script-driven gate must do to resume safely.

## When the node cache helps

The cache works on the **nodes of a run with deps**: a gate, `jst test changed`,
`jst test uncovered`, `jst test ci` and the pinned gate. A scope run alone, without deps, is not
cached. A graph of several nodes gains most: after a fix to one file, the nodes whose inputs did not
change print their stored outcome and the run goes on to the rest.

A node's hash covers its words and settings, the files under `receipts.inputs` (as blob ids at HEAD),
`receipts.extra_files`, the machine, `receipts.toolchain` and `receipts.env`, the refs it names, the
tip of `{base}`, the scope's own `toolchain` and the hashes of its deps. It never covers the
checkout's path, so every copy of a commit shares an entry. The exact list: `jst test --help`.

## Opt in

The cache is on only for a project with a `receipts` section that names its `inputs` and writes out
`toolchain` and `env` (each may be `[]`):

```json
"receipts": {
  "inputs": ["."],
  "exclude": [".claude/**"],
  "env": ["CI"],
  "toolchain": [["go", "version"]]
}
```

The run also needs a clean tree: no change and no untracked file. Where a node cannot be cached, its
step line says `cache=off` and why: no `receipts` section, `receipts.toolchain` or `receipts.env`
not written out, a toolchain command that fails, a ref that cannot be resolved, or a tree that is
not clean. The run itself is not affected.

Lookups are skipped on `main`, `master` and the other `receipts.no_reuse_branches`, and by
`--no-reuse` or `JACKSTAY_NO_REUSE`. The run still writes its passes. An entry is used for
`receipts.max_age_hours` (default 72) and only by the jackstay version that wrote it.

A node that fails removes its entry and marks its hash. A rerun that passes is not cached until the
marker expires (`max_age_hours` and a day), so a flaky test does not become a stored pass.

## Keep a step out: `cache: false`

The hash cannot see what lies outside the repository. Set `"cache": false` on a scope that reads
the network, an SDK or a folder outside the checkout, or that builds files other scopes use. The
scope and every scope that depends on it run each time. A vulnerability scan is the usual case: its
result changes with the advisory database while the repository stays the same.

```json
"scan": {"run": ["govulncheck", "./..."], "kind": "check", "cache": false}
```

## Add what the machine contributes: `toolchain`

A scope's `toolchain` lists commands whose output goes into that node's hash, and so into its
dependants'. Use it for a tool one node needs that `receipts.toolchain` does not name for every node.

```json
"build": {"run": ["make", "build"], "toolchain": [["cc", "--version"], ["cat", ".tool-versions"]]}
```

A command that fails turns the cache off for that node and its dependants. A toolchain that changes
in the middle of a run goes unnoticed until the next run.

For a Swift project, list `xcrun swift --version` and `xcodebuild -version`, and add
`xcrun simctl list runtimes` when the installed simulator runtimes decide whether a test passes:

```json
"toolchain": [["xcrun", "swift", "--version"], ["xcodebuild", "-version"], ["xcrun", "simctl", "list", "runtimes"]]
```

## What a cached node counts for

A cached node keeps the outcome it stored and adds `cached` (the run that passed) and
`saved_seconds` to its step line. The run log gets one `cached` line, which `jst baseline` counts.
A run with cached nodes passes as any run does: it counts for the pinned gate, for
`land.changed_pass` and for `jst test passed`, under the same rules as a run that executed every
node. A cached node did not run, so it cannot change a clean copy's tree.

## Look at the cache and prune it

```sh
jst cache show
jst cache prune
```

`jst cache show` prints the cache root (`JACKSTAY_CACHE`, default `~/.jackstay/cache`), the files and
bytes of `test/` by kind, and each project's run-state folders. `jst cache show HASH` prints what is
stored for one hash: the outcome, the run, the head and the material the hash covered. The cache
bounds itself on each write, so pruning is housekeeping: `jst cache prune` removes entries and
run-state folders untouched for 30 days, then a project's oldest run-state folders past 2 GiB, and
keeps any folder with a live owner. `jst doctor --fix` runs the same prune.

`jst doctor` also checks Claude Code's sandbox settings. An agent that may write `test/` could forge
a stored pass, so doctor reports a sandbox that does. A read-only `test/` still gives hits: a run that
cannot write says `cache: not written` and its outcome is unchanged. See
[Claude Code](claude-code.md#the-sandbox).

## Make a script-driven gate restartable

A gate written as one script (a premerge that runs many steps itself) can resume after an
interruption. On a clean copy, `jst test SCOPE --commit REV` and `jst test changed BASE..REV` set
`JACKSTAY_RUN_STATE` for the script's commands: a folder under the cache root, kept per project and
commit, outside the copy and the same for every copy of that commit.

- **Read it.** Keep the script's own state (a log of finished steps) in `$JACKSTAY_RUN_STATE` when it
  is set, and where it was before when it is not.
- **Compare commands relative to the checkout root.** Each copy has its own absolute path. Remove the
  root from each step's command before comparing it with the stored one.
- **Stamp the toolchain.** Store the output of the toolchain commands with each finished step and
  refuse to reuse the step when it differs (`xcrun swift --version` and `xcodebuild -version` for a
  Swift project).
- **Reuse only on the exact commit with a clean tree.** A new commit gets a new folder, so a restart
  after a fix reruns everything; the node cache is what reuses across commits.

jackstay writes only `owners/<run id>` in the folder and takes no lock on it: the script's own lock
decides. A folder with a live owner is kept, and a project keeps its 20 newest commit folders. If
the folder cannot be made, the variable is not set and the run says so.

The variable is never set in a checkout, where the working tree is the state, and never for the
pinned gate, so a merge-queue verdict is always fresh. Every run-log line of a run that had a
folder carries `run_state`, so a pass that `land.changed_pass` counts shows that a resume was
possible.

To go further, split the script's steps into scopes, so that only the steps that need `{base}` hold
it, and mark the builds `"cache": false`. The node cache then does the reuse for them.

The design: [testing.md](../design/testing.md). The keys: the
[configuration reference](../reference/configuration.md); `jst cache`: the
[commands reference](../reference/commands.md#jst-cache).
