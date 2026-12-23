# Claude Code

With [Claude Code](https://code.claude.com/docs), jackstay's guard refuses destructive commands
before they run, `jst bg` stops a session's processes when it ends, and Claude Code can review your
changes. `jst adopt` writes the hook and the `AGENTS.md` block it reads
([Adopting a project](adopt.md#the-agents-block)).

## What works without Claude Code

Everything but the hook. You and any agent can run every `jst` command from a shell, and
`jst guard check -- 'rm -r build'` judges a command without a hook. What needs Claude Code:

| Feature | Without Claude Code |
|---|---|
| The guard refusing commands before they run | not applied; use `jst guard check`, or the [Codex hook](codex.md#the-guard-as-a-codex-hook) |
| `jst bg` stopping a command when its session ends | the deadline alone (and the nearest parent process that looks like a session's) |
| `jst owner`, `jst baseline`'s transcript counts, `jst stats sessions --claude` | nothing to read |
| `jst doctor`'s sandbox check | relevant when the sandbox is enabled |
| Claude Code review rounds | choose Codex for the round, or read saved review reports |

For messages between sessions, register the optional [session chat](session-chat.md) and its
hook, `jst hook claude`. The hook rings when something waits, with a count and never the text; the
session reads the text with `chat.inbox`.

## The guard hook

`jst adopt --apply` adds this to the project's `.claude/settings.json` (committed, so every
session and worktree has it):

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {"type": "command", "command": "\"$HOME/.local/bin/jst-guard\"", "timeout": 10}
        ]
      }
    ]
  }
}
```

Each Bash call, a subagent's included, is then judged before it runs:

- **Refused**: the hook answers `permissionDecision: deny` with the reason and what to run instead;
  the agent sees it, and the command does not run.
- **Warned** (a rule at level `warn`, `zsh-glob` by default): the hook answers with
  `additionalContext` for the agent and `systemMessage` for you, and **no** permission decision, so
  the call goes through your own permission settings unchanged. The agent reads a line beginning
  `jst guard let this command run, with a warning`.
- **Allowed**: nothing is said.
- **The guard's own fault**: the command runs, and you are told the guard did not check it
  (`failed_open`, counted by `jst doctor`).

The hook answers within 5 seconds and exits within 8; the settings give it 10. Claude Code loads a
project's hooks only after you accept its trust dialog. Only the Bash tool is checked.

If you installed jackstay under another prefix, change the command to that prefix's
`bin/jst-guard`; `jst adopt` accepts any `PreToolUse` Bash hook whose command ends in `jst-guard`.

To check that it works, tell `jst doctor` to expect the project, run any Bash command in a Claude
Code session there, and ask again:

```sh
jst doctor --expect my-service
jst doctor
jst log --command guard --since 1h
```

The walk-through with a probe command that the guard must refuse:
[Start in five minutes](getting-started.md#4-see-the-guard-refuse-a-command). What the guard
refuses: [The guard](guard.md).

## The sandbox

Claude Code's Bash sandbox writes only the folders its settings allow. jackstay keeps two kinds of
things in `~/.jackstay`. Some it writes while an agent's command runs in the sandbox; the rest is
evidence it later trusts (receipts, review rounds, the run log), which the sandbox may
only read, so an agent cannot record a pass it did not run. `jst test` and `jst review` record
that evidence, so they run outside the sandbox: inside it, `jst test` runs nothing and says so.
`jst setup --yes --select sandbox`, run in a project, lets the sandbox write the rest: it adds the
folders below to `sandbox.filesystem.allowWrite` in `.claude/settings.local.json` of the clone's main
checkout.

- **Run it once in each clone**, outside the sandbox, from any folder or linked worktree of it.
  Claude Code applies that file in the main checkout, its subdirectories and its linked worktrees.
- **Why the local file.** The entries are paths of one machine, and they widen what a sandboxed
  command may write outside the repository, which each person decides: so not the committed
  `.claude/settings.json`. `jst setup` refuses a local file git tracks, and adds the file to
  `.git/info/exclude` when git does not ignore it yet; where a rule in a `.gitignore` wins over that
  line, it names the rule and writes no settings.
- **Why not `~/.claude/settings.json`.** An entry there opens one project's folders to the sessions
  of every other. jackstay never writes that file, and does not count an entry there as this
  project's. Nor does it count one in the committed `.claude/settings.json`, which does not reach a
  session opened in a subdirectory.
- **A session reaches its own project only.** A sandboxed `jst` command on another project (`cd
  ../other && jst id next T`) cannot write that project's folders. Open the session there, or run the
  command outside the sandbox.
- **Whether the sandbox is on** is read as Claude Code does: the local file decides, then the
  project's `.claude/settings.json`, then `~/.claude/settings.json`; the lists of all three are
  merged. `jst setup` never turns it on or off.

| Path under `~/.jackstay` | Why jst writes it from a sandboxed command |
|---|---|
| `.all/telemetry`, `<project>/telemetry` | the journal |
| `.all/heavy-suite.lock`, its `.queue` and `.holder` | `jst lock` |
| `.all/procs` | `jst bg` and `jst procs` |
| `.all/chat`, `.all/session-chat` | chat commands |
| `.all/context-brief` | `jst brief save` |
| `<project>/ids` | `jst id next` |
| `<project>/clones` | `jst start` adds its clone to the project's known clones, by which `jst tidy --projects` knows the project is used |
| `.trash` | `jst discard` |

Each clone of a project also has a **clone folder**, `.git/jackstay` in its main checkout
(`git rev-parse --git-common-dir` and `/jackstay`): what every worktree of that clone shares and
what goes with the clone, never evidence: the locks of branch names and cards that `jst start`
takes, and the cards each branch is bound to. A session started in a linked worktree may write only
that worktree, so `jst setup` adds this clone's folder too. When `jst start` first runs in a clone
whose folder the sandbox may not write yet, it names the folder and the `jst setup` that grants it.
While the folder cannot be written, `jst start` makes no branch (exit 1).

In a project whose sandbox is on, `jst doctor` reports `sandbox-blocks-state` when the local
file does not let it write one of the folders above, and `sandbox-blocks-clone-state` when it does not
for this clone's folder; outside a project it says nothing of either. A checkout nested in a project,
with no `jackstay.json` of its own, is outside it. A clone with no main checkout (a bare repository's
worktree, a submodule) has no local file to write, which `jst doctor` notes. It reports
`sandbox-writes-evidence` when an entry of any of the three files lets the sandbox write evidence,
such as the whole `~/.jackstay`: `jst setup` replaces that entry in the local file, and you change it
in the others. Entries an earlier `jst setup` left in `~/.claude/settings.json` are a note
([how to remove them](upgrading.md#sandbox-grants-move-to-the-project)). What else runs outside the
sandbox:

| Command | Inside the sandbox |
|---|---|
| `jst tidy --fix` | keeps every worktree: the sandbox hides other processes, so it cannot prove a worktree unused |
| `jst tidy --projects --fix` | exit 2: `~/.jackstay` is read-only there |
| `jst procs stop`, a stop of something the sandbox did not start | refused by the system; jackstay names what to run outside |
| `jst lock` | exit 2 when the lock is not writable: run `jst setup` in the project |
| `jst test`, any form that runs something | runs nothing: it records evidence the sandbox may only read |
| `jst review` | refused, exit 6, when the reviewer cannot save its login or state (`~/.codex` for Codex, its state file for Claude Code); its rounds are evidence too |

## Claude Code as the reviewer

Install Claude Code 2.1.248 or newer. Check your login with `claude auth status`, or provide
`ANTHROPIC_API_KEY` through the environment. With a desktop login on macOS, run `jst review`
from a context that can access the system credential store. Check
`claude auth status` in that same context if the adapter reports an authentication failure.
[Claude Code CLI reference](https://code.claude.com/docs/en/cli-reference)

Choose Claude Code for one round:

```sh
jst review origin/main..HEAD --task parser-fix --reviewer claude-code --fresh
```

A task keeps its reviewers from round to round. To make Claude Code a project's default, list it
in `review.use`. Rounds, verdicts and the `review` section: [Reviews](review.md).

## What can go wrong

| What you see | Why |
|---|---|
| A hook error on every Bash call, and commands run unchecked | `jst-guard` is not at the path the settings name (127). Install, or fix the path. |
| `jst doctor`: `guard-never-called` / `expected-never-called` | No session has called the hook: the project's settings are not loaded (trust dialog), or the path is wrong. |
| `jst doctor`: `sandbox-blocks-state` | jst cannot keep its logs, locks, chat or jobs in this project's sandboxed sessions; run `jst setup` in the project, outside the sandbox: it adds only the folders listed above. |
| `jst doctor`: `sandbox-blocks-clone-state` | `jst start` in a sandboxed session cannot take the locks or write the card bindings kept in this clone's `.git/jackstay`; run `jst setup` in the clone, outside the sandbox. |
| `jst doctor`: `sandbox-writes-evidence` | the sandbox may write evidence (receipts, review rounds, the run log); the fix names each entry and its file: `jst setup` replaces a whole-home entry in the project's local file, and you change the others. |
| `jst test`: `Run it outside the sandbox.` | the run records evidence the sandbox may only read; run that command outside it. |
| The guard says `config-unusable` | `jackstay.json` cannot be used (broken, or newer than the installed jst reads); the built-in rules still apply. Run `jst check`. The guard says it about every 10 minutes in a session (two calls at once may both say it). |

The design: [the hook contract](../design/guard.md#the-hook-contract), [the hook's answers](../design/guard.md#7-the-hook).
