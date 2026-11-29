package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/Anatomydotexe/fx-repro/internal/graph"
	"github.com/Anatomydotexe/fx-repro/internal/manifest"
)

const scanHelpText = `Usage:
  fx-repro scan [--json] <resources-dir>

Finds every resource under <resources-dir> the way FXServer does and prints
the resources, their dependency graph, missing dependencies, and cycles.

  - A folder named like [category] is a category; its contents are scanned
    to any depth. Any other folder is one resource, named after the folder.
  - fxmanifest.lua is read when present, otherwise __resource.lua.
  - Manifests are read as text. Lua is never run.
  - Links that point outside <resources-dir> are not followed.
  - Problems with one resource are warnings; the scan keeps going.

Flags:
  --json      Print one JSON document (schema_version 1) instead of the summary
  -h, --help  Show this help

` + exitCodesText

// SchemaVersion is the version of the scan --json document. It changes only
// when an existing field changes meaning or is removed.
const SchemaVersion = 1

func runScan(args []string, stdout, stderr io.Writer) int {
	asJSON := false
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			positional = append(positional, args[i+1:]...)
			i = len(args)
		case isHelp(a):
			fmt.Fprint(stdout, scanHelpText)
			return ExitOK
		case a == "--json" || a == "-json":
			asJSON = true
		case strings.HasPrefix(a, "-") && a != "-":
			fmt.Fprintf(stderr, "scan: unknown flag %q\n\n%s", a, scanHelpText)
			return ExitUsage
		default:
			positional = append(positional, a)
		}
	}
	if len(positional) != 1 {
		fmt.Fprintf(stderr, "scan: expected exactly one resources directory, got %d\n\n%s", len(positional), scanHelpText)
		return ExitUsage
	}

	scan, err := manifest.Discover(positional[0])
	if err != nil {
		fmt.Fprintf(stderr, "scan: %v\n", err)
		return ExitIO
	}
	g := graph.Build(nodes(scan))

	if asJSON {
		if err := writeJSON(stdout, scan, g); err != nil {
			fmt.Fprintf(stderr, "scan: %v\n", err)
			return ExitIO
		}
	} else {
		writeHuman(stdout, scan, g)
	}
	if len(g.Missing) > 0 || len(g.Cycles) > 0 {
		return ExitIssues
	}
	return ExitOK
}

func nodes(scan *manifest.Scan) []graph.Node {
	out := make([]graph.Node, 0, len(scan.Resources))
	for _, r := range scan.Resources {
		out = append(out, graph.Node{
			Name:         r.Name,
			Dependencies: r.Directives.Dependencies,
			Provides:     r.Directives.Provides,
		})
	}
	return out
}

// --- JSON ---

type scanJSON struct {
	SchemaVersion int            `json:"schema_version"`
	Root          string         `json:"root"`
	Summary       summaryJSON    `json:"summary"`
	Resources     []resourceJSON `json:"resources"`
	Edges         []edgeJSON     `json:"edges"`
	Missing       []missingJSON  `json:"missing"`
	Cycles        []cycleJSON    `json:"cycles"`
	Warnings      []warningJSON  `json:"warnings"`
}

type summaryJSON struct {
	OK        bool `json:"ok"`
	Resources int  `json:"resources"`
	Edges     int  `json:"edges"`
	Missing   int  `json:"missing"`
	Cycles    int  `json:"cycles"`
	Warnings  int  `json:"warnings"`
}

type resourceJSON struct {
	Name         string           `json:"name"`
	Path         string           `json:"path"`
	Categories   []string         `json:"categories"`
	Manifest     string           `json:"manifest"`
	Dependencies []dependencyJSON `json:"dependencies"`
	Constraints  []string         `json:"constraints"`
	Provides     []string         `json:"provides"`
	Dependents   []string         `json:"dependents"`
}

type dependencyJSON struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Target string `json:"target,omitempty"`
}

type edgeJSON struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Declared string `json:"declared"`
}

type missingJSON struct {
	Resource   string `json:"resource"`
	Dependency string `json:"dependency"`
}

type cycleJSON struct {
	Resources []string `json:"resources"`
	Path      []string `json:"path"`
}

type warningJSON struct {
	Code     string `json:"code"`
	Resource string `json:"resource,omitempty"`
	Path     string `json:"path"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message"`
}

