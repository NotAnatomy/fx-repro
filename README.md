# fx-repro

Reduce a crashing FiveM (Cfx.re FXServer) server to a minimal, shareable reproduction, resource by resource.

**Status: early, usable end to end.** `scan` reads a resources folder and prints its dependency graph. `plan` proposes the next dependency-closed bisection trial and keeps a state file. `record` records each trial's verdict and prints the next trial, until one unit is left. `status` shows where the search stands. `export` writes the trial, or the result, as a cfg snippet and a shareable report.

## The problem

A server crashes, or clients crash on connect, and the owner does not know which resource did it. The usual fix is manual: disable resources one by one, or disable half, restart, and repeat. That is the advice on the Cfx.re forum in [An MLO is causing a crash and idk which one](https://forum.cfx.re/t/an-mlo-is-causing-a-crash-and-idk-which-one-how-can-i-figure-this-out/5157230).

No FiveM resource bisector exists. The same hand narrowing shows up when people isolate client crashes in citizenfx/rfc discussions [#380](https://github.com/citizenfx/rfc/discussions/380) and [#162](https://github.com/citizenfx/rfc/discussions/162).

Most of the real demand is **client** crashes. The server process often stays up; the player's game dies, and only the human can say whether that trial crashed. v1 is an interactive, dependency-aware guided bisect: the tool proposes a reduced set that still includes required dependencies, and the human reports each trial as crash, works, or unknown. Automatic crash detection is a later, optional step. The tool never claims to detect client crashes itself.

## Goal

Read the server's resources and their manifests (`fxmanifest.lua` / `__resource.lua`), including dependencies. Propose reduced configurations that keep required dependencies. Let the operator record each trial, keep a history that can resume, and converge on a minimal repro they can share.

## Workflow

1. **Scan.** Read resource folders and manifests into a dependency graph.
2. **Plan.** Propose the next reduced set. The set stays closed under required dependencies.
3. **Trial.** The human applies that set and tries to reproduce the crash.
4. **Record.** The human marks the trial crash, works, or unknown.
5. **Reduce.** `record` prints the next set. Repeat trial and record until one unit is left.
6. **Export.** Write that set as a cfg snippet and a shareable repro report.

### Walkthrough

```sh
fx-repro scan resources            # check the dependency graph
fx-repro plan resources            # trial 1; writes resources/.fx-repro/state.json
fx-repro export resources          # writes resources/.fx-repro/trial.cfg and repro.md
```

Copy your `server.cfg` to a test cfg (say `test.cfg`), replace its `ensure` and `start` lines with `exec resources/.fx-repro/trial.cfg`, and start FXServer with `+exec test.cfg`. Your real `server.cfg` is not touched. Try the crash, then:

```sh
fx-repro record crash resources    # or works, or unknown; prints the next trial
fx-repro export resources          # refresh trial.cfg for the next trial
fx-repro status resources          # where the search stands
```

Repeat until `record` says the search is done. A last `export` writes the minimal set to `trial.cfg` and the report to share to `repro.md`.

## Usage

### scan

```sh
fx-repro scan [--json] <resources-dir>
```

`scan` finds resources the way FXServer does and prints each resource, its dependency edges, missing dependencies, dependency cycles, and warnings.

- A folder named in square brackets, like `[gameplay]`, is a category. Its contents are scanned to any depth. Any other folder is one resource, named after the folder (not after a `name` line in the manifest). fx-repro does not look for resources inside a resource folder.
- `fxmanifest.lua` is read when present; otherwise `__resource.lua`. With both, only `fxmanifest.lua` counts.
- Manifests are read as text. Lua is never run.
- `dependency 'x'`, `dependency("x")`, `dependency { ... }`, and `dependencies { ... }` declare dependencies, with any quoting (`'`, `"`, `[[ ]]`). Commented-out lines do not count. `dependencies 'x'` (plural with a single string) is a warning: FXServer never reads it.
- A dependency is satisfied by a resource of that name, by a resource bundled with FXServer (`chat`, `monitor`, `webpack`, `yarn`), or by a resource that declares `provide 'x'`. Values starting with `/`, such as `/server:5848` or `/onesync`, are server constraints and are listed, not resolved.
- `.git`, hidden folders, and `txadmin` are skipped. `chat`, `yarn`, and `webpack` folders are skipped with a warning, because FXServer uses its own copies.
- Links that resolve outside `<resources-dir>` are not followed.
- A manifest fx-repro cannot read, or a folder with no manifest, is a warning. The scan keeps going.

### `scan --json`

`--json` prints one JSON document on stdout (abridged example below: only one of the three resources is shown). Errors (exit 2 and 4) go to stderr as text, with nothing on stdout. Every list is an array, never `null`. Resources are sorted by name; `path` is relative to `<resources-dir>` and always uses `/`.

```json
{
  "schema_version": 1,
  "root": "resources",
  "summary": { "ok": false, "resources": 3, "edges": 2, "missing": 1, "cycles": 0, "warnings": 1 },
  "resources": [
    {
      "name": "my-hud",
      "path": "[gameplay]/my-hud",
      "categories": ["[gameplay]"],
      "manifest": "fxmanifest.lua",
      "dependencies": [
        { "name": "my-core", "status": "resolved", "target": "my-core" },
        { "name": "mysql-async", "status": "provided", "target": "my-db" },
        { "name": "my-missing", "status": "missing" }
      ],
      "constraints": ["/server:5848"],
      "provides": [],
      "dependents": []
    }
  ],
  "edges": [
    { "from": "my-hud", "to": "my-core", "declared": "my-core" },
    { "from": "my-hud", "to": "my-db", "declared": "mysql-async" }
  ],
  "missing": [{ "resource": "my-hud", "dependency": "my-missing" }],
  "cycles": [],
  "warnings": [{ "code": "parse_error", "resource": "my-db", "path": "[db]/my-db/fxmanifest.lua", "line": 7, "message": "unfinished string starting here" }]
}
```

- `status` is `resolved`, `provided` (another resource `provide`s the name), `system` (bundled with FXServer), or `missing`. `target` is omitted when missing.
- `edges` link scanned resources only. `declared` is the name in the manifest, which differs from `to` when it resolved through `provide`.
- A cycle looks like `{ "resources": ["a", "b"], "path": ["a", "b", "a"] }`: `resources` is a group that all depend on each other, sorted; `path` is one concrete loop through them. A resource that depends on itself is a cycle of one.
- `warnings[].code` is one of `no_manifest`, `both_manifests`, `category_manifest`, `duplicate_resource`, `system_resource_folder`, `outside_root`, `symlink_loop`, `unreadable`, `manifest_too_large`, `parse_error`, `non_literal`, `ignored_directive`, `conditional_directive`, or `directive_in_function`. `resource` and `line` are omitted when they do not apply.
- `schema_version` changes only when an existing field is removed or changes meaning.

### plan

```sh
fx-repro plan [--json] [--pin <name>]... [--state <path>] [--fresh] <resources-dir>
```

`plan` scans `<resources-dir>` the same way as `scan`, then prints one trial: the resources to enable and the resources to disable. Apply it, try the crash, and run `record` with `crash`, `works`, or `unknown`. fx-repro assumes the server crashes with every resource enabled.

- Every enabled resource has its dependencies enabled, including a resource that `provide`s a dependency. System resources (`chat`, `monitor`, `webpack`, `yarn`) are not in the lists; FXServer supplies them.
- Resources in a dependency cycle are one unit: enabled or disabled together. `plan` warns about each cycle.
- A missing dependency is a warning. The resource that needs it is still a candidate, but FXServer will not start it.
- `--pin <name>` keeps a resource enabled in every trial and out of the search. Repeat it or use commas: `--pin core --pin map,voice`. Pinning a resource also pins everything it depends on (and so the rest of its cycle), with a warning. Nothing is pinned unless you ask. A name that is not a scanned resource is a usage error.
- The first trial enables a dependency-closed half of the candidates. Resources are put in dependency order (dependencies first; ties go to the smallest name), and the trial enables the prefix of that order whose size is closest to half. Expect about `ceil(log2(units))` trials; cycles that cannot be split make it less exact.
- After `crash`, the suspects shrink to what the trial enabled. After `works`, what the trial enabled stays on as a baseline and the suspects become what it disabled. After `unknown`, the same sets are proposed again under the next trial id. The search is done when one unit is left.

#### State file

The plan is saved to `<resources-dir>/.fx-repro/state.json` (or `--state <path>`); the folder is created as needed. FXServer and `scan` skip hidden folders, and `.fx-repro/` is in this repo's `.gitignore`. The file holds resource names and planner metadata only: no file contents, no `server.cfg` values.

- `root` is stored relative to the state file's folder when possible (`..` for the default path), so moving the whole server folder keeps the plan. Older files with an absolute `root` still load.
- Running `plan` again prints the same trial until a verdict is recorded for it; then it prints the next one.
- The plan keeps its pins, so `--pin` may be left out on later runs. Different pins, a state file for another folder, a changed set of resources or dependencies, or a corrupt file is an error (exit 4). `--fresh` discards the file and starts over.

The format is documented in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md#state-file).

### `plan --json`

`--json` prints the state document plus `state_path`, `missing`, and `cycles` (abridged example below). Errors (exit 2 and 4) go to stderr as text, with nothing on stdout. Every list is an array, never `null`. `root` is relative to the state file's folder (or absolute, when no relative path exists, such as another drive on Windows); `state_path` is absolute. Both use `/`.

```json
{
  "schema_version": 1,
  "root": "..",
  "pinned": ["my-core"],
  "candidates": ["my-db", "my-garage", "my-hud", "my-map"],
  "units": [{ "resources": ["my-db"] }, { "resources": ["my-garage"] }, { "resources": ["my-hud"] }, { "resources": ["my-map"] }],
  "trial": { "id": 1, "enable": ["my-core", "my-db", "my-garage"], "disable": ["my-hud", "my-map"] },
  "history": [],
  "baseline": [],
  "suspects": ["my-db", "my-garage", "my-hud", "my-map"],
  "done": false,
  "steps_estimated": 2,
  "warnings": [{ "code": "missing_dependency", "message": "my-hud needs \"my-missing\", which no scanned resource is named or provides; FXServer will not start my-hud" }],
  "state_path": "C:/FXServer/server-data/resources/.fx-repro/state.json",
  "missing": [{ "resource": "my-hud", "dependency": "my-missing" }],
  "cycles": []
}
```

- `trial.enable` is in dependency order (dependencies first), then by name. `trial.disable` is sorted by name.
- `missing` and `cycles` have the same shape as in `scan --json`.
- `warnings[].code` is one of `cycle`, `missing_dependency`, `pinned_dependency`, `pinned_cycle`, `uneven_split`, `single_unit`, or `scan_warnings` (the scan had warnings; run `scan` to see them).
- `schema_version` changes only when an existing field is removed or changes meaning.

### record

```sh
fx-repro record [--json] [--state <path>] <crash|works|unknown> [<resources-dir>]
```

`record` gives the current trial its verdict, advances the search, saves the state file, and prints the next trial. When one unit is left, it names it: that unit, with the pins and the baseline enabled, is the crash. If the last trial with every candidate enabled worked, the crash did not reproduce.

- `crash`: the crash happened with only the trial's resources enabled. `works`: it did not. `unknown`: the trial could not be judged; the next trial repeats the same sets under a new id. Verdicts are exactly these lowercase words.
- The state file is `--state <path>`, else `<resources-dir>/.fx-repro/state.json`, else `./.fx-repro/state.json`. Without `<resources-dir>`, the state file's `root` is used. A `<resources-dir>` that is not the plan's root is an error (exit 4).
- `record` scans the resources again. If they or their dependencies changed since the plan, it refuses (exit 4); start over with `plan --fresh`.
- Each trial gets one verdict. `record` refuses (exit 4) when the trial already has one, or the search is done. It never overwrites a verdict.
- With no state file, run `plan` first. `record` does not take `--pin` or `--fresh`.
- `--json` prints the same document as `plan --json`, for the new state. Errors (exit 2 and 4) go to stderr as text, with nothing on stdout.

### status

```sh
fx-repro status [--json] [--state <path>] [<resources-dir>]
```

`status` prints the plan's resources, the verdicts so far, the warnings, and either the current trial with its suspects and the estimated trials left, or the result when the search is done. It finds the state file and resources directory the same way as `record`, and never writes the file.

- It scans the resources again only to add a note when they changed since the plan (so `record` would refuse) or when the directory cannot be opened. Either way it still prints the state file and exits 0.
- `--json` prints the state document plus `state_path`: the fields of `plan --json` without `missing` and `cycles`, since `status` reports the file as it is. Errors (exit 2 and 4) go to stderr as text, with nothing on stdout.

### export

```sh
fx-repro export [--json] [--state <path>] [--cfg <path>] [--report <path>] [<resources-dir>]
```

`export` writes two files from the state file. It finds the state file and resources directory the same way as `record`, and never changes the state file.

- **Cfg snippet** (`--cfg`, default `trial.cfg` next to the state file): a comment header, then `ensure` for each enabled resource (dependencies first) and `stop` for each disabled one. Paste it into a separate cfg or `exec` it from one; do not replace `server.cfg` with it. A name with a space or other special character is double-quoted; a name with a `"` or a control character cannot be a cfg argument and is written as a comment. Nothing else is written: no `server.cfg` keys, no license keys, no URLs.
- **Repro report** (`--report`, default `repro.md` next to the state file): Markdown to paste on a forum or into an issue. It says whether the search is done, then lists what to enable and disable, the culprit or suspects, the baseline, the pins, the verdicts, the dependency edges among the enabled resources, and the planner and scan warnings.
- **Which set.** While the search goes on, both files are the current trial, and the report says it is not a final repro. When it is done, they enable the pins, the baseline, and the resources it narrowed to, in dependency order, and stop every other candidate. That set is not always the last trial: after a `works` verdict, the culprit was found by elimination. When the crash did not reproduce, they are the last trial tested, and the report says no crashing set was found.
- **Nothing private.** The report has resource names, paths relative to `<resources-dir>` (with `/`), edges, verdicts, and warnings. It never has the state file path or an absolute path: the resources directory and home directory in a warning become `<resources-dir>` and `<home>`, and any other absolute path becomes `<path>`.
- `export` scans the resources again for paths and edges. If the directory cannot be opened, or changed since the plan, it still exports names from the state file, with a `resources_unavailable` or `resources_changed` warning and no paths or edges.
- `-` writes the cfg (`--cfg -`) or the report (`--report -`) to stdout instead, and the summary goes to stderr. Both on stdout is a usage error.
- **server.cfg.** `export` never creates, overwrites, or edits a file named `server.cfg` (any case, in any folder). Naming one with `--cfg` or `--report` is refused with exit 4 before anything is written. A file is written to a temporary file and renamed into place, so a link at the output path is replaced, not followed. `plan` and `record` refuse a `--state` named `server.cfg` the same way.

### `export --json`

`--json` prints the report as one JSON document instead of the summary; the cfg and Markdown files are still written. `--json` with `--cfg -` or `--report -` is a usage error. Errors (exit 2 and 4) go to stderr as text, with nothing on stdout. Every list is an array, never `null`. Abridged example (a search that narrowed to `my-hud`):

```json
{
  "schema_version": 1,
  "done": true,
  "result": "repro",
  "trial_id": 3,
  "enable": ["my-core", "my-db", "my-hud"],
  "disable": ["my-garage", "my-map"],
  "pinned": ["my-core"],
  "baseline": ["my-db"],
  "suspects": ["my-hud"],
  "history": [{ "id": 1, "verdict": "crash" }, { "id": 2, "verdict": "works" }, { "id": 3, "verdict": "works" }],
  "resources": [{ "name": "my-hud", "path": "[gameplay]/my-hud" }],
  "edges": [{ "from": "my-hud", "to": "my-core", "declared": "my-core" }],
  "warnings": [{ "code": "parse_error", "resource": "my-db", "path": "[db]/my-db/fxmanifest.lua", "line": 7, "message": "unfinished string starting here" }]
}
```

- `result` is `in_progress` (the current trial), `repro` (done; `enable` is the minimal crashing set), or `no_repro` (done without a crashing set; `enable` is the last trial).
- `enable` is in dependency order; `disable` is sorted. `suspects` is the culprit when `result` is `repro`.
- `resources` lists the enabled resources with their `path`, as in `scan --json`; it and `edges` are empty when the resources could not be scanned.
- `warnings` has the plan's warnings, the scan's warnings (with `resource`, `path`, and `line` when they apply), and `resources_unavailable` or `resources_changed` from `export`.
- There is no `root` or `state_path`: they are machine paths.
- `schema_version` changes only when an existing field is removed or changes meaning.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success. For `scan` and `plan`: no missing dependencies or cycles. Warnings may still be listed. `record`, `status`, and `export` exit 0 whenever they succeed. Help also exits 0. |
| 2 | Usage error: unknown command or flag, wrong number of arguments, `--pin` of a resource that was not found, a verdict that is not `crash`, `works`, or `unknown`, two `export` outputs on stdout, or two `export` outputs that are the same file. |
| 3 | `scan` or `plan` finished and found missing dependencies or dependency cycles. `plan` still prints its trial and writes the state file. |
| 4 | The resources directory does not exist, is not a directory, or cannot be read; the state file is missing, cannot be read or written, is invalid, or is for another resources directory (see `--fresh`); `record` refused: the search is done, the trial already has a verdict, or the resources changed; or `export` refused a file named `server.cfg` or could not write a file. |

## Non-goals

- No automatic client-crash detection. The human confirms whether a crash is real.
- No redistribution of commercial or escrowed assets. An export names resources and dependency edges; it does not pack those files.
- No export of secrets: `server.cfg` keys, license keys, database URLs, or connection strings. fx-repro never reads or writes `server.cfg`.

## Neighbors

These solve different jobs. They are complementary, not competitors.

- [fivem-server-doctor-mcp](https://github.com/mkcrw/fivem-server-doctor-mcp) — static checks of config, manifests, and logs.
- [fivem-mcp](https://github.com/eeharumt/fivem-mcp) — live RCON control of a running server.

## Design inspiration

[Qendolin/mod-bisect-tool](https://github.com/Qendolin/mod-bisect-tool) (Minecraft, MPL-2.0) is the prior art for a guided, dependency-aware mod bisect. It is design inspiration only. This repo copies none of its code.

## Build

Requires Go 1.22.

```sh
go build -o fx-repro ./cmd/fx-repro
./fx-repro scan tests/fixtures
./fx-repro plan --state /tmp/fx-repro-state.json tests/fixtures
./fx-repro record --state /tmp/fx-repro-state.json crash
./fx-repro status --state /tmp/fx-repro-state.json
./fx-repro export --state /tmp/fx-repro-state.json --cfg -
go test ./...
```

`CGO_ENABLED=0` is the intended release build: one static binary for Windows or Linux.

## AI assistance

Much of this code is written with AI coding agents; a human maintainer reviews and confirms behavior.
