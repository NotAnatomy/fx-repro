package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Anatomydotexe/fx-repro/internal/history"
)

// serverTree is a synthetic resources folder: a chain, a provide, a system
// dependency, a cycle, and independent resources.
var serverTree = map[string]string{
	"[core]/core":    "",
	"[core]/db":      "dependency 'core'",
	"[core]/db-impl": "provide 'mysql-async'",
	"[jobs]/garage":  "dependencies { 'db', 'mysql-async', 'yarn' }",
	"[jobs]/hud":     "dependency 'core'",
	"[maps]/map-1":   "",
	"[maps]/map-2":   "",
	"cyc-a":          "dependency 'cyc-b'",
	"cyc-b":          "dependencies { 'cyc-a', 'core' }",
}

func writeTree(t *testing.T, manifests map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range manifests {
		dir := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		src := "-- FIXTURE ONLY. Synthetic resource for fx-repro tests.\nfx_version 'cerulean'\ngame 'gta5'\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(dir, "fxmanifest.lua"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// decodePlan pins the --json shape: unknown fields are errors.
func decodePlan(t *testing.T, out string) planJSON {
	t.Helper()
	var doc planJSON
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return doc
}

func planJSONRun(t *testing.T, wantCode int, args ...string) planJSON {
	t.Helper()
	code, out, errOut := run(append([]string{"plan", "--json"}, args...)...)
	if code != wantCode {
		t.Fatalf("plan %q: exit code = %d, want %d\n%s%s", args, code, wantCode, out, errOut)
	}
	return decodePlan(t, out)
}

// edges returns each scanned resource's dependency targets, from scan --json.
func edges(t *testing.T, dir string) map[string][]string {
	t.Helper()
	_, out, _ := run("scan", "--json", dir)
	var doc scanJSON
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	m := map[string][]string{}
	for _, e := range doc.Edges {
		m[e.From] = append(m[e.From], e.To)
	}
	return m
}

func checkClosed(t *testing.T, deps map[string][]string, enable []string) {
	t.Helper()
	on := map[string]bool{}
	for _, name := range enable {
		on[name] = true
	}
	for _, name := range enable {
		for _, dep := range deps[name] {
			if !on[dep] {
				t.Errorf("%s is enabled without its dependency %s: %v", name, dep, enable)
			}
		}
	}
}

func TestPlanUsage(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	for _, args := range [][]string{
		{"plan"},
		{"plan", "a", "b"},
		{"plan", "--yaml", fixtures},
		{"plan", "--json"},
		{"plan", "--json=1", fixtures},
		{"plan", fixtures, "--pin"},
		{"plan", "--pin", ",", fixtures},
		{"plan", "--state", "", fixtures},
		{"plan", fixtures, "--state"},
	} {
		code, out, errOut := run(args...)
		if code != ExitUsage {
			t.Errorf("%q exit code = %d, want %d", args, code, ExitUsage)
		}
		if out != "" || !strings.Contains(errOut, "fx-repro plan [--json] [--pin <name>]... [--state <path>] [--fresh] <resources-dir>") {
			t.Errorf("%q: stdout=%q stderr=%q", args, out, errOut)
		}
	}

	code, out, errOut := run("plan", "--state", state, "--pin", "fixture-base,fixture-nope", fixtures)
	if code != ExitUsage || out != "" || !strings.Contains(errOut, `"fixture-nope" is not a scanned resource`) {
		t.Errorf("unknown pin: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Errorf("unknown pin wrote a state file: %v", err)
	}

	for _, args := range [][]string{{"plan", "--help"}, {"plan", "-h"}, {"help", "plan"}, {"plan", fixtures, "--help"}} {
		code, out, _ := run(args...)
		if code != ExitOK || !strings.Contains(out, "--pin <name>") || !strings.Contains(out, ".fx-repro/state.json") || !strings.Contains(out, "Exit codes:") {
			t.Errorf("%q: code=%d stdout=%q", args, code, out)
		}
	}
}

func TestPlanIOErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "server.cfg")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "state.json")
	check := func(name string, wantErr string, args ...string) {
		t.Helper()
		code, out, errOut := run(append([]string{"plan"}, args...)...)
		if code != ExitIO || out != "" || !strings.HasPrefix(errOut, "plan: ") || !strings.Contains(errOut, wantErr) {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", name, code, out, errOut)
		}
	}
	for _, target := range []string{filepath.Join(dir, "missing"), file} {
		check("bad dir "+target, "", "--state", state, target)
		check("bad dir --json "+target, "", "--json", "--state", state, target)
	}
	check("state under a file", "state file", "--state", filepath.Join(file, "state.json"), fixtures)
	check("write under a file", "cannot write state file", "--fresh", "--state", filepath.Join(file, "state.json"), fixtures)
	check("state named server.cfg", "never writes a file named server.cfg", "--fresh", "--state", file, fixtures)
	if readFile(t, file) != "" {
		t.Errorf("plan wrote server.cfg")
	}

	tree := writeTree(t, map[string]string{"a": ""})
	for name, content := range map[string]string{
		"corrupt":    "{not json",
		"schema":     `{"schema_version": 2}`,
		"other root": `{"schema_version": 1, "root": "/somewhere/else"}`,
		"verdict":    `{"schema_version": 1, "root": "` + filepath.ToSlash(tree) + `", "pinned": [], "candidates": ["a"], "units": [{"resources": ["a"]}], "history": [{"id": 1, "verdict": "maybe"}]}`,
	} {
		if err := os.WriteFile(state, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		check(name, "--fresh", "--state", state, tree)
		if code, _, errOut := run("plan", "--fresh", "--state", state, tree); code != ExitOK {
			t.Errorf("%s with --fresh: code=%d stderr=%q", name, code, errOut)
		}
	}
}

func TestPlanFixturesHuman(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	code, out, errOut := run("plan", "--state", state, fixtures)
	if code != ExitIssues || errOut != "" {
		t.Fatalf("exit code = %d, want %d\n%s%s", code, ExitIssues, out, errOut)
	}
	for _, want := range []string{
		"Plan for " + fixtures + ": 12 resources, 0 pinned, 12 candidates",
		"fixture-cycle-a and fixture-cycle-b depend on each other; they are always enabled or disabled together [cycle]",
		`fixture-missing-dep needs "fixture-does-not-exist"`,
		"scan reported 4 warnings",
		"Trial 1: enable 6, disable 6 (about 4 trials left, counting this one)",
		"Enable (dependencies first)\n  fixture-base\n",
		"State: " + state,
		"fx-repro record --state " + state + " crash|works|unknown " + fixtures,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(fixtures, ".fx-repro")); !os.IsNotExist(err) {
		t.Errorf("plan wrote into the fixtures tree: %v", err)
	}
}

// TestPlanFixturesJSON pins the documented --json shape and checks that it
// matches the state file.
func TestPlanFixturesJSON(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	doc := planJSONRun(t, ExitIssues, fixtures, "--state", state)

	root, _ := filepath.Abs(fixtures)
	absState, _ := filepath.Abs(state)
	if dir, _ := rootDir(state, doc.Root); doc.SchemaVersion != 1 || dir != root || doc.StatePath != filepath.ToSlash(absState) {
		t.Errorf("schema_version=%d root=%q state_path=%q", doc.SchemaVersion, doc.Root, doc.StatePath)
	}
	if len(doc.Candidates) != 12 || len(doc.Pinned) != 0 || len(doc.Units) != 11 || doc.Done || doc.StepsEstimated != 4 {
		t.Errorf("candidates=%d pinned=%d units=%d done=%v steps=%d", len(doc.Candidates), len(doc.Pinned), len(doc.Units), doc.Done, doc.StepsEstimated)
	}
	n, h := len(doc.Candidates), len(doc.Trial.Enable)
	if doc.Trial.ID != 1 || h < n/2-1 || h > n/2+1 || h+len(doc.Trial.Disable) != n {
		t.Errorf("trial = %+v", doc.Trial)
	}
	checkClosed(t, edges(t, fixtures), doc.Trial.Enable)
	if !reflect.DeepEqual(doc.Suspects, doc.Candidates) {
		t.Errorf("suspects = %v", doc.Suspects)
	}
	if want := []missingJSON{{Resource: "fixture-missing-dep", Dependency: "fixture-does-not-exist"}}; !reflect.DeepEqual(doc.Missing, want) {
		t.Errorf("missing = %+v", doc.Missing)
	}
	if len(doc.Cycles) != 1 || !reflect.DeepEqual(doc.Cycles[0].Resources, []string{"fixture-cycle-a", "fixture-cycle-b"}) {
		t.Errorf("cycles = %+v", doc.Cycles)
	}
	var codes []string
	for _, w := range doc.Warnings {
		codes = append(codes, w.Code)
	}
	if want := []string{"cycle", "missing_dependency", "scan_warnings"}; !reflect.DeepEqual(codes, want) {
		t.Errorf("warning codes = %q, want %q", codes, want)
	}

	data, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	var st history.State
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&st); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st, doc.State) {
		t.Errorf("state file differs from --json:\n%+v\n%+v", st, doc.State)
	}
}

