package tidy

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/trash"
)

// The identifiers of what --fix did or called off.
const (
	didRemoveTree   = "removed-worktree"
	didDeleteBranch = "deleted-branch"
	didKeepTree     = "kept-worktree"
	didSalvage      = "salvaged"
	didKeepBranch   = "kept-branch"
	didFailTree     = "remove-failed"
	didFailBranch   = "delete-failed"
	didPrune        = "pruned"
	didFailPrune    = "prune-failed"
	didNotSweep     = "not-pruned"
	didUnbind       = "removed-binding"
	didFailUnbind   = "remove-binding-failed"
)

// fix removes what the report marks removable and returns the number of failures (an item called
// off counts: it was asked to go and is still there). Between the survey and this another session
// may commit on a branch, write an ignored file or start working in a worktree, so each item is
// judged again just before it is removed (without fetching), and a branch is deleted only at the
// tip that was judged (`git update-ref -d`, which git refuses when the branch has moved).
func (tidy *tidier) fix(ctx context.Context, found *report, say func(action)) int {
	main, failures := found.Repository, 0
	here := repo{dir: main}
	tidy.batches = found.batches
	again := func(wanted scope) (*report, string) {
		wanted.start = main
		fresh, err := tidy.survey(ctx, wanted)
		if err != nil {
			return nil, err.Error()
		}
		return fresh, ""
	}
	switch {
	case len(found.Prunable) > 0 && !found.Scoped:
		// A record whose folder is gone may be a worktree that was moved, not removed: pruning it
		// would cut the moved folder off from the repository. Only a record named is pruned.
		failures += len(found.Prunable)
		say(action{ID: didNotSweep, Target: strings.Join(found.Prunable, ", "),
			Detail: "worktree records whose folder is gone are not pruned by a sweep (a moved worktree needs " +
				"`git worktree repair <new path>`; a removed one: `jst tidy --fix --worktree <path>`)"})
	case len(found.Prunable) > 0:
		for _, done := range pruneRecords(ctx, main, found.Prunable) {
			if done.ID == didFailPrune {
				failures++
			}
			say(done)
		}
	}
	// Every change to a branch's name happens holding that name's lock (cardbinding.Lock), which
	// `jst start` holds from making a branch to checking it out: a worktree on a branch is judged
	// again, removed, and its branch judged again and deleted in one hold of the branch's lock.
	gone, settled := map[string]bool{}, map[string]bool{}
	for _, item := range found.Worktrees {
		if !item.Remove {
			continue
		}
		for _, done := range tidy.fixTree(ctx, here, found, item, again) {
			switch done.ID {
			case didRemoveTree:
				gone[item.Path] = true
			case didDeleteBranch, didKeepBranch, didFailBranch:
				settled[done.Target] = true
			}
			if done.ID != didRemoveTree && done.ID != didSalvage && done.ID != didDeleteBranch {
				failures++
			}
			say(done)
		}
	}
	for _, item := range found.Branches {
		if !item.Remove || settled[item.Name] || (item.WithWorktree != "" && !gone[item.WithWorktree]) {
			continue
		}
		id, detail := fixBranch(ctx, here, item, again)
		if id != didDeleteBranch {
			failures++
		}
		say(action{ID: id, Target: item.Name, Detail: detail})
	}
	if !found.Scoped {
		failures += sweepBindings(ctx, here, say)
	}
	return failures
}

// sweepBindings removes the card bindings of branches this clone no longer has, and returns the
// number of failures. A deleted branch keeps its binding, so that one made again under the name (a
// harness restoring a worktree) is bound as before; only a sweep of the whole clone ends that. Each
// branch is looked for again holding its name's lock: one made since the list keeps its binding.
func sweepBindings(ctx context.Context, here repo, say func(action)) int {
	gone, err := cardbinding.Gone(ctx, here.git())
	if err != nil {
		say(action{ID: didFailUnbind, Target: here.dir, Detail: err.Error()})
		return 1
	}
	failures := 0
	for _, branch := range gone {
		revisitingBinding(branch)
		if removed, err := removeBinding(ctx, here, branch); err != nil {
			failures++
			say(action{ID: didFailUnbind, Target: branch, Detail: err.Error()})
		} else if removed {
			say(action{ID: didUnbind, Target: branch, Detail: "this clone has no such branch"})
		}
	}
	return failures
}

