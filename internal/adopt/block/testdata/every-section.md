## jst: the tools for working on this project

`jst` is installed here; use it before a hand-written shell loop. `jst help` lists the commands,
`jst <command> --help` gives a command's flags, an example and its exit codes.

### Instead of a hand-written command

- **Instead of `go test`, `pytest`, `npm test` or another runner**, run `jst test SCOPE`
  (`jst test list` names them and when each is due). Only `passed` is a pass: read the last
  `jst test:` line. After a failure, `jst test last`, not a rerun (a run not logged names its
  output file).
  Before a pull request: `jst test gate --commit HEAD` (on a clean copy of the commit).
  Preview path-based selection with `jst test plan changed --base REF`.
  Some of a scope's tests, instead of the runner's own filter: `jst test SCOPE --filter PATTERN`
  (a scope with `focus`; recorded as focused, never the scope's pass). No scope fits: `jst test -- COMMAND`.
  `jst test` records evidence the agent sandbox may only read: run it outside the sandbox.
- **Instead of `gh pr checks --watch` or `gh run watch`**, run `jst checks wait` or
  `jst checks run-wait`; `jst checks status` reads them once. jackstay acts as `github.account`.
- **Instead of `sleep N`**, run `jst wait … --timeout S`: until a process ends, a file appears or a
  log line matches.
- **Instead of `git worktree add` or `remove`**, run `jst start NAME` and, once it is merged,
  `jst tidy --fix --branch NAME`. `jst sync` merges the default branch in; never rebase.
  When `jst start` says to run `jst setup` once outside the sandbox, ask the owner to run it.
- **Instead of `&` or `nohup`**, run `jst bg --for MIN --name N -- COMMAND`; `jst procs stop N`
  stops it.
- **Instead of `git restore` or `git checkout -- PATH`**, run `jst discard PATH…`;
  it drops the changes and logs it (`jst trash list`).

### The other tools

- **Share a counted pass**: `jst receipts export KEY`. Check one with `jst receipts verify`, taking
  the expected digest, revision and key from a trusted source, never from the receipt.
- **A step that says `cached`** reused a pass: `jst cache show HASH` shows what it covered;
  `jst cache prune` clears old entries.
- **A heavy command** others on this machine must not overlap: `jst lock -- COMMAND`.
- **When the guard refuses** a command, run what it names instead, never a workaround. Read a
  `jst guard let this command run, with a warning` line before going on. Its rules: `jackstay.json` (`guard`).
- **Land a change**: `jst land --title T` pushes, opens the change request, waits for the required
  checks and merges. It stops at `jst land: ready for a person` for the paths `land.human_paths`
  lists: say so and stop; never merge on the host (`gh pr merge` is refused), never run
  `--confirm`.
  It merges only after a passing `jst test changed`, run from a clean tree after the last commit;
  when it says `base moved`, fetch and run `jst test changed` again.
- **Several slices in one change request**: `jst batch new NAME`, then in its worktree
  `jst batch add SLICE` once per slice, and again after the slice's review fixes (only its new
  commits go in); `jst batch show` lists the members. Land the batch with `jst land`; never rebase
  a slice that is in a batch. When a CI check fails on it, `jst batch blame CHECK` names the
  members whose own diff touches what the check judges (`test.checks`).
- **Review**, outside the agent sandbox (it records the round): `jst review BASE..REV --task NAME`
  (the project's reviewers; `--reviewer claude-code` or `codex,claude-code` for others);
  `--background` returns at once and the result comes as a chat
  event; `jst review check BASE..REV --task NAME` says if it is clear.
  Before calling a finding a blocker, check its rating: an unusual one blocks only with an ordinary-work path.
- **The `jst mcp` tools**, when this session has them, run these commands as MCP operations; a
  long one answers with a run id: read it with `runs.status` until it is not running.
  `land.confirm` merges on the host: call it only after a person approved that change and its head.
- **Commits to the default branch** carry `Card: <ID>` or `Card: none (why)`; check with
  `jst lint range origin/trunk..HEAD` before pushing; `jst cards ID` shows what landed per card.
  A new card keeps `"commits": []`: its commits are the `Card:` lines, never written into the card.
- **Work for a card** starts with `jst start NAME --card ID`, which binds the branch to the card:
  `jst land` names it without `--card` (`--closes` when the change finishes it);
  `jst review` without `--task` files the rounds under it when the branch has one card.
  A card held by another worktree's branch is refused; `jst cards held` lists them: work there instead.
  Next card in this worktree once its branch has landed and it is clean: `jst start NAME --card ID --here`.
- **A review finding left for later** becomes a card: `jst cards new --from-review TASK ROUND --finding ID`
  (the ids are in `jst review show TASK ROUND --json`, `outcome.ledger`); never number a card by hand.
- **Where a stage stands**, after a compaction too: `jst stage show STAGE` lists its cards as their
  branches have them, who holds each, `next:` and `blocked:`.
- **Numbers** come from `jst id next SERIES`, never by hand; `jst new SERIES --slug S` makes a
  record, `jst view SERIES` prints their table.
- **A user-facing change** gets a changelog entry: `jst changes new --slug S`; `jst changes check`.
- **Releases** are made by the release workflow's pull request, never a tag by hand;
  `jst release prepare` shows the next one.
- **After a surprising failure**, read `jst log --session ID` (or `--trace ID`) and
  `jst stats REPORT` before asking.
- **What is going on here**: `jst status` shows worktrees, agent sessions, recent events, chat,
  the brief and background jobs; `jst status PATH…` gives one row per repository.
- **Carry task context through compaction** with `jst brief save` and `jst brief show`. Keep the brief short and free of secrets.
- **The owner's words**: `jst owner --grep RE` to find a ruling to quote.
- **Share an adoption profile** with `jst profile export`; verify its digest before adopting it.
- **Coordinate with other sessions**: `jst setup --chat` shows the MCP host setup. Use chat tools
  to send a request, read your inbox and acknowledge messages you process.
- **Chat in Codex**: read your inbox with `chat.inbox` from `jst chat serve`; the Codex bridge's push
  returns in jackstay 1.
- **Chat in Claude Code**: the owner-configured `jst hook claude` rings when messages wait; read them
  with `chat.inbox` and answer a request with `chat.respond`.
- **Is jackstay healthy here**: `jst doctor`; `jst check` (is `jackstay.json` usable); `jst adopt --plan` (is
  this project up to date with jackstay). For machine PATH repairs, preview `jst setup --plan`.
