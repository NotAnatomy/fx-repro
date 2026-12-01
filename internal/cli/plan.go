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
    trial until a verdict is recorded for it. An existing plan keeps its
    pins; --pin may be left out.

Flags:
  --pin <name>    Always enable <name>. Repeat it, or separate names with commas
  --state <path>  State file (default <resources-dir>/.fx-repro/state.json)
  --fresh         Start a new plan, replacing an existing state file
  --json          Print one JSON document (schema_version 1) instead of the summary
  -h, --help      Show this help

` + exitCodesText

type planFlags struct {
	asJSON bool
	fresh  bool
	pins   []string
	state  string
	dir    string
}

func parsePlanFlags(args []string, stdout, stderr io.Writer) (planFlags, int, bool) {
	var f planFlags
	var positional []string
	usage := func(format string, a ...any) (planFlags, int, bool) {
		fmt.Fprintf(stderr, "plan: "+format+"\n\n%s", append(a, planHelpText)...)
		return f, ExitUsage, false
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		flag, value, hasValue := strings.Cut(a, "=")
		switch {
		case a == "--":
			positional = append(positional, args[i+1:]...)
			i = len(args)
		case isHelp(a):
			fmt.Fprint(stdout, planHelpText)
			return f, ExitOK, false
		case a == "--json" || a == "-json":
			f.asJSON = true
		case a == "--fresh" || a == "-fresh":
			f.fresh = true
		case flag == "--pin" || flag == "-pin" || flag == "--state" || flag == "-state":
			if !hasValue {
				if i+1 == len(args) {
					return usage("%s needs a value", flag)
				}
				i++
				value = args[i]
			}
			if strings.HasSuffix(flag, "state") {
				if value == "" {
					return usage("%s needs a path", flag)
				}
				f.state = value
				continue
			}
			before := len(f.pins)
			for _, name := range strings.Split(value, ",") {
				if name = strings.TrimSpace(name); name != "" {
					f.pins = append(f.pins, name)
				}
			}
			if len(f.pins) == before {
				return usage("%s needs a resource name", flag)
			}
		case strings.HasPrefix(a, "-") && a != "-":
			return usage("unknown flag %q", a)
		default:
			positional = append(positional, a)
		}
	}
	if len(positional) != 1 {
		return usage("expected exactly one resources directory, got %d", len(positional))
	}
	f.dir = positional[0]
	if f.state == "" {
		f.state = filepath.Join(f.dir, ".fx-repro", "state.json")
	}
	return f, 0, true
}

func runPlan(args []string, stdout, stderr io.Writer) int {
	f, code, ok := parsePlanFlags(args, stdout, stderr)
	if !ok {
		return code
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(stderr, "plan: "+format+"\n", a...)
		return code
	}

	scan, err := manifest.Discover(f.dir)
	if err != nil {
		return fail(ExitIO, "%v", err)
	}
	g := graph.Build(nodes(scan))
	root, err := filepath.Abs(f.dir)
	if err != nil {
		return fail(ExitIO, "%v", err)
	}
	root = filepath.ToSlash(root)

	var old *history.State
	if !f.fresh {
		old, err = history.Read(f.state)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			old = nil
		case err != nil:
			return fail(ExitIO, "%v (use --fresh to start over)", err)
		case old.Root != root:
			return fail(ExitIO, "state file %q is for %s, not %s (use --state for a separate file, or --fresh to start over)", f.state, old.Root, root)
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
		return fail(ExitUsage, "--pin: %v in %s", err, f.dir)
	}
	units := []history.Unit{}
	for _, u := range search.Units {
		units = append(units, history.Unit{Resources: u})
	}

	var entries []history.Entry
	var verdicts []string
	if old != nil {
		if !reflect.DeepEqual(old.Pinned, search.Pinned) {
			return fail(ExitIO, "state file %q was planned with pins [%s], not [%s] (pass the same --pin, or --fresh to start over)",
				f.state, strings.Join(old.Pinned, ", "), strings.Join(search.Pinned, ", "))
		}
		if !reflect.DeepEqual(old.Candidates, search.Candidates) || !reflect.DeepEqual(old.Units, units) {
			return fail(ExitIO, "resources or their dependencies changed since state file %q was written (use --fresh to start over)", f.state)
		}
		entries = old.History
		for _, e := range entries {
			verdicts = append(verdicts, e.Verdict)
		}
	}
	step, err := search.Next(verdicts)
	if err != nil {
		return fail(ExitIO, "state file %q: %v (use --fresh to start over)", f.state, err)
	}

	warnings := []history.Warning{}
	for _, w := range append(append([]planner.Warning{}, search.Warnings...), step.Warnings...) {
		warnings = append(warnings, history.Warning(w))
	}
	if n := len(scan.Warnings); n > 0 {
		warnings = append(warnings, history.Warning{Code: "scan_warnings", Message: fmt.Sprintf(
			"scan reported %s; run \"fx-repro scan\" to see them", plural(n, "warning", "warnings"))})
	}
	st := &history.State{
		SchemaVersion:  history.SchemaVersion,
		Root:           root,
		Pinned:         search.Pinned,
		Candidates:     search.Candidates,
		Units:          units,
		Trial:          history.Trial(step.Trial),
		History:        entries,
		Baseline:       step.Baseline,
		Suspects:       step.Suspects,
		Done:           step.Done,
		StepsEstimated: step.Estimate,
		Warnings:       warnings,
	}
	if err := history.Write(f.state, st); err != nil {
		return fail(ExitIO, "%v", err)
	}

	if f.asJSON {
		if err := writePlanJSON(stdout, st, f.state, g); err != nil {
			return fail(ExitIO, "%v", err)
		}
	} else {
		writePlanHuman(stdout, f, st, step, len(g.Resources))
	}
	if len(g.Missing) > 0 || len(g.Cycles) > 0 {
		return ExitIssues
	}
	return ExitOK
}

// planJSON is the state document plus where it was written and the graph
// problems behind its warnings.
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

func writePlanHuman(w io.Writer, f planFlags, st *history.State, step planner.Step, resources int) {
	fmt.Fprintf(w, "Plan for %s: %s, %d pinned, %s\n", f.dir,
		plural(resources, "resource", "resources"), len(st.Pinned), plural(len(st.Candidates), "candidate", "candidates"))
	if len(st.Pinned) > 0 {
		fmt.Fprintf(w, "Pinned: %s\n", strings.Join(st.Pinned, ", "))
	}
	if len(st.History) > 0 {
		var recorded []string
		for _, e := range st.History {
			recorded = append(recorded, fmt.Sprintf("trial %d %s", e.ID, e.Verdict))
		}
		fmt.Fprintf(w, "Recorded: %s\n", strings.Join(recorded, ", "))
	}

	if len(st.Warnings) > 0 {
		fmt.Fprintf(w, "\nWarnings (%d)\n", len(st.Warnings))
		for _, warn := range st.Warnings {
			fmt.Fprintf(w, "  %s [%s]\n", warn.Message, warn.Code)
		}
	}

	fmt.Fprintln(w)
	switch {
	case len(st.Candidates) == 0 && resources == 0:
		fmt.Fprintln(w, "Nothing to bisect: no resources found.")
	case len(st.Candidates) == 0:
		fmt.Fprintln(w, "Nothing to bisect: every resource is pinned.")
	case step.Done && len(st.Suspects) == 0:
		fmt.Fprintf(w, "Done: trial %d enabled every candidate and worked, so the crash did not reproduce.\n", st.Trial.ID)
	case step.Done:
		fmt.Fprintf(w, "Done after %s: narrowed to %s.\n", plural(len(st.History), "trial", "trials"), strings.Join(st.Suspects, ", "))
		if len(st.Baseline) > 0 {
			fmt.Fprintf(w, "Baseline kept enabled with it: %s\n", strings.Join(st.Baseline, ", "))
		}
		fmt.Fprintln(w, "Next: fx-repro export will write this set (not implemented yet).")
	default:
		if step.Retry {
			fmt.Fprintf(w, "Trial %d repeats trial %d, which was recorded unknown.\n", st.Trial.ID, st.Trial.ID-1)
		}
		fmt.Fprintf(w, "Trial %d: enable %d, disable %d (about %s left, counting this one)\n",
			st.Trial.ID, len(st.Trial.Enable), len(st.Trial.Disable), plural(st.StepsEstimated, "trial", "trials"))
		fmt.Fprintln(w, "\nEnable (dependencies first)")
		for _, name := range st.Trial.Enable {
			fmt.Fprintf(w, "  %s\n", name)
		}
		fmt.Fprintln(w, "\nDisable")
		if len(st.Trial.Disable) == 0 {
			fmt.Fprintln(w, "  (none)")
		}
		for _, name := range st.Trial.Disable {
			fmt.Fprintf(w, "  %s\n", name)
		}
	}

	fmt.Fprintf(w, "\nState: %s\n", f.state)
	if !step.Done {
		fmt.Fprintln(w, "Next: start the server with only the enabled resources, try the crash, then run")
		fmt.Fprintln(w, "  fx-repro record crash|works|unknown   (not implemented yet)")
	}
}
