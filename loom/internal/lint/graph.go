// Package lint holds the static checks that run over recipes and tools before anything executes:
// on `loom lint`, and on `loom run` over the recipes a run can reach.
package lint

// file-kw: route graph successor dominator reachable forward-only fall-through predecessor

import "github.com/CurtisDSlone/loom/internal/recipes"

// RouteGraph is where a recipe's steps can go. Every edge points forward, which is what lets the
// dominator computation be a single pass in file order.
type RouteGraph struct {
	recipe *recipes.Recipe
	succ   map[string][]string
	pred   map[string][]string
	order  []string
	index  map[string]int
	doms   map[string]map[string]bool
}

// BuildGraph computes the successors of every step, then the dominators.
//
// A backward or missing target adds no edge: routes-forward reports it, and adding the edge would
// break the forward-only assumption every other rule relies on.
func BuildGraph(r *recipes.Recipe) *RouteGraph {
	g := &RouteGraph{
		recipe: r,
		succ:   map[string][]string{},
		pred:   map[string][]string{},
		index:  map[string]int{},
	}
	for i, s := range r.Steps {
		id := s.Common().ID
		g.order = append(g.order, id)
		g.index[id] = i
	}
	for i, s := range r.Steps {
		id := s.Common().ID
		for _, t := range g.targetsOf(r, i, s) {
			if j, ok := g.index[t]; ok && j > i {
				g.succ[id] = append(g.succ[id], t)
				g.pred[t] = append(g.pred[t], id)
			}
		}
	}
	g.computeDominators()
	return g
}

// targetsOf lists every step id this step can move to.
func (g *RouteGraph) targetsOf(r *recipes.Recipe, i int, s recipes.Step) []string {
	c := s.Common()
	var out []string

	switch st := s.(type) {
	case *recipes.ExitStep:
		return nil // an exit is where a path stops
	case *recipes.ChooseStep:
		callsRecipe := false
		for _, ch := range st.Choices {
			if ch.Goto != "" {
				out = append(out, ch.Goto)
			}
			if ch.Recipe != "" {
				callsRecipe = true
			}
		}
		if st.Default != "" {
			out = append(out, st.Default)
		}
		// A choice that calls a recipe continues after this step, so the fall-through is real.
		if callsRecipe {
			out = append(out, g.fallThrough(r, i)...)
		}
	case *recipes.BranchStep:
		callsRecipe := false
		for _, cs := range st.Cases {
			if cs.Target.Goto != "" {
				out = append(out, cs.Target.Goto)
			}
			if cs.Target.Recipe != "" {
				callsRecipe = true
			}
		}
		if st.Default.Goto != "" {
			out = append(out, st.Default.Goto)
		}
		if st.Default.Recipe != "" {
			callsRecipe = true
		}
		if callsRecipe {
			out = append(out, g.fallThrough(r, i)...)
		}
	default:
		if c.Goto != "" {
			out = append(out, c.Goto)
		} else {
			out = append(out, g.fallThrough(r, i)...)
		}
	}
	// An unset on_fail ends the run, so it is not an edge.
	if c.OnFail != "" {
		out = append(out, c.OnFail)
	}
	return out
}

func (g *RouteGraph) fallThrough(r *recipes.Recipe, i int) []string {
	if i+1 < len(r.Steps) {
		return []string{r.Steps[i+1].Common().ID}
	}
	return nil
}

// computeDominators walks in file order. Because every edge points forward, a step's predecessors
// are all settled by the time it is reached, so one pass is exact.
func (g *RouteGraph) computeDominators() {
	g.doms = map[string]map[string]bool{}
	for i, id := range g.order {
		if i == 0 {
			g.doms[id] = map[string]bool{id: true}
			continue
		}
		preds := g.pred[id]
		if len(preds) == 0 {
			// Unreachable: nothing dominates it but itself. `unreachable` reports it.
			g.doms[id] = map[string]bool{id: true}
			continue
		}
		var acc map[string]bool
		for _, p := range preds {
			pd := g.doms[p]
			if acc == nil {
				acc = map[string]bool{}
				for k := range pd {
					acc[k] = true
				}
				continue
			}
			for k := range acc {
				if !pd[k] {
					delete(acc, k)
				}
			}
		}
		if acc == nil {
			acc = map[string]bool{}
		}
		acc[id] = true
		g.doms[id] = acc
	}
}

// Successors returns the steps this step can move to.
func (g *RouteGraph) Successors(id string) []string { return g.succ[id] }

// Dominates reports whether a runs on every path that reaches b.
func (g *RouteGraph) Dominates(a, b string) bool {
	d, ok := g.doms[b]
	return ok && d[a]
}

// IsReachable reports whether any path reaches this step. The first step always is.
func (g *RouteGraph) IsReachable(id string) bool {
	if len(g.order) > 0 && g.order[0] == id {
		return true
	}
	return len(g.pred[id]) > 0
}
