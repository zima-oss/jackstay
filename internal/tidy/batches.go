package tidy

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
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

// landedBatches are the slices of the local batch branches that landed: `SLICE@TIP` → the batch's
// name. A batch branch landed when tidy finds it finished: merged into a default ref, adding
// nothing to it, or the head of a merged pull request (a batch squashed and then built on, whose
// lines main has since changed again). Every local branch is read, whatever the scope. The
// members of a batch only GitHub could show landed, while it cannot be asked, are unknown:
// `SLICE@TIP` → why, and a note says so.
func landedBatches(ctx context.Context, judge *judge, here repo, local []string) (found, unknown map[string]string) {
	found, unknown = map[string]string{}, map[string]string{}
	if judge.defaultRef == "" {
		return found, unknown
	}
	for _, name := range local {
		if name == judge.defaultShort {
			continue
		}
		commits := here.commits(ctx, judge.defaultRef+"..refs/heads/"+name)
		if !marked(commits, name) {
			continue
		}
		batch := judge.branch(ctx, name, here.tipOf(ctx, name))
		hostUnknown := !batch.finished && (judge.hub == nil || batch.why.ID == whyGitHubUnknown || batch.why.ID == whySearchUnknown)
		if (!batch.finished && !hostUnknown) || (batch.pull > 0 && here.squashUndone(ctx, judge.defaultRef, name, batch.pull)) {
			continue
		}
		members := landedMembers(commits, inEffect(commits))
		if hostUnknown && len(members) > 0 {
			judge.say(noteBatchUnknown, "batch %s is neither merged nor adds nothing, and GitHub was not asked or could not say "+
				"whether a pull request from it was merged: its slices are kept", name)
		}
		for line := range members {
			if hostUnknown {
				unknown[line] = fmt.Sprintf("a member of batch %s, which only GitHub could show landed (a merged pull "+
					"request from it), and GitHub was not asked or could not say", name)
			} else {
				found[line] = name
			}
		}
	}
	return found, unknown
}

// squashUndone says whether the squash of pull request number, on ref since the batch branch name
// (the commit whose subject ends `(#N)`, as the host writes it), was reverted there and not put
// back: a `This reverts commit H` or `Reverts OWNER/REPO#N` line of a commit in effect.
func (here repo) squashUndone(ctx context.Context, ref, name string, number int) bool {
	commits := here.commits(ctx, "refs/heads/"+name+".."+ref)
	effect := inEffect(commits)
	for _, commit := range commits {
		if pullOf(commit) == number {
			return !effect[commit.Hash]
		}
	}
	return false
}

// pullNumber is the pull request a host's merge names at the end of its subject, `(#N)`.
var pullNumber = regexp.MustCompile(`\(#([0-9]+)\)$`)

// pullOf is the pull request number a commit's subject ends with, 0 when none.
func pullOf(commit cards.Commit) int {
	match := pullNumber.FindStringSubmatch(subject(commit))
	if match == nil {
		return 0
	}
	number, _ := strconv.Atoi(match[1])
	return number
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
// later commit in effect reverts (`This reverts commit H`, H whole or a prefix; `Reverts
// OWNER/REPO#N`, the commit whose subject ends `(#N)`): a slice reverted out of its batch, as
// `jst batch` advises, is undone, and a revert of that revert puts it back.
func inEffect(commits []cards.Commit) map[string]bool {
	reverted, found := map[string]bool{}, map[string]bool{}
	for index, commit := range commits {
		if reverted[commit.Hash] {
			continue
		}
		found[commit.Hash] = true
		targets, pulls := cards.Reverted(commit.Message)
		for _, older := range commits[index+1:] {
			for _, target := range targets {
				if strings.HasPrefix(older.Hash, target) {
					reverted[older.Hash] = true
				}
			}
			if number := pullOf(older); number > 0 && slices.Contains(pulls, number) {
				reverted[older.Hash] = true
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