// removeBinding removes the binding of branch, holding its name's lock, unless the branch is there
// again.
func removeBinding(ctx context.Context, here repo, branch string) (bool, error) {
	held, err := cardbinding.Lock(ctx, here.git(), branch)
	if err != nil {
		return false, err
	}
	defer held.Release()
	return cardbinding.RemoveIfGone(ctx, here.git(), branch)
}

// fixTree removes a finished worktree and then the finished branch checked out there, holding the
// branch's lock (none for a detached worktree) from the worktree's last look to the branch's
// deletion. The worktree is judged again under the lock and removed only if it is still the one
// judged: the same branch at the same commit, still finished. No other worktree can have been made
// at its path since the survey: this is the clone's one `jst tidy --fix` (lockFix), the only one
// that frees a path, and `jst start` refuses a path that is taken. A worktree whose branch's lock
// another command held when this one asked for it is kept: the survey may have seen it while a
// start was still publishing it. What was done, in order.
func (tidy *tidier) fixTree(ctx context.Context, here repo, found *report, item treeItem, again func(scope) (*report, string)) []action {
	revisitingTree(item.Path)
	if item.Branch != "" {
		held, waited, err := cardbinding.LockWaited(ctx, here.git(), item.Branch)
		if err != nil {
			return []action{{ID: didKeepTree, Target: item.Path, Detail: err.Error()}}
		}
		defer held.Release()
		// The survey may have seen a worktree a `jst start` of the name was still publishing: one
		// that held the name while this sweep judged it leaves it to the next sweep.
		if waited {
			return []action{{ID: didKeepTree, Target: item.Path, Detail: "a `jst start` or `jst tidy` of branch " + item.Branch +
				" held its name during this sweep: the next sweep judges it"}}
		}
	}
	fresh, whyNot := again(scope{worktrees: []string{item.Path}})
	var now *treeItem
	if fresh != nil {
		for index := range fresh.Worktrees {
			if fresh.Worktrees[index].Path == item.Path {
				now = &fresh.Worktrees[index]
			}
		}
	}
	switch {
	case whyNot != "":
	case now == nil:
		whyNot = "not found again"
	case now.Branch != item.Branch:
		whyNot = "another branch is checked out there"
	case now.Head != item.Head:
		whyNot = "its commit moved"
	case !now.Remove:
		whyNot = details(now.Keep)
	}
	if whyNot != "" {
		return []action{{ID: didKeepTree, Target: item.Path, Detail: "it changed since the survey (" + whyNot + ")"}}
	}
	var done []action
	kept, err := salvage(found.Repository, *now)
	if err != nil {
		return []action{{ID: didKeepTree, Target: item.Path, Detail: "moving its ignored files into jst trash failed (" + err.Error() +
			"): the worktree is kept"}}
	}
	if kept != "" {
		done = append(done, action{ID: didSalvage, Target: item.Path, Detail: kept})
	}
	if _, err := here.run(ctx, "worktree", "remove", item.Path); err != nil {
		detail := gitSaid(err, 300)
		if kept != "" {
			detail += " (its salvaged files stay in jst trash: " + kept + ")"
		}
		return append(done, action{ID: didFailTree, Target: item.Path, Detail: detail})
	}
	done = append(done, action{ID: didRemoveTree, Target: item.Path, Detail: item.Why.Detail})
	for _, branch := range found.Branches {
		if item.Branch != "" && branch.Name == item.Branch && branch.Remove && branch.WithWorktree == item.Path {
			id, detail := judgeAndDelete(ctx, here, branch, again)
			done = append(done, action{ID: id, Target: branch.Name, Detail: detail})
		}
	}
	return done
}

