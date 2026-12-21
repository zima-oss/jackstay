package land

import (
	"fmt"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/hosting"
	"github.com/zima-oss/jackstay/internal/lint"
)

// policy is step 2's decision, bound to the base and head it was made for.
type policy struct {
	base     config.Land
	hasBase  bool
	baseSHA  string
	headSHA  string
	agentMay bool
	// cards is the base's `cards` section where it puts the Card line in the description, else nil.
	cards map[string]any
	// baseFile is the base's jackstay.json as judged (nil: none).
	baseFile []byte
	// reasons say why the change is a person's.
	reasons []string
}

// projectFile is jackstay's file; its policy is read from the base's copy and the change's.
const projectFile = "jackstay.json"

// basePolicyAtTip is the `land` section of the base's file at the remote's tip of the base, for
// the plan (step 2 judges it again at the change's own base commit).
func (work *session) basePolicyAtTip() (config.Land, bool, error) {
	if _, err := work.git.Run(work.ctx, "fetch", "--quiet", "--", work.remoteName,
		"refs/heads/"+work.base+":refs/remotes/"+work.remoteName+"/"+work.base); err != nil {
		return config.Land{}, false, failf(exitRefused, "%s cannot be fetched from %s: %v", work.base, work.remoteName, err)
	}
	return work.policyAt("refs/remotes/" + work.remoteName + "/" + work.base)
}

// fileAt is jackstay.json at a revision with its `extends` applied, as JSON (nil when there is none,
// or it cannot be read: policyAt refuses that).
func (work *session) fileAt(revision string) []byte {
	data, _, err := work.resolvedAt(revision)
	if err != nil {
		return nil
	}
	return data
}

// resolvedAt is jackstay.json at a revision with its `extends` applied from the same revision, as
// JSON: (nil, false, nil) when the revision has none.
func (work *session) resolvedAt(revision string) ([]byte, bool, error) {
	read := func(relative string) ([]byte, bool, error) {
		if _, err := work.git.Run(work.ctx, "cat-file", "-e", revision+":"+relative); err != nil {
			return nil, false, nil
		}
		data, err := work.git.Run(work.ctx, "show", revision+":"+relative)
		return data, err == nil, err
	}
	data, exists, err := read(projectFile)
	if err != nil || !exists {
		return nil, false, err
	}
	resolved, err := config.ResolvedJSON(data, read)
	return resolved, true, err
}

// policyAt is the `land` section of jackstay.json at a revision, its `extends` applied: (zero,
// false) when the file or the section is not there.
func (work *session) policyAt(revision string) (config.Land, bool, error) {
	data, exists, err := work.resolvedAt(revision)
	if err != nil {
		return config.Land{}, false, failf(exitRefused, "%s at %s cannot be read: %v", projectFile, short(revision, 10), err)
	}
	if !exists {
		return config.Land{}, false, nil
	}
	land, found, err := config.LandOf(data)
	if err != nil {
		return config.Land{}, false, failf(exitRefused, "the `land` section of %s at %s cannot be used: %v", projectFile, short(revision, 10), err)
	}
	return land, found, nil
}

// judgePolicy is step 2: the paths the change touches (merge base to head), against
// `human_paths` from the base's file and from the change's. Autonomy is read from
// the base's file only, so a branch cannot keep a permission the base has withdrawn.
func (work *session) judgePolicy(change hosting.Change) (policy, error) {
	if err := work.haveCommit(change.Number, change.HeadSHA); err != nil {
		return policy{}, err
	}
	if err := work.haveBase(change); err != nil {
		return policy{}, err
	}
	decision := policy{baseSHA: change.BaseSHA, headSHA: change.HeadSHA}
	var err error
	if decision.base, decision.hasBase, err = work.policyAt(change.BaseSHA); err != nil {
		return policy{}, err
	}
	decision.baseFile = work.fileAt(change.BaseSHA)
	decision.cards = cardsSectionOf(decision.baseFile)
	touched, alone, err := work.pathsTouched(decision.base, decision.hasBase, change.BaseSHA, change.HeadSHA)
	if err != nil {
		return policy{}, failf(exitRefused, "#%d: %v", change.Number, err)
	}
	if err := work.judgeAlone(change, alone); err != nil {
		return policy{}, err
	}
	switch {
	case !decision.hasBase:
		decision.reasons = append(decision.reasons, fmt.Sprintf("%s has no landing policy yet (no `land` section in its %s)", change.Base, projectFile))
	case work.options.prepare:
		decision.reasons = append(decision.reasons, "--prepare")
	case decision.base.Autonomy != config.AutonomyMergeWhenGreen:
		decision.reasons = append(decision.reasons, fmt.Sprintf("`land.autonomy` is %s on %s", decision.base.Autonomy, change.Base))
	}
	if len(touched) > 0 {
		shown := touched[:min(len(touched), 5)]
		more := ""
		if len(touched) > len(shown) {
			more = fmt.Sprintf(" (+%d)", len(touched)-len(shown))
		}
		decision.reasons = append(decision.reasons, "it touches paths only a person lands: "+strings.Join(shown, ", ")+more)
	}
	decision.agentMay = len(decision.reasons) == 0
	return decision, nil
}

