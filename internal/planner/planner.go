// Package planner proposes bisection trials over a resolved dependency
// graph. Every trial is closed under required dependencies: an enabled
// resource always has the resources it requires enabled too.
//
// Resources in one dependency cycle form a unit that is enabled or disabled
// as a whole. Units are ordered dependencies first, breaking ties by the
// smallest member name, and each trial enables a prefix of the suspect units
// in that order. A prefix of a dependency order is always closed.
//
// The search assumes the full set of resources crashes. It keeps a baseline
// B (resources a working trial had enabled) and suspects S. Each trial
// enables the pins, B, and a half H of S. A crash shrinks S to H. A working
// trial moves H into B and leaves S without H. The search is done when one
// unit is left.
package planner

import (
	"fmt"
	"math/bits"
	"sort"
	"strings"

	"github.com/Anatomydotexe/fx-repro/internal/graph"
)

// Verdicts recorded for a trial.
const (
	Crash   = "crash"
	Works   = "works"
	Unknown = "unknown"
)

// Warning codes.
const (
	CodeCycle             = "cycle"
	CodeMissingDependency = "missing_dependency"
	CodePinnedCycle       = "pinned_cycle"
	CodePinnedDependency  = "pinned_dependency"
	CodeUnevenSplit       = "uneven_split"
	CodeSingleUnit        = "single_unit"
)

// Warning is something the operator should know about a plan.
type Warning struct {
	Code    string
	Message string
}

// Trial is one configuration to try.
type Trial struct {
	ID      int
	Enable  []string // pins and tested resources, dependencies first
	Disable []string // every other candidate, sorted
}

// Search is the bisection space for one graph and one set of pins.
type Search struct {
	Pinned     []string   // sorted: the user's pins and everything they need
	Candidates []string   // every other scanned resource, sorted
	Units      [][]string // candidate units, dependencies first; members sorted
	Warnings   []Warning  // cycles, missing dependencies, added pins
	rank       map[string]int
}

// Step is where the search stands after a history of verdicts.
type Step struct {
	Trial    Trial
	Baseline []string // sorted: candidates enabled in a trial that worked
	Suspects []string // sorted: candidates that may still hold the cause
	// Done means the search cannot narrow further. Trial is then the last
	// trial that got a verdict (or a pins-only trial if nothing was tested).
	Done bool
	// Retry means the last verdict was unknown and Trial repeats its sets.
	Retry bool
	// Estimate is about how many trials are left, counting this one:
	// ceil(log2(suspect units)), at least 1. It is 0 when Done.
	Estimate int
	Warnings []Warning // about this trial's split
}

// New builds the search space. Every pin must name a scanned resource.
func New(g *graph.Graph, pins []string) (*Search, error) {
	unitOf := map[string]int{}
	var units [][]string
	for _, c := range g.Cycles {
		for _, m := range c.Members {
			unitOf[m] = len(units)
		}
		units = append(units, c.Members)
	}
	for _, r := range g.Resources {
		if _, ok := unitOf[r.Name]; !ok {
			unitOf[r.Name] = len(units)
			units = append(units, []string{r.Name})
		}
	}
	requires := map[string][]string{}
	for _, e := range g.Edges {
		requires[e.From] = append(requires[e.From], e.To)
	}

	userPins := map[string]bool{}
	for _, p := range pins {
		if _, ok := g.Resource(p); !ok {
			return nil, fmt.Errorf("%q is not a scanned resource", p)
		}
		userPins[p] = true
	}
	pinned := map[string]bool{}
	pulledBy := map[string]string{}
	for _, p := range sortedKeys(userPins) {
		pinned[p] = true
		for queue := []string{p}; len(queue) > 0; queue = queue[1:] {
			for _, dep := range requires[queue[0]] {
				if !pinned[dep] {
					pinned[dep] = true
					pulledBy[dep] = p
					queue = append(queue, dep)
				}
			}
		}
	}

	s := &Search{Pinned: sortedKeys(pinned), Candidates: []string{}, Units: [][]string{}, Warnings: []Warning{}, rank: map[string]int{}}
	for i, u := range dependencyOrder(units, unitOf, g.Edges) {
		for _, name := range units[u] {
			s.rank[name] = i
		}
		if !pinned[units[u][0]] {
			s.Units = append(s.Units, units[u])
			s.Candidates = append(s.Candidates, units[u]...)
		}
	}
	sort.Strings(s.Candidates)

	for _, c := range g.Cycles {
		msg := fmt.Sprintf("%s depends on itself", c.Members[0])
		if len(c.Members) > 1 {
			msg = fmt.Sprintf("%s depend on each other; they are always enabled or disabled together", joinAnd(c.Members))
		}
		s.Warnings = append(s.Warnings, Warning{CodeCycle, msg})
	}
	for _, m := range g.Missing {
		s.Warnings = append(s.Warnings, Warning{CodeMissingDependency, fmt.Sprintf(
			"%s needs %q, which no scanned resource is named or provides; FXServer will not start %s", m.Resource, m.Dependency, m.Resource)})
	}
	for _, name := range sortedKeys(pinned) {
		by, ok := pulledBy[name]
		if !ok || userPins[name] {
			continue
		}
		if unitOf[name] == unitOf[by] {
			s.Warnings = append(s.Warnings, Warning{CodePinnedCycle, fmt.Sprintf("%s is pinned too: it is in a dependency cycle with pinned %s", name, by)})
		} else {
			s.Warnings = append(s.Warnings, Warning{CodePinnedDependency, fmt.Sprintf("%s is pinned too: pinned %s depends on it", name, by)})
		}
	}
	return s, nil
}

