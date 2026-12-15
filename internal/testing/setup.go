package scopes

import (
	"fmt"
	"slices"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/version"
)

// A setup step (`"kind": "setup"`: an install, a restore) prepares the checkout for the nodes that
// depend on it. It never enters the test cache nor its dependants' keys: theirs cover what it reads.
// In a run that looks the cache up, it waits until a dependant is about to run without a cache
// entry, and runs just before it; when every dependant comes from the cache, it does not run at
// all and its line says `not-needed` and why. A setup step no node with `run` depends on (one a
// list names beside the others) runs in its place, as do all of them when there are no lookups.

// setupRun is the setup steps of one graph run.
type setupRun struct {
	proj  *project
	cache *nodeCache
	order []string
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
func (proj *project) newSetupRun(nodes *graph, order []string, cache *nodeCache) *setupRun {
	setups := &setupRun{proj: proj, cache: cache, order: order, dependants: map[string][]string{}, waiting: map[string]int{}}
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

// under are the setup steps a node depends on, directly or through other nodes, in the run's order.
func (setups *setupRun) under(name string) []string {
	below := map[string]bool{}
	var visit func(node string)
	visit = func(node string) {
		_, entry := find(setups.proj.section, node)
		for _, dep := range depsOf(entry) {
			if !below[dep] {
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

// deferred says a setup step waits for a dependant that needs it (its line is at index); it then
// gives its dependants' keys nothing.
func (setups *setupRun) deferred(name string, entry map[string]any, index int) bool {
	if !isSetup(entry) || len(setups.dependants[name]) == 0 {
		return false
	}
	setups.waiting[name] = index
	setups.cache.nodes[name] = nodeHashes{}
	setups.proj.say("step %s: setup: it runs before the first of %s that does not come from the cache", name,
		joinComma(setups.dependants[name]))
	return true
}

// before runs the setup steps a node needs, unless its cache entry stands in for its run. ready
// is false when a setup step it needs did not pass; signalled is set when jackstay was asked to
// stop meanwhile: the status it ends with.
func (setups *setupRun) before(name, kind string, entry map[string]any, gateID string, state *gateState,
	outcomes map[string]string) (bool, *int) {
	var needed []string
	for _, setup := range setups.under(name) {
		_, waits := setups.waiting[setup]
		switch {
		case waits:
			needed = append(needed, setup)
		case !passing(outcomes[setup]):
			return false, nil
		}
	}
	if len(needed) == 0 {
		return true, nil
	}
	why := setups.whyRuns(name, kind, entry)
	if why == "" {
		return true, nil
	}
	proj := setups.proj
	for _, setup := range needed {
		index := setups.waiting[setup]
		delete(setups.waiting, setup)
		proj.say("step %s: setup runs: %s needs it (%s)", setup, name, why)
		setupKind, setupEntry := find(proj.section, setup)
		line, signalled := proj.gateStep(setup, setupKind, setupEntry, gateID, setups.cache)
		if signalled != nil {
			return false, signalled
		}
		line["why"] = fmt.Sprintf("%s runs: %s", name, why)
		state.steps[index] = line
		outcomes[setup] = textOf(line["outcome"])
		if !passing(outcomes[setup]) {
			setups.failed = true
			return false, nil
		}
	}
	return true, nil
}

// whyRuns is why a node would run rather than come from the cache, or "" when an entry of its
// hash stands in for it now.
func (setups *setupRun) whyRuns(name, kind string, entry map[string]any) string {
	proj := setups.proj
	chosen := resolve(proj.section, name, kind, entry)
	found, err := proj.wordsOf(chosen, proj.argumentsOf(name))
	if err != nil {
		return err.Error()
	}
	node, off := setups.cache.node(name, chosen, found, entry, withEnv(proj.commandEnv(), chosen.env))
	if node == nil {
		return "cache=off: " + off
	}
	if _, ok, missed := setups.cache.store.Lookup(node.hash, version.Version); !ok {
		return "not in the cache: " + missed
	}
	return ""
}

// finish says why each setup step still waiting did not run: what became of its dependants.
func (setups *setupRun) finish(state *gateState) {
	for _, setup := range setups.order {
		index, waits := setups.waiting[setup]
		if !waits {
			continue
		}
		// Every node of the order has a line by now.
		var said []string
		everyCached := true
		for _, dependant := range setups.dependants[setup] {
			line := state.steps[slices.IndexFunc(state.steps, func(each step) bool { return each["step"] == dependant })]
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
		state.steps[index]["why"] = why
		setups.proj.say("step %s: not run (%s)", setup, why)
	}
}
