package planner

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Anatomydotexe/fx-repro/internal/graph"
)

func node(name string, deps ...string) graph.Node { return graph.Node{Name: name, Dependencies: deps} }

// server is a small synthetic resource set: a chain, a provide, a cycle, a
// missing dependency, a system dependency, and some independent resources.
func server() *graph.Graph {
	return graph.Build([]graph.Node{
		node("core"),
		node("db", "core"),
		{Name: "db-impl", Provides: []string{"mysql-async"}},
		node("garage", "db", "mysql-async", "yarn"),
		node("hud", "core"),
		node("cyc-a", "cyc-b"),
		node("cyc-b", "cyc-a", "core"),
		node("broken", "ghost"),
		node("map-1"),
		node("map-2"),
	})
}

func mustNew(t *testing.T, g *graph.Graph, pins ...string) *Search {
	t.Helper()
	s, err := New(g, pins)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mustNext(t *testing.T, s *Search, verdicts ...string) Step {
	t.Helper()
	step, err := s.Next(verdicts)
	if err != nil {
		t.Fatal(err)
	}
	return step
}

func set(names []string) map[string]bool {
	out := map[string]bool{}
	for _, n := range names {
		out[n] = true
	}
	return out
}

// checkTrial fails unless the trial is closed under dependencies, enables
// every pin, disables every other candidate, and enables each resource
// after the resources it requires.
func checkTrial(t *testing.T, g *graph.Graph, s *Search, tr Trial) {
	t.Helper()
	on := set(tr.Enable)
	pos := map[string]int{}
	for i, name := range tr.Enable {
		pos[name] = i
	}
	for _, e := range g.Edges {
		if on[e.From] && !on[e.To] {
			t.Errorf("trial %d enables %s without %s: %v", tr.ID, e.From, e.To, tr.Enable)
		}
		if on[e.From] && pos[e.To] > pos[e.From] && !inCycle(g, e.From, e.To) {
			t.Errorf("trial %d enables %s before its dependency %s", tr.ID, e.From, e.To)
		}
	}
	for _, p := range s.Pinned {
		if !on[p] {
			t.Errorf("trial %d does not enable pinned %s", tr.ID, p)
		}
	}
	if got := len(tr.Enable) + len(tr.Disable); got != len(s.Pinned)+len(s.Candidates) {
		t.Errorf("trial %d: %d enabled + disabled, want %d", tr.ID, got, len(s.Pinned)+len(s.Candidates))
	}
	for _, d := range tr.Disable {
		if on[d] || set(s.Pinned)[d] {
			t.Errorf("trial %d both enables and disables %s", tr.ID, d)
		}
	}
	for _, c := range g.Cycles {
		if n := len(c.Members); n > 1 && on[c.Members[0]] != on[c.Members[n-1]] {
			t.Errorf("trial %d splits cycle %v", tr.ID, c.Members)
		}
	}
}

func inCycle(g *graph.Graph, a, b string) bool {
	for _, c := range g.Cycles {
		if set(c.Members)[a] && set(c.Members)[b] {
			return true
		}
	}
	return false
}

func codes(ws []Warning) []string {
	out := []string{}
	for _, w := range ws {
		out = append(out, w.Code)
	}
	return out
}

func TestFirstTrial(t *testing.T) {
	g := server()
	s := mustNew(t, g)
	wantUnits := [][]string{{"broken"}, {"core"}, {"cyc-a", "cyc-b"}, {"db"}, {"db-impl"}, {"garage"}, {"hud"}, {"map-1"}, {"map-2"}}
	if !reflect.DeepEqual(s.Units, wantUnits) {
		t.Errorf("units = %v\nwant    %v", s.Units, wantUnits)
	}
	step := mustNext(t, s)
	checkTrial(t, g, s, step.Trial)
	// 10 candidates: the prefix broken, core, cyc-a, cyc-b, db is exactly half.
	want := Trial{ID: 1, Enable: []string{"broken", "core", "cyc-a", "cyc-b", "db"}, Disable: []string{"db-impl", "garage", "hud", "map-1", "map-2"}}
	if !reflect.DeepEqual(step.Trial, want) {
		t.Errorf("trial = %+v\nwant    %+v", step.Trial, want)
	}
	if step.Estimate != 4 || step.Done || step.Retry {
		t.Errorf("step = %+v", step)
	}
	if got, want := codes(s.Warnings), []string{CodeCycle, CodeMissingDependency}; !reflect.DeepEqual(got, want) {
		t.Errorf("warnings = %v, want %v", got, want)
	}
	if !strings.Contains(s.Warnings[0].Message, "cyc-a and cyc-b") || !strings.Contains(s.Warnings[1].Message, `"ghost"`) {
		t.Errorf("warnings = %+v", s.Warnings)
	}
}

func TestProviderIsEnabled(t *testing.T) {
	g := graph.Build([]graph.Node{
		node("app", "virtual"),
		{Name: "impl", Provides: []string{"virtual"}},
		node("zz-1"),
		node("zz-2"),
	})
	s := mustNew(t, g)
	step := mustNext(t, s)
	if want := []string{"impl", "app"}; !reflect.DeepEqual(step.Trial.Enable, want) {
		t.Errorf("enable = %v, want %v", step.Trial.Enable, want)
	}
	checkTrial(t, g, s, step.Trial)
}

func TestPins(t *testing.T) {
	g := server()
	s := mustNew(t, g, "garage", "cyc-a", "garage")
	if want := []string{"core", "cyc-a", "cyc-b", "db", "db-impl", "garage"}; !reflect.DeepEqual(s.Pinned, want) {
		t.Errorf("pinned = %v, want %v", s.Pinned, want)
	}
	if want := []string{"broken", "hud", "map-1", "map-2"}; !reflect.DeepEqual(s.Candidates, want) {
		t.Errorf("candidates = %v, want %v", s.Candidates, want)
	}
	var msgs []string
	for _, w := range s.Warnings {
		msgs = append(msgs, w.Code+": "+w.Message)
	}
	for _, want := range []string{
		"pinned_dependency: core is pinned too: pinned cyc-a depends on it",
		"pinned_cycle: cyc-b is pinned too: it is in a dependency cycle with pinned cyc-a",
		"pinned_dependency: db-impl is pinned too: pinned garage depends on it",
	} {
		if !strings.Contains(strings.Join(msgs, "\n"), want) {
			t.Errorf("warnings missing %q:\n%s", want, strings.Join(msgs, "\n"))
		}
	}
	step := mustNext(t, s)
	checkTrial(t, g, s, step.Trial)
	// Candidates broken, hud, map-1, map-2: the first half is broken and hud.
	if want := []string{"broken", "core", "cyc-a", "cyc-b", "db", "db-impl", "garage", "hud"}; !reflect.DeepEqual(step.Trial.Enable, want) {
		t.Errorf("enable = %v, want %v", step.Trial.Enable, want)
	}

	if _, err := New(g, []string{"nope"}); err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Errorf("unknown pin: err = %v", err)
	}
}

