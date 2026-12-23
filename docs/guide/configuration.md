# Configuration

Everything that differs between projects is in one file, `jackstay.json`, at the root of the
repository. `jst adopt` writes a first one; you add a section when you start using a feature.

```sh
jst check
```

`jst check` says whether the file is usable, and names each problem with the key it is in. It exits
0 when the file is usable and 2 when it is not, so a project's gate can run it.

## A small file

```json
{
  "$schema": "https://raw.githubusercontent.com/zima-oss/jackstay/v0.7.3/schemas/jackstay.schema.json",
  "jackstay_schema": 3,
  "project": "my-service",
  "test": {
    "judge": "steps",
    "timeout": 1800,
    "scopes": {
      "quick": {"run": ["python3", "-m", "pytest", "-q"], "evidence": "([0-9]+) passed", "when": "while working"},
      "gate": {"run": ["just", "gate"], "evidence": "Ran ([0-9]+) tests", "when": "before a pull request"}
    }
  },
  "review": {"use": ["codex"]}
}
```

- `jackstay_schema` says which jackstay the file is written for. 0.6.0 reads 1, 2 and 3; use 3 for
  the keys added in 0.6.0 ([Upgrading from 0.5.x](upgrading.md)).
- `$schema` lets an editor complete keys and show what each does.
- Every other section belongs to one feature. A section left out turns its feature off or leaves
  its defaults.

## The sections

| Section | What it configures | Guide |
|---|---|---|
| `test`, `receipts`, `lock` | test scopes, their judges, receipts and the lock (the machine's or the repository's) | [Tests](tests.md) |
| `guard`, `trash` | the guard's rules and levels, whether the trash keeps things | [The guard](guard.md) |
| `procs` | the deadlines of background processes | [Background processes](background.md) |
| `github`, `land` | the account and remote jackstay uses on GitHub; who merges a change, how, and which paths only a person lands | [Branches and GitHub](branches-and-github.md) |
| `review` | reviewers, severities and rounds | [Reviews](review.md) |
| `ids`, `records`, `cards`, `changes`, `release` | numbers, records, cards, changelogs and releases | [Records](records.md), [Releases](releases.md) |
| `telemetry` | what the local journal keeps | [What jackstay did](observability.md) |
| `adopt` | the workflows' pin and the organisation's profile | [Adopting a project](adopt.md) |
| `brief` | how long a compaction brief stays fresh | [Compaction briefs](context-brief.md) |
| `baseline` | what `jst baseline` counts | `jst baseline --help` |
| `chat` | chat between this repository's agent sessions | [Session chat](session-chat.md) |
| `status` | the repositories `jst status` reads when none are named | [`jst status`](status.md) |
| `extends`, `paths`, `worktrees` | the presets and files this one builds on, folder classes and named path sets, where worktrees go | below |

Every section and key, with its type, default and meaning: [Configuration
reference](../reference/configuration.md).

## Building on presets: `extends`

From schema 5 (jackstay 0.7.2), a file can be laid over presets that jackstay ships and over
files of your own:

```json
{
  "jackstay_schema": 5,
  "extends": ["jackstay:build/node@1", "jackstay:os/macos@1", "jackstay:agents/claude@1", "config/jackstay.base.json"],
  "paths": {"classes": {"dist": "disposable", "node_modules": "keep"}}
}
```

- An entry is a preset, `jackstay:GROUP/NAME@N`, or a path to a JSON file relative to the file
  that names it, inside the folder of `jackstay.json`. A local file may have its own `extends`; a
  cycle is an error.
- They are applied in order, then the file itself on top, as tsconfig does: objects merge key by
  key (an empty object keeps what it lays over); lists and values replace the one before.
- `$schema`, `jackstay_schema` and `project` are never taken from an extended file: they belong to
  the file itself.
- An unknown preset, a missing file, a malformed entry or an unknown key in an extended file makes
  `jst check` fail (exit 2), and every command refuses the file. Commands that read a commit's
  `jackstay.json` (`jst land`, `jst lint`, `jst test --commit`, `jst release`) read its extended
  files from the same commit.

Every command reads the merged file. To see it:

```sh
jst check --effective            # the merged file, as JSON
jst check --effective --origins  # each value's key and where it came from
```

