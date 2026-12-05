package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/Anatomydotexe/fx-repro/internal/export"
)

const exportUsage = "fx-repro export [--json] [--state <path>] [--cfg <path>] [--report <path>] [<resources-dir>]"

// decodeExport pins the --json shape: unknown fields are errors, lists are
// never null.
func decodeExport(t *testing.T, out string) export.Report {
	t.Helper()
	if strings.Contains(out, "null") {
		t.Errorf("export --json has a null:\n%s", out)
	}
	var rep export.Report
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rep); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if rep.SchemaVersion != 1 {
		t.Errorf("schema_version = %d", rep.SchemaVersion)
	}
	return rep
}

// cfgLines are the ensure and stop lines a cfg snippet should hold.
func cfgLines(enable, disable []string) string {
	var b strings.Builder
	for _, name := range enable {
		b.WriteString("ensure " + name + "\n")
	}
	for _, name := range disable {
		b.WriteString("stop " + name + "\n")
	}
	return b.String()
}

func TestExportUsage(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	for _, args := range [][]string{
		{"export", "a", "b"},
		{"export", "--yaml"},
		{"export", "--pin", "x"},
		{"export", "--fresh"},
		{"export", "--cfg"},
		{"export", "--cfg="},
		{"export", "--report", ""},
		{"export", "--json", "--cfg", "-"},
		{"export", "--json", "--report=-"},
		{"export", "--cfg", "-", "--report", "-"},
		{"export", "--state", state, "--report", state},
		{"export", "--cfg", "x.txt", "--report", "./x.txt"},
	} {
		code, out, errOut := run(args...)
		if code != ExitUsage || out != "" || !strings.Contains(errOut, exportUsage) {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
	}
	for _, args := range [][]string{{"export", "--help"}, {"export", "-h"}, {"help", "export"}, {"export", "--state", state, "--help"}} {
		code, out, errOut := run(args...)
		if code != ExitOK || errOut != "" || !strings.Contains(out, exportUsage) || !strings.Contains(out, "server.cfg") || !strings.Contains(out, "Exit codes:") {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Errorf("export wrote a state file: %v", err)
	}
}

func TestExportNoState(t *testing.T) {
	tree := writeTree(t, map[string]string{"a": ""})
	for _, extra := range [][]string{nil, {"--json"}} {
		code, out, errOut := run(append([]string{"export", tree}, extra...)...)
		if code != ExitIO || out != "" || !strings.Contains(errOut, `run "fx-repro plan" first`) {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", extra, code, out, errOut)
		}
	}
	if _, err := os.Stat(filepath.Join(tree, ".fx-repro")); !os.IsNotExist(err) {
		t.Errorf("export without a state file wrote files: %v", err)
	}
}

func TestExportRefusesServerCfg(t *testing.T) {
	tree := writeTree(t, serverTree)
	planJSONRun(t, ExitIssues, tree)
	cfg := filepath.Join(filepath.Dir(tree), "server.cfg")
	const mine = "# the operator's real config\nensure core\n"
	if err := os.WriteFile(cfg, []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--cfg", cfg},
		{"--cfg", filepath.Join(tree, "nested", "SERVER.CFG")},
		{"--report=" + filepath.Join(tree, "server.cfg")},
		{"--json", "--cfg", "server.cfg."},
	} {
		code, out, errOut := run(append([]string{"export", tree}, args...)...)
		if code != ExitIO || out != "" || !strings.Contains(errOut, "never writes a file named server.cfg") || !strings.Contains(errOut, "- for stdout") {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
	}
	for _, path := range []string{filepath.Join(tree, "nested"), filepath.Join(tree, "server.cfg"), filepath.Join(tree, ".fx-repro", "trial.cfg")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("a refused export wrote %s: %v", path, err)
		}
	}

	// A link named trial.cfg that points at server.cfg is replaced, not
	// written through.
	link := filepath.Join(tree, ".fx-repro", "trial.cfg")
	if err := os.Symlink(cfg, link); err == nil {
		if code, _, errOut := run("export", tree); code != ExitOK {
			t.Fatalf("export over a link: code=%d stderr=%q", code, errOut)
		}
		if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink != 0 {
			t.Errorf("trial.cfg is still a link: %v", err)
		}
	}
	if readFile(t, cfg) != mine {
		t.Errorf("export changed server.cfg:\n%s", readFile(t, cfg))
	}
}

func TestExportInProgress(t *testing.T) {
	tree := writeTree(t, serverTree)
	doc := planJSONRun(t, ExitIssues, tree)
	doc = recordJSON(t, "crash", tree)
	dir := filepath.Join(tree, ".fx-repro")

	code, out, errOut := run("export", tree)
	if code != ExitOK || errOut != "" {
		t.Fatalf("code=%d\n%s%s", code, out, errOut)
	}
	for _, want := range []string{
		"Exported trial 2, the current trial: the search is in progress, so this is not a final repro.",
		"Cfg snippet: " + filepath.Join(dir, "trial.cfg"),
		"Report:      " + filepath.Join(dir, "repro.md"),
		"Do not replace your server.cfg with it.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("summary missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "ensure ") || strings.Contains(out, "## ") {
		t.Errorf("summary dumps the files:\n%s", out)
	}
	for _, name := range []string{"trial.cfg", "repro.md"} {
		if _, err := os.Stat(filepath.Join(tree, name)); !os.IsNotExist(err) {
			t.Errorf("%s written in the resources root: %v", name, err)
		}
	}

	cfg := readFile(t, filepath.Join(dir, "trial.cfg"))
	if !strings.HasPrefix(cfg, "# fx-repro trial 2 (in progress)\n") || !strings.HasSuffix(cfg, "\n\n"+cfgLines(doc.Trial.Enable, doc.Trial.Disable)) || strings.Contains(cfg, "\r") {
		t.Errorf("cfg does not match trial 2 %+v:\n%s", doc.Trial, cfg)
	}
	md := readFile(t, filepath.Join(dir, "repro.md"))
	if !strings.Contains(md, "The search is in progress. These lists are trial 2") || !strings.Contains(md, "- Trial 1: crash") {
		t.Errorf("report:\n%s", md)
	}

	// --cfg - prints exactly the snippet; the summary moves to stderr.
	code, out, errOut = run("export", "--cfg", "-", tree)
	if code != ExitOK || out != cfg || !strings.Contains(errOut, "Report:") || strings.Contains(errOut, "Cfg snippet:") {
		t.Errorf("--cfg -: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	code, out, _ = run("export", "--report", "-", tree)
	if code != ExitOK || out != md {
		t.Errorf("--report -: code=%d stdout=%q", code, out)
	}

	// With --state elsewhere, the files default to its folder.
	state := filepath.Join(t.TempDir(), "state.json")
	planJSONRun(t, ExitIssues, "--state", state, tree)
	code, out, _ = run("export", "--json", "--state", state)
	rep := decodeExport(t, out)
	if code != ExitOK || rep.Done || rep.Result != export.InProgress || rep.TrialID != 1 {
		t.Errorf("--json: code=%d %+v", code, rep)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(state), "trial.cfg")); err != nil {
		t.Errorf("--json did not write the cfg next to the state file: %v", err)
	}
}

// TestExportFinished bisects for each culprit, then exports. A search whose
// last verdict was works found the culprit by elimination, so the export
// must enable it although the last trial did not. The tree sits under a
// path with a username, which must not reach the report.
func TestExportFinished(t *testing.T) {
	base := t.TempDir()
	tree := filepath.Join(base, "home", "alice", "fxserver", "resources")
	if err := os.MkdirAll(filepath.Dir(tree), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(writeTree(t, serverTree), tree); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tree, "[maps]", "no-manifest"), 0o755); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(base, "home", "alice", "state", "state.json")
	deps := edges(t, tree)
	leak := regexp.MustCompile(`alice|/home/|/Users/|/tmp/|[A-Za-z]:[\\/]`)
	noLeak := func(name, text string) {
		t.Helper()
		if m := leak.FindString(text); m != "" || strings.Contains(text, filepath.ToSlash(base)) || strings.Contains(text, base) {
			t.Errorf("%s leaks a path (%q):\n%s", name, m, text)
		}
	}

	afterWorks := 0
	for _, culprit := range []string{"core", "db", "db-impl", "garage", "hud", "map-1", "map-2", "cyc-b"} {
		doc := bisect(t, deps, culprit, planJSONRun(t, ExitIssues, "--fresh", "--state", state, tree), "--state", state)

		code, out, errOut := run("export", "--json", "--state", state)
		if code != ExitOK || errOut != "" {
			t.Fatalf("%s: code=%d stderr=%q", culprit, code, errOut)
		}
		rep := decodeExport(t, out)
		if !rep.Done || rep.Result != export.Repro || !reflect.DeepEqual(rep.Suspects, doc.Suspects) || !reflect.DeepEqual(rep.Baseline, doc.Baseline) {
			t.Errorf("%s: report %+v, state %+v", culprit, rep, doc.State)
		}
		want := map[string]bool{}
		for _, name := range append(append(append([]string{}, doc.Pinned...), doc.Baseline...), doc.Suspects...) {
			want[name] = true
		}
		if len(rep.Enable) != len(want) || !contains(rep.Enable, culprit) || len(rep.Enable)+len(rep.Disable) != len(doc.Candidates) {
			t.Errorf("%s: enable %v disable %v, want pins, baseline, and suspects %v", culprit, rep.Enable, rep.Disable, doc.Suspects)
		}
		checkClosed(t, deps, rep.Enable)
		if doc.History[len(doc.History)-1].Verdict == "works" && !contains(doc.Trial.Enable, culprit) {
			afterWorks++
		}

		cfg := readFile(t, filepath.Join(filepath.Dir(state), "trial.cfg"))
		if !strings.HasPrefix(cfg, "# fx-repro minimal repro set (search done after trial ") || !strings.Contains(cfg, "# Narrowed to: ") ||
			!strings.HasSuffix(cfg, "\n\n"+cfgLines(rep.Enable, rep.Disable)) {
			t.Errorf("%s: cfg:\n%s", culprit, cfg)
		}
		md := readFile(t, filepath.Join(filepath.Dir(state), "repro.md"))
		for _, want := range []string{"The search is done after trial ", "## Culprit\n\n- `" + doc.Suspects[0] + "`", "## Baseline", "## History\n\n- Trial 1: "} {
			if !strings.Contains(md, want) {
				t.Errorf("%s: report missing %q:\n%s", culprit, want, md)
			}
		}
		noLeak(culprit+" report", md)
		noLeak(culprit+" --json", out)
	}
	if afterWorks == 0 {
		t.Fatal("no culprit was found after a works verdict; the test does not cover that case")
	}

	// The last search (cyc-b) checked in detail: edges, paths, warnings.
	code, out, _ := run("export", "--json", "--state", state)
	rep := decodeExport(t, out)
	if code != ExitOK || !reflect.DeepEqual(rep.Suspects, []string{"cyc-a", "cyc-b"}) {
		t.Fatalf("cyc-b: code=%d %+v", code, rep)
	}
	if want := (export.Edge{From: "cyc-b", To: "core", Declared: "core"}); !containsEdge(rep.Edges, want) {
		t.Errorf("edges = %+v, want %+v", rep.Edges, want)
	}
	if want := (export.Resource{Name: "core", Path: "[core]/core"}); !reflect.DeepEqual(rep.Resources[0], want) {
		t.Errorf("resources = %+v", rep.Resources)
	}
	var codes []string
	for _, w := range rep.Warnings {
		codes = append(codes, w.Code)
	}
	if want := []string{"cycle", "no_manifest"}; !reflect.DeepEqual(codes, want) {
		t.Errorf("warning codes = %q, want %q", codes, want)
	}
	md := readFile(t, filepath.Join(filepath.Dir(state), "repro.md"))
	for _, want := range []string{"- `cyc-b` -> `core`", "`[maps]/no-manifest`: no-manifest does not have a resource manifest", "[cycle]"} {
		if !strings.Contains(md, want) {
			t.Errorf("report missing %q:\n%s", want, md)
		}
	}

	// Without the resources directory, export still writes names from the
	// state file, in an order that matches the planner's when nothing is
	// pinned, and does not echo the path it could not open.
	if err := os.Rename(tree, tree+"-gone"); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run("export", "--json", "--state", state)
	gone := decodeExport(t, out)
	if code != ExitOK || errOut != "" || !reflect.DeepEqual(gone.Enable, rep.Enable) || len(gone.Edges) != 0 || len(gone.Resources) != 0 ||
		gone.Warnings[len(gone.Warnings)-1].Code != "resources_unavailable" {
		t.Errorf("without resources: code=%d stderr=%q %+v", code, errOut, gone)
	}
	noLeak("--json without resources", out)
	code, out, _ = run("export", "--state", state)
	if code != ExitOK || !strings.Contains(out, "Note: the resources directory could not be opened") {
		t.Errorf("summary without resources: code=%d\n%s", code, out)
	}
	noLeak("report without resources", readFile(t, filepath.Join(filepath.Dir(state), "repro.md")))
}

func containsEdge(list []export.Edge, e export.Edge) bool {
	for _, x := range list {
		if x == e {
			return true
		}
	}
	return false
}

func TestExportNoRepro(t *testing.T) {
	tree := writeTree(t, map[string]string{"a": ""})
	planJSONRun(t, ExitOK, tree)
	recordJSON(t, "works", tree)
	code, out, _ := run("export", tree)
	if code != ExitOK || !strings.Contains(out, "Exported trial 1: the search is done, but no crashing set was found.") {
		t.Errorf("code=%d\n%s", code, out)
	}
	dir := filepath.Join(tree, ".fx-repro")
	if cfg := readFile(t, filepath.Join(dir, "trial.cfg")); !strings.Contains(cfg, "no crashing set was found") || !strings.HasSuffix(cfg, "\n\nensure a\n") {
		t.Errorf("cfg:\n%s", cfg)
	}
	if md := readFile(t, filepath.Join(dir, "repro.md")); !strings.Contains(md, "no crashing set was found: trial 1 enabled every candidate and worked") {
		t.Errorf("report:\n%s", md)
	}
}
