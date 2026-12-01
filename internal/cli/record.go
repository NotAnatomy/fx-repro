package cli

import (
	"fmt"
	"io"
	"reflect"

	"github.com/Anatomydotexe/fx-repro/internal/graph"
	"github.com/Anatomydotexe/fx-repro/internal/history"
	"github.com/Anatomydotexe/fx-repro/internal/manifest"
	"github.com/Anatomydotexe/fx-repro/internal/planner"
)

const recordHelpText = `Usage:
  fx-repro record [--json] [--state <path>] <crash|works|unknown> [<resources-dir>]

Records the verdict for the current trial of "fx-repro plan", then prints
the next trial, or the result when the search is done.

  crash    the crash happened with only the trial's resources enabled
  works    the trial ran without the crash
  unknown  the trial could not be judged; the same sets are proposed again

  - <resources-dir> is scanned again to check that the plan still matches
    it. Without it, the root stored in the state file is used.
  - Each trial gets one verdict. record refuses a trial that already has
    one, and refuses once the search is done.

Flags:
  --state <path>  State file (default <resources-dir>/.fx-repro/state.json,
                  or ./.fx-repro/state.json without <resources-dir>)
  --json          Print one JSON document (schema_version 1), as plan --json does
  -h, --help      Show this help

` + exitCodesText

func runRecord(args []string, stdout, stderr io.Writer) int {
	f, code, ok := parseFlags("record", recordHelpText, args, stdout, stderr)
	if !ok {
		return code
	}
	if len(f.args) == 0 || len(f.args) > 2 {
		return usage(stderr, "record", recordHelpText, "expected a verdict and an optional resources directory, got %s", plural(len(f.args), "argument", "arguments"))
	}
	verdict, dir := f.args[0], ""
	if !isVerdict(verdict) {
		return usage(stderr, "record", recordHelpText, "verdict must be crash, works, or unknown, not %q", verdict)
	}
	if len(f.args) == 2 {
		dir = f.args[1]
	}
	if f.state == "" {
		f.state = defaultState(dir)
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "record: "+format+"\n", a...)
		return ExitIO
	}

	st, dir, err := openState(f.state, dir)
	if err != nil {
		return fail("%v", err)
	}
	scan, err := manifest.Discover(dir)
	if err != nil {
		return fail("%v", err)
	}
	g := graph.Build(nodes(scan))
	search, err := planner.New(g, st.Pinned)
	if err != nil {
		return fail("state file %q pins a resource that is gone: %v (run \"fx-repro plan --fresh\" to start over)", f.state, err)
	}
	if stale(st, search) {
		return fail("resources or their dependencies changed since state file %q was written (run \"fx-repro plan --fresh\" to start over)", f.state)
	}
	step, err := search.Next(verdicts(st.History))
	if err != nil {
		return fail("state file %q: %v (run \"fx-repro plan --fresh\" to start over)", f.state, err)
	}
	switch {
	case st.Done:
		return fail("the search is already done; nothing to record (see \"%s\")", again("status", "", dir, f.state))
	case st.Trial.ID <= len(st.History):
		return fail("trial %d already has a verdict (%s); run \"%s\" for the next trial", st.Trial.ID, st.History[st.Trial.ID-1].Verdict, again("plan", "", dir, f.state))
	case !reflect.DeepEqual(st.Trial, history.Trial(step.Trial)):
		return fail("state file %q: trial %d does not match its history (run \"fx-repro plan --fresh\" to start over)", f.state, st.Trial.ID)
	}

	entries := append(st.History, history.Entry{ID: st.Trial.ID, Verdict: verdict})
	step, err = search.Next(verdicts(entries))
	if err != nil {
		return fail("%v", err)
	}
	root, err := storedRoot(f.state, dir)
	if err != nil {
		return fail("%v", err)
	}
	next := newState(root, search, entries, step, len(scan.Warnings))
	if err := history.Write(f.state, next); err != nil {
		return fail("%v", err)
	}

	if f.asJSON {
		if err := writePlanJSON(stdout, next, f.state, g); err != nil {
			return fail("%v", err)
		}
		return ExitOK
	}
	fmt.Fprintf(stdout, "Recorded trial %d: %s.", st.Trial.ID, verdict)
	if !next.Done {
		fmt.Fprintf(stdout, " %s left.", plural(len(next.Suspects), "suspect", "suspects"))
	}
	fmt.Fprintln(stdout)
	writeOutcome(stdout, next)
	writeNext(stdout, next, dir, f.state)
	return ExitOK
}