// aloneTouched are the paths of one set `land.alone` names that a change touches.
type aloneTouched struct {
	set   string
	paths []string
}

// pathsTouched judges the paths from the merge base of base and head to head against the policy
// of the base's file and of head's own: those `human_paths` matches, and, set by set, those of the
// sets `land.alone` names. From the merge base, so a head that merged the base in is judged on its
// own diff only. A moved submodule is a path touched whatever Git's submodule settings ignore.
func (work *session) pathsTouched(basePolicy config.Land, hasBase bool, base, head string) ([]string, []aloneTouched, error) {
	changed, hasChanged, err := work.policyAt(head)
	if err != nil {
		return nil, nil, err
	}
	mergeBase, err := work.gitLine("merge-base", base, head)
	if err != nil {
		return nil, nil, failf(exitRefused, "the merge base of %s and %s cannot be found: %v", short(base, 10), short(head, 10), err)
	}
	out, err := work.git.Run(work.ctx, "diff", "--no-relative", "--ignore-submodules=none", "--name-only", "--no-renames", "-z", mergeBase, head, "--")
	if err != nil {
		return nil, nil, failf(exitRefused, "the paths %s touches cannot be listed: %v", short(head, 10), err)
	}
	var patterns []string
	var sets []config.PathSet
	if hasBase {
		patterns = append(patterns, basePolicy.HumanPaths...)
		sets = append(sets, basePolicy.Alone...)
	}
	if hasChanged {
		patterns = append(patterns, changed.HumanPaths...)
		sets = append(sets, changed.Alone...)
	}
	var touched []string
	var alone []aloneTouched
	for _, file := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		if file == "" {
			continue
		}
		if slices.ContainsFunc(patterns, func(pattern string) bool { return config.PathMatchesAnyCase(pattern, file) }) {
			touched = append(touched, file)
		}
		for _, set := range sets {
			if !set.Matches(file) {
				continue
			}
			index := slices.IndexFunc(alone, func(each aloneTouched) bool { return each.set == set.Name })
			if index < 0 {
				alone, index = append(alone, aloneTouched{set: set.Name}), len(alone)
			}
			if !slices.Contains(alone[index].paths, file) {
				alone[index].paths = append(alone[index].paths, file)
			}
		}
	}
	return touched, alone, nil
}

// judgeAlone refuses a batch, a head with a `Batch-member:` line in base..head, whose own diff
// touches a path of a set `land.alone` names: such a change lands by itself, not in a batch.
func (work *session) judgeAlone(change hosting.Change, alone []aloneTouched) error {
	if len(alone) == 0 {
		return nil
	}
	commits, err := lint.CommitsBetween(work.ctx, work.git, change.BaseSHA, change.HeadSHA)
	if err != nil {
		return failf(exitRefused, "#%d: whether it is a batch cannot be read: %v", change.Number, err)
	}
	if !slices.ContainsFunc(commits, func(commit cards.Commit) bool { return len(cards.BatchMembers(commit.Message)) > 0 }) {
		return nil
	}
	var named []string
	for _, each := range alone {
		shown := each.paths[:min(len(each.paths), 5)]
		more := ""
		if len(each.paths) > len(shown) {
			more = fmt.Sprintf(" (+%d)", len(each.paths)-len(shown))
		}
		named = append(named, fmt.Sprintf("set `%s`: %s%s", each.set, strings.Join(shown, ", "), more))
	}
	return failf(exitRefused, "#%d is a batch (a commit has a `Batch-member:` line) and its own diff touches paths that "+
		"land alone (`land.alone`):\n- %s\nland the slice that touches them by itself, not in a batch", change.Number, strings.Join(named, "\n- "))
}
