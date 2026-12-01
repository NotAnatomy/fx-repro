# fx-repro

Reduce a crashing FiveM (Cfx.re FXServer) server to a minimal, shareable reproduction, resource by resource.

**Status: early, partly usable.** `scan` reads a resources folder and prints its dependency graph. `plan` proposes the next dependency-closed bisection trial and keeps a state file. `record`, `status`, and `export` print `not implemented yet` and exit 1, so verdicts cannot be recorded from the CLI yet.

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
5. **Reduce.** Repeat plan and record until the crashing set is minimal.
6. **Export.** Write that set as a shareable repro.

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

`plan` scans `<resources-dir>` the same way as `scan`, then prints one trial: the resources to enable and the resources to disable. Apply it, try the crash, and (once `record` exists) record `crash`, `works`, or `unknown`. fx-repro assumes the server crashes with every resource enabled.

- Every enabled resource has its dependencies enabled, including a resource that `provide`s a dependency. System resources (`chat`, `monitor`, `webpack`, `yarn`) are not in the lists; FXServer supplies them.
- Resources in a dependency cycle are one unit: enabled or disabled together. `plan` warns about each cycle.
- A missing dependency is a warning. The resource that needs it is still a candidate, but FXServer will not start it.
- `--pin <name>` keeps a resource enabled in every trial and out of the search. Repeat it or use commas: `--pin core --pin map,voice`. Pinning a resource also pins everything it depends on (and so the rest of its cycle), with a warning. Nothing is pinned unless you ask. A name that is not a scanned resource is a usage error.
- The first trial enables a dependency-closed half of the candidates. Resources are put in dependency order (dependencies first; ties go to the smallest name), and the trial enables the prefix of that order whose size is closest to half. Expect about `ceil(log2(units))` trials; cycles that cannot be split make it less exact.
- After `crash`, the suspects shrink to what the trial enabled. After `works`, what the trial enabled stays on as a baseline and the suspects become what it disabled. After `unknown`, the same sets are proposed again under the next trial id. The search is done when one unit is left.

#### State file

The plan is saved to `<resources-dir>/.fx-repro/state.json` (or `--state <path>`); the folder is created as needed. FXServer and `scan` skip hidden folders, and `.fx-repro/` is in this repo's `.gitignore`. The file holds resource names and planner metadata only: no file contents, no `server.cfg` values.

- Running `plan` again prints the same trial until a verdict is recorded for it; then it prints the next one.
- The plan keeps its pins, so `--pin` may be left out on later runs. Different pins, a state file for another folder, a changed set of resources or dependencies, or a corrupt file is an error (exit 4). `--fresh` discards the file and starts over.

The format is documented in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md#state-file).

### `plan --json`

`--json` prints the state document plus `state_path`, `missing`, and `cycles` (abridged example below). Errors (exit 2 and 4) go to stderr as text, with nothing on stdout. Every list is an array, never `null`. `root` and `state_path` are absolute and use `/`.

```json
{
  "schema_version": 1,
  "root": "C:/FXServer/server-data/resources",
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

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success. For `scan` and `plan`: no missing dependencies or cycles. Warnings may still be listed. Help also exits 0. |
| 1 | The command is not implemented yet (`record`, `status`, `export`). |
| 2 | Usage error: unknown command or flag, wrong number of arguments, or `--pin` of a resource that was not found. |
| 3 | `scan` or `plan` finished and found missing dependencies or dependency cycles. `plan` still prints its trial and writes the state file. |
| 4 | The resources directory does not exist, is not a directory, or cannot be read; or the state file cannot be read or written, or is invalid (see `--fresh`). |

## Non-goals

- No automatic client-crash detection. The human confirms whether a crash is real.
- No redistribution of commercial or escrowed assets. An export names resources and dependency edges; it does not pack those files.
- No export of secrets: `server.cfg` keys, license keys, database URLs, or connection strings.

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
go test ./...
```

`CGO_ENABLED=0` is the intended release build: one static binary for Windows or Linux.

## AI assistance

Much of this code is written with AI coding agents; a human maintainer reviews and confirms behavior.