func TestPlanEmptyListsAreArrays(t *testing.T) {
	dir := t.TempDir()
	code, out, _ := run("plan", "--json", dir)
	if code != ExitOK {
		t.Fatalf("exit code = %d\n%s", code, out)
	}
	if strings.Contains(out, "null") {
		t.Errorf("output has a null:\n%s", out)
	}
	doc := decodePlan(t, out)
	if !doc.Done || doc.Trial.ID != 1 || len(doc.Trial.Enable) != 0 {
		t.Errorf("empty plan = %+v", doc)
	}
	if _, err := os.Stat(filepath.Join(dir, ".fx-repro", "state.json")); err != nil {
		t.Errorf("default state file: %v", err)
	}
	code, out, _ = run("plan", dir)
	if code != ExitOK || !strings.Contains(out, "Nothing to bisect: no resources found.") {
		t.Errorf("code=%d\n%s", code, out)
	}
}

func TestPlanPinsAndClosure(t *testing.T) {
	tree := writeTree(t, serverTree)
	deps := edges(t, tree)
	state := filepath.Join(t.TempDir(), "state.json")
	doc := planJSONRun(t, ExitIssues, "--state", state, "--pin", "hud", "--pin", "map-1,map-2", tree)

	if want := []string{"core", "hud", "map-1", "map-2"}; !reflect.DeepEqual(doc.Pinned, want) {
		t.Errorf("pinned = %v, want %v", doc.Pinned, want)
	}
	on := map[string]bool{}
	for _, name := range doc.Trial.Enable {
		on[name] = true
	}
	for _, p := range doc.Pinned {
		if !on[p] {
			t.Errorf("pinned %s not enabled", p)
		}
		for _, d := range doc.Trial.Disable {
			if d == p {
				t.Errorf("pinned %s is disabled", p)
			}
		}
	}
	if on["cyc-a"] != on["cyc-b"] {
		t.Errorf("cycle split: %v", doc.Trial.Enable)
	}
	checkClosed(t, deps, doc.Trial.Enable)
	if !strings.Contains(doc.Warnings[len(doc.Warnings)-1].Message, "core is pinned too: pinned hud depends on it") {
		t.Errorf("warnings = %+v", doc.Warnings)
	}

	// Walk a whole search with a fake crash in garage: every trial is
	// closed, and garage's provider is enabled whenever garage is.
	doc = bisect(t, deps, "garage", doc, "--state", state)
	if !reflect.DeepEqual(doc.Suspects, []string{"garage"}) {
		t.Errorf("narrowed to %v, want garage", doc.Suspects)
	}
	_, out, _ := run("plan", "--state", state, tree)
	if !strings.Contains(out, "narrowed to garage") {
		t.Errorf("human output:\n%s", out)
	}
}

