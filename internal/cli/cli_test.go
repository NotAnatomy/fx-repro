package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var fixtures = filepath.Join("..", "..", "tests", "fixtures")

func run(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{nil, {"-h"}, {"--help"}, {"help"}} {
		code, out, errOut := run(args...)
		if code != ExitOK {
			t.Fatalf("%q exit code = %d, want 0", args, code)
		}
		for _, command := range commands {
			if !strings.Contains(out, command) {
				t.Errorf("help missing %q", command)
			}
		}
		if !strings.Contains(out, "Exit codes:") {
			t.Errorf("help does not document exit codes")
		}
		if errOut != "" {
			t.Fatalf("help wrote to stderr: %q", errOut)
		}
	}
}

func TestStubCommands(t *testing.T) {
	for _, command := range []string{"plan", "record", "status", "export"} {
		code, out, _ := run(command)
		if code != ExitNotImplemented {
			t.Errorf("%s exit code = %d, want %d", command, code, ExitNotImplemented)
		}
		if strings.TrimSpace(out) != NotImplemented {
			t.Errorf("%s stdout = %q, want %q", command, out, NotImplemented)
		}
	}
}

func TestUnknownCommand(t *testing.T) {
	code, out, errOut := run("bisect")
	if code != ExitUsage || out != "" || !strings.Contains(errOut, `unknown command "bisect"`) {
		t.Errorf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestScanUsage(t *testing.T) {
	for _, args := range [][]string{{"scan"}, {"scan", "a", "b"}, {"scan", "--yaml", fixtures}, {"scan", "--json"}} {
		code, out, errOut := run(args...)
		if code != ExitUsage {
			t.Errorf("%q exit code = %d, want %d", args, code, ExitUsage)
		}
		if out != "" || !strings.Contains(errOut, "fx-repro scan [--json] <resources-dir>") {
			t.Errorf("%q: stdout=%q stderr=%q", args, out, errOut)
		}
	}
	for _, args := range [][]string{{"scan", "--help"}, {"scan", "-h"}, {"help", "scan"}} {
		code, out, _ := run(args...)
		if code != ExitOK || !strings.Contains(out, "--json") || !strings.Contains(out, "Exit codes:") {
			t.Errorf("%q: code=%d stdout=%q", args, code, out)
		}
	}
}

func TestScanIOErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "server.cfg")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{filepath.Join(dir, "missing"), file} {
		for _, extra := range [][]string{nil, {"--json"}} {
			code, out, errOut := run(append([]string{"scan", target}, extra...)...)
			if code != ExitIO {
				t.Errorf("scan %s %q: exit code = %d, want %d", target, extra, code, ExitIO)
			}
			if out != "" || !strings.HasPrefix(errOut, "scan: ") {
				t.Errorf("scan %s: stdout=%q stderr=%q", target, out, errOut)
			}
		}
	}
}

func TestScanCleanTree(t *testing.T) {
	code, out, errOut := run("scan", filepath.Join(fixtures, "[nested]"))
	if code != ExitOK {
		t.Fatalf("exit code = %d, want 0\n%s%s", code, out, errOut)
	}
	for _, want := range []string{
		"2 resources, 1 dependency edge",
		"fixture-nested-leaf  -> fixture-nested-top",
		"[deeper]/fixture-nested-leaf",
		"Result: OK, no missing dependencies or cycles (1 warning)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"not-the-folder-name", "fixture-not-discovered"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("output contains %q:\n%s", unwanted, out)
		}
	}
}

func TestScanFixturesHuman(t *testing.T) {
	code, out, errOut := run("scan", fixtures)
	if code != ExitIssues {
		t.Fatalf("exit code = %d, want %d\n%s%s", code, ExitIssues, out, errOut)
	}
	if errOut != "" {
		t.Errorf("stderr = %q", errOut)
	}
	for _, want := range []string{
		"12 resources, 13 dependency edges",
		"fixture-legacy          fixture-legacy                         __resource.lua (legacy)",
		"fixture-needs-base      -> fixture-base",
		"fixture-odd-syntax      -> fixture-virtual-db  (fixture-provider provides it)",
		"fixture-odd-syntax      -> yarn                (bundled with FXServer)",
		"fixture-odd-syntax      requires /server:5848  (server constraint, not a resource)",
		"Missing dependencies (1)",
		`fixture-missing-dep needs "fixture-does-not-exist"`,
		"Cycles (1)",
		"fixture-cycle-a -> fixture-cycle-b -> fixture-cycle-a",
		"[syntax]/fixture-broken/fxmanifest.lua:8: unfinished string starting here [parse_error]",
		"Result: 2 issues (1 missing dependency, 1 cycle), 4 warnings",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q", want)
		}
	}
	// Commented-out, string-embedded, chained, ignored, and shadowed values
	// must never become dependencies.
	for _, unwanted := range []string{
		"fixture-line-commented", "fixture-block-commented", "fixture-level-commented",
		"fixture-in-a-string", "fixture-chained-extra", "-> fixture-ignored-single-string",
		"fixture-only-in-legacy-manifest", "fixture-after-the-error", "fixture-not-discovered",
	} {
		if strings.Contains(out, unwanted) {
			t.Errorf("output contains %q", unwanted)
		}
	}
	if t.Failed() {
		t.Logf("output:\n%s", out)
	}
}

