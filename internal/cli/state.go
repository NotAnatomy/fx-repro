package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/Anatomydotexe/fx-repro/internal/history"
	"github.com/Anatomydotexe/fx-repro/internal/planner"
)

// flags are the parsed arguments of plan, record, status, and export.
type flags struct {
	asJSON bool
	fresh  bool
	pins   []string
	state  string
	cfg    string
	report string
	args   []string // positional
}

// parseFlags reads the flags of plan, record, status, and export; --pin and
// --fresh are plan only, --cfg and --report export only. When ok is false,
// help or a usage error was printed and code is the exit code.
func parseFlags(cmd, help string, args []string, stdout, stderr io.Writer) (f flags, code int, ok bool) {
	isPlan, isExport := cmd == "plan", cmd == "export"
	for i := 0; i < len(args); i++ {
		a := args[i]
		flag, value, hasValue := strings.Cut(a, "=")
		name, dashed := strings.CutPrefix(flag, "-")
		name = strings.TrimPrefix(name, "-")
		switch {
		case a == "--":
			f.args = append(f.args, args[i+1:]...)
			i = len(args)
		case isHelp(a):
			fmt.Fprint(stdout, help)
			return f, ExitOK, false
		case a == "--json" || a == "-json":
			f.asJSON = true
		case isPlan && (a == "--fresh" || a == "-fresh"):
			f.fresh = true
		case dashed && (name == "state" || isPlan && name == "pin" || isExport && (name == "cfg" || name == "report")):
			if !hasValue {
				if i+1 == len(args) {
					return f, usage(stderr, cmd, help, "%s needs a value", flag), false
				}
				i++
				value = args[i]
			}
			if name != "pin" {
				if value == "" {
					return f, usage(stderr, cmd, help, "%s needs a path", flag), false
				}
				switch name {
				case "state":
					f.state = value
				case "cfg":
					f.cfg = value
				default:
					f.report = value
				}
				continue
			}
			before := len(f.pins)
			for _, name := range strings.Split(value, ",") {
				if name = strings.TrimSpace(name); name != "" {
					f.pins = append(f.pins, name)
				}
			}
			if len(f.pins) == before {
				return f, usage(stderr, cmd, help, "%s needs a resource name", flag), false
			}
		case strings.HasPrefix(a, "-") && a != "-":
			return f, usage(stderr, cmd, help, "unknown flag %q", a), false
		default:
			f.args = append(f.args, a)
		}
	}
	return f, 0, true
}

// usage prints a usage error and the command's help, and returns ExitUsage.
func usage(stderr io.Writer, cmd, help, format string, a ...any) int {
	fmt.Fprintf(stderr, cmd+": "+format+"\n\n%s", append(a, help)...)
	return ExitUsage
}

func defaultState(dir string) string { return filepath.Join(dir, ".fx-repro", "state.json") }

// storedRoot is how a state file at statePath records dir: relative to the
// state file's folder when possible, else absolute. It always uses /.
func storedRoot(statePath, dir string) (string, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	absState, err := filepath.Abs(statePath)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(filepath.Dir(absState), absDir); err == nil {
		return filepath.ToSlash(rel), nil
	}
	return filepath.ToSlash(absDir), nil
}

// rootDir resolves a state file's root: an absolute root is used as is, a
// relative one is relative to the state file's folder.
func rootDir(statePath, root string) (string, error) {
	root = filepath.FromSlash(root)
	if filepath.IsAbs(root) {
		return filepath.Clean(root), nil
	}
	return filepath.Abs(filepath.Join(filepath.Dir(statePath), root))
}

// samePath reports whether two absolute paths name the same file or
// directory.
func samePath(a, b string) bool {
	if a == b {
		return true
	}
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

// checkRoot returns an error unless dir is the resources directory the state
// file at statePath was planned for.
func checkRoot(st *history.State, statePath, dir string) error {
	root, err := rootDir(statePath, st.Root)
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if !samePath(root, abs) {
		return fmt.Errorf("state file %q is for %s, not %s", statePath, root, abs)
	}
	return nil
}

// openState reads the state file for record and status and returns it with
// the resources directory: dir when given (it must be the state's root),
// else the state's root.
func openState(statePath, dir string) (*history.State, string, error) {
	st, err := history.Read(statePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", fmt.Errorf("no state file at %s; run \"fx-repro plan\" first", statePath)
	}
	if err == nil {
		err = validate(st, statePath)
	}
	if err != nil {
		return nil, "", fmt.Errorf("%v (run \"fx-repro plan --fresh\" to start over)", err)
	}
	if dir == "" {
		dir, err = rootDir(statePath, st.Root)
	} else {
		err = checkRoot(st, statePath, dir)
	}
	return st, dir, err
}

// validate checks what record and status rely on without a scan.
func validate(st *history.State, statePath string) error {
	if st.Root == "" {
		return fmt.Errorf("state file %q is not valid: it has no root", statePath)
	}
	if st.Trial.ID < 1 || st.Trial.ID > len(st.History)+1 {
		return fmt.Errorf("state file %q is not valid: trial %d does not follow %s", statePath, st.Trial.ID, plural(len(st.History), "verdict", "verdicts"))
	}
	for _, e := range st.History {
		if !isVerdict(e.Verdict) {
			return fmt.Errorf("state file %q is not valid: trial %d has verdict %q", statePath, e.ID, e.Verdict)
		}
	}
	return nil
}

