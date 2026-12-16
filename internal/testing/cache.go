package scopes

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/receipts"
	"github.com/zima-oss/jackstay/internal/testcache"
	"github.com/zima-oss/jackstay/internal/version"
)

// nodeCache is the test cache of one graph run (docs/design/land.md section 7.3): the store, the
// tree at HEAD read once, the toolchain commands run once, and each node's hashes so far.
type nodeCache struct {
	proj  *project
	store *testcache.Store
	// off says why the whole run has no cache ("" when it has one); noLookups why no entry is
	// read ("" when lookups are made), while passes are still written.
	off       string
	noLookups string
	head      string
	tree      []testcache.Blob
	toolchain *testcache.Toolchain
	nodes     map[string]nodeHashes
}

// nodeHashes are what a node gives its dependants' hashes: a node with `run` its own hash, a
// composite its deps'; or why it has none, which leaves every node after it without one.
type nodeHashes struct {
	hashes []string
	off    string
}

// openCache is the cache of a graph run, its state said once: off for the whole run, or no
// lookups.
func (proj *project) openCache() *nodeCache {
	cache := &nodeCache{proj: proj, toolchain: testcache.NewToolchain(nil), nodes: map[string]nodeHashes{}}
	cache.off = cache.runRefusal()
	if cache.off != "" {
		proj.say("cache=off (%s)", cache.off)
		return cache
	}
	cache.noLookups = cache.lookupRefusal()
	if cache.noLookups != "" {
		proj.say("cache: no lookups (%s); a pass is still written", cache.noLookups)
	}
	return cache
}

// runRefusal is why no node of the run has a hash, or "". The cache is opted into through the
// receipts section: without it, or without its inputs, there is none.
func (cache *nodeCache) runRefusal() string {
	section := cache.proj.receipts
	if len(section) == 0 {
		return "jackstay.json has no receipts section"
	}
	if len(textsOf(section["inputs"])) == 0 {
		return "jackstay.json names no receipts.inputs"
	}
	for _, key := range []string{"toolchain", "env"} {
		if _, written := section[key].([]any); !written {
			return fmt.Sprintf("receipts.%s is not written out (it may be [])", key)
		}
	}
	store, err := testcache.Open(cache.proj.clock.Now, receipts.MaxAge(section))
	if err != nil {
		return "no cache folder: " + err.Error()
	}
	cache.store = store
	return cache.clean()
}

// clean is why the checkout is not cache-clean, or "".
func (cache *nodeCache) clean() string {
	why, err := testcache.Clean(cache.proj.ctx, cache.proj.root, cache.proj.loaded.PathClasses())
	switch {
	case err != nil:
		return "git failed: " + err.Error()
	case why != "":
		return "not clean: " + why
	}
	return ""
}

// lookupRefusal is why no entry is read in this run, or "": --no-reuse, JACKSTAY_NO_REUSE, or
// HEAD on or at the tip of one of receipts.no_reuse_branches, as for receipts.
func (cache *nodeCache) lookupRefusal() string {
	proj := cache.proj
	switch {
	case proj.options.noLookups:
		return "--no-reuse"
	case proj.getenv(receipts.NoReuseVariable) != "":
		return receipts.NoReuseVariable + " is set"
	}
	branches := receipts.DefaultNoReuseBranches
	if listed, present := proj.receipts["no_reuse_branches"]; present {
		branches = textsOf(listed)
	}
	git := gitcli.Git{Dir: proj.root}
	branch, _ := git.Line(proj.ctx, "symbolic-ref", "--short", "-q", "HEAD")
	if branch = strings.TrimSpace(branch); branch != "" && slices.Contains(branches, branch) {
		return "the branch is " + branch
	}
	if tip := receipts.HeadIsTipOf(proj.ctx, git, branches); tip != "" {
		return "HEAD is the commit " + tip + " points at"
	}
	return ""
}

// composite records a composite's hashes: those of its deps that are eligible here. A setup step
// records its deps' the same way (outcomes nil), and never a hash of its own.
func (cache *nodeCache) composite(name string, entry map[string]any, outcomes map[string]string) {
	if cache.off != "" {
		return
	}
	var hashes []string
	for _, dep := range depsOf(entry) {
		if outcomes[dep] == outcomeSkipped {
			continue
		}
		known, found := cache.nodes[dep]
		if !found || known.off != "" {
			cache.nodes[name] = nodeHashes{off: "its dep " + dep + " has no hash"}
			return
		}
		hashes = append(hashes, known.hashes...)
	}
	cache.nodes[name] = nodeHashes{hashes: hashes}
}