// TestScanFixturesJSON pins the documented --json shape.
func TestScanFixturesJSON(t *testing.T) {
	code, out, errOut := run("scan", fixtures, "--json") // flag after the directory works too
	if code != ExitIssues {
		t.Fatalf("exit code = %d, want %d: %s", code, ExitIssues, errOut)
	}

	var raw map[string]any
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	for _, key := range []string{"schema_version", "root", "summary", "resources", "edges", "missing", "cycles", "warnings"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("missing top-level key %q", key)
		}
	}

	var doc scanJSON
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 1 || doc.Root != fixtures {
		t.Errorf("schema_version=%d root=%q", doc.SchemaVersion, doc.Root)
	}
	wantSummary := summaryJSON{OK: false, Resources: 12, Edges: 13, Missing: 1, Cycles: 1, Warnings: 4}
	if doc.Summary != wantSummary {
		t.Errorf("summary = %+v, want %+v", doc.Summary, wantSummary)
	}
	if want := []missingJSON{{Resource: "fixture-missing-dep", Dependency: "fixture-does-not-exist"}}; !reflect.DeepEqual(doc.Missing, want) {
		t.Errorf("missing = %+v", doc.Missing)
	}
	wantCycles := []cycleJSON{{Resources: []string{"fixture-cycle-a", "fixture-cycle-b"}, Path: []string{"fixture-cycle-a", "fixture-cycle-b", "fixture-cycle-a"}}}
	if !reflect.DeepEqual(doc.Cycles, wantCycles) {
		t.Errorf("cycles = %+v", doc.Cycles)
	}

	byName := map[string]resourceJSON{}
	for _, r := range doc.Resources {
		byName[r.Name] = r
		// every list is an array, never null
		if r.Categories == nil || r.Dependencies == nil || r.Constraints == nil || r.Provides == nil || r.Dependents == nil {
			t.Errorf("%s has a null list: %+v", r.Name, r)
		}
	}
	leaf := byName["fixture-nested-leaf"]
	if leaf.Path != "[nested]/[deeper]/fixture-nested-leaf" || !reflect.DeepEqual(leaf.Categories, []string{"[nested]", "[deeper]"}) {
		t.Errorf("leaf = %+v", leaf)
	}
	base := byName["fixture-base"]
	wantDependents := []string{"fixture-both-manifests", "fixture-broken", "fixture-legacy", "fixture-missing-dep", "fixture-needs-base", "fixture-odd-syntax"}
	if !reflect.DeepEqual(base.Dependents, wantDependents) {
		t.Errorf("base dependents = %q", base.Dependents)
	}
	odd := byName["fixture-odd-syntax"]
	wantOdd := []dependencyJSON{
		{"fixture-base", "resolved", "fixture-base"},
		{"fixture-legacy", "resolved", "fixture-legacy"},
		{"fixture-needs-base", "resolved", "fixture-needs-base"},
		{"fixture-virtual-db", "provided", "fixture-provider"},
		{"yarn", "system", "yarn"},
		{"chat", "system", "chat"},
		{"fixture-nested-top", "resolved", "fixture-nested-top"},
	}
	if !reflect.DeepEqual(odd.Dependencies, wantOdd) {
		t.Errorf("odd-syntax dependencies = %+v", odd.Dependencies)
	}
	if !reflect.DeepEqual(odd.Constraints, []string{"/server:5848", "/onesync"}) {
		t.Errorf("odd-syntax constraints = %q", odd.Constraints)
	}
	if byName["fixture-legacy"].Manifest != "__resource.lua" {
		t.Errorf("legacy manifest = %q", byName["fixture-legacy"].Manifest)
	}

	var codes []string
	for _, w := range doc.Warnings {
		codes = append(codes, w.Code)
	}
	if want := []string{"no_manifest", "both_manifests", "parse_error", "ignored_directive"}; !reflect.DeepEqual(codes, want) {
		t.Errorf("warning codes = %q, want %q", codes, want)
	}
}

func TestScanJSONEmptyListsAreArrays(t *testing.T) {
	code, out, _ := run("scan", "--json", t.TempDir())
	if code != ExitOK {
		t.Fatalf("exit code = %d", code)
	}
	for _, key := range []string{`"resources": []`, `"edges": []`, `"missing": []`, `"cycles": []`, `"warnings": []`, `"ok": true`} {
		if !strings.Contains(out, key) {
			t.Errorf("output missing %s:\n%s", key, out)
		}
	}
}
