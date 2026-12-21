//go:build integration

package branch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hereFixture is a cardsFixture with a worktree on branch first, bound to T-1, whose one commit
// landed on the remote's main: a finished branch in a clean worktree.
func hereFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	fix := cardsFixture(t)
	tree := filepath.Join(fix.base, "first")
	fix.start("first", "--no-fetch", "--card", "T-1", "--path", tree).want(t, 0, "work for T-1")
	fix.commitIn(tree, sliceCommit{message: "first's work", files: map[string]string{"first.txt": "one\n"}})
	fix.git(tree, "push", "-q", "origin", "first:main")
	return fix, tree
}

func (fix *fixture) branchOf(dir string) string {
	fix.t.Helper()
	return fix.git(dir, "symbolic-ref", "--short", "HEAD")
}

func (fix *fixture) noBranch(name string) {
	fix.t.Helper()
	if _, err := fix.gitMay(fix.root, "rev-parse", "--verify", "--quiet", "refs/heads/"+name); err == nil {
		fix.t.Fatalf("branch %s was made", name)
	}
}

// In a clean worktree whose branch landed, --here moves it to a new branch from the fetched
// default branch, bound to the new card; the old card is no longer held, the old branch keeps its
// binding, and jst tidy removes the old branch.
func TestStartHereMovesAFinishedWorktreeToANewBoundBranch(t *testing.T) {
	fix, tree := hereFixture(t)
	fix.git(fix.other, "pull", "-q", "--ff-only", "origin", "main")
	fix.advanceMain("later.txt", "after first\n")
	fix.in(tree, runStart, "second", "--card", "T-2", "--here").
		want(t, 0, "branch first is finished (merged", "branch second on refs/remotes/origin/main", "work for T-2", "worktree "+tree+"\n", "branch first is checked out nowhere now")
	if got := fix.branchOf(tree); got != "second" {
		t.Fatalf("the worktree is on %s", got)
	}
	if got := fix.git(tree, "rev-parse", "HEAD"); got != fix.git(fix.root, "rev-parse", "origin/main") {
		t.Fatalf("second starts at %s, not the fetched main", got)
	}
	if _, err := os.Stat(filepath.Join(tree, "later.txt")); err != nil {
		t.Fatalf("second is not on the fetched main: %v", err)
	}
	if got := fix.git(fix.root, "config", "--get-all", "branch.second.jstCard"); got != "T-2" {
		t.Fatalf("binding %q", got)
	}
	if got := fix.git(fix.root, "config", "--get-all", "branch.first.jstCard"); got != "T-1" {
		t.Fatalf("the old branch's binding is %q", got)
	}
	if got, err := fix.gitMay(tree, "rev-parse", "--abbrev-ref", "second@{upstream}"); err == nil {
		t.Fatalf("second tracks %s", got)
	}
	held := fix.cardsHeld(fix.root)
	held.want(t, 0, "T-2\tbranch second\t"+tree)
	if strings.Contains(held.stdout, "T-1") {
		t.Fatalf("T-1 is still held: %s", held.stdout)
	}
	// T-1 is free: a start of it elsewhere is not refused.
	t.Chdir(fix.root)
	fix.start("again", "--no-fetch", "--card", "T-1", "--path", filepath.Join(fix.base, "again")).want(t, 0, "work for T-1")
	fix.tidyFix("first").want(t, 0)
	fix.noBranch("first")
	if got, err := fix.gitMay(fix.root, "config", "--get-all", "branch.first.jstCard"); err == nil {
		t.Fatalf("tidy left the old binding: %q", got)
	}
}

// A branch with no commit since it was made leaves as a finished one does, even when it starts
// from work that is not on the default branch (--from); once it has a commit of its own that has
// not landed, --here refuses (exit 1), names a new worktree instead, and makes nothing.
func TestStartHereLeavesAnUnmovedBranchAndRefusesUnlandedCommits(t *testing.T) {
	fix := cardsFixture(t)
	fix.git(fix.root, "switch", "-q", "-c", "side")
	fix.commitHere("side work", map[string]string{"side.txt": "side\n"})
	fix.git(fix.root, "switch", "-q", "main")
	tree := filepath.Join(fix.base, "stacked")
	fix.start("stacked", "--no-fetch", "--from", "side", "--path", tree).want(t, 0)
	fix.in(tree, runStart, "next", "--no-fetch", "--here").want(t, 0, "branch stacked has no commit since it was made", "worktree "+tree)

	fix.commitIn(tree, sliceCommit{message: "unlanded", files: map[string]string{"own.txt": "own\n"}})
	fix.in(tree, runStart, "third", "--no-fetch", "--card", "T-2", "--here").
		want(t, 1, "branch next has commits that are not on refs/remotes/origin/main", "`jst start third --card T-2` starts it in a new worktree")
	fix.noBranch("third")
	if got := fix.branchOf(tree); got != "next" {
		t.Fatalf("the worktree moved to %s", got)
	}
}

