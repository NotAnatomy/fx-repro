# Architecture

## Language

Go. fx-repro is a local CLI for server admins on Windows and Linux. The work is directory walks, small text manifests, a dependency graph, and a resumable history file. The standard library covers that, and `CGO_ENABLED=0` produces one static binary. Cross-compiling is `GOOS` and `GOARCH` with no C toolchain, so a release is a single file an admin downloads and runs.

Rust would also ship a static binary. It is more toolchain than this tool needs.

## What v1 is

No FiveM resource bisector exists. Owners still cut a resources folder down by hand. Most reports are client crashes, which this process cannot observe: the server stays up while the player's game dies. v1 is a guided bisect. The tool proposes the next dependency-closed set, the human runs that trial, and the human records `crash`, `works`, or `unknown`. Automatic crash detection is a later, optional step.

The search shape — bisection that keeps required dependencies enabled, driven by a human verdict — is the same idea as [Qendolin/mod-bisect-tool](https://github.com/Qendolin/mod-bisect-tool) (Minecraft, MPL-2.0). That project is design inspiration only. This repo copies none of its code.

## Modules

These packages are the whole layout. `scan`, `plan`, `record`, `status`, and `export` are implemented.

| Package | Job |
| --- | --- |
| `cmd/fx-repro` | Process entry point. Calls `internal/cli`. |
| `internal/cli` | Argument parsing, exit codes, and output: `scan`, `plan`, `record`, `status`, and `export` (human summary or `--json`). Loads the state file and writes files. |
| `internal/manifest` | Find resource folders the way FXServer does, and read `fxmanifest.lua` / `__resource.lua` as text for `dependency` and `provide` values. Never execute Lua. |
| `internal/graph` | Resources and their `dependency` / `dependencies` edges, resolved by name, FXServer system resource, or `provide`. Reports missing dependencies and cycles (strongly connected components). |
| `internal/planner` | Bisection. A trial set stays closed under required dependencies: enabling a resource enables what it requires, and a required resource stays while a dependent is still on. Replays recorded verdicts to find the next trial. |
| `internal/history` | The versioned state file: search space, current trial, and each verdict (`crash`, `works`, `unknown`), so a run can resume. |
| `internal/export` | Builds the export artifacts from the state file and, when it still matches, a fresh scan: the cfg snippet (`ensure` / `stop` lines) and the repro report (Markdown and `--json`). Resource names, relative paths, dependency edges, verdicts, and warnings only. No commercial or escrowed file bytes. No `server.cfg` secrets, license keys, or connection strings. Strips absolute paths from warnings. |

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

## Plan rules

`plan` builds on the resolved graph from `scan`; it does not read manifests itself.

- **Units.** Each dependency cycle (a strongly connected component from `graph.Cycles`) is one unit; every other resource is a unit of one. A unit is enabled or disabled as a whole.
- **Pins.** Pinned resources are enabled in every trial and are never suspects. A pin pulls in everything it depends on, transitively, which covers the rest of its cycle; each added pin is a warning. Nothing is pinned by default.
- **Candidates.** Every scanned resource that is not pinned. System resources and missing names are never candidates and never appear in a trial.
- **Order.** Units are sorted dependencies first (Kahn's algorithm). When several are ready, the unit with the smallest first member name goes next. Within a unit, names are sorted. `trial.enable` uses this order.
- **Split.** Given suspect units S in that order, the trial tests the prefix of S whose resource count is closest to half of S, never empty and never all of S; a tie goes to the larger prefix. A prefix of a dependency order is closed, so no closure step is needed. If cycles make an even half impossible, the trial says so (`uneven_split`). One unit cannot be split; the trial enables it whole (`single_unit`).
- **Search.** fx-repro assumes the full set crashes. Pins P, baseline B (initially empty), suspects S (initially all candidates). A trial enables P ∪ B ∪ H, with H the split of S, and disables every other candidate. `crash`: S becomes H. `works`: B becomes B ∪ H and S becomes S \ H. `unknown`: nothing changes; the same sets are proposed under the next trial id. P ∪ B ∪ S is always closed, so dependencies of the remaining suspects that sit in B stay enabled.
- **Done.** When S is empty, or one unit is left after at least one `crash` or `works`. The answer is S, given P and B enabled. `trial` then stays the last trial that got a verdict (or, with no candidates at all, a trial 1 that enables only the pins).
- **Estimate.** `steps_estimated` is `ceil(log2(units in S))`, at least 1, counting the current trial; 0 when done. It is an estimate: uneven splits and `unknown` verdicts add trials.
- **Replay.** The next trial is a pure function of the units, the pins, and the list of verdicts. Rerunning `plan` with the same inputs writes the same state.

`plan` exits 3 for missing dependencies or cycles, like `scan`, but still writes the state and prints the trial. It refuses an existing state file (exit 4, unless `--fresh`) when it is corrupt, has another `schema_version`, is for another `root`, was planned with other pins, or no longer matches the scanned resources and units.

## Record and status

`record` and `status` never build a plan; they need the state file `plan` wrote. `record` rescans the root, rebuilds the search with the stored pins, and applies the same checks as `plan`: same pins, candidates, and units. It then checks that the current trial has no verdict yet, that the search is not done, and that `trial` is what replaying `history` gives. It appends `{id: trial.id, verdict}`, replays the verdicts with the planner, and writes the new state, with warnings recomputed as `plan` does. Any refusal is exit 4 and leaves the file untouched.

`status` reads the file and prints it. It rescans only to note that the resources changed or cannot be opened; it never writes.

## Export

`export` reads the state file and never writes it. It rescans the root and rebuilds the search with the stored pins, only for relative paths, dependency edges, scan warnings, and the planner's order; it does not replay verdicts. If the scan fails or no longer matches the plan (the same check as `record`), it exports names from the state file and says so in a warning.

- **In progress:** `trial.enable` and `trial.disable` as stored.
- **Done with suspects:** pins ∪ baseline ∪ suspects, which is closed by construction, sorted by the planner's order (`Search.Order`, the order of `trial.enable`); every other candidate is disabled. The last trial is not used: after `works`, it did not include the culprit. Without a scan, the order is the pins, then the candidates in `units` order; pins never depend on candidates, so that is dependencies first too.
- **Done without suspects:** the last trial, reported as no crashing set found.

Outputs go through `history.WriteFile`, the same temporary-file-and-rename writer as the state file. It refuses any path whose last element is `server.cfg` (any case, trailing dots and spaces ignored). Warning messages are scrubbed: the absolute resources directory and home directory are replaced by name, and any other absolute path (`C:\`, `\\host`, `/a/b...`) by `<path>`.

## State file

Default path `<resources-dir>/.fx-repro/state.json`; `--state <path>` overrides it. FXServer and `scan` skip the hidden `.fx-repro` folder. The file is written to a temporary file in the same folder and renamed into place.

```json
{
  "schema_version": 1,
  "root": "..",
  "pinned": ["my-core"],
  "candidates": ["cyc-a", "cyc-b", "my-db", "my-hud"],
  "units": [{ "resources": ["cyc-a", "cyc-b"] }, { "resources": ["my-db"] }, { "resources": ["my-hud"] }],
  "trial": { "id": 2, "enable": ["my-core", "cyc-a", "cyc-b", "my-db"], "disable": ["my-hud"] },
  "history": [{ "id": 1, "verdict": "works" }],
  "baseline": ["cyc-a", "cyc-b"],
  "suspects": ["my-db", "my-hud"],
  "done": false,
  "steps_estimated": 1,
  "warnings": [{ "code": "cycle", "message": "cyc-a and cyc-b depend on each other; they are always enabled or disabled together" }]
}
```

| Field | Meaning |
| --- | --- |
| `schema_version` | `1`. Changes only when an existing field is removed or changes meaning. |
| `root` | `<resources-dir>`, with `/`: relative to the state file's folder (`..` for the default path), or absolute when no relative path exists (another drive on Windows). An absolute `root`, as earlier versions wrote, still loads; `plan` and `record` rewrite it as relative. Paths are resolved, then compared, so either form matches. |
| `pinned` | Pinned resources, including what pins pulled in. Sorted. |
| `candidates` | Every other scanned resource. Sorted. |
| `units` | Candidate units in dependency order; members sorted. |
| `trial` | `id` (from 1), `enable` (pins and tested resources, dependency order), `disable` (every other candidate, sorted). |
| `history` | One entry per trial, in order: `{"id": n, "verdict": "crash" \| "works" \| "unknown"}`. Ids are 1, 2, 3, ... `record` appends here. |
| `baseline` | Candidates kept on because a trial with them worked. Sorted. |
| `suspects` | Candidates that may still hold the cause. Sorted. |
| `done` | The search cannot narrow further. |
| `steps_estimated` | Trials left, counting the current one; see Plan rules. |
| `warnings` | `{code, message}`, the same as `plan --json`. |

Every list is an array, never `null`. The file holds resource names and planner metadata only: no file contents, no `server.cfg` values, license keys, or connection strings. When `trial.id` has an entry in `history` and `done` is false, the next `plan` run advances; otherwise it reprints the same trial. `warnings` are recomputed on every run.

## Trial loop

`scan` fills the graph from a resources directory. `plan` asks the planner for the first set and writes the state file. The human applies that set and tries the crash. `record` appends the verdict to `history`, replays it through the planner, writes the state, and prints the next set, until one unit is left. `status` shows where the search stands. `export` writes the current trial, or the smallest set still marked crashing with its dependency closure, as a cfg snippet and a shareable report.

That is the whole program. No plugin host, no embedded server, no crash watcher in v1.