func TestCrashShrinksToEnabledHalf(t *testing.T) {
	g := server()
	s := mustNew(t, g)
	first := mustNext(t, s)
	step := mustNext(t, s, Crash)
	if want := []string{"broken", "core", "cyc-a", "cyc-b", "db"}; !reflect.DeepEqual(step.Suspects, want) {
		t.Errorf("suspects = %v, want the first trial's enabled half", step.Suspects)
	}
	if len(step.Baseline) != 0 {
		t.Errorf("baseline = %v", step.Baseline)
	}
	if step.Trial.ID != 2 || step.Estimate >= first.Estimate {
		t.Errorf("trial %d, estimate %d (was %d)", step.Trial.ID, step.Estimate, first.Estimate)
	}
	for _, name := range step.Trial.Enable {
		if !set(first.Trial.Enable)[name] {
			t.Errorf("trial 2 enables %s, which trial 1 did not", name)
		}
	}
	checkTrial(t, g, s, step.Trial)
}

func TestWorksMovesToDisabledHalf(t *testing.T) {
	g := server()
	s := mustNew(t, g)
	first := mustNext(t, s)
	step := mustNext(t, s, Works)
	if !reflect.DeepEqual(step.Suspects, first.Trial.Disable) {
		t.Errorf("suspects = %v, want trial 1's disabled half %v", step.Suspects, first.Trial.Disable)
	}
	if !reflect.DeepEqual(step.Baseline, []string{"broken", "core", "cyc-a", "cyc-b", "db"}) {
		t.Errorf("baseline = %v", step.Baseline)
	}
	// The baseline stays on, so db-impl and garage can be tested with the
	// dependencies they need (core, db) still enabled.
	for _, name := range first.Trial.Enable {
		if !set(step.Trial.Enable)[name] {
			t.Errorf("trial 2 disables baseline %s", name)
		}
	}
	if step.Estimate >= first.Estimate {
		t.Errorf("estimate %d, was %d", step.Estimate, first.Estimate)
	}
	checkTrial(t, g, s, step.Trial)
}

func TestUnknownRepeatsTrial(t *testing.T) {
	s := mustNew(t, server())
	first := mustNext(t, s, Crash)
	step := mustNext(t, s, Crash, Unknown)
	if !step.Retry || step.Trial.ID != 3 || !reflect.DeepEqual(step.Trial.Enable, first.Trial.Enable) || !reflect.DeepEqual(step.Trial.Disable, first.Trial.Disable) {
		t.Errorf("after unknown: %+v\nprevious     %+v", step, first)
	}
}

