package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Anatomydotexe/fx-repro/internal/history"
)

func recordJSON(t *testing.T, args ...string) planJSON {
	t.Helper()
	code, out, errOut := run(append([]string{"record", "--json"}, args...)...)
	if code != ExitOK || errOut != "" {
		t.Fatalf("record %q: exit code = %d\n%s%s", args, code, out, errOut)
	}
	if strings.Contains(out, "null") {
		t.Errorf("record --json has a null:\n%s", out)
	}
	return decodePlan(t, out)
}

// bisect records verdicts until the search is done, answering crash
// whenever culprit is enabled. Every trial must be dependency-closed.
// args locate the plan (a resources directory and/or --state).
func bisect(t *testing.T, deps map[string][]string, culprit string, doc planJSON, args ...string) planJSON {
	t.Helper()
	for i := 0; !doc.Done; i++ {
		if i > 8 {
			t.Fatalf("no result after %d trials", i)
		}
		checkClosed(t, deps, doc.Trial.Enable)
		verdict := "works"
		if contains(doc.Trial.Enable, culprit) {
			verdict = "crash"
		}
		doc = recordJSON(t, append([]string{verdict}, args...)...)
	}
	return doc
}

func contains(list []string, name string) bool {
	for _, s := range list {
		if s == name {
			return true
		}
	}
	return false
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRecordStatusUsage(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	for _, args := range [][]string{
		{"record"},
		{"record", "maybe"},
		{"record", "CRASH"},
		{"record", "cr"},
		{"record", ""},
		{"record", "crash", "a", "b"},
		{"record", "--yaml", "crash"},
		{"record", "--pin", "x", "crash"},
		{"record", "--fresh", "crash"},
		{"record", "--json=1", "crash"},
		{"record", "crash", "--state"},
		{"record", "--state=", "crash"},
	} {
		code, out, errOut := run(args...)
		if code != ExitUsage || out != "" || !strings.Contains(errOut, "fx-repro record [--json] [--state <path>] <crash|works|unknown> [<resources-dir>]") {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
	}
	for _, args := range [][]string{
		{"status", "a", "b"},
		{"status", "--yaml"},
		{"status", "--pin", "x"},
		{"status", "--fresh"},
		{"status", "--state"},
	} {
		code, out, errOut := run(args...)
		if code != ExitUsage || out != "" || !strings.Contains(errOut, "fx-repro status [--json] [--state <path>] [<resources-dir>]") {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
	}
	for _, args := range [][]string{
		{"record", "--help"}, {"record", "-h"}, {"help", "record"}, {"record", "--state", state, "crash", fixtures, "--help"},
		{"status", "--help"}, {"status", "-h"}, {"help", "status"}, {"status", "--state", state, "--help"},
	} {
		code, out, errOut := run(args...)
		name := args[0]
		if name == "help" {
			name = args[1]
		}
		if code != ExitOK || errOut != "" || !strings.Contains(out, "fx-repro "+name+" [--json] [--state <path>]") ||
			!strings.Contains(out, "--json") || !strings.Contains(out, ".fx-repro/state.json") || !strings.Contains(out, "Exit codes:") {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Errorf("help wrote a state file: %v", err)
	}
}

func TestRecordStatusIOErrors(t *testing.T) {
	tree := writeTree(t, serverTree)
	state := filepath.Join(t.TempDir(), "state.json")
	check := func(name, wantErr string, args ...string) {
		t.Helper()
		for _, extra := range [][]string{nil, {"--json"}} {
			code, out, errOut := run(append(args, extra...)...)
			if code != ExitIO || out != "" || !strings.HasPrefix(errOut, args[0]+": ") || !strings.Contains(errOut, wantErr) {
				t.Errorf("%s %q: code=%d stdout=%q stderr=%q", name, extra, code, out, errOut)
			}
		}
	}

	check("no state", `run "fx-repro plan" first`, "record", "crash", tree)
	check("no state", `run "fx-repro plan" first`, "status", tree)
	check("no state", `run "fx-repro plan" first`, "status", "--state", state)

	for name, content := range map[string]string{
		"corrupt":  "{not json",
		"schema":   `{"schema_version": 2}`,
		"no root":  `{"schema_version": 1, "trial": {"id": 1}}`,
		"trial id": `{"schema_version": 1, "root": "x", "trial": {"id": 3}, "history": [{"id": 1, "verdict": "crash"}]}`,
		"verdict":  `{"schema_version": 1, "root": "x", "trial": {"id": 2}, "history": [{"id": 1, "verdict": "maybe"}]}`,
	} {
		if err := os.WriteFile(state, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		check(name, "plan --fresh", "record", "--state", state, "crash")
		check(name, "plan --fresh", "status", "--state", state)
	}

	planJSONRun(t, ExitIssues, "--fresh", "--state", state, tree)
	planned := readFile(t, state)

	other := writeTree(t, serverTree)
	check("other dir", "is for "+tree, "record", "--state", state, "crash", other)
	check("other dir", "is for "+tree, "status", "--state", state, other)

	writeTreeInto(t, tree, "new-thing")
	check("changed", "changed since", "record", "--state", state, "crash")
	if code, out, _ := run("status", "--state", state); code != ExitOK || !strings.Contains(out, "Note: resources or their dependencies changed") {
		t.Errorf("status of a changed tree: code=%d\n%s", code, out)
	}

	if err := os.RemoveAll(tree); err != nil {
		t.Fatal(err)
	}
	check("resources gone", "", "record", "--state", state, "works")
	code, out, errOut := run("status", "--state", state)
	if code != ExitOK || errOut != "" || !strings.Contains(out, "Note: cannot open the resources directory") || !strings.Contains(out, "Trial 1: enable") {
		t.Errorf("status without resources: code=%d stderr=%q\n%s", code, errOut, out)
	}
	if readFile(t, state) != planned {
		t.Errorf("a refused record or status changed the state file")
	}
}

func TestRecordRefuses(t *testing.T) {
	tree := writeTree(t, map[string]string{"a": "", "b": "dependency 'a'"})
	state := filepath.Join(tree, ".fx-repro", "state.json")
	planJSONRun(t, ExitOK, tree)

	// A verdict appended without record: record will not replace it.
	st, err := history.Read(state)
	if err != nil {
		t.Fatal(err)
	}
	st.History = append(st.History, history.Entry{ID: 1, Verdict: "crash"})
	if err := history.Write(state, st); err != nil {
		t.Fatal(err)
	}
	before := readFile(t, state)
	code, out, errOut := run("record", "works", tree)
	if code != ExitIO || out != "" || !strings.Contains(errOut, "trial 1 already has a verdict (crash); run \"fx-repro plan "+tree+"\"") {
		t.Errorf("recorded trial: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	_, out, _ = run("status", tree)
	if !strings.Contains(out, "Trial 1 is recorded crash.") || !strings.Contains(out, "Next: trial 1 already has a verdict; run\n  fx-repro plan "+tree) {
		t.Errorf("status of a recorded trial:\n%s", out)
	}
	if readFile(t, state) != before {
		t.Errorf("refused record changed the state file")
	}

	if doc := planJSONRun(t, ExitOK, tree); !doc.Done || !reflect.DeepEqual(doc.Suspects, []string{"a"}) {
		t.Fatalf("after plan: %+v", doc.State)
	}
	before = readFile(t, state)
	code, out, errOut = run("record", "crash", tree)
	if code != ExitIO || out != "" || !strings.Contains(errOut, "the search is already done") {
		t.Errorf("done: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if readFile(t, state) != before {
		t.Errorf("refused record changed the state file")
	}
}

func TestRecordNoRepro(t *testing.T) {
	tree := writeTree(t, map[string]string{"a": ""})
	planJSONRun(t, ExitOK, tree)
	code, out, errOut := run("record", "works", tree)
	if code != ExitOK || errOut != "" || !strings.Contains(out, "Recorded trial 1: works.\n") ||
		!strings.Contains(out, "trial 1 enabled every candidate and worked, so the crash did not reproduce") || strings.Contains(out, "Next:") {
		t.Errorf("code=%d stderr=%q\n%s", code, errOut, out)
	}
}

// TestRecordAdvances checks each verdict against the previous trial, and
// that the state file is what record printed.
func TestRecordAdvances(t *testing.T) {
	tree := writeTree(t, serverTree)
	state := filepath.Join(tree, ".fx-repro", "state.json")
	prev := planJSONRun(t, ExitIssues, tree)

	tested := func(doc planJSON) []string {
		var out []string
		for _, name := range doc.Suspects {
			if contains(doc.Trial.Enable, name) {
				out = append(out, name)
			}
		}
		return out
	}
	without := func(list, remove []string) []string {
		out := []string{}
		for _, name := range list {
			if !contains(remove, name) {
				out = append(out, name)
			}
		}
		return out
	}

	doc := recordJSON(t, "crash", tree)
	if doc.Trial.ID != 2 || !reflect.DeepEqual(doc.History, []history.Entry{{ID: 1, Verdict: "crash"}}) ||
		!reflect.DeepEqual(doc.Suspects, tested(prev)) || len(doc.Suspects) >= len(prev.Suspects) || len(doc.Baseline) != 0 {
		t.Errorf("after crash: %+v", doc.State)
	}
	prev = doc

	doc = recordJSON(t, "works", tree)
	wantBaseline := append(append([]string{}, prev.Baseline...), tested(prev)...)
	sort.Strings(wantBaseline)
	if doc.Trial.ID != 3 || !reflect.DeepEqual(doc.Baseline, wantBaseline) || !reflect.DeepEqual(doc.Suspects, without(prev.Suspects, prev.Trial.Enable)) {
		t.Errorf("after works: %+v, from %+v", doc.State, prev.State)
	}
	for _, name := range doc.Baseline {
		if !contains(doc.Trial.Enable, name) {
			t.Errorf("baseline %s is not enabled in trial 3: %v", name, doc.Trial.Enable)
		}
	}
	prev = doc

	code, out, errOut := run("record", "unknown", tree)
	if code != ExitOK || errOut != "" {
		t.Fatalf("record unknown: code=%d\n%s%s", code, out, errOut)
	}
	for _, want := range []string{
		"Recorded trial 3: unknown. " + plural(len(prev.Suspects), "suspect", "suspects") + " left.",
		"Trial 4 repeats trial 3, which was recorded unknown.",
		"Trial 4: enable ",
		"Enable (dependencies first)",
		"State: " + state,
		"fx-repro record crash|works|unknown " + tree,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("record unknown output missing %q:\n%s", want, out)
		}
	}
	st, err := history.Read(state)
	if err != nil {
		t.Fatal(err)
	}
	if st.Trial.ID != 4 || !reflect.DeepEqual(st.Trial.Enable, prev.Trial.Enable) || !reflect.DeepEqual(st.Trial.Disable, prev.Trial.Disable) ||
		!reflect.DeepEqual(st.Suspects, prev.Suspects) || len(st.History) != 3 {
		t.Errorf("after unknown: %+v, from %+v", *st, prev.State)
	}

	// The --json document is the state file plus state_path, missing, cycles.
	doc = recordJSON(t, "crash", tree)
	file, err := history.Read(state)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*file, doc.State) || doc.Root != ".." || len(doc.Cycles) != 1 || len(doc.Missing) != 0 {
		t.Errorf("record --json differs from the state file:\n%+v\n%+v", *file, doc)
	}
}

func TestStatus(t *testing.T) {
	tree := writeTree(t, serverTree)
	state := filepath.Join(t.TempDir(), "state.json")
	planJSONRun(t, ExitIssues, "--state", state, tree)

	status := func(want ...string) {
		t.Helper()
		before, err := os.Stat(state)
		if err != nil {
			t.Fatal(err)
		}
		content := readFile(t, state)
		code, out, errOut := run("status", "--state", state)
		if code != ExitOK || errOut != "" {
			t.Fatalf("status: code=%d\n%s%s", code, out, errOut)
		}
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("status output missing %q:\n%s", w, out)
			}
		}
		if after, _ := os.Stat(state); readFile(t, state) != content || !after.ModTime().Equal(before.ModTime()) {
			t.Errorf("status wrote the state file")
		}

		code, out, _ = run("status", "--json", "--state", state, tree)
		if code != ExitOK || strings.Contains(out, "null") {
			t.Fatalf("status --json: code=%d\n%s", code, out)
		}
		var doc statusJSON
		dec := json.NewDecoder(strings.NewReader(out))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&doc); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		file, _ := history.Read(state)
		abs, _ := filepath.Abs(state)
		if !reflect.DeepEqual(doc.State, *file) || doc.StatePath != filepath.ToSlash(abs) || doc.SchemaVersion != 1 {
			t.Errorf("status --json = %+v, state file %+v", doc, *file)
		}
	}

	status("Status of "+tree+": 9 resources, 0 pinned, 9 candidates",
		"Suspects (9): core, cyc-a, cyc-b, db, db-impl, garage, hud, map-1, map-2",
		"Trial 1 is waiting for a verdict.",
		"Trial 1: enable 5, disable 4 (about 3 trials left, counting this one)",
		"State: "+state,
		"fx-repro record --state "+state+" crash|works|unknown "+tree)

	recordJSON(t, "works", "--state", state)
	status("Recorded: trial 1 works", "Trial 2 is waiting for a verdict.", "Trial 2: enable ")

	doc := bisect(t, edges(t, tree), "hud", recordJSON(t, "unknown", "--state", state), "--state", state)
	if !reflect.DeepEqual(doc.Suspects, []string{"hud"}) {
		t.Fatalf("narrowed to %v, want hud", doc.Suspects)
	}
	status("Recorded: trial 1 works, trial 2 unknown, trial 3 ",
		"Done after "+plural(len(doc.History), "trial", "trials")+": narrowed to hud.",
		"Baseline kept enabled with it: core, ",
		"Next: write this set as a cfg snippet and a shareable report with\n  fx-repro export --state "+state+" "+tree)
	if _, out, _ := run("status", "--state", state); strings.Contains(out, "waiting") || strings.Contains(out, "Next: start") {
		t.Errorf("finished status still asks for a trial:\n%s", out)
	}
}

// TestBisectEndToEnd drives plan and then record alone until one unit is
// left, for several culprits.
func TestBisectEndToEnd(t *testing.T) {
	tree := writeTree(t, serverTree)
	deps := edges(t, tree)
	for culprit, want := range map[string][]string{
		"garage": {"garage"},
		"hud":    {"hud"},
		"core":   {"core"},
		"map-2":  {"map-2"},
		"cyc-b":  {"cyc-a", "cyc-b"},
	} {
		doc := bisect(t, deps, culprit, planJSONRun(t, ExitIssues, "--fresh", tree), tree)
		if !reflect.DeepEqual(doc.Suspects, want) || doc.StepsEstimated != 0 {
			t.Errorf("%s: narrowed to %v, want %v", culprit, doc.Suspects, want)
		}
	}
}

// TestBisectFixtures runs the loop on the committed fixtures with the state
// file outside the tree; record finds the tree from the state file alone.
func TestBisectFixtures(t *testing.T) {
	deps := edges(t, fixtures)
	for _, culprit := range []string{"fixture-needs-base", "fixture-odd-syntax", "fixture-legacy"} {
		state := filepath.Join(t.TempDir(), "state.json")
		doc := bisect(t, deps, culprit, planJSONRun(t, ExitIssues, "--state", state, fixtures), "--state", state)
		if !reflect.DeepEqual(doc.Suspects, []string{culprit}) {
			t.Errorf("narrowed to %v, want %s", doc.Suspects, culprit)
		}
		code, out, errOut := run("status", "--state", state)
		if code != ExitOK || !strings.Contains(out, "narrowed to "+culprit+".") || strings.Contains(out, "Note:") {
			t.Errorf("status: code=%d stderr=%q\n%s", code, errOut, out)
		}
		if code, _, errOut := run("record", "--state", state, "works"); code != ExitIO || !strings.Contains(errOut, "already done") {
			t.Errorf("record after done: code=%d stderr=%q", code, errOut)
		}
	}
	if _, err := os.Stat(filepath.Join(fixtures, ".fx-repro")); !os.IsNotExist(err) {
		t.Errorf("wrote into the fixtures tree: %v", err)
	}
}

// TestStateRoot checks that root is stored relative to the state file, so
// moving the server folder keeps the plan, and that an absolute root from
// an older state file still loads.
func TestStateRoot(t *testing.T) {
	base := t.TempDir()
	tree := filepath.Join(base, "server", "resources")
	if err := os.MkdirAll(filepath.Dir(tree), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(writeTree(t, serverTree), tree); err != nil {
		t.Fatal(err)
	}
	planJSONRun(t, ExitIssues, tree)

	moved := filepath.Join(base, "moved")
	if err := os.Rename(filepath.Join(base, "server"), moved); err != nil {
		t.Fatal(err)
	}
	tree = filepath.Join(moved, "resources")
	state := filepath.Join(tree, ".fx-repro", "state.json")

	// Only the state path: root ".." resolves to the moved tree.
	if doc := recordJSON(t, "--state", state, "crash"); doc.Root != ".." || doc.Trial.ID != 2 {
		t.Errorf("record by state path: root=%q trial=%d", doc.Root, doc.Trial.ID)
	}
	// "--" ends flags; the moved tree matches the stored root.
	if code, out, errOut := run("record", "--json", "--", "works", tree); code != ExitOK {
		t.Errorf("record -- works: code=%d\n%s%s", code, out, errOut)
	}

	// An absolute root, as plan used to write, still loads. record and plan
	// write it back relative.
	absolute := func() {
		t.Helper()
		st, err := history.Read(state)
		if err != nil {
			t.Fatal(err)
		}
		st.Root = filepath.ToSlash(tree)
		if err := history.Write(state, st); err != nil {
			t.Fatal(err)
		}
	}
	absolute()
	if code, out, errOut := run("status", "--state", state); code != ExitOK || !strings.Contains(out, "Status of "+tree+":") || strings.Contains(out, "Note:") {
		t.Errorf("status with an absolute root: code=%d stderr=%q\n%s", code, errOut, out)
	}
	if doc := recordJSON(t, "unknown", "--state", state); doc.Root != ".." || doc.Trial.ID != 4 {
		t.Errorf("record with an absolute root: root=%q trial=%d", doc.Root, doc.Trial.ID)
	}
	absolute()
	if doc := planJSONRun(t, ExitIssues, filepath.Join(tree, "..", "resources")); doc.Root != ".." || doc.Trial.ID != 4 {
		t.Errorf("plan with an absolute root: root=%q trial=%d", doc.Root, doc.Trial.ID)
	}
}
