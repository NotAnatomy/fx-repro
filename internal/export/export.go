// Package export builds the two artifacts of "fx-repro export" from a state
// file: a cfg snippet of ensure and stop lines, and a shareable repro report.
// Both hold resource names, relative paths, dependency edges, verdicts, and
// warnings only: no file contents, no server.cfg values, no absolute paths.
package export

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/Anatomydotexe/fx-repro/internal/graph"
	"github.com/Anatomydotexe/fx-repro/internal/history"
	"github.com/Anatomydotexe/fx-repro/internal/manifest"
	"github.com/Anatomydotexe/fx-repro/internal/planner"
)

// SchemaVersion is the version of the export --json document. It changes
// only when an existing field changes meaning or is removed.
const SchemaVersion = 1

// Results.
const (
	InProgress = "in_progress" // the current trial; the search goes on
	Repro      = "repro"       // done: enable is the minimal crashing set
	NoRepro    = "no_repro"    // done without a crashing set; enable is the last trial
)

// Report is the shareable repro; export --json prints it.
type Report struct {
	SchemaVersion int             `json:"schema_version"`
	Done          bool            `json:"done"`
	Result        string          `json:"result"`
	TrialID       int             `json:"trial_id"`
	Enable        []string        `json:"enable"`
	Disable       []string        `json:"disable"`
	Pinned        []string        `json:"pinned"`
	Baseline      []string        `json:"baseline"`
	Suspects      []string        `json:"suspects"`
	History       []history.Entry `json:"history"`
	Resources     []Resource      `json:"resources"`
	Edges         []Edge          `json:"edges"`
	Warnings      []Warning       `json:"warnings"`
}

// Resource is an enabled resource and its folder relative to the resources
// directory, with "/".
type Resource struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Edge is a dependency between two enabled resources, as scan reports it.
type Edge struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Declared string `json:"declared"`
}

// Warning is a planner or scan warning, or a note from export.
type Warning struct {
	Code     string `json:"code"`
	Resource string `json:"resource,omitempty"`
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message"`
}

// Scanned is a fresh scan of the plan's resources directory that still
// matches the state file.
type Scanned struct {
	Scan   *manifest.Scan
	Graph  *graph.Graph
	Search *planner.Search
}

// Build returns the report for st. scanned is nil when the resources
// directory could not be used; notes then say why. Warning messages are
// scrubbed of absolute paths: root (the resources directory) and home are
// replaced by name, and any other absolute path by <path>.
func Build(st *history.State, scanned *Scanned, notes []Warning, root, home string) Report {
	r := Report{
		SchemaVersion: SchemaVersion,
		Done:          st.Done,
		Result:        InProgress,
		TrialID:       st.Trial.ID,
		Enable:        st.Trial.Enable,
		Disable:       st.Trial.Disable,
		Pinned:        st.Pinned,
		Baseline:      st.Baseline,
		Suspects:      st.Suspects,
		History:       st.History,
		Resources:     []Resource{},
		Edges:         []Edge{},
		Warnings:      []Warning{},
	}
	switch {
	case st.Done && len(st.Suspects) > 0:
		r.Result = Repro
		r.Enable, r.Disable = minimal(st, scanned)
	case st.Done:
		r.Result = NoRepro
	}

	for _, w := range st.Warnings {
		if scanned == nil || w.Code != history.CodeScanWarnings {
			r.Warnings = append(r.Warnings, Warning{Code: w.Code, Message: w.Message})
		}
	}
	if scanned != nil {
		on := map[string]bool{}
		for _, name := range r.Enable {
			on[name] = true
		}
		paths := map[string]string{}
		for _, res := range scanned.Scan.Resources {
			paths[res.Name] = res.RelPath
		}
		for _, name := range r.Enable {
			r.Resources = append(r.Resources, Resource{Name: name, Path: paths[name]})
		}
		for _, e := range scanned.Graph.Edges {
			if on[e.From] && on[e.To] {
				r.Edges = append(r.Edges, Edge{From: e.From, To: e.To, Declared: e.Declared})
			}
		}
		for _, w := range scanned.Scan.Warnings {
			r.Warnings = append(r.Warnings, Warning{Code: w.Code, Resource: w.Resource, Path: w.Path, Line: w.Line, Message: w.Message})
		}
	}
	r.Warnings = append(r.Warnings, notes...)
	for i := range r.Warnings {
		r.Warnings[i].Path = scrub(r.Warnings[i].Path, root, home)
		r.Warnings[i].Message = scrub(r.Warnings[i].Message, root, home)
	}
	return r
}

