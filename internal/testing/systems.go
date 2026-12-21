package scopes

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/receipts"
)

// Where tests run (docs/design/land.md section 7.4): `jst test changed`, `jst test uncovered` and
// `jst test pre-pr` split the nodes they reach between here, CI and other systems; `jst test ci`
// runs what CI covers on this system.

const (
	// uncoveredCommand, prePRCommand and ciCommand are `jst test uncovered`, `jst test pre-pr` and
	// `jst test ci`; none can be a scope's name (the six, or `x-…`).
	uncoveredCommand = "uncovered"
	prePRCommand     = "pre-pr"
	ciCommand        = "ci"
)

// CIJobName is the CI job that runs `jst test ci` on a system, which the base's rules require.
func CIJobName(system string) string { return "jst test ci (" + system + ")" }

// partitionOf puts every node with `run` that the walk from the selected scopes reaches on this
// system in one group, the first that fits: here (eligible here and not covered, in the command's
// sense), ci (covered on some system), elsewhere (neither). The same walk on each other system
// adds to elsewhere, with that system, the nodes with `run` it reaches that are eligible there,
// covered on no system and not reached by this system's walk (eligible here or not): a selected
// scope that cannot run here still leaves its tests to another machine. For `pre-pr` the walks
// neither list nor go through the scopes `test.pre_pr.skip` names.
func (proj *project) partitionOf(command string, selected []string) partition {
	nodes := newGraph(proj.section, proj.operatingSystem)
	nodes.withoutBase = command == uncoveredCommand
	if command == prePRCommand {
		nodes = proj.prePRGraph()
	}
	covered := map[string]map[string]bool{}
	for _, system := range operatingSystems {
		covered[system] = coveredOn(proj.section, system)
	}
	split := partition{command: command, where: map[string][]string{}}
	reached := nodes.walk(selected)
	for _, name := range reached {
		if _, entry := find(proj.section, name); isComposite(entry) || nodes.withoutBase && needsBase(entry) {
			continue
		}
		anywhere := slices.ContainsFunc(operatingSystems, func(system string) bool { return covered[system][name] })
		uncovered := !anywhere
		if command == uncoveredCommand {
			uncovered = !covered[proj.operatingSystem][name]
		}
		switch {
		case nodes.eligible(name) && uncovered:
			split.here = append(split.here, name)
		case anywhere:
			split.ci = append(split.ci, name)
		default:
			split.addElsewhere(proj.section, name)
		}
	}
	for _, system := range operatingSystems {
		if system == proj.operatingSystem {
			continue
		}
		other := newGraph(proj.section, system)
		other.withoutBase, other.skipped = nodes.withoutBase, nodes.skipped
		for _, name := range other.walk(selected) {
			_, entry := find(proj.section, name)
			if isComposite(entry) || !other.eligible(name) || slices.Contains(reached, name) ||
				slices.ContainsFunc(operatingSystems, func(system string) bool { return covered[system][name] }) {
				continue
			}
			if !slices.Contains(split.elsewhere, name) {
				split.elsewhere = append(split.elsewhere, name)
			}
			split.where[name] = append(split.where[name], system)
		}
	}
	return split
}

// addElsewhere puts a node in elsewhere, with the systems it can run on.
func (split *partition) addElsewhere(section map[string]any, name string) {
	split.elsewhere = append(split.elsewhere, name)
	for _, system := range operatingSystems {
		if newGraph(section, system).eligible(name) {
			split.where[name] = append(split.where[name], system)
		}
	}
}

// runSplit runs the nodes a split puts here, with their deps from any group, and says the groups.
func (proj *project) runSplit(command string, selected []string) int {
	split := proj.partitionOf(command, selected)
	return proj.gate(command, split.here, &split)
}

// uncoveredSelection are the scopes `jst test uncovered` starts from: every scope that runs
// without test names, IDs or a --base.
func (proj *project) uncoveredSelection() []string {
	scopes := objectOf(proj.section["scopes"])
	var selected []string
	for _, name := range orderedScopes(scopes) {
		entry := objectOf(scopes[name])
		if name != "focused" && !needsTestArguments(entry) && !needsBase(entry) {
			selected = append(selected, name)
		}
	}
	return selected
}

// UncoveredCommand is `jst test uncovered [--commit REV] [--keep-going]`.
func UncoveredCommand(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	base, err := newTester(stdout, stderr)
	if err != nil {
		receipts.Say(stderr, "the working folder cannot be read: %v", err)
		receipts.Say(stderr, "outcome=not-started (nothing was run)")
		return statusRefused
	}
	return base.uncovered(args)
}