func strs(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func buildJSON(scan *manifest.Scan, g *graph.Graph) scanJSON {
	doc := scanJSON{
		SchemaVersion: SchemaVersion,
		Root:          scan.Root,
		Summary: summaryJSON{
			OK:        len(g.Missing) == 0 && len(g.Cycles) == 0,
			Resources: len(g.Resources),
			Edges:     len(g.Edges),
			Missing:   len(g.Missing),
			Cycles:    len(g.Cycles),
			Warnings:  len(scan.Warnings),
		},
		Resources: []resourceJSON{},
		Edges:     []edgeJSON{},
		Missing:   []missingJSON{},
		Cycles:    []cycleJSON{},
		Warnings:  []warningJSON{},
	}
	byName := map[string]manifest.Resource{}
	for _, r := range scan.Resources {
		byName[r.Name] = r
	}
	for _, r := range g.Resources {
		src := byName[r.Name]
		deps := []dependencyJSON{}
		for _, d := range r.Dependencies {
			deps = append(deps, dependencyJSON{Name: d.Name, Status: d.Status, Target: d.Target})
		}
		doc.Resources = append(doc.Resources, resourceJSON{
			Name:         r.Name,
			Path:         src.RelPath,
			Categories:   strs(src.Categories),
			Manifest:     src.Manifest,
			Dependencies: deps,
			Constraints:  strs(r.Constraints),
			Provides:     strs(r.Provides),
			Dependents:   strs(r.Dependents),
		})
	}
	for _, e := range g.Edges {
		doc.Edges = append(doc.Edges, edgeJSON{From: e.From, To: e.To, Declared: e.Declared})
	}
	for _, m := range g.Missing {
		doc.Missing = append(doc.Missing, missingJSON{Resource: m.Resource, Dependency: m.Dependency})
	}
	for _, c := range g.Cycles {
		doc.Cycles = append(doc.Cycles, cycleJSON{Resources: c.Members, Path: c.Path})
	}
	for _, w := range scan.Warnings {
		doc.Warnings = append(doc.Warnings, warningJSON{Code: w.Code, Resource: w.Resource, Path: w.Path, Line: w.Line, Message: w.Message})
	}
	return doc
}

func writeJSON(w io.Writer, scan *manifest.Scan, g *graph.Graph) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(buildJSON(scan, g))
}

// --- human summary ---

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func writeHuman(w io.Writer, scan *manifest.Scan, g *graph.Graph) {
	byName := map[string]manifest.Resource{}
	for _, r := range scan.Resources {
		byName[r.Name] = r
	}

	fmt.Fprintf(w, "Scanned %s: %s, %s\n", scan.Root,
		plural(len(g.Resources), "resource", "resources"),
		plural(len(g.Edges), "dependency edge", "dependency edges"))

	fmt.Fprintln(w, "\nResources")
	if len(g.Resources) == 0 {
		fmt.Fprintln(w, "  (none found)")
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  NAME\tPATH\tMANIFEST")
		for _, r := range g.Resources {
			src := byName[r.Name]
			m := src.Manifest
			if m == manifest.LegacyManifest {
				m += " (legacy)"
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s\n", r.Name, src.RelPath, m)
		}
		tw.Flush()
	}

	fmt.Fprintln(w, "\nDependencies")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	any := false
	for _, r := range g.Resources {
		for _, d := range r.Dependencies {
			any = true
			switch d.Status {
			case graph.Resolved:
				fmt.Fprintf(tw, "  %s\t-> %s\n", r.Name, d.Name)
			case graph.Provided:
				fmt.Fprintf(tw, "  %s\t-> %s\t(%s provides it)\n", r.Name, d.Name, d.Target)
			case graph.System:
				fmt.Fprintf(tw, "  %s\t-> %s\t(bundled with FXServer)\n", r.Name, d.Name)
			case graph.Missing:
				fmt.Fprintf(tw, "  %s\t-> %s\tMISSING\n", r.Name, d.Name)
			}
		}
		for _, c := range r.Constraints {
			any = true
			fmt.Fprintf(tw, "  %s\trequires %s\t(server constraint, not a resource)\n", r.Name, c)
		}
	}
	tw.Flush()
	if !any {
		fmt.Fprintln(w, "  (none)")
	}

	if len(g.Missing) > 0 {
		fmt.Fprintf(w, "\nMissing dependencies (%d)\n", len(g.Missing))
		for _, m := range g.Missing {
			fmt.Fprintf(w, "  %s needs %q, which no scanned resource is named or provides\n", m.Resource, m.Dependency)
		}
	}

	if len(g.Cycles) > 0 {
		fmt.Fprintf(w, "\nCycles (%d)\n", len(g.Cycles))
		for _, c := range g.Cycles {
			fmt.Fprintf(w, "  %s\n", strings.Join(c.Path, " -> "))
			if len(c.Members) > len(c.Path)-1 {
				fmt.Fprintf(w, "    (all of %s depend on each other)\n", strings.Join(c.Members, ", "))
			}
		}
	}

	if len(scan.Warnings) > 0 {
		fmt.Fprintf(w, "\nWarnings (%d)\n", len(scan.Warnings))
		for _, warn := range scan.Warnings {
			loc := warn.Path
			if warn.Line > 0 {
				loc = fmt.Sprintf("%s:%d", loc, warn.Line)
			}
			fmt.Fprintf(w, "  %s: %s [%s]\n", loc, warn.Message, warn.Code)
		}
	}

	fmt.Fprintln(w)
	issues := len(g.Missing) + len(g.Cycles)
	if issues == 0 {
		fmt.Fprintf(w, "Result: OK, no missing dependencies or cycles (%s)\n", plural(len(scan.Warnings), "warning", "warnings"))
		return
	}
	fmt.Fprintf(w, "Result: %s (%s, %s), %s\n",
		plural(issues, "issue", "issues"),
		plural(len(g.Missing), "missing dependency", "missing dependencies"),
		plural(len(g.Cycles), "cycle", "cycles"),
		plural(len(scan.Warnings), "warning", "warnings"))
}
