package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/Anatomydotexe/fx-repro/internal/graph"
	"github.com/Anatomydotexe/fx-repro/internal/history"
	"github.com/Anatomydotexe/fx-repro/internal/manifest"
	"github.com/Anatomydotexe/fx-repro/internal/planner"
)

const statusHelpText = `Usage:
  fx-repro status [--json] [--state <path>] [<resources-dir>]

Prints where the bisection stands: the verdicts so far, the current trial
and its suspects, or the result when the search is done. status only reads
the state file; it never changes it.

  - Without <resources-dir>, the root stored in the state file is used.
  - The human summary notes when the resources directory cannot be opened,
    or its resources changed since the plan (record would refuse it).

Flags:
  --state <path>  State file (default <resources-dir>/.fx-repro/state.json,
                  or ./.fx-repro/state.json without <resources-dir>)
  --json          Print the state file as one JSON document (schema_version 1),
                  plus state_path
  -h, --help      Show this help

` + exitCodesText

// statusJSON is the state document plus where it was read from.
type statusJSON struct {
	history.State
	StatePath string `json:"state_path"`
}

func runStatus(args []string, stdout, stderr io.Writer) int {
	f, code, ok := parseFlags("status", statusHelpText, args, stdout, stderr)
	if !ok {
		return code
	}
	if len(f.args) > 1 {
		return usage(stderr, "status", statusHelpText, "expected at most one resources directory, got %d", len(f.args))
	}
	dir := ""
	if len(f.args) == 1 {
		dir = f.args[0]
	}
	if f.state == "" {
		f.state = defaultState(dir)
	}
	st, dir, err := openState(f.state, dir)
	if err != nil {
		fmt.Fprintf(stderr, "status: %v\n", err)
		return ExitIO
	}

	if f.asJSON {
		abs, err := filepath.Abs(f.state)
		if err != nil {
			fmt.Fprintf(stderr, "status: %v\n", err)
			return ExitIO
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(statusJSON{State: *st, StatePath: filepath.ToSlash(abs)}); err != nil {
			fmt.Fprintf(stderr, "status: %v\n", err)
			return ExitIO
		}
		return ExitOK
	}

	writeSummary(stdout, "Status of "+dir, st)
	if note := resourcesNote(st, dir); note != "" {
		fmt.Fprintf(stdout, "\nNote: %s\n", note)
	}
	if !st.Done {
		fmt.Fprintf(stdout, "\nSuspects (%d): %s\n", len(st.Suspects), strings.Join(st.Suspects, ", "))
		if st.Trial.ID <= len(st.History) {
			fmt.Fprintf(stdout, "Trial %d is recorded %s.\n", st.Trial.ID, st.History[st.Trial.ID-1].Verdict)
		} else {
			fmt.Fprintf(stdout, "Trial %d is waiting for a verdict.\n", st.Trial.ID)
		}
	}
	writeOutcome(stdout, st)
	writeNext(stdout, st, dir, f.state)
	return ExitOK
}

// resourcesNote scans dir again and says why record would refuse the plan,
// or returns "".
func resourcesNote(st *history.State, dir string) string {
	scan, err := manifest.Discover(dir)
	if err != nil {
		return fmt.Sprintf("cannot open the resources directory (%v); this is the state file only", err)
	}
	search, err := planner.New(graph.Build(nodes(scan)), st.Pinned)
	if err != nil || stale(st, search) {
		return "resources or their dependencies changed since this plan was written; record will refuse it until you run \"fx-repro plan --fresh\""
	}
	return ""
}