// cacheNode is the cache's part in one node's run: its hash and what is compared after it ran.
type cacheNode struct {
	cache    *nodeCache
	name     string
	chosen   leaf
	found    words
	entry    map[string]any
	env      []string
	hash     string
	material testcache.Material
	inputs   []string
	// head, stamps and started are taken as the command starts; stampErr says why there are no
	// stamps (so no entry).
	head     string
	stamps   map[string]unix.Stat_t
	stampErr string
	started  time.Time
	// missed is why no entry stood in for the node's run, once it was looked up.
	missed string
}

// setupOff is why a setup step has no hash: its dependants get its deps' hashes, not one of its own.
const setupOff = "a setup step never enters the cache, nor its dependants' keys"

// node is a node's hash, or why it has none (also recorded, for its dependants).
func (cache *nodeCache) node(name string, chosen leaf, found words, entry map[string]any, env []string) (*cacheNode, string) {
	if cache.off != "" {
		return nil, cache.off
	}
	if chosen.stepKind == config.StepKindSetup {
		cache.composite(name, entry, nil)
		return nil, setupOff
	}
	node := &cacheNode{cache: cache, name: name, chosen: chosen, found: found, entry: entry, env: env}
	hash, material, inputs, why := node.hashNow()
	if why != "" {
		cache.nodes[name] = nodeHashes{off: why}
		return nil, why
	}
	node.hash, node.material, node.inputs = hash, material, inputs
	cache.nodes[name] = nodeHashes{hashes: []string{hash}}
	return node, ""
}

// hashNow is the node's hash as the checkout is now, the material and the paths it stamps; or why
// there is none.
func (node *cacheNode) hashNow() (string, testcache.Material, []string, string) {
	cache, proj := node.cache, node.cache.proj
	if node.entry["cache"] == false {
		return "", testcache.Material{}, nil, "`cache: false`"
	}
	var deps []string
	for _, dep := range depsOf(node.entry) {
		known, found := cache.nodes[dep]
		if !found || known.off != "" {
			return "", testcache.Material{}, nil, "its dep " + dep + " has no hash"
		}
		deps = append(deps, known.hashes...)
	}
	if why := cache.clean(); why != "" {
		return "", testcache.Material{}, nil, why
	}
	head := proj.head()
	if head == "" {
		return "", testcache.Material{}, nil, "git cannot read HEAD"
	}
	if head != cache.head {
		tree, err := testcache.Tree(proj.ctx, proj.root)
		if err != nil {
			return "", testcache.Material{}, nil, err.Error()
		}
		cache.head, cache.tree = head, tree
	}
	material, inputs, err := node.materialNow(deps)
	if err != nil {
		return "", testcache.Material{}, nil, err.Error()
	}
	hash, material, err := testcache.Hash(material, proj.root)
	if err != nil {
		return "", testcache.Material{}, nil, err.Error()
	}
	return hash, material, inputs, ""
}