// minimal enables the pins, the baseline, and the suspects of a finished
// search, in the planner's order, and disables every other candidate. The
// last trial may not hold the suspects: after a working trial they were
// found by elimination. Without a scan, the order is the pins, then the
// candidates in unit order; pins never depend on candidates, so that is
// dependencies first too.
func minimal(st *history.State, scanned *Scanned) (enable, disable []string) {
	names := append(append(append([]string{}, st.Pinned...), st.Baseline...), st.Suspects...)
	on := map[string]bool{}
	for _, name := range names {
		on[name] = true
	}
	if scanned != nil {
		enable = scanned.Search.Order(names)
	} else {
		enable = append([]string{}, st.Pinned...)
		for _, u := range st.Units {
			for _, name := range u.Resources {
				if on[name] {
					enable = append(enable, name)
				}
			}
		}
	}
	disable = []string{}
	for _, name := range st.Candidates {
		if !on[name] {
			disable = append(disable, name)
		}
	}
	return enable, disable
}

// absPath matches an absolute path that starts a word: C:\ or C:/, \\host,
// or /dir/... with at least two elements (so a constraint like /onesync
// stays).
var absPath = regexp.MustCompile(`(^|[\s"'(=])(?:[A-Za-z]:[\\/]|\\\\|/[^\s/"'()]+/)[^\s"'()]*`)

