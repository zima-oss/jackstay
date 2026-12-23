# Rules for agents working on jackstay

For any AI coding agent working in this repository. People: see [CONTRIBUTING.md](CONTRIBUTING.md);
the same rules hold.

- **Read before writing.** Start from the README, the guide (`docs/guide/`) and the design of the
  part you change (`docs/design/`). A change of design is proposed in an issue first; once agreed,
  it is recorded as a short decision in `docs/decisions/` (context, decision, consequences).
- **jackstay uses itself.** This repository is adopted by jackstay: its guard hook judges your
  shell commands (`.claude/settings.json`), and its tools are listed in the block at the end of this
  file. When the guard refuses a command, run what it names instead; never rephrase the command to
  get around it.
- **The gate before a push**: `jst test gate`, green; CI runs the same scopes as
  `jst test ci (linux)`. While working, run the tests
  of the package you change; `-tags integration` for the tests that start real processes or git.
- **Tests**: every fix comes with the test that failed without it; no test depends on timing or on
  an idle machine.
- **Names**: whole words in framework code, never single letters or cryptic abbreviations (tests
  may use short names).
- **General, not particular**: jackstay knows no project, runner or organisation. What differs
  between projects is data (`jackstay.json`, a profile), never a code path named after one.
  A fact about the project that uses jackstay (a path, a tool, a CI check name, an id scheme, what
  lands alone) is configuration in `jackstay.json`, never code: data only, off by default, added
  when it differs between projects. Review asks of every change: does the code name a project's
  path, tool or check?
- **macOS and Linux**: code that reads the system has a variant for each (`*_darwin.go`,
  `*_linux.go`); CI runs the gate on Linux.
- **The AGENTS block is code**: a new command, or a change in what an agent should do with one,
  changes its item in `internal/adopt/block` and the golden files in the same commit; then
  `jst adopt --apply` here, and commit this file with it.
- **Dependencies** need a reason and a row in `docs/licences.md` (Apache-2.0, MIT or BSD).
- **Commits and pull requests** are in English, one change each, saying what changed and why. No
  force-push to a shared branch.
- **Secrets**: never write a token, key or password into a file, a test, a log or a commit message;
  tests use made-up values.
- **Public evidence**: use synthetic fixture identities and neutral paths. Keep personal account
  identifiers and private pilot repository references out of tracked files and commit metadata.
  The one exception is `github.account` in `jackstay.json`: the login jackstay itself acts as.

<!-- jackstay-adopt: begin agents-block sha256:7a81f8166b4d — written by `jst adopt` from jackstay.json and the profile; change those, not this text -->
## jst: the tools for working on this project

`jst` is installed here; use it before a hand-written shell loop. `jst help` lists the commands,
`jst <command> --help` gives a command's flags, an example and its exit codes.

### Instead of a hand-written command

- **Instead of `go test`, `pytest`, `npm test` or another runner**, run `jst test SCOPE`
  (`jst test list` names them and when each is due). Only `passed` is a pass: read the last
  `jst test:` line. After a failure, `jst test last`, not a rerun (a run not logged names its
  output file).
  Before a pull request: `jst test gate --commit HEAD` (on a clean copy of the commit). No scope fits: `jst test -- COMMAND`.
  `jst test` records evidence the agent sandbox may only read: run it outside the sandbox.
- **Where tests run**: CI runs x-check, x-docs, x-go, x-repo, x-sec on Linux and is the gate.
  `jst test pre-pr` runs only what CI covers on no system. Before an install or a tag:
  `jst test uncovered`.
- **Instead of `gh pr checks --watch` or `gh run watch`**, run `jst checks wait` or
  `jst checks run-wait`; `jst checks status` reads them once. jackstay acts as `github.account`.
- **Instead of `sleep N`**, run `jst wait … --timeout S`: until a process ends, a file appears or a
  log line matches.
- **Instead of `&` or `nohup`**, run `jst bg --for MIN --name N -- COMMAND`; `jst procs stop N`
  stops it.
- **Instead of `git restore` or `git checkout -- PATH`**, run `jst discard PATH…`;
  it drops the changes and logs it (`jst trash list`).

### The other tools

- **Branches and worktrees**: `jst start NAME` makes a branch and its worktree on the default
  branch as fetched; `jst tidy --fix --branch NAME` removes them once merged; a harness may make its
  own. `jst sync` merges the default branch in; never rebase.
- **Share a counted pass**: `jst receipts export KEY`. Check one with `jst receipts verify`, taking
  the expected digest, revision and key from a trusted source, never from the receipt.
- **A step that says `cached`** reused a pass: `jst cache show HASH` shows what it covered;
  `jst cache prune` clears old entries.
- **A heavy command** the other worktrees of this repository must not overlap: `jst lock -- COMMAND`.
- **When the guard refuses** a command, run what it names instead, never a workaround. Read a
  `jst guard let this command run, with a warning` line before going on.
- **Land a change**: `jst land --title T` pushes, opens the change request, waits for the required
  checks and merges. It stops at `jst land: ready for a person` for the paths `land.human_paths`
  lists: say so and stop; never merge on the host (`gh pr merge` is refused), never run
  `--confirm`.
- **Several slices in one change request**: `jst batch new NAME` makes a batch branch and its
  worktree; `jst batch add SLICE` adds a slice's new commits to it (adding a slice again takes only
  its new commits); `jst batch show` lists the members; `jst land` on a batch lands it;
  `jst batch blame CHECK` names the members whose own diff touches what the check judges
  (`test.checks`). Never rebase a slice that is in a batch: a re-add takes only commits the batch
  lacks.
- **Review**, outside the agent sandbox (it records the round): `jst review BASE..REV --task NAME`
  (the project's reviewers; `--reviewer claude-code` or `codex,claude-code` for others);
  `--background` returns at once and the result comes as a chat
  event; `jst review check BASE..REV --task NAME` says if it is clear.
  Before calling a finding a blocker, check its rating: an unusual one blocks only with an ordinary-work path.
- **The `jst mcp` tools**, when this session has them, run these commands as MCP operations; a
  long one answers with a run id: read it with `runs.status` until it is not running.
  Give a call that changes something a new `request_key`; if its answer is lost, repeat it with the same key.
  `land.confirm` merges on the host: call it only after a person approved that change and its head.
- **Numbers** come from `jst id next SERIES`, never by hand.
- **After a surprising failure**, read `jst log --session ID` (or `--trace ID`) and
  `jst stats REPORT` before asking.
- **What is going on here**: `jst status` shows worktrees, agent sessions, recent events, chat,
  the brief and background jobs; `jst status PATH…` gives one row per repository.
- **Carry task context through compaction** with `jst brief save` and `jst brief show`. Keep the brief short and free of secrets.
- **The owner's words**: `jst owner --grep RE` to find a ruling to quote.
- **Share an adoption profile** with `jst profile export`; verify its digest before adopting it.
- **Is jackstay healthy here**: `jst doctor`; `jst check` (is `jackstay.json` usable); `jst adopt --plan` (is
  this project up to date with jackstay). For machine PATH repairs, preview `jst setup --plan`.
<!-- jackstay-adopt: end agents-block -->