// materialNow is what the node's hash covers (land.md section 7.3) and the paths of its inputs.
func (node *cacheNode) materialNow(deps []string) (testcache.Material, []string, error) {
	cache, proj := node.cache, node.cache.proj
	section := proj.receipts
	runCwd := filepath.Clean(filepath.Join(proj.root, node.chosen.cwd))
	relative, err := testcache.Relative(proj.root, runCwd)
	if err != nil {
		return testcache.Material{}, nil, err
	}
	// The words keep {report} and {report_dir}, which are filled in only as the command starts.
	definitionOf := definition(node.chosen, node.found.argv, relative)
	definitionOf["step_kind"] = node.chosen.stepKind
	definitionOf["leftovers"] = items(proj.section["leftovers"])
	definitionOf["requires"] = node.entry["requires"]
	definitionOf["toolchain"] = node.entry["toolchain"]
	// A scope's own `inputs` replace receipts.inputs; its `exclude` adds to receipts.exclude. With
	// neither, the material is what it was before they existed, so are the stored entries.
	exclude := append(textsOf(section["exclude"]), textsOf(node.entry["exclude"])...)
	blobs := testcache.Select(cache.tree, textsOf(section["inputs"]), exclude)
	if has(node.entry, "inputs") {
		blobs = testcache.SelectMatching(cache.tree, textsOf(node.entry["inputs"]), exclude)
		definitionOf["inputs"] = node.entry["inputs"]
	}
	if has(node.entry, "exclude") {
		definitionOf["exclude"] = node.entry["exclude"]
	}
	extra := textsOf(section["extra_files"])
	extraDigests, err := testcache.ExtraFiles(proj.root, extra)
	if err != nil {
		return testcache.Material{}, nil, err
	}
	stamped := make([]string, 0, len(blobs)+len(extra))
	for _, blob := range blobs {
		stamped = append(stamped, blob.Path)
	}
	for _, name := range extra {
		if extraDigests[name] != "absent" {
			stamped = append(stamped, name)
		}
	}
	// The project's toolchain goes through the run's memo, not the receipts key's own runs.
	withoutTools := maps.Clone(section)
	delete(withoutTools, "toolchain")
	facts, err := receipts.EnvironmentFacts(proj.ctx, withoutTools, runCwd, node.env)
	if err != nil {
		return testcache.Material{}, nil, err
	}
	projectTools, err := cache.toolchain.Outputs(proj.ctx, commandsOf(section["toolchain"]), runCwd, node.env)
	if err != nil {
		return testcache.Material{}, nil, err
	}
	for _, said := range projectTools {
		facts.Toolchain = append(facts.Toolchain, receipts.ToolSaid{Command: said.Command, Said: said.Said})
	}
	ownTools, err := cache.toolchain.Outputs(proj.ctx, commandsOf(node.entry["toolchain"]), runCwd, node.env)
	if err != nil {
		return testcache.Material{}, nil, err
	}
	command := receipts.CommandEntry(section, node.found.argv)
	refs, mergeBases := map[string]string{}, map[string]string{}
	ownRefs := append(textsOf(command["refs"]), textsOf(node.entry["refs"])...)
	for _, name := range append(textsOf(section["refs"]), ownRefs...) {
		if refs[name], err = cache.ask("rev-parse", "--verify", "--quiet", name+"^{commit}"); err != nil {
			return testcache.Material{}, nil, err
		}
	}
	ownMergeBases := append(textsOf(command["merge_bases"]), textsOf(node.entry["merge_bases"])...)
	for _, name := range append(textsOf(section["merge_bases"]), ownMergeBases...) {
		if mergeBases[name], err = cache.ask("merge-base", "HEAD", name); err != nil {
			return testcache.Material{}, nil, err
		}
	}
	material := testcache.Material{Definition: definitionOf, Inputs: blobs, ExtraFiles: extraDigests, Environment: facts,
		Refs: refs, MergeBases: mergeBases, Toolchain: ownTools, Deps: nonNil(deps)}
	if slices.Contains(placeholdersOf(node.chosen.run), "base") {
		tip, err := cache.ask("rev-parse", "--verify", "--quiet", node.found.base+"^{commit}")
		if err != nil {
			return testcache.Material{}, nil, err
		}
		mergeBase, err := cache.ask("merge-base", "HEAD", tip)
		if err != nil {
			return testcache.Material{}, nil, err
		}
		material.Base = &testcache.Base{Tip: tip, MergeBase: mergeBase}
	}
	return material, stamped, nil
}

// ask is git's one-word answer in the checkout, or an error naming the question.
func (cache *nodeCache) ask(args ...string) (string, error) {
	out, err := cache.proj.git(cache.proj.ctx, cache.proj.root, args...)
	answer := strings.TrimSpace(string(out))
	if err != nil || answer == "" {
		return "", fmt.Errorf("git could not answer `git %s`", strings.Join(args, " "))
	}
	return answer, nil
}

// commandsOf is a list of commands, each a list of words.
func commandsOf(value any) [][]string {
	var commands [][]string
	for _, raw := range items(value) {
		commands = append(commands, textsOf(raw))
	}
	return commands
}

