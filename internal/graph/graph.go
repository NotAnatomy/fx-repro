// Package graph holds scanned resources and their dependency edges, and
// reports missing dependencies and dependency cycles.
//
// Resolution follows FXServer (citizenfx/fivem,
// code/components/citizen-resources-core/src/ResourceDependencyLoader.cpp and
// ResourceManager.cpp):
//
//  1. A value starting with "/" (such as "/server:5848", "/onesync",
//     "/gameBuild:2802") is a constraint on the server, not a resource.
//  2. Otherwise a resource with exactly that name satisfies it.
//  3. Otherwise a system resource bundled with FXServer satisfies it.
//  4. Otherwise a resource that declares `provide '<name>'` satisfies it.
//  5. Otherwise the dependency is missing.
package graph

import (
	"sort"
	"strings"
)

// SystemResources ship inside FXServer (citizen/system_resources) and so
// satisfy a dependency even though they are not in the resources folder.
var SystemResources = []string{"chat", "monitor", "webpack", "yarn"}

// Resolution kinds for a declared dependency.
const (
	Resolved = "resolved" // a scanned resource with that name
	Provided = "provided" // a scanned resource that provides that name
	System   = "system"   // a resource bundled with FXServer
	Missing  = "missing"  // nothing satisfies it
)

// Node is one resource as input to Build.
type Node struct {
	Name string
	// Dependencies are the raw declared values, constraints included,
	// duplicates allowed.
	Dependencies []string
	Provides     []string
}

// Dependency is one declared resource dependency and how it resolved.
type Dependency struct {
	Name   string // as declared
	Status string // Resolved, Provided, System, or Missing
	Target string // resource that satisfies it (Resolved, Provided, System)
}

// Resource is a node after resolution.
type Resource struct {
	Name         string
	Dependencies []Dependency // resource dependencies, deduplicated, declared order
	Constraints  []string     // "/..." values, deduplicated, declared order
	Provides     []string
	Dependents   []string // scanned resources with an edge to this one, sorted
}

// Edge is a dependency between two scanned resources.
type Edge struct {
	From     string
	To       string
	Declared string // the declared name; differs from To when Provided
}

// MissingDep is a dependency nothing satisfies.
type MissingDep struct {
	Resource   string
	Dependency string
}

// Cycle is a strongly connected group of resources that depend on each
// other. A resource that depends on itself is a cycle of one.
type Cycle struct {
	Members []string // sorted
	Path    []string // one concrete loop, first element repeated at the end
}

// Graph is the resolved dependency graph.
type Graph struct {
	Resources []Resource // sorted by name
	Edges     []Edge     // sorted by From, then To
	Missing   []MissingDep
	Cycles    []Cycle
	index     map[string]int
}

// IsConstraint reports whether a dependency value is an FXServer constraint
// rather than a resource name. FXServer treats every value that starts with
// "/" this way (ResourceManagerConstraintsComponent.cpp).
func IsConstraint(dep string) bool { return strings.HasPrefix(dep, "/") }

