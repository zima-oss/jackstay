package tidy

import (
	"context"
	"strings"

	"github.com/zima-oss/jackstay/internal/cards"
)

// A batch (docs/design/implementation.md section 8.7) is a branch whose commits over the default
// branch begin with `Batch: NAME`; each slice it takes in is a member commit carrying
// `Batch-member: SLICE@TIP`. A slice landed with its batch when the batch landed, at least one of
// the slice's member commits is in the batch, every one of them is in effect (none undone by a
// revert), and the newest one names the slice's tip. Only commits are read: the member lines of a
// squash's message are not, since a revert there names a commit that is not on the default branch,
// so a batch landed by a squash is known by its branch while that is here.

// landedBatches are the slices of the local batch branches that are merged into a default ref or
// add nothing to it: `SLICE@TIP` → the batch's name. Every local branch is read, whatever the
// scope.
func landedBatches(ctx context.Context, judge *judge, here repo, local []string) map[string]string {
	found := map[string]string{}
	if judge.defaultRef == "" {
		return found
	}
	for _, name := range local {
		if name == judge.defaultShort {
			continue
		}
		commits := here.commits(ctx, judge.defaultRef+"..refs/heads/"+name)
		if !marked(commits, name) || !batchLanded(ctx, judge, here.tipOf(ctx, name)) {
			continue
		}
		for line := range landedMembers(commits, inEffect(commits)) {
			found[line] = name
		}
	}
	return found
}

// marked says whether one of a branch's commits is its batch's first commit, `Batch: NAME`.
func marked(commits []cards.Commit, name string) bool {
	for _, commit := range commits {
		if subject(commit) == cards.BatchMarker+name {
			return true
		}
	}
	return false
}

func subject(commit cards.Commit) string {
	first, _, _ := strings.Cut(commit.Message, "\n")
	return strings.TrimSpace(first)
}

// batchLanded says whether a batch at tip is merged into a default ref or adds nothing to it.
func batchLanded(ctx context.Context, judge *judge, tip string) bool {
	if tip == "" {
		return false
	}
	for _, ref := range judge.defaults {
		if count, known := judge.git.ahead(ctx, ref, tip); (known && count == 0) || judge.git.addsNothing(ctx, ref, tip) {
			return true
		}
	}
	return false
}

// landedByMerge are the slices of the batches merged into ref since tip that landed with them:
// `SLICE@TIP` → the batch's name. A batch merged in is a merge on ref's first-parent line since
// tip whose other parent's first-parent line, back to the merge's first parent, reaches the
// batch's first commit `Batch: NAME`; whether the merge and a member commit are in effect is
// judged over every commit of tip..ref, so a revert on the batch, a revert on ref after the merge,
// and a revert of the merge itself all count. A merged batch branch has no commits over the
// default branch, so landedBatches never reads it: whether it is in effect is asked here only.
func (here repo) landedByMerge(ctx context.Context, ref, tip string) map[string]string {
	found := map[string]string{}
	if strings.HasPrefix(ref, "-") || strings.HasPrefix(tip, "-") {
		return found
	}
	merges, err := here.run(ctx, "rev-list", "--first-parent", "--merges", "--parents", tip+".."+ref, "--")
	if err != nil || len(strings.TrimSpace(string(merges))) == 0 {
		return found
	}
	var effect map[string]bool
	for _, line := range strings.Split(strings.TrimSpace(string(merges)), "\n") {
		parents := strings.Fields(line)
		for _, other := range parents[min(2, len(parents)):] {
			batch := here.commits(ctx, parents[1]+".."+other, "--first-parent")
			for index, commit := range batch {
				name, isMarker := strings.CutPrefix(subject(commit), cards.BatchMarker)
				if !isMarker || strings.HasPrefix(name, "update ") {
					continue
				}
				if effect == nil {
					effect = inEffect(here.commits(ctx, tip+".."+ref))
				}
				if !effect[parents[0]] {
					// The merge was reverted (`git revert -m 1`, a host's revert button): nothing of
					// the batch is on ref, unless a revert of that revert brought it back.
					break
				}
				for member := range landedMembers(batch[:index+1], effect) {
					found[member] = name
				}
				break
			}
		}
	}
	return found
}

// inEffect are the commits (a child before its parents, as git log --topo-order lists them) that no
// later commit in effect reverts (`This reverts commit H`, H whole or a prefix): a slice reverted
// out of its batch, as `jst batch` advises, is undone, and a revert of that revert puts it back.
func inEffect(commits []cards.Commit) map[string]bool {
	reverted, found := map[string]bool{}, map[string]bool{}
	for index, commit := range commits {
		if reverted[commit.Hash] {
			continue
		}
		found[commit.Hash] = true
		targets, _ := cards.Reverted(commit.Message)
		for _, target := range targets {
			for _, older := range commits[index+1:] {
				if strings.HasPrefix(older.Hash, target) {
					reverted[older.Hash] = true
				}
			}
		}
	}
	return found
}

// landedMembers are the slices of a batch's commits (newest first) whose every member commit is in
// effect, each at the tip its newest member line names: `SLICE@TIP`. A slice one of whose member
// commits was undone is left out, whichever it was.
func landedMembers(batch []cards.Commit, effect map[string]bool) map[string]bool {
	newest, undone := map[string]string{}, map[string]bool{}
	for _, commit := range batch {
		for _, line := range cards.BatchMembers(commit.Message) {
			slice, tip, ok := cards.BatchMember(line)
			if !ok {
				continue
			}
			if _, seen := newest[slice]; !seen {
				newest[slice] = tip
			}
			if !effect[commit.Hash] {
				undone[slice] = true
			}
		}
	}
	found := map[string]bool{}
	for slice, tip := range newest {
		if !undone[slice] {
			found[slice+"@"+tip] = true
		}
	}
	return found
}