func TestPlanStateLifecycle(t *testing.T) {
	tree := writeTree(t, serverTree)
	defaultState := filepath.Join(tree, ".fx-repro", "state.json")
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	if code, out, errOut := run("plan", tree); code != ExitIssues {
		t.Fatalf("code=%d\n%s%s", code, out, errOut)
	}
	first := read(defaultState)

	// The state folder is hidden, so a rescan does not see it.
	if _, out, _ := run("scan", tree); strings.Contains(out, ".fx-repro") || !strings.Contains(out, "9 resources") {
		t.Errorf("scan after plan:\n%s", out)
	}

	// Rerunning, or planning the same tree into another file, gives the same
	// state; only root differs, since it is relative to the state file.
	run("plan", tree)
	other := filepath.Join(t.TempDir(), "other.json")
	run("plan", "--state", other, tree)
	if read(defaultState) != first {
		t.Errorf("plan is not idempotent:\n%s\n%s", first, read(defaultState))
	}
	a, errA := history.Read(defaultState)
	b, errB := history.Read(other)
	if errA != nil || errB != nil {
		t.Fatal(errA, errB)
	}
	if dir, _ := rootDir(other, b.Root); a.Root != ".." || dir != tree {
		t.Errorf("roots = %q, %q (resolves to %s)", a.Root, b.Root, dir)
	}
	b.Root = a.Root
	if !reflect.DeepEqual(a, b) {
		t.Errorf("plan is not deterministic:\n%+v\n%+v", a, b)
	}

	trial1 := planJSONRun(t, ExitIssues, tree).Trial
	record := func(verdict string) {
		t.Helper()
		st, err := history.Read(defaultState)
		if err != nil {
			t.Fatal(err)
		}
		st.History = append(st.History, history.Entry{ID: st.Trial.ID, Verdict: verdict})
		if err := history.Write(defaultState, st); err != nil {
			t.Fatal(err)
		}
	}

	record("crash")
	doc := planJSONRun(t, ExitIssues, tree)
	if doc.Trial.ID != 2 || len(doc.Trial.Enable) >= len(trial1.Enable) || doc.StepsEstimated >= 4 {
		t.Errorf("after crash: %+v", doc.Trial)
	}
	trial2 := doc.Trial

	record("unknown")
	_, out, _ := run("plan", tree)
	if !strings.Contains(out, "Trial 3 repeats trial 2, which was recorded unknown.") || !strings.Contains(out, "Recorded: trial 1 crash, trial 2 unknown") {
		t.Errorf("after unknown:\n%s", out)
	}
	doc = planJSONRun(t, ExitIssues, tree)
	if doc.Trial.ID != 3 || !reflect.DeepEqual(doc.Trial.Enable, trial2.Enable) {
		t.Errorf("after unknown: %+v, want the sets of %+v", doc.Trial, trial2)
	}

	// Pins are part of the plan: a different --pin is refused, the same one
	// or none at all resumes.
	if code, _, errOut := run("plan", "--pin", "hud", tree); code != ExitIO || !strings.Contains(errOut, "was planned with pins []") {
		t.Errorf("pin change: code=%d stderr=%q", code, errOut)
	}

	if doc = planJSONRun(t, ExitIssues, "--fresh", tree); doc.Trial.ID != 1 || len(doc.History) != 0 || !reflect.DeepEqual(doc.Trial, trial1) {
		t.Errorf("after --fresh: %+v", doc)
	}
	if read(defaultState) != first {
		t.Errorf("--fresh state differs from the first plan")
	}

	planJSONRun(t, ExitIssues, "--fresh", "--pin", "hud", tree)
	if doc = planJSONRun(t, ExitIssues, tree); !reflect.DeepEqual(doc.Pinned, []string{"core", "hud"}) {
		t.Errorf("resume without --pin: pinned = %v", doc.Pinned)
	}
	planJSONRun(t, ExitIssues, "--pin", "hud", tree)

	// A changed resource set invalidates the plan.
	writeTreeInto(t, tree, "new-thing")
	if code, _, errOut := run("plan", tree); code != ExitIO || !strings.Contains(errOut, "changed since") {
		t.Errorf("changed tree: code=%d stderr=%q", code, errOut)
	}
}

func writeTreeInto(t *testing.T, root, name string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fxmanifest.lua"), []byte("fx_version 'cerulean'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
