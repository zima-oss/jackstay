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
)

// fix removes what the report marks removable and returns the number of failures (an item called
// off counts: it was asked to go and is still there). Between the survey and this another session
// may commit on a branch, write an ignored file or start working in a worktree, so each item is
// judged again just before it is removed (without fetching), and a branch is deleted only at the
// tip that was judged (`git update-ref -d`, which git refuses when the branch has moved).
func (tidy *tidier) fix(ctx context.Context, found *report, say func(action)) int {
	main, failures := found.Repository, 0
	here := repo{dir: main}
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
	gone := map[string]bool{}
	for _, item := range found.Worktrees {
		if !item.Remove {
			continue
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
		case now.Head != item.Head:
			whyNot = "its commit moved"
		case !now.Remove:
			whyNot = details(now.Keep)
		}
		if whyNot != "" {
			failures++
			say(action{ID: didKeepTree, Target: item.Path, Detail: "it changed since the survey (" + whyNot + ")"})
			continue
		}
		kept, err := salvage(main, *now)
		if err != nil {
			failures++
			say(action{ID: didKeepTree, Target: item.Path, Detail: "moving its ignored files into jst trash failed (" + err.Error() +
				"): the worktree is kept"})
			continue
		}
		if kept != "" {
			say(action{ID: didSalvage, Target: item.Path, Detail: kept})
		}
		if _, err := here.run(ctx, "worktree", "remove", item.Path); err != nil {
			failures++
			detail := gitSaid(err, 300)
			if kept != "" {
				detail += " (its salvaged files stay in jst trash: " + kept + ")"
			}
			say(action{ID: didFailTree, Target: item.Path, Detail: detail})
			continue
		}
		gone[item.Path] = true
		say(action{ID: didRemoveTree, Target: item.Path, Detail: item.Why.Detail})
	}
	for _, item := range found.Branches {
		if !item.Remove || (item.WithWorktree != "" && !gone[item.WithWorktree]) {
			continue
		}
		id, detail := fixBranch(ctx, here, item, again)
		if id != didDeleteBranch {
			failures++
		}
		say(action{ID: id, Target: item.Name, Detail: detail})
	}
	return failures
}

// fixBranch deletes a finished branch and unsets its card binding (update-ref leaves the branch's
// config, and a new branch of the name would be bound to the old cards), holding the name's
// clone-wide lock from its last look at the branch: `jst start` holds the lock from making a
// branch to checking it out, so a branch a start has made is judged only once it is checked out,
// and a start of the name waits until the old binding is gone. The branch is judged again under
// the lock (without fetching) and deleted only at the tip that was judged (`git update-ref -d`,
// which git refuses when the branch has moved). What was done, and its detail.
func fixBranch(ctx context.Context, here repo, item branchItem, again func(scope) (*report, string)) (string, string) {
	revisiting(item.Name)
	held, err := cardbinding.Lock(ctx, here.git(), item.Name)
	if err != nil {
		return didFailBranch, err.Error()
	}
	defer held.Release()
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

// revisiting runs when a branch is about to be judged again, before its lock (a test makes the
// name again there).
var revisiting = func(string) {}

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
