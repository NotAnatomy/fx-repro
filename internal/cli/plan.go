package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/Anatomydotexe/fx-repro/internal/graph"
	"github.com/Anatomydotexe/fx-repro/internal/history"
	"github.com/Anatomydotexe/fx-repro/internal/manifest"
	"github.com/Anatomydotexe/fx-repro/internal/planner"
)

const planHelpText = `Usage:
  fx-repro plan [--json] [--pin <name>]... [--state <path>] [--fresh] <resources-dir>

Scans <resources-dir> like "fx-repro scan" and proposes the next bisection
trial: which resources to enable and which to disable.

  - An enabled resource always has its dependencies enabled too.
  - Resources in a dependency cycle are enabled or disabled together.
  - Pinned resources are always enabled and never suspected. Pinning a
    resource also pins everything it depends on.
  - Progress is kept in a state file. Running plan again prints the same
    trial until "fx-repro record" gives it a verdict. An existing plan keeps
    its pins; --pin may be left out.

Flags:
  --pin <name>    Always enable <name>. Repeat it, or separate names with commas
  --state <path>  State file (default <resources-dir>/.fx-repro/state.json)
  --fresh         Start a new plan, replacing an existing state file
  --json          Print one JSON document (schema_version 1) instead of the summary
  -h, --help      Show this help

` + exitCodesText

func runPlan(args []string, stdout, stderr io.Writer) int {
	f, code, ok := parseFlags("plan", planHelpText, args, stdout, stderr)
	if !ok {
		return code
	}
	if len(f.args) != 1 {
		return usage(stderr, "plan", planHelpText, "expected exactly one resources directory, got %d", len(f.args))
	}
	dir := f.args[0]
	if f.state == "" {
		f.state = defaultState(dir)
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(stderr, "plan: "+format+"\n", a...)
		return code
	}

	scan, err := manifest.Discover(dir)
	if err != nil {
		return fail(ExitIO, "%v", err)
	}
	g := graph.Build(nodes(scan))
	root, err := storedRoot(f.state, dir)
	if err != nil {
		return fail(ExitIO, "%v", err)
	}

	var old *history.State
	if !f.fresh {
		old, err = history.Read(f.state)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			old = nil
		case err != nil:
			return fail(ExitIO, "%v (use --fresh to start over)", err)
		default:
			if err := checkRoot(old, f.state, dir); err != nil {
				return fail(ExitIO, "%v (use --state for a separate file, or --fresh to start over)", err)
			}
		}
	}

	pins := f.pins
	if old != nil && len(pins) == 0 {
		pins = old.Pinned
	}
	search, err := planner.New(g, pins)
	if err != nil {
		if len(f.pins) == 0 {
			return fail(ExitIO, "state file %q pins a resource that is gone: %v (use --fresh to start over)", f.state, err)
		}
		return fail(ExitUsage, "--pin: %v in %s", err, dir)
	}

	var entries []history.Entry
	if old != nil {
		if len(f.pins) > 0 && !reflect.DeepEqual(old.Pinned, search.Pinned) {
			return fail(ExitIO, "state file %q was planned with pins [%s], not [%s] (pass the same --pin, or --fresh to start over)",
				f.state, strings.Join(old.Pinned, ", "), strings.Join(search.Pinned, ", "))
		}
		if stale(old, search) {
			return fail(ExitIO, "resources or their dependencies changed since state file %q was written (use --fresh to start over)", f.state)
		}
		entries = old.History
	}
	step, err := search.Next(verdicts(entries))
	if err != nil {
		return fail(ExitIO, "state file %q: %v (use --fresh to start over)", f.state, err)
	}

	st := newState(root, search, entries, step, len(scan.Warnings))
	if err := history.Write(f.state, st); err != nil {
		return fail(ExitIO, "%v", err)
	}

	if f.asJSON {
		if err := writePlanJSON(stdout, st, f.state, g); err != nil {
			return fail(ExitIO, "%v", err)
		}
	} else {
		writeSummary(stdout, "Plan for "+dir, st)
		writeOutcome(stdout, st)
		writeNext(stdout, st, dir, f.state)
	}
	if len(g.Missing) > 0 || len(g.Cycles) > 0 {
		return ExitIssues
	}
	return ExitOK
}

// planJSON is the state document plus where it was written and the graph
// problems behind its warnings. plan and record print it.
type planJSON struct {
	history.State
	StatePath string        `json:"state_path"`
	Missing   []missingJSON `json:"missing"`
	Cycles    []cycleJSON   `json:"cycles"`
}

func writePlanJSON(w io.Writer, st *history.State, statePath string, g *graph.Graph) error {
	abs, err := filepath.Abs(statePath)
	if err != nil {
		return err
	}
	doc := planJSON{State: *st, StatePath: filepath.ToSlash(abs), Missing: []missingJSON{}, Cycles: []cycleJSON{}}
	for _, m := range g.Missing {
		doc.Missing = append(doc.Missing, missingJSON{Resource: m.Resource, Dependency: m.Dependency})
	}
	for _, c := range g.Cycles {
		doc.Cycles = append(doc.Cycles, cycleJSON{Resources: c.Members, Path: c.Path})
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}