`--origins` prints one line per value, its key then its origin: `jackstay.json` for the file
itself, a preset's name, or a local file's path from the project's root. A class is a value of its
own: `paths.classes.node_modules  jackstay:build/node@1`.

### Named path sets: `paths.sets`

From schema 6 (jackstay 0.8.0), `paths.sets` names lists of path globs that other keys refer to by
name, so a list of paths is written once:

```json
"paths": {"sets": {"ci": [".github/**"], "docs": ["docs/**", "*.md"]}}
```

- A name is lowercase letters, digits and `-`, beginning with a letter; each set lists at least one
  glob.
- A glob is written from the project's root, without `..` or a leading `/`: `**` stands for zero
  or more whole path segments, and `*`, `?` and `[...]` stay within one segment, so `docs/*` does
  not cover `docs/a/b.md`. A glob may instead begin `~/`, anchored at the home folder; a key that
  judges the repository's paths (`land.alone`, `land.human_paths`, `test.selection`, `test.checks`)
  refuses a set holding one.
- A set may match nothing in the tree yet (a project with no `.github` folder can still name it).
- Layers of `extends` merge sets by name: a later layer's set of one name replaces the earlier
  one's.
- A name no set has is refused where a key uses it, with the known names listed. When `paths`
  cannot be used, a section that names its sets cannot be used either, and says so: its sets are
  never read as empty.

