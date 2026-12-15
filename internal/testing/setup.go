package scopes

import (
	"fmt"
	"slices"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/version"
)

// A setup step (`"kind": "setup"`: an install, a restore) prepares the checkout for the nodes that
// depend on it. It never enters the test cache and gives its dependants' keys nothing of its own
// (they take its deps' hashes through it): theirs cover what it reads. In a run that looks the
// cache up, it waits until a dependant, its `requires` passed and its hash computed, is about to
// run without a cache entry, and runs immediately before it; when every dependant comes from the cache, it
// does not run at all and its line says `not-needed` and why. A setup step no node with `run`
// depends on (one a list names beside the others) runs in its place, as do all of them when there
// are no lookups.

// setupRun is the setup steps of one graph run.
type setupRun struct {
	proj     *project
	nodes    *graph
	cache    *nodeCache
	order    []string
	state    *gateState
	outcomes map[string]string
	// dependants are, for each setup step, the nodes with `run` of the run that depend on it,
	// directly or through other nodes, in the run's order.
	dependants map[string][]string
	// waiting are the setup steps not run yet, each with the index of its line.
	waiting map[string]int
	// failed says a setup step run for a dependant did not pass.
	failed bool
}

func isSetup(entry map[string]any) bool { return textOf(entry["kind"]) == config.StepKindSetup }

// newSetupRun finds the setup steps of the run's order and their dependants; none wait when the
// run looks nothing up.
func (proj *project) newSetupRun(nodes *graph, order []string, cache *nodeCache, state *gateState, outcomes map[string]string) *setupRun {
	setups := &setupRun{proj: proj, nodes: nodes, cache: cache, order: order, state: state, outcomes: outcomes, dependants: map[string][]string{},
		waiting: map[string]int{}}
	if cache.off != "" || cache.noLookups != "" {
		return setups
	}
	for _, name := range order {
		_, entry := find(proj.section, name)
		if entry == nil || isComposite(entry) || !nodes.eligible(name) {
			continue
		}
		for _, setup := range setups.under(name) {
			setups.dependants[setup] = append(setups.dependants[setup], name)
		}
	}
	return setups
}

// under are the setup steps a node depends on, directly or through other nodes, in the run's
// order: through eligible nodes only, as the walk goes (a dep of a node skipped on this system is
// not one of the run's).
func (setups *setupRun) under(name string) []string {
	below := map[string]bool{}
	var visit func(node string)
	visit = func(node string) {
		if !setups.nodes.eligible(node) {
			return
		}
		_, entry := find(setups.proj.section, node)
		for _, dep := range depsOf(entry) {
			if !below[dep] && setups.nodes.eligible(dep) {
				below[dep] = true
				visit(dep)
			}
		}
	}
	visit(name)
	var found []string
	for _, each := range setups.order {
		if _, entry := find(setups.proj.section, each); below[each] && entry != nil && isSetup(entry) {
			found = append(found, each)
		}
	}
	return found
}

// deferred says a setup step waits for a dependant that needs it; its line is the next one.
func (setups *setupRun) deferred(name string, entry map[string]any) bool {
	if !isSetup(entry) || len(setups.dependants[name]) == 0 {
		return false
	}
	setups.waiting[name] = len(setups.state.steps)
	setups.cache.composite(name, entry, nil)
	setups.proj.say("step %s: setup: it runs before the first of %s that does not come from the cache", name,
		joinComma(setups.dependants[name]))
	return true
}

// blocked says a setup step the node depends on ended and did not pass.
func (setups *setupRun) blocked(name string) bool {
	return slices.ContainsFunc(setups.under(name), func(setup string) bool {
		outcome, ended := setups.outcomes[setup]
		_, waits := setups.waiting[setup]
		return ended && !waits && !passing(outcome)
	})
}

// runFor runs the setup steps still waiting that a node needs, unless its cache entry stands in
// for its run: node is its part in the cache (nil: none, for the reason off). ran says some did;
// ok is false when one did not pass; signalled is set when jackstay was asked to stop meanwhile:
// the status it ends with.
func (setups *setupRun) runFor(name string, node *cacheNode, off, gateID string) (ran, ok bool, signalled *int) {
	var needed []string
	for _, setup := range setups.under(name) {
		if _, waits := setups.waiting[setup]; waits {
			needed = append(needed, setup)
		}
	}
	if len(needed) == 0 {
		return false, true, nil
	}
	why := "cache=off: " + off
	if node != nil {
		_, hit, missed := setups.cache.store.Lookup(node.hash, version.Version)
		if hit {
			return false, true, nil
		}
		why = "not in the cache: " + missed
	}
	proj := setups.proj
	for _, setup := range needed {
		index := setups.waiting[setup]
		delete(setups.waiting, setup)
		proj.say("step %s: setup runs: %s needs it (%s)", setup, name, why)
		setupKind, setupEntry := find(proj.section, setup)
		line, stopped := proj.gateStep(setup, setupKind, setupEntry, gateID, setups.cache, nil)
		if stopped != nil {
			return true, false, stopped
		}
		line["why"] = fmt.Sprintf("%s runs: %s", name, why)
		setups.state.steps[index] = line
		setups.outcomes[setup] = textOf(line["outcome"])
		if !passing(setups.outcomes[setup]) {
			setups.failed = true
			return true, false, nil
		}
	}
	return true, true, nil
}

// finish says why each setup step still waiting did not run: what became of its dependants.
func (setups *setupRun) finish() {
	steps := setups.state.steps
	for _, setup := range setups.order {
		index, waits := setups.waiting[setup]
		if !waits {
			continue
		}
		// Every node of the order has a line by now.
		var said []string
		everyCached := true
		for _, dependant := range setups.dependants[setup] {
			line := steps[slices.IndexFunc(steps, func(each step) bool { return each["step"] == dependant })]
			if line["cached"] != nil {
				said = append(said, dependant+" cached")
				continue
			}
			everyCached = false
			said = append(said, dependant+" "+textOf(line["outcome"]))
		}
		why := "no dependant ran: " + joinComma(said)
		if everyCached {
			why = "every dependant came from the cache: " + joinComma(setups.dependants[setup])
		}
		steps[index]["why"] = why
		setups.proj.say("step %s: not run (%s)", setup, why)
	}
}