// dependencyOrder sorts units so each comes after the units it depends on.
// When several are ready, the one with the smallest first member goes next.
func dependencyOrder(units [][]string, unitOf map[string]int, edges []graph.Edge) []int {
	waiting := make([]int, len(units))
	dependents := make([][]int, len(units))
	seen := map[[2]int]bool{}
	for _, e := range edges {
		from, to := unitOf[e.From], unitOf[e.To]
		if from == to || seen[[2]int{from, to}] {
			continue
		}
		seen[[2]int{from, to}] = true
		waiting[from]++
		dependents[to] = append(dependents[to], from)
	}
	var ready, order []int
	for u := range units {
		if waiting[u] == 0 {
			ready = append(ready, u)
		}
	}
	for len(ready) > 0 {
		best := 0
		for i := range ready {
			if units[ready[i]][0] < units[ready[best]][0] {
				best = i
			}
		}
		u := ready[best]
		ready = append(ready[:best], ready[best+1:]...)
		order = append(order, u)
		for _, d := range dependents[u] {
			if waiting[d]--; waiting[d] == 0 {
				ready = append(ready, d)
			}
		}
	}
	return order
}

// Next replays verdicts, one per trial in order, and returns the trial to
// run now. The same verdicts always give the same step.
func (s *Search) Next(verdicts []string) (Step, error) {
	suspects := make([]int, len(s.Units)) // indexes into s.Units, in order
	for i := range suspects {
		suspects[i] = i
	}
	var baseline []int
	decided := false
	last := s.trial(1, nil, nil)
	for i, v := range verdicts {
		id := i + 1
		if finished(suspects, decided) {
			return Step{}, fmt.Errorf("trial %d has a verdict, but the search ended before it", id)
		}
		half := s.split(suspects)
		last = s.trial(id, baseline, half)
		switch v {
		case Crash:
			suspects = half
		case Works:
			baseline = append(baseline, half...)
			suspects = suspects[len(half):]
		case Unknown:
		default:
			return Step{}, fmt.Errorf("trial %d has verdict %q; want %s, %s, or %s", id, v, Crash, Works, Unknown)
		}
		decided = decided || v != Unknown
	}

	step := Step{
		Baseline: s.names(baseline),
		Suspects: s.names(suspects),
		Retry:    len(verdicts) > 0 && verdicts[len(verdicts)-1] == Unknown,
		Warnings: []Warning{},
	}
	if finished(suspects, decided) {
		step.Trial, step.Done = last, true
		return step, nil
	}
	half := s.split(suspects)
	step.Trial = s.trial(len(verdicts)+1, baseline, half)
	step.Estimate = max(1, bits.Len(uint(len(suspects)-1)))
	if len(suspects) == 1 {
		step.Warnings = append(step.Warnings, Warning{CodeSingleUnit, fmt.Sprintf(
			"one unit is left to test (%s); it cannot be split, so this trial enables all of it", joinAnd(s.Units[suspects[0]]))})
	} else if h, n := s.size(half), s.size(suspects); abs(2*h-n) > 1 {
		step.Warnings = append(step.Warnings, Warning{CodeUnevenSplit, fmt.Sprintf(
			"dependency cycles cannot be split, so this trial tests %d of %d suspects", h, n)})
	}
	return step, nil
}

func finished(suspects []int, decided bool) bool {
	return len(suspects) == 0 || len(suspects) == 1 && decided
}

// split returns the prefix of two or more suspect units whose resource count
// is closest to half, preferring the larger on a tie. It is never empty and
// never all of them. One unit cannot be split and is returned whole.
func (s *Search) split(suspects []int) []int {
	if len(suspects) < 2 {
		return suspects
	}
	total := s.size(suspects)
	best, bestDist, n := 0, 0, 0
	for k := 1; k < len(suspects); k++ {
		n += len(s.Units[suspects[k-1]])
		if dist := abs(2*n - total); best == 0 || dist <= bestDist {
			best, bestDist = k, dist
		}
	}
	return suspects[:best]
}

func (s *Search) size(units []int) int {
	n := 0
	for _, u := range units {
		n += len(s.Units[u])
	}
	return n
}

func (s *Search) names(units []int) []string {
	out := []string{}
	for _, u := range units {
		out = append(out, s.Units[u]...)
	}
	sort.Strings(out)
	return out
}

// Order returns names sorted the way a trial's enable list is: dependencies
// first, then by name.
func (s *Search) Order(names []string) []string {
	out := append([]string{}, names...)
	sort.Slice(out, func(i, j int) bool {
		if ri, rj := s.rank[out[i]], s.rank[out[j]]; ri != rj {
			return ri < rj
		}
		return out[i] < out[j]
	})
	return out
}

// trial enables the pins, the baseline units, and the tested units.
func (s *Search) trial(id int, baseline, tested []int) Trial {
	enable := s.Order(append(append(append([]string{}, s.Pinned...), s.names(baseline)...), s.names(tested)...))
	on := map[string]bool{}
	for _, name := range enable {
		on[name] = true
	}
	disable := []string{}
	for _, name := range s.Candidates {
		if !on[name] {
			disable = append(disable, name)
		}
	}
	return Trial{ID: id, Enable: enable, Disable: disable}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func joinAnd(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