// uncovered runs, on a clean copy of the exact commit, what CI does not cover on this system; its
// `passed` or `left-to-ci` line is the record `jst install` from a checkout needs.
func (base *tester) uncovered(args []string) int {
	_, rest, chosen, err := parse(append([]string{uncoveredCommand}, args...))
	if err == nil && (len(rest) > 0 || chosen.base != "" || chosen.failed || len(chosen.filters) > 0) {
		err = refused("usage: jst test uncovered [--commit REV] [--keep-going] [--project NAME]")
	}
	revision := chosen.commit
	if revision == "" {
		revision = "HEAD"
	}
	exact := ""
	if err == nil {
		var commit []byte
		commit, err = base.git(context.Background(), base.here, "rev-parse", "--verify", "--quiet", revision+"^{commit}")
		exact = strings.TrimSpace(string(commit))
		if err != nil || strings.HasPrefix(revision, "-") {
			err = refused("`" + revision + "` is not a commit")
		}
	}
	if err == nil && chosen.project == "" {
		// The commit names the project, as `jst install` reads it, so an uncommitted rename cannot
		// file the record under another name.
		if root, _ := config.Find(base.here); root != "" {
			var committed config.Config
			committed, err = committedConfig(func(args ...string) ([]byte, error) {
				return base.git(context.Background(), root, args...)
			}, exact)
			chosen.project = config.ProjectName(root, committed, root)
		}
	}
	if err != nil {
		base.say("%v", err)
		base.say("outcome=not-started (nothing was run)")
		return statusRefused
	}
	base.pin = &gatePin{commit: exact}
	words := []string{uncoveredCommand, "--commit", exact}
	if chosen.project != "" {
		words = append(words, "--project", chosen.project)
	}
	if chosen.keepGoing {
		words = append(words, "--keep-going")
	}
	if chosen.lock != nil && *chosen.lock {
		words = append(words, "--lock")
	} else if chosen.lock != nil {
		words = append(words, "--no-lock")
	}
	return base.scope(words)
}

// CICommand is `jst test ci [--keep-going]`: every scope covered on this system, once, in graph
// order; the one command of the CI job `jst test ci (SYSTEM)`.
func CICommand(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	base, err := newTester(stdout, stderr)
	if err != nil {
		receipts.Say(stderr, "the working folder cannot be read: %v", err)
		receipts.Say(stderr, "outcome=not-started (nothing was run)")
		return statusRefused
	}
	return base.scope(append([]string{ciCommand}, args...))
}

// PrePRCommand is `jst test pre-pr [--keep-going]`: before a pull request, what CI covers on no
// system, from the scopes `jst test uncovered` starts from, less those `test.pre_pr.skip` names.
func PrePRCommand(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	base, err := newTester(stdout, stderr)
	if err != nil {
		receipts.Say(stderr, "the working folder cannot be read: %v", err)
		receipts.Say(stderr, "outcome=not-started (nothing was run)")
		return statusRefused
	}
	return base.scope(append([]string{prePRCommand}, args...))
}

// prePRProblems are what is wrong with `test.pre_pr`: a skipped name that is not a scope, and a
// skipped scope that a node with `run`, not skipped itself, needs through its deps: `pre-pr` would
// have to run it, or run that node without it.
func prePRProblems(section map[string]any) []string {
	scopes := objectOf(section["scopes"])
	skipped := textsOf(objectOf(section["pre_pr"])["skip"])
	var found []string
	for _, name := range skipped {
		if !has(scopes, name) {
			found = append(found, fmt.Sprintf("`test.pre_pr.skip` names undeclared scope `%s`", name))
		}
	}
	if len(skipped) == 0 {
		return found
	}
	// Only what `pre-pr` can reach matters: the scopes not skipped and the nodes their deps reach
	// without going through a skipped one. A step only a skipped scope reaches never runs.
	reached := map[string]bool{}
	var visit func(name string)
	visit = func(name string) {
		if reached[name] || slices.Contains(skipped, name) {
			return
		}
		reached[name] = true
		_, entry := find(section, name)
		for _, dep := range depsOf(entry) {
			visit(dep)
		}
	}
	for _, name := range sortedKeys(scopes) {
		visit(name)
	}
	for _, name := range sortedKeys(reached) {
		kind, entry := find(section, name)
		if entry == nil || isComposite(entry) {
			continue
		}
		if needed := skippedDep(section, name, skipped, map[string]bool{}); needed != "" {
			remedy := "skip `" + name + "` too"
			if kind == kindStep {
				remedy = "skip the scopes that reach step `" + name + "` too"
			}
			found = append(found, fmt.Sprintf("`test.pre_pr.skip` names `%s`, which `%s` needs to run: %s, or drop `%s` from the skip",
				needed, name, remedy, needed))
		}
	}
	return found
}