`land.alone` and `land.human_paths` ([Branches and GitHub](branches-and-github.md#the-land-section)),
`test.checks` ([`jst batch blame`](branches-and-github.md#land-several-slices-together-jst-batch)),
the rules of `test.selection` ([tests](tests.md#choose-a-scope-from-changed-paths)) and the guard's
`guard.rules.<id>.paths` ([guard](guard.md#levels-and-your-own-rules)) name sets. A schema-5 file
wrote globs in the last three; `jst adopt --apply --pin` moves them into sets
([upgrading](upgrading.md#upgrading-to-080)). Presets do not hold sets.

### The presets

`jst check --preset list` names them and `jst check --preset NAME` prints one. A preset's content
never changes once released: a change ships as the next number (`@2`), so `extends` means the same
after an upgrade. Presets hold only `paths.classes`.

| Preset | `disposable` | `salvage` | `keep` |
|---|---|---|---|
| `build/swift@1` | `.build`, `DerivedData` | | |
| `build/node@1` | `node_modules` | | |
| `build/python@1` | `__pycache__`, `.pytest_cache`, `.mypy_cache`, `.ruff_cache`, `.tox`, `.venv`, `venv`, `htmlcov`, `[!.]*.egg-info` | | |
| `build/jvm@1` | `.gradle`, `target` | | |
| `build/rust@1` | `target` | | |
| `os/macos@1` | `.DS_Store` | | |
| `files/secrets@1` | | | `.env`, `.env.*`, `*.p8`, `*.p12`, `*.pfx`, `*.pem`, `*.key`, `*.mobileprovision`, `*.provisionprofile` |
| `agents/claude@1` | `.cc-writes` | `.claude/settings.local.json` | |
| `agents/omc@1` | `.omc/state`, `.omc/logs`, `.omc/sessions` | `.omc/plans`, `.omc/handoffs`, `.omc/research`, `.omc/artifacts`, `.omc/ultragoal`, `.omc/notepad.md`, `.omc/project-memory.json` | |
| `agents/omx@1` | `.omx/state`, `.omx/logs`, `.omx/sessions` | `.omx/plans`, `.omx/handoffs` | |
| `agents/codex@1` | | `.codex/**` | |
| `agents/cursor@1` | | `.cursor/**` | |
| `legacy@1` | all of the build, OS and runtime entries above, `.claude/.cc-writes` too | `.claude/**`, `.omc/**`, `.omx/**`, `.codex/**`, `.cursor/**` | |

`.claude/worktrees` is in no preset: it holds worktrees.

`files/secrets@1` is for a project whose secret files must be neither deleted nor copied into the
trash: `jst tidy` then keeps a landed worktree that holds one outside a disposable folder, and names
the file. Nothing lists it for you; without it an ignored `.env` or key is unclassified, and salvaged.

`legacy@1` is what jackstay held in code before schema 5, and what a file of schema 4 or below
still gets, with its `guard.regenerable` names added as disposable; there a disposable name comes after
salvage, as it always did. Its disposable entries are the
union of three lists: the guard's built-in regenerable names (`.build` to `*.egg-info`, written `[!.]*.egg-info`, since `*.egg-info` would match `.env.egg-info`), the test
cache's regenerable folders (adding `target` and `.gradle`), and tidy's runtime state
(`.cc-writes`, `.DS_Store`, and `state`, `logs` and `sessions` under `.omc` and `.omx`). Its
salvage entries are the agents' folders the test cache's clean check passed over.

## Folder classes: `paths`

`paths.classes` (schema 5) gives each path entry a class, saying what jackstay may do with the
ignored files of a checkout:

- `disposable`: deleted without a word (build outputs, caches, runtime state).
- `salvage`: moved to `jst trash`, kept and restorable, before a worktree is removed.
- `keep`: the worktree is kept and the entry named, as before 0.7.2. Use it to take back a
  preset's entry: `"node_modules": "keep"` over `jackstay:build/node@1`.

`paths.salvage_limit_mb` (default 200): past this, a landed worktree is kept and its folders
named, so a forgotten build folder does not fill the trash.

An entry is either:

- a name, without `/`: it matches a file or folder of that name at any depth (`node_modules`,
  `[!.]*.egg-info`);
- a glob with `/`, anchored at the project's root: `*` and `?` stay within one part, `**` stands
  for zero or more whole parts (`web/**/dist`). It covers what it matches and everything below.

**The first class with an entry that covers the path is its class, asked in this order: `disposable`,
`keep`, `salvage`.** So a disposable folder is disposable with all it holds: with
`"build": "disposable"` and `"*.p8": "keep"`, a key at `build/x.p8` is deleted with the folder.
Everywhere else `*.p8` is kept, in a salvage folder too. And `.omc/state` can be disposable inside a
salvage `.omc/**`.

`jst check` refuses a malformed glob, a leading or trailing `/`, and one that would cover nearly
everything (`*`, `?*`, `**/*`, and `**/*.p8`: write `*.p8`, a name matches at any depth). A `disposable` entry must not match an `.env` file at any depth:
its last part, as a glob, must match no name of the family `.env` and `.env.<anything>` (the check
is exact, not a sample of names). So not `.env*`, `web/.env.preview`, `.e*`, `*.local`, `**/.env*`,
`*.egg-info` (it matches `.env.egg-info`: write `[!.]*.egg-info`), nor a glob ending in `**` or `*`
(`build/*` matches `build/.env`); `.environment` and `env` are fine. `salvage` and `keep` never delete, so they may. An entry that
matches nothing is fine: build outputs are often absent. Schema 5 no longer reads
`guard.regenerable`: give those names `"disposable"` in `paths.classes`.

A disposable entry always wins, so do not write one that can cover what you keep. `jst check` refuses
a `keep` or `salvage` entry that a disposable one covers as written, since it never applies
(`web/node_modules` beside `node_modules`, `dist/keep-me` beside `dist`); it does not work out what two
globs could both match. To keep one folder of a build output, name the disposable folders beside it.

Who reads the classes: the guard reads only the disposable names, the entries without `/`, and
lets `rm -r` delete a path with such a name in it ([guard](guard.md#disposable-classes)); `jst tidy` removes a landed worktree's disposable files with
it, salvages its salvage and unclassified ones into the trash first, and keeps it for a keep one
([branches](branches-and-github.md#remove-what-is-finished-jst-tidy)); and the test cache's clean
check allows a disposable or salvage path hidden by an ignore rule outside the committed
`.gitignore` files. A path no entry classes is refused by the guard (unless a temporary or cache folder), salvaged by `jst tidy`, and
unclean for the test cache.

`worktrees.dir` (schema 5) names the folder, relative to the main checkout, where `jst start`
puts a worktree when it is not given `--path`.

## Rules for many projects: profiles

An organisation that adopts many projects the same way keeps its defaults and rules in a profile,
not in each file. `jst adopt --profile` applies one and records it in `adopt.profile`:
[Adopting a project](adopt.md).
