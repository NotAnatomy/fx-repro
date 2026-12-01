package graph

import (
	"reflect"
	"testing"
)

func deps(names ...string) []string { return names }

func statuses(t *testing.T, g *Graph, name string) map[string]string {
	t.Helper()
	r, ok := g.Resource(name)
	if !ok {
		t.Fatalf("resource %q not in graph", name)
	}
	out := map[string]string{}
	for _, d := range r.Dependencies {
		out[d.Name] = d.Status + ":" + d.Target
	}
	return out
}

func TestResolution(t *testing.T) {
	g := Build([]Node{
		{Name: "app", Dependencies: deps("base", "db-alias", "yarn", "/server:5848", "/onesync", "ghost", "base")},
		{Name: "base"},
		{Name: "db-impl", Provides: deps("db-alias")},
		{Name: "db-other", Provides: deps("db-alias")},
	})

	want := map[string]string{
		"base":     "resolved:base",
		"db-alias": "provided:db-impl", // first provider in input order
		"yarn":     "system:yarn",
		"ghost":    "missing:",
	}
	if got := statuses(t, g, "app"); !reflect.DeepEqual(got, want) {
		t.Errorf("statuses = %v, want %v", got, want)
	}
	app, _ := g.Resource("app")
	if !reflect.DeepEqual(app.Constraints, []string{"/server:5848", "/onesync"}) {
		t.Errorf("constraints = %q", app.Constraints)
	}
	if len(app.Dependencies) != 4 {
		t.Errorf("duplicate dependency not collapsed: %+v", app.Dependencies)
	}
	if want := []MissingDep{{Resource: "app", Dependency: "ghost"}}; !reflect.DeepEqual(g.Missing, want) {
		t.Errorf("missing = %+v", g.Missing)
	}
	wantEdges := []Edge{{From: "app", To: "base", Declared: "base"}, {From: "app", To: "db-impl", Declared: "db-alias"}}
	if !reflect.DeepEqual(g.Edges, wantEdges) {
		t.Errorf("edges = %+v, want %+v", g.Edges, wantEdges)
	}
	base, _ := g.Resource("base")
	if !reflect.DeepEqual(base.Dependents, []string{"app"}) {
		t.Errorf("base dependents = %q", base.Dependents)
	}
	if len(g.Cycles) != 0 {
		t.Errorf("unexpected cycles %+v", g.Cycles)
	}
}

func TestExactNameBeatsProvide(t *testing.T) {
	g := Build([]Node{
		{Name: "app", Dependencies: deps("mysql")},
		{Name: "mysql"},
		{Name: "replacement", Provides: deps("mysql")},
	})
	if got := statuses(t, g, "app")["mysql"]; got != "resolved:mysql" {
		t.Errorf("mysql = %q", got)
	}
}

func TestCycles(t *testing.T) {
	g := Build([]Node{
		{Name: "a", Dependencies: deps("b")},
		{Name: "b", Dependencies: deps("c")},
		{Name: "c", Dependencies: deps("a", "d")},
		{Name: "d"},
		{Name: "self", Dependencies: deps("self")},
		{Name: "x", Dependencies: deps("y")},
		{Name: "y", Dependencies: deps("x", "a")},
	})
	want := []Cycle{
		{Members: []string{"a", "b", "c"}, Path: []string{"a", "b", "c", "a"}},
		{Members: []string{"self"}, Path: []string{"self", "self"}},
		{Members: []string{"x", "y"}, Path: []string{"x", "y", "x"}},
	}
	if !reflect.DeepEqual(g.Cycles, want) {
		t.Errorf("cycles = %+v\nwant     %+v", g.Cycles, want)
	}
}

func TestCycleThroughProvide(t *testing.T) {
	g := Build([]Node{
		{Name: "a", Dependencies: deps("virtual")},
		{Name: "b", Provides: deps("virtual"), Dependencies: deps("a")},
	})
	if len(g.Cycles) != 1 || !reflect.DeepEqual(g.Cycles[0].Members, []string{"a", "b"}) {
		t.Errorf("cycles = %+v", g.Cycles)
	}
}

func TestDeterministic(t *testing.T) {
	nodes := []Node{
		{Name: "z", Dependencies: deps("a", "m")},
		{Name: "m", Dependencies: deps("z")},
		{Name: "a"},
	}
	first := Build(nodes)
	for i := 0; i < 20; i++ {
		if g := Build(nodes); !reflect.DeepEqual(g.Resources, first.Resources) || !reflect.DeepEqual(g.Cycles, first.Cycles) || !reflect.DeepEqual(g.Edges, first.Edges) {
			t.Fatal("Build is not deterministic")
		}
	}
	if first.Resources[0].Name != "a" {
		t.Errorf("resources not sorted: %v", first.Resources)
	}
}

func TestEmpty(t *testing.T) {
	g := Build(nil)
	if len(g.Resources) != 0 || len(g.Edges) != 0 || len(g.Missing) != 0 || len(g.Cycles) != 0 {
		t.Errorf("empty graph: %+v", g)
	}
}