// TestFindsCulprit plays out whole searches against a fake server that
// crashes whenever one resource is enabled, and checks every trial on the
// way.
func TestFindsCulprit(t *testing.T) {
	g := server()
	for _, pins := range [][]string{nil, {"hud"}} {
		s := mustNew(t, g, pins...)
		for _, culprit := range s.Candidates {
			var verdicts []string
			step := mustNext(t, s)
			for !step.Done {
				checkTrial(t, g, s, step.Trial)
				if len(verdicts) > 6 {
					t.Fatalf("culprit %s: no result after %d trials", culprit, len(verdicts))
				}
				v := Works
				if set(step.Trial.Enable)[culprit] {
					v = Crash
				}
				verdicts = append(verdicts, v)
				step = mustNext(t, s, verdicts...)
			}
			if !set(step.Suspects)[culprit] || len(step.Suspects) > 2 {
				t.Errorf("culprit %s: narrowed to %v", culprit, step.Suspects)
			}
			if len(verdicts) > 4 || step.Estimate != 0 {
				t.Errorf("culprit %s: %d trials, estimate %d", culprit, len(verdicts), step.Estimate)
			}
		}
	}
}

func TestUnevenSplitAndSingleUnit(t *testing.T) {
	g := graph.Build([]graph.Node{
		node("a", "b"), node("b", "c"), node("c", "e"), node("e", "a"), node("d", "a"), node("z"),
	})
	s := mustNew(t, g)
	step := mustNext(t, s)
	if !reflect.DeepEqual(step.Trial.Enable, []string{"a", "b", "c", "e"}) || !reflect.DeepEqual(codes(step.Warnings), []string{CodeUnevenSplit}) {
		t.Errorf("trial %+v warnings %+v", step.Trial, step.Warnings)
	}
	checkTrial(t, g, s, step.Trial)

	s = mustNew(t, g, "d", "z")
	if len(s.Units) != 0 {
		t.Fatalf("units = %v", s.Units)
	}
	g = graph.Build([]graph.Node{node("x", "y"), node("y", "x"), node("pin")})
	s = mustNew(t, g, "pin")
	step = mustNext(t, s)
	if step.Done || !reflect.DeepEqual(step.Trial.Enable, []string{"pin", "x", "y"}) || step.Estimate != 1 ||
		!reflect.DeepEqual(codes(step.Warnings), []string{CodeSingleUnit}) {
		t.Errorf("single unit: %+v", step)
	}
	if done := mustNext(t, s, Crash); !done.Done || !reflect.DeepEqual(done.Suspects, []string{"x", "y"}) || done.Trial.ID != 1 {
		t.Errorf("single unit crash: %+v", done)
	}
	if done := mustNext(t, s, Works); !done.Done || len(done.Suspects) != 0 {
		t.Errorf("single unit works: %+v", done)
	}
}

func TestNothingToBisect(t *testing.T) {
	for _, tc := range []struct {
		g    *graph.Graph
		pins []string
	}{
		{graph.Build(nil), nil},
		{server(), []string{"garage", "hud", "broken", "map-1", "map-2", "cyc-b"}},
	} {
		s := mustNew(t, tc.g, tc.pins...)
		step := mustNext(t, s)
		if !step.Done || step.Trial.ID != 1 || !reflect.DeepEqual(step.Trial.Enable, s.Pinned) || len(step.Trial.Disable) != 0 || step.Estimate != 0 {
			t.Errorf("pins %v: %+v", tc.pins, step)
		}
		if step.Trial.Enable == nil || step.Trial.Disable == nil || step.Suspects == nil || step.Baseline == nil {
			t.Errorf("nil list in %+v", step)
		}
	}
}

func TestBadHistory(t *testing.T) {
	s := mustNew(t, server())
	if _, err := s.Next([]string{Crash, "maybe"}); err == nil || !strings.Contains(err.Error(), `trial 2 has verdict "maybe"`) {
		t.Errorf("bad verdict: err = %v", err)
	}
	long := []string{Crash, Crash, Crash, Crash, Crash, Crash, Crash, Crash, Crash, Crash}
	if _, err := s.Next(long); err == nil || !strings.Contains(err.Error(), "search ended") {
		t.Errorf("verdict after the end: err = %v", err)
	}
}

func TestDeterministic(t *testing.T) {
	first := mustNext(t, mustNew(t, server()), Works, Crash)
	for i := 0; i < 20; i++ {
		if step := mustNext(t, mustNew(t, server()), Works, Crash); !reflect.DeepEqual(step, first) {
			t.Fatalf("run %d differs:\n%+v\n%+v", i, step, first)
		}
	}
}
