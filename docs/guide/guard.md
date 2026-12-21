# The guard, discard and trash

The guard stops an agent's shell command before it destroys work that cannot be got back:
uncommitted edits, branches whose commits are nowhere else, folders. Each refusal names a command
that does the job safely, often one of jackstay's own: `jst discard` drops uncommitted changes, and
`jst trash` deletes; both log each deletion, and with `trash.keep` on (experimental) they keep a
copy you can restore.

The guard runs as a hook in [Claude Code](claude-code.md#the-guard-hook) (written by `jst adopt`)
or [Codex](codex.md#the-guard-as-a-codex-hook). Without a hook, ask it about any command yourself.

## Ask the guard about a command

```sh
jst guard check -- 'git push --force origin main'
jst guard check -- 'rm -rf build'
jst guard check --cwd ../other-repo -- 'git branch -D old-feature'
```

`check` judges the command as the hook would, in the folder `--cwd` names (default: here). It
exits 0 when the command is allowed (a warning, if any, on standard error) and 2 when it is refused
(the reason on standard error). `jst-guard`, installed beside `jst`, is the hook's name for
`jst guard`. Every flag and exit status: `jst guard --help`.

### What it refuses

The line is parsed as a shell parses it, so text inside quotes, a commit message or a `grep`
pattern is data, while `$(…)`, `bash -c '…'`, `xargs`, `find -exec` and the like are looked into.
The built-in rules, by id:

| Rule | Refuses | Suggests |
|---|---|---|
| `git-reset-hard` | `git reset --hard` | `jst discard <path>`; `git reset --keep <commit>` |
| `git-checkout-path`, `git-restore-worktree` | `git checkout -- <path>`, `git checkout .`, `git restore <path>` over uncommitted changes | `jst discard <path>`; `git restore --staged` |
| `git-checkout-force`, `git-switch-discard` | `git checkout -f`, `git switch --discard-changes` | `git stash push -u`, then `git switch` |
| `git-clean-force` | `git clean -f` | `git clean -n`, then `jst trash <path>` |
| `git-rm-force` | `git rm -f` | `git rm`; `git rm --cached` |
| `git-push-force` | `git push --force`, `-f`, `+refspec`, `--mirror` | `--force-with-lease --force-if-includes` |
| `git-push-prune`, `git-push-delete-protected` | `git push --prune`; deleting `main`, `master` or the configured default branch (`cards.branch`, `release.base`) on the remote | `--prune --dry-run`; one `--delete` |
| `git-branch-force-delete` | `git branch -D` of a branch whose commits are nowhere else (a warning when its pull request is merged on the host) | `jst tidy --branch <name>`; `git branch -d` |
| `git-branch-reset` | `git checkout -B`, `git switch -C`, `git branch -f` over a branch that would lose commits | `git tag archive/<name> <name>` first |
| `git-stash-drop`, `git-stash-clear` | `git stash drop` (warns by default), `git stash clear` | `git stash apply`; `git stash branch` |
| `git-worktree-force` | `git worktree remove --force` of a worktree with changes (a warning when its branch's pull request is merged on the host and the changes are only untracked files) | `jst tidy --worktree <path>` |
| `git-update-ref-delete`, `git-update-ref-move` | `git update-ref -d`, moving a ref by hand | `git branch -d`; `git tag -d` |
| `git-filter-branch`, `git-filter-repo` | history rewrites | the owner runs them in their own terminal |
| `git-read-tree-reset`, `git-checkout-index-force` | `git read-tree -u --reset`, `git checkout-index -f` | `jst discard <path>` |
| `git-config-alias`, `git-config-worktree` | git configuration on the line the guard cannot read (aliases, includes, config files), moving the work tree | the git command written out |
| `cards-push`, `card-push-unreadable-config` | a push to the cards branch without valid `Card:` lines ([records](records.md)) | `jst lint range` |
| `gh-pr-merge`, `glab-mr-merge` | `gh pr merge`, `glab mr merge`: a merge on the host outside `jst land`, past the project's landing policy | `jst land` |
| `rm-recursive` | `rm -r` of anything but temporary, cache and regenerable folders | `jst trash <path>` |
| `find-delete` | `find … -delete` | `find … -print`, then `jst trash` |
| `env-split-string` | `env -S STRING` it cannot split | the command without `env -S` |
| `zsh-glob` | in zsh, an unquoted pattern that matches no file (`--include=*.go`): zsh would stop the command | the same command with the word quoted |

### Hints: the jst command for a raw one

Six rules warn by default rather than refuse: the command is harmless, and jst has one that does
the same with a deadline, with evidence or with the card binding. The command runs, and the agent is told which jst command
to use next time.

| Rule | Warns of | Suggests |
|---|---|---|
| `sleep-wait` | a plain `sleep N` | `jst wait … --timeout S`: `--pid`, `--file`, `--line RE --in FILE`, `--quiet` |
| `poll-loop` | a `while` or `until` loop that runs `sleep`, or that runs `jst wait` or `jst procs` and throws the exit status away (`\|\| true`, `\|\| :`, `!`) | `jst wait --line RE --in FILE` or `jst wait --pid PID`, with `--timeout S`, once |
| `test-runner` | a raw test runner: `go test`, `swift test`, `pytest` (and `python -m pytest`), `npm test`, `pnpm test`, `yarn test`, `bun test`, `vitest`, `xcodebuild test`, `mvn test`, `gradle test`, `cargo test`, `dotnet test` | `jst test SCOPE` (`jst test SCOPE --filter PATTERN` for some of its tests), or `jst test -- COMMAND` with the command as written |
| `git-worktree` | `git worktree add`, `git worktree remove` (without `--force`, which `git-worktree-force` judges) | `jst start NAME`; `jst tidy --fix --worktree PATH` (or `--branch NAME`) |
| `gh-watch` | `gh run watch`, `gh pr checks --watch` | `jst checks run-wait WORKFLOW [--ref BRANCH\|SHA]`; `jst checks wait [PR]`; each with `--timeout S` |
| `card-worktree-switch` | `git switch -c NAME`, `git switch --create NAME` or `git checkout -b NAME` in a checkout whose branch is bound to a card (`jst start --card`); a checkout with no binding sees nothing | `jst start NAME --card ID --here` once the checkout is clean and its branch has landed; `jst start NAME --card ID` for a new worktree |

The runner is found from the parsed line, as every rule is: `echo "go test"`, `grep 'swift test'`
or `go vet` are not runners, and a sleep inside a loop is the loop's one warning. A command handed
to jst (`jst test -- go test ./...`, `jst bg … -- sleep 30`) is jst's own and is never warned of.
The hints come only through the hook, that is to an agent's shell tool; your own terminal never
sees them, and `jst guard check` prints them on standard error and exits 0. Set any of them to
`off` or `refuse` in `guard.rules`; such an entry needs `"jackstay_schema": 4` (jackstay 0.7.0 or
later), and one for `card-worktree-switch` `"jackstay_schema": 6` (0.8.0 or later).

What is let through matters as much: `git branch -D` of a branch that adds nothing to the default
branch (after a squash merge), `git checkout -- <path>` where nothing is uncommitted, `rm -r` of a
named folder in a temporary folder (`/tmp`, `$TMPDIR`, `/var/folders/…/T`; not a pattern like
`/tmp/*` or a pattern entered with a trailing slash, not a folder holding a git checkout at any
depth unless it is the session's own throwaway, and not the folder the
command runs in or the project when they are there, except in the session's scratch folder or a
folder `mktemp` made in the same command), `rm -r` of a named folder in a per-user cache
(`~/.cache/<name>`, `~/Library/Caches/<name>`, Go's `GOCACHE` and `GOMODCACHE`), and `rm -r` of
regenerable folders (below).

### Large outputs (experimental)

`guard.output` turns on output shortening, an experiment that is off by default. It reads one plain
command at a time (never a compound line, a pipeline, a redirection, a subshell or an assignment)
and judges whether it is likely to print more than `limit_kb` (default 8 KiB):

- `cat` of a file larger than the limit, and `sed` without `-n` or `-i` of one (the size is read from
  the disk);
- `grep -r` or `rg` over the whole project (no path narrower than its top) without `-l`, `-L`, `-c`,
  `-m` or `-q`;
- `git log`, `git show` and `git diff` without a count (`-n N`, `-N`, `--max-count`), a summary
  (`--stat`, `--name-only`, `--name-status`, `-s`) or a path.

```json
{ "guard": { "output": { "mode": "hint", "limit_kb": 8 } } }
```

With `"mode": "hint"` the rule `large-output` warns and names the narrower form; it never refuses
(its level is `warn` or `off`). With `"mode": "rewrite"` the hook answers with the command run as
`jst out -- COMMAND` instead: `jst out` runs it, keeps both its streams whole in the project's
outputs folder (the newest 30), prints at most the limit of it, the first lines and the last, with
their line ends as they were and `jst out: N lines cut (A to B of T); jst out show ID --lines A-B`
between them, and ends with the command's status. That `jst out show` line prints the lines that
were cut, of that run by its id, whatever runs since; `jst out last` prints the newest output. An
output counts only once its command ended and all of it was read: one that was not read to its
end prints nothing but a warning (the exit status is the command's), and one still being written,
stopped, or incomplete is never shown as an output. Outputs are kept by `jst test`'s rule: the
newest 30 complete ones stay; an incomplete or unfinished one never pushes a complete one out and
goes once it has not changed for a week, so one still being written stays. The
rewrite adds no
permission decision: the person's own permission rules judge the rewritten command (in auto mode
Claude Code may deny a call whose input a hook changed; the agent can then run it again). The
journal records each hint (a `warned` decision with `large-output`), each rewrite
(`jackstay.out.rewrite`) and each reread by `jst out show` or `last` (`jackstay.out.reread`), so the experiment can be
judged. `jst check` says when `guard.output` is set; the key, and `guard.rules.large-output`, need
`"jackstay_schema": 6` (jackstay 0.8.0 or later).

### Disposable classes

The guard's regenerable names are the names your project's `paths.classes` call `disposable`
([configuration](configuration.md#folder-classes-paths)): the entries without `/`, such as
`node_modules` from the preset `jackstay:build/node@1` or `[!.]*.egg-info` from
`jackstay:build/python@1`. A path with such a name in it may be deleted with `rm -r` (inside
the checkout, a name strictly below its root: a checkout kept under a folder called `build` is not
deletable for that, nor is that folder), and
`find . -name <name> -exec rm -rf {} +` (or `-delete`) goes when every `-name` is one. Entries with
`/` (`web/cache`, `.omc/state`) are not read by the guard: only `jst tidy` and the test cache read
them.

A file of schema 4 or below, and a repository without a `jackstay.json`, has the names of
`jackstay:legacy@1`: `.build`, `DerivedData`, `node_modules`, `__pycache__`, `.pytest_cache`,
`.mypy_cache`, `.ruff_cache`, `.tox`, `.venv`, `venv`, `htmlcov`, `[!.]*.egg-info`, `target`,
`.gradle`, `.cc-writes` and `.DS_Store`, plus its `guard.regenerable` (counted only inside its
checkout). A `jackstay.json` whose classes cannot be established (an `extends` that cannot be
applied, an unusable `paths`) gives no names until `jst check` passes.

When `git branch -D` or `git worktree remove --force` would be refused, the guard asks GitHub once,
as the project's `github.account`, whether a pull request from that branch was merged with the
branch's current tip. If so, the command runs with a warning (a squash merge leaves the branch's
commits on no other ref). A worktree qualifies only when it has no edits to tracked files, staged
or not: its untracked files may go. The question is bounded at 1.5 seconds; without
`github.account`, a sign-in or the network, the refusal stands. A project that sets the rule's
level to `refuse` in `guard.rules` keeps the refusal.

A path known only when the command runs (`rm -rf "$DIR"` with `DIR` read from a file) is refused:
the guard does not guess. A line it cannot parse is refused with the advice to write it plainly.
Every refusal ends by saying that the owner can run the exact command in their own terminal, and
that an agent must not rephrase it to get around the guard.

### Levels, and your own rules

Every rule refuses by default, except `zsh-glob` and `git-stash-drop`, which warn (a dropped
stash stays reachable to `git fsck` for weeks), and the four hints above, which warn. A project sets levels in
`jackstay.json`:

```json
"guard": {
  "rules": {
    "zsh-glob":       {"level": "refuse"},
    "git-push-force": {"level": "warn"},
    "rm-recursive":   {"paths": ["regenerated"]}
  },
  "deny": [
    {"id": "no-prod-deploy", "command": "^deploy .*--env prod", "why": "production deploys go through CI",
     "instead": "open a pull request; CI deploys on merge"}
  ]
}
```

- `level`: `refuse`, `warn` (the command runs, and the agent is told what the rule says) or `off`.
- `paths` (only `rm-recursive` and `find-delete`): the path sets (`paths.sets`, here
  `"regenerated": ["Generated/**", "~/Library/Caches/myapp/**"]`) whose globs name folders below
  the project's top or below `~/` where a recursive delete is allowed; schema 5 writes the globs
  themselves. Each glob must name a folder there, not the top or `.git`, or the file is refused.
  They apply only when the line is that one `rm` or `find` command and the path is written as its
  real path.
- `regenerable` (schema 4 and below): extra folder names that may always be deleted. Schema 5
  does not read it: give those names `"disposable"` in `paths.classes`.
- `deny`: your own rules, with RE2 patterns (`command`, an optional `env` and `unless`), shown as
  `project:<id>`.
- `git-config-alias`, `git-config-worktree`, `env-split-string` and `card-push-unreadable-config`
  say a command cannot be judged; they take no level.

Check the section with `jst check`. A `guard` section that cannot be used turns off your rules and
levels (the built-in rules stay on). The guard says so to each session about every 10 minutes
(two calls at once may both say it), and again when the file changes; `jst check` gives the reason.

### What it cannot see

A command inside a script, a `justfile` recipe or a `Makefile`; a deletion by other means
(`python -c`, `rsync --delete`, `mv`); tools other than the agent's shell tool; your own terminal.
It fails open on a fault of its own code (the command runs, and you are told), because a guard that
blocked on its own bug would stop every session at once. `jst doctor` counts those failures, which
should be zero.

The full table, with every allowance: [the guard's design](../design/guard.md).

## Drop uncommitted changes: `jst discard`

`jst discard` puts each path (a file or a folder) back to HEAD. Whatever that throws away, the file
on disk or a staged version that differs from both, is deleted, and each deletion is logged with
its size and SHA-256 (`jst trash list` shows them):

```sh
jst discard src/parser.go docs/draft.md
```

```text
jst discard: src/parser.go: what was on disk deleted, 1834 bytes, sha256 5f1c0e9a2b7d (logged: `jst trash list`)
jst discard: 2 path(s) back to HEAD; what they dropped is deleted and logged (`jst trash list`)
```

With `trash.keep` on, it is kept in jackstay's trash instead, and `jst trash restore` puts it back
(see below). An untracked file is left alone (`jst trash PATH` deletes it). Every path is checked before anything
changes: with one bad path (outside a work tree, in a merge conflict, a submodule) nothing is done.
Every flag and exit status: `jst discard --help`.

## Delete with a log: `jst trash`

```sh
jst trash build/old-output
jst trash list
jst trash -- list
```

`jst trash` deletes each path at once and logs the deletion: the path, its kind, size and SHA-256
(of a folder, of a listing of its entries), the project, the session and the command. `jst trash
list` shows the log, newest first; the last line deletes a path named `list`. The log lives in
`~/.jackstay/.trash/`, which Claude Code's sandbox can write once `~/.jackstay` is allowed
([Claude Code](claude-code.md#the-sandbox)); the system's Trash cannot be written from inside it.
Nothing is kept: a deleted item cannot be restored.

### Keep a copy: `trash.keep` (experimental)

With `"trash": {"keep": "on"}` in `jackstay.json`, `jst trash` and `jst discard` keep each item
as an entry instead of deleting it:

```sh
jst trash restore 20261117-224808-2
jst trash restore 20261117-224808-2 --to /tmp/old-output
```

The second puts an entry back somewhere else. Each entry is kept for the `trash.keep_days`
(default 7) of the project it came from; once older, the next `jst trash` or `jst discard` removes
it, and `jst trash prune` removes it now. Every flag and exit status: `jst trash --help`.

## What can go wrong

- **A refusal for a command you meant**: read its `Instead`. If you mean it, run it in your
  own terminal. To loosen a rule for a whole project, set its level in `guard.rules`.
- **A `zsh-glob` warning on a pattern that will match later** (a folder that is empty now): quote
  the word; the warning is about the shell, not about danger.
- **`jst trash restore` refused**: something is already at the path; use `--to PATH`. An entry
  that was deleted (`trash.keep` off) cannot be restored.
- **The trash is per machine**: an entry is kept `trash.keep_days`, then gone.

The design: [guard.md](../design/guard.md), [discard-and-clean-gate.md](../design/discard-and-clean-gate.md).