// fixBranch deletes a finished branch and removes its card binding (a new branch of the name would
// be bound to the old cards), holding the name's
// clone-wide lock from its last look at the branch: `jst start` holds the lock from making a
// branch to checking it out, so a branch a start has made is judged only once it is checked out,
// and a start of the name waits until the old binding is gone. What was done, and its detail.
func fixBranch(ctx context.Context, here repo, item branchItem, again func(scope) (*report, string)) (string, string) {
	held, err := cardbinding.Lock(ctx, here.git(), item.Name)
	if err != nil {
		return didFailBranch, err.Error()
	}
	defer held.Release()
	return judgeAndDelete(ctx, here, item, again)
}

// judgeAndDelete judges the branch again (without fetching), its name's lock held, and deletes it
// only at the tip that was judged (`git update-ref -d`, which git refuses when the branch has
// moved), then removes its binding.
func judgeAndDelete(ctx context.Context, here repo, item branchItem, again func(scope) (*report, string)) (string, string) {
	fresh, whyNot := again(scope{branches: []string{item.Name}})
	var now *branchItem
	if fresh != nil {
		for index := range fresh.Branches {
			if fresh.Branches[index].Name == item.Name {
				now = &fresh.Branches[index]
			}
		}
	}
	switch {
	case whyNot != "":
	case now == nil:
		whyNot = "not found again"
	case now.Why.ID == whyCheckedOut:
		whyNot = "it is " + now.Why.Detail + " now"
	case now.WithWorktree != "":
		// Any worktree now, a path this sweep removed included: a branch made again since, of the
		// name and at the tip, may be checked out there.
		whyNot = "it is checked out in " + now.WithWorktree + " now"
	case !now.Remove || item.Tip == "" || now.Tip != item.Tip:
		whyNot = "its tip moved or it is no longer finished"
	}
	if whyNot != "" {
		return didKeepBranch, "it changed since the survey (" + whyNot + ")"
	}
	if _, err := here.run(ctx, "update-ref", "-d", "refs/heads/"+item.Name, item.Tip); err != nil {
		return didFailBranch, gitSaid(err, 300)
	}
	refDeleted(item.Name)
	if err := cardbinding.Set(ctx, here.git(), item.Name, nil); err != nil {
		return didFailBranch, "deleted, and its card binding stays: " + err.Error()
	}
	return didDeleteBranch, item.Why.Detail
}

// revisitingTree runs when a worktree is about to be judged again, before its branch's lock (a
// test replaces it there).
var revisitingTree = func(string) {}

// revisitingBinding runs when the binding of a gone branch is about to be looked at again, before its
// name's lock (a test makes the branch again there).
var revisitingBinding = func(string) {}

// refDeleted runs between the ref's deletion and the binding's (a test starts the name there).
var refDeleted = func(string) {}

// salvageInto is trash.Salvage; a test makes it fail.
var salvageInto = trash.Salvage

// salvage moves a worktree's salvage and unclassified ignored files into one kept `jst trash` entry,
// whatever `trash.keep` says, and says what it did ("" when there was nothing to move).
func salvage(main string, item treeItem) (string, error) {
	if len(item.Salvage) == 0 {
		return "", nil
	}
	folder, err := trash.Folder()
	if err != nil {
		return "", err
	}
	paths := make([]string, 0, len(item.Salvage))
	var total int64
	for _, one := range item.Salvage {
		paths = append(paths, one.Path)
		total += one.Bytes
	}
	entry, err := salvageInto(folder, item.Path, paths, trash.ProjectOf(main), trash.Session(), "tidy", trash.KeepDays(main), time.Now())
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d ignored paths (%s) kept in jst trash as %s for %d days (`jst trash restore %s` puts them back)",
		len(paths), sizeText(total), entry.ID, *entry.KeepDays, entry.ID), nil
}

func details(reasons []reason) string {
	said := make([]string, 0, len(reasons))
	for _, why := range reasons {
		said = append(said, why.Detail)
	}
	return strings.Join(said, "; ")
}
