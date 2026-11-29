# Architecture

## Language

Go. fx-repro is a local CLI for server admins on Windows and Linux. The work is directory walks, small text manifests, a dependency graph, and a resumable history file. The standard library covers that, and `CGO_ENABLED=0` produces one static binary. Cross-compiling is `GOOS` and `GOARCH` with no C toolchain, so a release is a single file an admin downloads and runs.

Rust would also ship a static binary. It is more toolchain than this tool needs.

## What v1 is

No FiveM resource bisector exists. Owners still cut a resources folder down by hand. Most reports are client crashes, which this process cannot observe: the server stays up while the player's game dies. v1 is a guided bisect. The tool proposes the next dependency-closed set, the human runs that trial, and the human records `crash`, `works`, or `unknown`. Automatic crash detection is a later, optional step.

The search shape — bisection that keeps required dependencies enabled, driven by a human verdict — is the same idea as [Qendolin/mod-bisect-tool](https://github.com/Qendolin/mod-bisect-tool) (Minecraft, MPL-2.0). That project is design inspiration only. This repo copies none of its code.

## Modules

These packages are the planned layout. `cmd/fx-repro`, `internal/cli`, `internal/manifest`, and `internal/graph` exist today; `scan` is the only implemented command.

| Package | Job |
| --- | --- |
| `cmd/fx-repro` | Process entry point. Calls `internal/cli`. |
| `internal/cli` | Argument parsing, exit codes, and output: `scan` (human summary or `--json`); `plan`, `record`, `status`, `export` stubs. |
| `internal/manifest` | Find resource folders the way FXServer does, and read `fxmanifest.lua` / `__resource.lua` as text for `dependency` and `provide` values. Never execute Lua. |
| `internal/graph` | Resources and their `dependency` / `dependencies` edges, resolved by name, FXServer system resource, or `provide`. Reports missing dependencies and cycles (strongly connected components). |
| `internal/planner` | Delta-debugging / bisection. A trial set stays closed under required dependencies: enabling a resource enables what it requires, and a required resource stays while a dependent is still on. |
| `internal/history` | Local record of each trial (`crash`, `works`, `unknown`) so a run can resume. |
| `internal/export` | Minimal shareable repro: resource names and dependency edges. No commercial or escrowed file bytes. No `server.cfg` secrets, license keys, or connection strings. |

## Scan rules

`scan` copies FXServer's own rules rather than guessing. The sources, in [citizenfx/fivem](https://github.com/citizenfx/fivem) (read at commit `8cbec36`, November 2026):

- **Discovery** — `code/components/citizen-server-impl/src/ServerResourceList.cpp` (`ScanResources`). Breadth-first. A folder whose name starts with `[` and ends with `]` is a category and is scanned; any other folder is a resource named after the folder. `.git`, hidden folders, and `txadmin` are skipped; `chat`, `yarn`, and `webpack` are skipped in favor of FXServer's `system_resources` copies. The first folder found with a name wins; later ones are duplicates. A category that holds a manifest is a warning and is still a category. FXServer reads directory entries in the OS's order; fx-repro sorts them by name so results are stable.
- **Manifest precedence** — `code/components/citizen-resources-metadata-lua/src/LuaMetaDataLoader.cpp`. `fxmanifest.lua` is tried first; `__resource.lua` only when it does not exist.
- **Directive semantics** — `data/shared/citizen/scripting/resource_init.lua`. A call with a string stores the value under the call's name; a call with a table stores each array entry under the name minus one trailing `s`. A chained second argument is stored as `<key>_extra`.
- **Which keys are dependencies** — `code/components/citizen-resources-core/src/ResourceDependencyLoader.cpp` reads `dependency` and `dependencie`. So `dependencies 'x'` (string) is never read; fx-repro warns about it.
- **Constraints** — `ResourceManagerConstraintsComponent.cpp`: any value starting with `/` is a server constraint, not a resource.
- **`provide`** — `ResourceManager.cpp`: a name with no matching resource resolves to a resource that `provide`s it.
- **System resources** — `ext/system-resources` (`chat`, `webpack`, `yarn`) and its `manifest.json` (`monitor`) ship with FXServer and satisfy dependencies.

fx-repro's own additions: it never follows a link that resolves outside the scanned directory, and it reads manifests with a small Lua tokenizer instead of running them. A dependency inside a function body is not counted; one inside an `if` or loop is counted with a warning. An argument that is not a literal string (a variable, a concatenation) is a warning, not a guess.

FXServer starts a dependency that is already `Starting` without error, so a cycle does not by itself stop a server. `scan` still reports cycles: every resource in one has to be enabled or disabled together, which the planner must know.

## Trial loop

`scan` fills the graph from a resources directory. `plan` asks the planner for the next set. The human applies that set and tries the crash. `record` stores the verdict. `plan` repeats on what is still unknown. `export` writes the smallest set still marked crashing, plus its dependency closure.

That is the whole program. No plugin host, no embedded server, no crash watcher in v1.