func isVerdict(v string) bool {
	return v == planner.Crash || v == planner.Works || v == planner.Unknown
}

func unitsOf(search *planner.Search) []history.Unit {
	units := []history.Unit{}
	for _, u := range search.Units {
		units = append(units, history.Unit{Resources: u})
	}
	return units
}

// stale reports whether a stored plan no longer matches the search rebuilt
// from a new scan.
func stale(st *history.State, search *planner.Search) bool {
	return !reflect.DeepEqual(st.Pinned, search.Pinned) ||
		!reflect.DeepEqual(st.Candidates, search.Candidates) ||
		!reflect.DeepEqual(st.Units, unitsOf(search))
}

func verdicts(entries []history.Entry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Verdict)
	}
	return out
}

// newState is the state file for a search after the verdicts in entries.
func newState(root string, search *planner.Search, entries []history.Entry, step planner.Step, scanWarnings int) *history.State {
	warnings := []history.Warning{}
	for _, w := range append(append([]planner.Warning{}, search.Warnings...), step.Warnings...) {
		warnings = append(warnings, history.Warning(w))
	}
	if scanWarnings > 0 {
		warnings = append(warnings, history.Warning{Code: history.CodeScanWarnings, Message: fmt.Sprintf(
			"scan reported %s; run \"fx-repro scan\" to see them", plural(scanWarnings, "warning", "warnings"))})
	}
	return &history.State{
		SchemaVersion:  history.SchemaVersion,
		Root:           root,
		Pinned:         search.Pinned,
		Candidates:     search.Candidates,
		Units:          unitsOf(search),
		Trial:          history.Trial(step.Trial),
		History:        entries,
		Baseline:       step.Baseline,
		Suspects:       step.Suspects,
		Done:           step.Done,
		StepsEstimated: step.Estimate,
		Warnings:       warnings,
	}
}

// --- human output shared by plan, record, and status ---

// writeSummary prints the resource counts, pins, verdicts, and warnings.
func writeSummary(w io.Writer, title string, st *history.State) {
	fmt.Fprintf(w, "%s: %s, %d pinned, %s\n", title, plural(len(st.Pinned)+len(st.Candidates), "resource", "resources"),
		len(st.Pinned), plural(len(st.Candidates), "candidate", "candidates"))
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
}

// writeOutcome prints the current trial, or the result when the search is done.
func writeOutcome(w io.Writer, st *history.State) {
	fmt.Fprintln(w)
	n := len(st.History)
	switch {
	case len(st.Candidates) == 0 && len(st.Pinned) == 0:
		fmt.Fprintln(w, "Nothing to bisect: no resources found.")
	case len(st.Candidates) == 0:
		fmt.Fprintln(w, "Nothing to bisect: every resource is pinned.")
	case st.Done && len(st.Suspects) == 0:
		fmt.Fprintf(w, "Done: trial %d enabled every candidate and worked, so the crash did not reproduce.\n", st.Trial.ID)
	case st.Done:
		fmt.Fprintf(w, "Done after %s: narrowed to %s.\n", plural(n, "trial", "trials"), strings.Join(st.Suspects, ", "))
		if len(st.Baseline) > 0 {
			fmt.Fprintf(w, "Baseline kept enabled with it: %s\n", strings.Join(st.Baseline, ", "))
		}
	default:
		if n > 0 && st.Trial.ID == n+1 && st.History[n-1].Verdict == planner.Unknown {
			fmt.Fprintf(w, "Trial %d repeats trial %d, which was recorded unknown.\n", st.Trial.ID, n)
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
}

// writeNext prints the state path and what to run next.
func writeNext(w io.Writer, st *history.State, dir, statePath string) {
	fmt.Fprintf(w, "\nState: %s\n", statePath)
	switch {
	case st.Done && len(st.Suspects) > 0:
		fmt.Fprintf(w, "Next: write this set as a cfg snippet and a shareable report with\n  %s\n", again("export", "", dir, statePath))
	case st.Done:
	case st.Trial.ID <= len(st.History):
		fmt.Fprintf(w, "Next: trial %d already has a verdict; run\n  %s\n", st.Trial.ID, again("plan", "", dir, statePath))
	default:
		fmt.Fprintln(w, "Next: start the server with only the enabled resources, try the crash, then run")
		fmt.Fprintf(w, "  %s\n", again("record", "crash|works|unknown", dir, statePath))
	}
}

// again is the command line that runs verb on the same plan: --state when
// the state file is not in its default place, then arg, then dir.
func again(verb, arg, dir, statePath string) string {
	parts := []string{"fx-repro", verb}
	a, errA := filepath.Abs(statePath)
	b, errB := filepath.Abs(defaultState(dir))
	if errA != nil || errB != nil || a != b {
		parts = append(parts, "--state", quote(statePath))
	}
	if arg != "" {
		parts = append(parts, arg)
	}
	return strings.Join(append(parts, quote(dir)), " ")
}

func quote(path string) string {
	if strings.ContainsAny(path, " \t") {
		return `"` + path + `"`
	}
	return path
}