// start takes what the end of the run is compared with: HEAD, the inputs' stamps, the moment.
func (node *cacheNode) start() {
	if node == nil {
		return
	}
	node.head, node.started = node.cache.head, node.cache.proj.clock.Now()
	stamps, err := testcache.Stamps(node.cache.proj.root, node.inputs)
	if err != nil {
		node.stampErr = "an input could not be stamped: " + err.Error()
		return
	}
	node.stamps = stamps
}

// lookUpCache is the entry that stands in for the node's run, said and logged; nil when there is none
// to use, lookups are off, or its use could not be logged (the command then runs).
func (run *leafRun) lookUpCache(node *cacheNode, underLock bool) *result {
	if node == nil {
		return nil
	}
	if node.cache.noLookups != "" {
		node.missed = "no lookups: " + node.cache.noLookups
		return nil
	}
	entry, ok, why := node.cache.store.Lookup(node.hash, version.Version)
	if !ok {
		node.missed = why
		if underLock {
			run.say("step %s: not in the cache (%s); it runs", node.name, why)
		}
		return nil
	}
	where := "before-lock"
	if underLock {
		where = "under-lock"
	}
	fields := map[string]any{"outcome": entry.Outcome, "cached": entry.RunID, "saved_seconds": entry.Seconds, "lookup": where,
		"cached_head": entry.Head}
	for name, value := range run.facts {
		fields[name] = value
	}
	if !run.log(receipts.EventCached, run.words.argv, node.hash, fields) {
		// Every use of the cache is counted, or it does not happen.
		run.say("step %s: a cache entry exists, but its use could not be logged (%s); the command runs.", node.name, run.runLog.Path)
		return nil
	}
	run.say("step %s: cached: %s in run %s at %s, %s s saved; nothing was run", node.name, entry.Outcome, entry.RunID,
		short(entry.Head), formatSeconds(entry.Seconds))
	return &result{outcome: entry.Outcome, cached: entry.RunID, savedSeconds: entry.Seconds}
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// finish keeps what the node's run says for the cache: a pass is written when nothing it covers
// changed while it ran, a failure marks its hash. It returns the step line's `cache` word.
func (node *cacheNode) finish(ended result) string {
	if node == nil || ended.signalled {
		return ""
	}
	proj, store := node.cache.proj, node.cache.store
	switch ended.outcome {
	case receipts.OutcomeFailed, receipts.OutcomePassedOnRetry:
		if err := store.Fail(node.hash, ended.runID); err != nil {
			proj.say("step %s: cache: the failure is not recorded (%v)", node.name, err)
			return "failure not recorded"
		}
		return "failure recorded"
	case receipts.OutcomePassed, receipts.OutcomeExited0:
	default:
		return ""
	}
	if why := node.changed(); why != "" {
		proj.say("step %s: cache: not written (%s)", node.name, why)
		return "not written: " + why
	}
	entry := testcache.Entry{Hash: node.hash, Outcome: ended.outcome, Seconds: ended.seconds, Evidence: ended.counted,
		Jackstay: version.Version, RunID: ended.runID, Head: node.head, Worktree: proj.runLog.Where.Worktree,
		Started: node.started, Ended: proj.clock.Now(), Material: testcache.Explain(node.material)}
	if err := store.Write(entry); err != nil {
		var notWritten *testcache.NotWritten
		if errors.As(err, &notWritten) {
			proj.say("step %s: %v", node.name, err)
			return "not written: " + notWritten.Err.Error()
		}
		proj.say("step %s: cache: not written (%v)", node.name, err)
		return "not written: " + err.Error()
	}
	return "written"
}

// changed is why the node's pass does not speak for its hash, or "": the checkout is no longer
// clean, HEAD moved, an input was rewritten (even to the same content) or the hash is not the same.
func (node *cacheNode) changed() string {
	if node.stampErr != "" {
		return node.stampErr
	}
	if head := node.cache.proj.head(); head != node.head {
		return "HEAD moved while it ran"
	}
	stamps, err := testcache.Stamps(node.cache.proj.root, node.inputs)
	if err != nil {
		return "an input could not be stamped: " + err.Error()
	}
	if !maps.Equal(stamps, node.stamps) {
		return "an input was rewritten while it ran"
	}
	hash, _, _, why := node.hashNow()
	switch {
	case why != "":
		return why
	case hash != node.hash:
		return "its hash changed while it ran"
	}
	return ""
}