// Build resolves dependencies. Node names must be unique.
func Build(nodes []Node) *Graph {
	g := &Graph{index: map[string]int{}}
	sorted := append([]Node(nil), nodes...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	for i, n := range sorted {
		g.index[n.Name] = i
		g.Resources = append(g.Resources, Resource{Name: n.Name, Provides: dedupe(n.Provides)})
	}

	// providers in input (discovery) order, so the choice is stable
	providers := map[string][]string{}
	for _, n := range nodes {
		for _, p := range dedupe(n.Provides) {
			providers[p] = append(providers[p], n.Name)
		}
	}
	system := map[string]bool{}
	for _, s := range SystemResources {
		system[s] = true
	}

	dependents := map[string]map[string]bool{}
	edgeSeen := map[[2]string]bool{}
	for i, n := range sorted {
		r := &g.Resources[i]
		for _, dep := range dedupe(n.Dependencies) {
			if IsConstraint(dep) {
				r.Constraints = append(r.Constraints, dep)
				continue
			}
			d := Dependency{Name: dep}
			switch {
			case g.has(dep):
				d.Status, d.Target = Resolved, dep
			case system[dep]:
				d.Status, d.Target = System, dep
			case len(providers[dep]) > 0:
				d.Status, d.Target = Provided, providers[dep][0]
			default:
				d.Status = Missing
				g.Missing = append(g.Missing, MissingDep{Resource: n.Name, Dependency: dep})
			}
			r.Dependencies = append(r.Dependencies, d)
			if d.Status == Resolved || d.Status == Provided {
				key := [2]string{n.Name, d.Target}
				if !edgeSeen[key] {
					edgeSeen[key] = true
					g.Edges = append(g.Edges, Edge{From: n.Name, To: d.Target, Declared: dep})
				}
				if dependents[d.Target] == nil {
					dependents[d.Target] = map[string]bool{}
				}
				dependents[d.Target][n.Name] = true
			}
		}
	}
	for i := range g.Resources {
		g.Resources[i].Dependents = sortedKeys(dependents[g.Resources[i].Name])
	}
	sort.SliceStable(g.Edges, func(i, j int) bool {
		if g.Edges[i].From != g.Edges[j].From {
			return g.Edges[i].From < g.Edges[j].From
		}
		return g.Edges[i].To < g.Edges[j].To
	})
	g.Cycles = g.findCycles()
	return g
}

func (g *Graph) has(name string) bool {
	_, ok := g.index[name]
	return ok
}

// Resource returns the named resource.
func (g *Graph) Resource(name string) (Resource, bool) {
	i, ok := g.index[name]
	if !ok {
		return Resource{}, false
	}
	return g.Resources[i], true
}

// successors returns edge targets of a resource, in declared order.
func (g *Graph) successors(name string) []string {
	r, _ := g.Resource(name)
	var out []string
	seen := map[string]bool{}
	for _, d := range r.Dependencies {
		if (d.Status == Resolved || d.Status == Provided) && !seen[d.Target] {
			seen[d.Target] = true
			out = append(out, d.Target)
		}
	}
	return out
}

// findCycles runs Tarjan's strongly connected components algorithm.
func (g *Graph) findCycles() []Cycle {
	var (
		counter int
		stack   []string
		onStack = map[string]bool{}
		index   = map[string]int{}
		low     = map[string]int{}
		cycles  []Cycle
	)
	var visit func(v string)
	visit = func(v string) {
		index[v], low[v] = counter, counter
		counter++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range g.successors(v) {
			if _, seen := index[w]; !seen {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if onStack[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] != index[v] {
			return
		}
		var members []string
		for {
			w := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[w] = false
			members = append(members, w)
			if w == v {
				break
			}
		}
		if len(members) == 1 && !contains(g.successors(v), v) {
			return
		}
		sort.Strings(members)
		cycles = append(cycles, Cycle{Members: members, Path: g.loopPath(members)})
	}
	for _, r := range g.Resources {
		if _, seen := index[r.Name]; !seen {
			visit(r.Name)
		}
	}
	sort.Slice(cycles, func(i, j int) bool { return cycles[i].Members[0] < cycles[j].Members[0] })
	return cycles
}

// loopPath finds the shortest loop from the first (smallest) member back to
// itself, staying inside the component.
func (g *Graph) loopPath(members []string) []string {
	in := map[string]bool{}
	for _, m := range members {
		in[m] = true
	}
	start := members[0]
	prev := map[string]string{}
	queue := []string{start}
	visited := map[string]bool{}
	for len(queue) > 0 {
		v := queue[0]
		queue = queue[1:]
		for _, w := range g.successors(v) {
			if !in[w] {
				continue
			}
			if w == start {
				path := []string{start}
				for at := v; at != start; at = prev[at] {
					path = append(path, at)
				}
				// path is start, v, ..., reversed after start
				for i, j := 1, len(path)-1; i < j; i, j = i+1, j-1 {
					path[i], path[j] = path[j], path[i]
				}
				return append(path, start)
			}
			if !visited[w] {
				visited[w] = true
				prev[w] = v
				queue = append(queue, w)
			}
		}
	}
	return append(append([]string(nil), members...), start)
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