func scrub(s, root, home string) string {
	for _, p := range []struct{ path, name string }{{root, "<resources-dir>"}, {home, "<home>"}} {
		if len(p.path) > 1 {
			s = strings.ReplaceAll(s, p.path, p.name)
			s = strings.ReplaceAll(s, strings.ReplaceAll(p.path, `\`, "/"), p.name)
		}
	}
	return absPath.ReplaceAllString(s, "${1}<path>")
}

// plain reports whether name needs no quoting: ASCII letters, digits, and
// - _ . only.
func plain(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// oneLine is s, or s as a quoted Go string when it holds a control
// character, so it never breaks a line.
func oneLine(s string) string {
	if strings.ContainsFunc(s, func(c rune) bool { return unicode.IsControl(c) || c == '\u2028' || c == '\u2029' }) {
		return strconv.QuoteToASCII(s)
	}
	return s
}

// Cfg is the server.cfg snippet: a comment header, then ensure for every
// enabled resource and stop for every disabled one. A name with a space or
// another special character is double-quoted. A name with a double quote or
// a control character cannot be written as a cfg argument; it becomes a
// comment instead.
func Cfg(r Report) string {
	var b strings.Builder
	switch r.Result {
	case Repro:
		fmt.Fprintf(&b, "# fx-repro minimal repro set (search done after trial %d)\n", r.TrialID)
		names := make([]string, len(r.Suspects))
		for i, name := range r.Suspects {
			names[i] = oneLine(name)
		}
		fmt.Fprintf(&b, "# Narrowed to: %s\n", strings.Join(names, ", "))
	case NoRepro:
		fmt.Fprintf(&b, "# fx-repro trial %d (search done: no crashing set was found)\n", r.TrialID)
		b.WriteString("# This is the last trial tested, not a repro.\n")
	default:
		fmt.Fprintf(&b, "# fx-repro trial %d (in progress)\n", r.TrialID)
	}
	b.WriteString("# Paste or exec this file. Do not replace your server.cfg with it.\n# No secrets are included.\n\n")
	line := func(cmd, name string) {
		switch {
		case plain(name):
			fmt.Fprintf(&b, "%s %s\n", cmd, name)
		case strings.Contains(name, `"`) || oneLine(name) != name:
			fmt.Fprintf(&b, "# cannot write %s %s: the name has a quote or control character\n", cmd, strconv.QuoteToASCII(name))
		default:
			fmt.Fprintf(&b, "%s \"%s\"\n", cmd, name)
		}
	}
	for _, name := range r.Enable {
		line("ensure", name)
	}
	for _, name := range r.Disable {
		line("stop", name)
	}
	return b.String()
}

// Markdown is the shareable report.
func Markdown(r Report) string {
	var b strings.Builder
	b.WriteString("# fx-repro repro report\n\n")
	switch {
	case r.Result == Repro:
		fmt.Fprintf(&b, "The search is done after trial %d. The crash narrowed to %s. Enable is the minimal repro set: the culprit with the pinned and baseline resources it ran with.\n\n",
			r.TrialID, names(r.Suspects))
	case r.Result == NoRepro && len(r.History) == 0:
		b.WriteString("The search is done, but no crashing set was found: there was nothing to bisect.\n\n")
	case r.Result == NoRepro:
		fmt.Fprintf(&b, "The search is done, but no crashing set was found: trial %d enabled every candidate and worked, so the crash did not reproduce. The lists below are that last trial.\n\n", r.TrialID)
	default:
		fmt.Fprintf(&b, "The search is in progress. These lists are trial %d, the current trial, not a final repro.\n\n", r.TrialID)
	}

	paths := map[string]string{}
	for _, res := range r.Resources {
		paths[res.Name] = res.Path
	}
	var enable []string
	for _, name := range r.Enable {
		if p := paths[name]; p != "" {
			enable = append(enable, fmt.Sprintf("%s (%s)", code(name), code(p)))
		} else {
			enable = append(enable, code(name))
		}
	}
	section(&b, "Enable (dependencies first)", enable)
	section(&b, "Disable", codes(r.Disable))
	if r.Result == Repro {
		section(&b, "Culprit", codes(r.Suspects))
	} else {
		section(&b, "Suspects", codes(r.Suspects))
	}
	section(&b, "Baseline", codes(r.Baseline))
	section(&b, "Pinned", codes(r.Pinned))

	var lines []string
	for _, e := range r.History {
		lines = append(lines, fmt.Sprintf("Trial %d: %s", e.ID, e.Verdict))
	}
	section(&b, "History", lines)

	lines = nil
	for _, e := range r.Edges {
		line := fmt.Sprintf("%s -> %s", code(e.From), code(e.To))
		if e.Declared != e.To {
			line += fmt.Sprintf(" (declared %s)", code(e.Declared))
		}
		lines = append(lines, line)
	}
	section(&b, "Dependency edges among enabled resources", lines)

	lines = nil
	for _, w := range r.Warnings {
		loc := ""
		if w.Path != "" {
			loc = w.Path
			if w.Line > 0 {
				loc += ":" + strconv.Itoa(w.Line)
			}
			loc = code(loc) + ": "
		}
		lines = append(lines, fmt.Sprintf("%s%s [%s]", loc, strings.Join(strings.Fields(w.Message), " "), w.Code))
	}
	section(&b, "Warnings", lines)

	b.WriteString("Generated by fx-repro. It lists resource names, relative paths, dependency edges, verdicts, and warnings only: no resource files and no server.cfg values.\n")
	return b.String()
}

func section(b *strings.Builder, title string, lines []string) {
	fmt.Fprintf(b, "## %s\n\n", title)
	if len(lines) == 0 {
		b.WriteString("(none)\n")
	}
	for _, line := range lines {
		fmt.Fprintf(b, "- %s\n", line)
	}
	b.WriteString("\n")
}

// code is s as a Markdown code span, on one line.
func code(s string) string {
	return "`" + strings.ReplaceAll(oneLine(s), "`", `\x60`) + "`"
}

func codes(list []string) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = code(s)
	}
	return out
}

func names(list []string) string {
	return strings.Join(codes(list), ", ")
}