// skippedDep is the first skipped name a node's deps reach, through any node, or "".
func skippedDep(section map[string]any, name string, skipped []string, seen map[string]bool) string {
	_, entry := find(section, name)
	for _, dep := range depsOf(entry) {
		if slices.Contains(skipped, dep) {
			return dep
		}
		if seen[dep] {
			continue
		}
		seen[dep] = true
		if needed := skippedDep(section, dep, skipped, seen); needed != "" {
			return needed
		}
	}
	return ""
}

// prePRRunOrder are the nodes with `run` that `jst test pre-pr` would run here, in its order: the
// nodes it puts here, with their deps, as its run walks them.
func (proj *project) prePRRunOrder() []string {
	split := proj.partitionOf(prePRCommand, proj.uncoveredSelection())
	nodes := proj.prePRGraph()
	var order []string
	for _, name := range nodes.walk(split.here) {
		if _, entry := find(proj.section, name); entry != nil && !isComposite(entry) && nodes.eligible(name) {
			order = append(order, name)
		}
	}
	return order
}

// prePRGraph is this system's graph as `jst test pre-pr` walks it: no node that needs a --base,
// and none `test.pre_pr.skip` names.
func (proj *project) prePRGraph() *graph {
	nodes := newGraph(proj.section, proj.operatingSystem)
	nodes.withoutBase = true
	nodes.skipped = textsOf(objectOf(proj.section["pre_pr"])["skip"])
	return nodes
}

// UncoveredPassed is nil when `jst test uncovered` ended `passed` or `left-to-ci` on this
// machine's system for the revision of the checkout at root, else why not. The policy is the
// revision's own committed jackstay.json, never the working tree's: an install builds the commit,
// so an uncommitted edit cannot waive the record. A project none of whose committed scopes has
// `ci` declares no split, and needs none.
func UncoveredPassed(root, revision, system string) error {
	git := gitcli.Git{Dir: root}
	commit, err := git.Line(context.Background(), "rev-parse", "--verify", "--quiet", revision+"^{commit}")
	if err != nil {
		return fmt.Errorf("`%s` is not a commit of %s", revision, root)
	}
	loaded, err := committedConfig(func(args ...string) ([]byte, error) { return git.Run(context.Background(), args...) }, commit)
	if err != nil {
		return err
	}
	scopes := objectOf(loaded.Section("test")["scopes"])
	if !slices.ContainsFunc(sortedKeys(scopes), func(name string) bool { return has(objectOf(scopes[name]), "ci") }) {
		return nil
	}
	name := config.ProjectName(root, loaded, root)
	for _, record := range receipts.ReadRecords(receipts.RunLogPaths()) {
		outcome := record.Text("outcome")
		if record.Text("event") == receipts.EventGate && record.Text("scope") == uncoveredCommand &&
			record.Text("project") == name && (outcome == receipts.OutcomePassed || outcome == outcomeLeftToCI) &&
			record.Text("head") == commit && record.Text("pinned_candidate") == commit && record.Text("system") == system {
			return nil
		}
	}
	return fmt.Errorf("no passed or left-to-ci `jst test uncovered` on %s for %s: run it first (what CI does not cover there)",
		system, commit)
}

// committedConfig is the jackstay.json a commit holds beside the folder git runs in, checked; an
// empty one when the commit has none. Who a commit is, and what it asks for, come from the commit,
// never from the working tree.
func committedConfig(git func(args ...string) ([]byte, error), commit string) (config.Config, error) {
	listed, err := git("ls-tree", "--name-only", commit, "--", config.Name)
	if err != nil {
		return nil, fmt.Errorf("the tree of %s cannot be read: %w", commit, err)
	}
	if strings.TrimSpace(string(listed)) == "" {
		return config.Config{}, nil
	}
	data, err := git("show", commit+":./"+config.Name)
	if err != nil {
		return nil, fmt.Errorf("%s of %s cannot be read: %w", config.Name, commit, err)
	}
	loaded, _, err := config.ResolveData(data, func(relative string) ([]byte, bool, error) {
		listed, err := git("ls-tree", "--name-only", commit, "--", relative)
		if err != nil || strings.TrimSpace(string(listed)) == "" {
			return nil, false, err
		}
		data, err := git("show", commit+":./"+relative)
		return data, err == nil, err
	})
	if err != nil {
		return nil, fmt.Errorf("%s of %s cannot be used: %w", config.Name, commit, err)
	}
	problems := config.SectionProblems(loaded)
	if found := append(problems.Of(""), problems.Of("test")...); len(found) > 0 {
		return nil, fmt.Errorf("%s of %s cannot be used: %s", config.Name, commit, strings.Join(found, "; "))
	}
	return loaded, nil
}