// Uncommitted changes and untracked files git does not ignore refuse --here (exit 1); an ignored
// file does not.
func TestStartHereRefusesUncommittedWork(t *testing.T) {
	fix, tree := hereFixture(t)
	fix.write(tree, "first.txt", "edited\n")
	fix.in(tree, runStart, "second", "--no-fetch", "--card", "T-2", "--here").
		want(t, 1, "uncommitted changes or untracked files", "`jst start second --card T-2` starts it in a new worktree")
	fix.git(tree, "checkout", "--", "first.txt")
	fix.write(tree, "new.txt", "untracked\n")
	fix.in(tree, runStart, "second", "--no-fetch", "--here").want(t, 1, "uncommitted changes or untracked files")
	fix.noBranch("second")
	if err := os.Remove(filepath.Join(tree, "new.txt")); err != nil {
		t.Fatal(err)
	}
	fix.exclude("*.log")
	fix.write(tree, "build.log", "ignored\n")
	fix.in(tree, runStart, "second", "--no-fetch", "--here").want(t, 0, "worktree "+tree)
}

// A card held by a branch checked out in another worktree is refused (exit 1) and nothing is made;
// one held only by the branch this worktree leaves is not.
func TestStartHereRefusesACardHeldElsewhere(t *testing.T) {
	fix, tree := hereFixture(t)
	other := filepath.Join(fix.base, "other-tree")
	fix.start("holder", "--no-fetch", "--card", "T-2", "--path", other).want(t, 0)
	fix.in(tree, runStart, "second", "--no-fetch", "--card", "T-2", "--here").
		want(t, 1, "card T-2 is held by branch holder, checked out in "+other)
	fix.noBranch("second")
	if got := fix.branchOf(tree); got != "first" {
		t.Fatalf("the worktree moved to %s", got)
	}
	fix.in(tree, runStart, "first-more", "--no-fetch", "--card", "T-1", "--here").want(t, 0, "work for T-1", "worktree "+tree)
	fix.cardsHeld(fix.root).want(t, 0, "T-1\tbranch first-more\t"+tree)
}

// A NAME that is already a branch is the request's fault (exit 2): a branch is never bound again.
func TestStartHereNeverRebindsABranch(t *testing.T) {
	fix, tree := hereFixture(t)
	fix.git(fix.root, "branch", "taken", "main")
	fix.git(fix.root, "config", "branch.taken.jstCard", "T-9")
	fix.in(tree, runStart, "taken", "--no-fetch", "--card", "T-2", "--here").want(t, 2, "the branch taken is already there")
	if got := fix.git(fix.root, "config", "--get-all", "branch.taken.jstCard"); got != "T-9" {
		t.Fatalf("binding %q", got)
	}
	if got := fix.branchOf(tree); got != "first" {
		t.Fatalf("the worktree moved to %s", got)
	}
}

// The default branch and a detached HEAD are never left; --here takes no --path.
func TestStartHereRefusesTheDefaultBranchADetachedHeadAndAPath(t *testing.T) {
	fix, tree := hereFixture(t)
	fix.in(fix.root, runStart, "second", "--no-fetch", "--here").want(t, 1, "on the default branch main")
	fix.git(tree, "switch", "-q", "--detach")
	fix.in(tree, runStart, "second", "--no-fetch", "--here").want(t, 1, "HEAD is detached")
	fix.git(tree, "switch", "-q", "first")
	fix.in(tree, runStart, "second", "--here", "--path", "x").want(t, 2, "takes no --path")
	fix.noBranch("second")
}

// A switch that fails leaves the worktree on its old branch, and the new branch made and bound but
// checked out nowhere, so its card is not held; the message says how to go on.
func TestStartHereWhoseSwitchFailsSaysWhatIsLeft(t *testing.T) {
	fix, tree := hereFixture(t)
	saved := bound
	t.Cleanup(func() { bound = saved })
	lock := filepath.Join(fix.git(tree, "rev-parse", "--absolute-git-dir"), "index.lock")
	bound = func(string) { fix.write(filepath.Dir(lock), filepath.Base(lock), "") }
	fix.in(tree, runStart, "second", "--no-fetch", "--card", "T-2", "--here").
		want(t, 1, "git switch second failed", "still on first", "branch second is kept with its binding",
			"`git switch second` here", "jst tidy --fix --branch second")
	if got := fix.branchOf(tree); got != "first" {
		t.Fatalf("the worktree is on %s", got)
	}
	if got := fix.git(fix.root, "config", "--get-all", "branch.second.jstCard"); got != "T-2" {
		t.Fatalf("binding %q", got)
	}
	if held := fix.cardsHeld(fix.root); strings.Contains(held.stdout, "T-2") {
		t.Fatalf("T-2 is held: %s", held.stdout)
	}
}
