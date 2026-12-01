package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Anatomydotexe/fx-repro/internal/export"
	"github.com/Anatomydotexe/fx-repro/internal/graph"
	"github.com/Anatomydotexe/fx-repro/internal/history"
	"github.com/Anatomydotexe/fx-repro/internal/manifest"
	"github.com/Anatomydotexe/fx-repro/internal/planner"
)

const exportHelpText = `Usage:
  fx-repro export [--json] [--state <path>] [--cfg <path>] [--report <path>] [<resources-dir>]

Writes the current trial, or the result when the search is done, as two
files:

  - a cfg snippet of ensure and stop lines (default trial.cfg next to the
    state file). Paste it into a separate cfg or exec it; do not replace
    your server.cfg with it. export never writes a file named server.cfg.
  - a Markdown repro report to share (default repro.md next to the state
    file): what to enable and disable, the verdicts, the dependency edges
    among the enabled resources, and the warnings. It holds no absolute
    paths, no resource files, and no server.cfg values.

  - While the search goes on, both are the current trial. When it is done,
    they enable the pins, the baseline, and the resources it narrowed to,
    and stop every other candidate.
  - Without <resources-dir>, the root stored in the state file is used. If
    it cannot be opened, or changed since the plan, the report has names
    only: no paths and no dependency edges.

Flags:
  --state <path>   State file (default <resources-dir>/.fx-repro/state.json,
                   or ./.fx-repro/state.json without <resources-dir>)
  --cfg <path>     Write the cfg snippet here; - for stdout
  --report <path>  Write the Markdown report here; - for stdout
  --json           Print the report as one JSON document (schema_version 1)
                   instead of the summary; the files are still written
  -h, --help       Show this help

` + exitCodesText

// Codes of the notes export adds to the report's warnings.
const (
	codeResourcesUnavailable = "resources_unavailable"
	codeResourcesChanged     = "resources_changed"
)

func runExport(args []string, stdout, stderr io.Writer) int {
	f, code, ok := parseFlags("export", exportHelpText, args, stdout, stderr)
	if !ok {
		return code
	}
	if len(f.args) > 1 {
		return usage(stderr, "export", exportHelpText, "expected at most one resources directory, got %d", len(f.args))
	}
	switch {
	case f.cfg == "-" && f.report == "-":
		return usage(stderr, "export", exportHelpText, "--cfg - and --report - cannot both write to stdout")
	case f.asJSON && (f.cfg == "-" || f.report == "-"):
		return usage(stderr, "export", exportHelpText, "--json prints the report on stdout; it cannot share stdout with --cfg - or --report -")
	}
	dir := ""
	if len(f.args) == 1 {
		dir = f.args[0]
	}
	if f.state == "" {
		f.state = defaultState(dir)
	}
	if f.cfg == "" {
		f.cfg = filepath.Join(filepath.Dir(f.state), "trial.cfg")
	}
	if f.report == "" {
		f.report = filepath.Join(filepath.Dir(f.state), "repro.md")
	}
	if sameFile(f.cfg, f.report) || sameFile(f.cfg, f.state) || sameFile(f.report, f.state) {
		return usage(stderr, "export", exportHelpText, "--cfg, --report, and the state file must be three different files")
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "export: "+format+"\n", a...)
		return ExitIO
	}
	for _, path := range []string{f.cfg, f.report} {
		if history.IsServerCfg(path) {
			return fail("refusing to write %s: fx-repro never writes a file named server.cfg; pick another name, or - for stdout", path)
		}
	}

	st, dir, err := openState(f.state, dir)
	if err != nil {
		return fail("%v", err)
	}
	if !st.Done && st.Trial.ID <= len(st.History) {
		return fail("trial %d already has a verdict; run \"%s\" for the next trial", st.Trial.ID, again("plan", "", dir, f.state))
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return fail("%v", err)
	}
	home, _ := os.UserHomeDir()
	scanned, notes := rescan(st, dir)
	rep := export.Build(st, scanned, notes, root, home)

	for _, out := range []struct{ path, text string }{{f.cfg, export.Cfg(rep)}, {f.report, export.Markdown(rep)}} {
		if out.path == "-" {
			_, err = io.WriteString(stdout, out.text)
		} else {
			err = history.WriteFile(out.path, []byte(out.text))
		}
		if err != nil {
			return fail("cannot write %s: %v", out.path, err)
		}
	}

	if f.asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			return fail("%v", err)
		}
		return ExitOK
	}
	w := stdout
	if f.cfg == "-" || f.report == "-" {
		w = stderr
	}
	writeExportSummary(w, rep, f.cfg, f.report)
	return ExitOK
}

// sameFile reports whether two output paths, neither of them stdout, name
// the same file.
func sameFile(a, b string) bool {
	if a == "-" || b == "-" {
		return false
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	return errA == nil && errB == nil && samePath(absA, absB)
}

// rescan scans dir again for relative paths and dependency edges. When dir
// cannot be opened or no longer matches the plan, it returns nil and a note;
// the note never holds the path.
func rescan(st *history.State, dir string) (*export.Scanned, []export.Warning) {
	scan, err := manifest.Discover(dir)
	if err != nil {
		return nil, []export.Warning{{Code: codeResourcesUnavailable, Message: "the resources directory could not be opened, so this export has names from the state file only: no paths or dependency edges"}}
	}
	g := graph.Build(nodes(scan))
	search, err := planner.New(g, st.Pinned)
	if err != nil || stale(st, search) {
		return nil, []export.Warning{{Code: codeResourcesChanged, Message: "resources or their dependencies changed since the plan, so this export has names from the state file only: no paths or dependency edges"}}
	}
	return &export.Scanned{Scan: scan, Graph: g, Search: search}, nil
}

func writeExportSummary(w io.Writer, rep export.Report, cfg, report string) {
	switch rep.Result {
	case export.Repro:
		fmt.Fprintf(w, "Exported the minimal repro set: the search is done and narrowed to %s.\n", strings.Join(rep.Suspects, ", "))
	case export.NoRepro:
		fmt.Fprintf(w, "Exported trial %d: the search is done, but no crashing set was found.\n", rep.TrialID)
	default:
		fmt.Fprintf(w, "Exported trial %d, the current trial: the search is in progress, so this is not a final repro.\n", rep.TrialID)
	}
	fmt.Fprintf(w, "Enable %d, disable %d.\n", len(rep.Enable), len(rep.Disable))
	for _, warn := range rep.Warnings {
		if warn.Code == codeResourcesUnavailable || warn.Code == codeResourcesChanged {
			fmt.Fprintf(w, "Note: %s.\n", warn.Message)
		}
	}
	fmt.Fprintln(w)
	if cfg != "-" {
		fmt.Fprintf(w, "Cfg snippet: %s\n", cfg)
	}
	if report != "-" {
		fmt.Fprintf(w, "Report:      %s\n", report)
	}
	fmt.Fprintln(w, "\nPaste the snippet into a separate cfg, or exec it from one. Do not replace your server.cfg with it.")
}
