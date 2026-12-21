package branch

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/zima-oss/jackstay/internal/branchdone"
	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/flock"
)

// startHere is `jst start NAME --here`: the checkout the command runs in moves to a new branch NAME
// at commit, bound to the request's cards, in place of a branch whose work is done
// (docs/design/implementation.md section 4.1). It holds the locks start holds, in start's order
// (the name's, then the cards'), from its look at the held cards to the switch: the branch and its
// binding are made first (makeBranch), then the checkout switches to it. Stopped between the two,
// the new branch has its binding and is checked out nowhere, so it holds no card, and the checkout
// is still on its old branch, whose card it still holds: nothing is half bound.
func startHere(where place, main repo, request startRequest, base, commit string, stdout io.Writer) error {
	old, err := reusable(where, request, stdout)
	if err != nil {
		return err
	}
	request.reuse = where.root
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	held, err := lockName(ctx, main.git, request.name)
	if err != nil {
		return failed("%v", err)
	}
	defer held.Release()
	locks := []*flock.File{held}
	if len(request.cards) > 0 {
		cardLocks, err := cardbinding.LockCards(ctx, main.git, request.cards)
		if err != nil {
			return failed("%v", err)
		}
		defer func() {
			for _, one := range cardLocks {
				one.Release()
			}
		}()
		locks = append(locks, cardLocks...)
	}
	if err := makeBranch(ctx, main, request, commit); err != nil {
		return err
	}
	short, _ := main.line("rev-parse", "--short", commit)
	fmt.Fprintf(stdout, "branch %s on %s (%s)\n", request.name, base, short)
	if len(request.cards) > 0 {
		fmt.Fprintf(stdout, "branch %s is work for %s (jst land, jst review and jst brief read it)\n", request.name, strings.Join(request.cards, ", "))
	}
	bound(request.name)
	// The switch holds the locks too, which git inherits, as start's worktree add does.
	switching := at(where.root)
	for _, one := range locks {
		switching.git.Inherit = append(switching.git.Inherit, one.Inherited())
	}
	if _, err := switching.run("switch", "--quiet", request.name); err != nil {
		// git switch also fails when only its post-checkout hook did: the switch is then done.
		if now, _, readErr := cardbinding.Current(ctx, at(where.root).git); readErr == nil && now == request.name {
			return failed("git switch %s failed: %s\nthis checkout is on %s with its binding all the same (a hook failed after "+
				"the switch); %s is checked out nowhere and keeps its binding", request.name, gitSaid(err, 300), request.name, old)
		}
		return failed("git switch %s failed: %s\nthis checkout is still on %s; branch %s is kept with its binding and checked out "+
			"nowhere, so it holds no card: `git switch %s` here once that is mended, or `jst tidy --fix --branch %s` removes it",
			request.name, gitSaid(err, 300), old, request.name, request.name, request.name)
	}
	// The line jst start gives a new worktree, so a reader of start's output finds this one too.
	fmt.Fprintf(stdout, "worktree %s\n", where.root)
	fmt.Fprintf(stdout, "branch %s is checked out nowhere now: it keeps its binding, and `jst tidy --fix` removes it\n", old)
	checkedOut(request.name)
	rememberClone(where.main, stdout)
	return nil
}

// reusable is the branch checked out where the command runs when --here may leave it; otherwise
// why not (exit 1), naming the new worktree to start instead. It may leave a clean checkout
// (nothing uncommitted, no untracked file git does not ignore) whose branch is finished by tidy's
// rule (merged, or adds nothing: branchdone.ByGit) or has no commit since it was made (unmoved).
// A detached HEAD and the default branch are never left.
func reusable(where place, request startRequest, stdout io.Writer) (string, error) {
	here := at(where.root)
	instead := "`" + newWorktree(request) + "` starts it in a new worktree instead"
	status, err := here.run("status", "--porcelain", "-z", "--untracked-files=normal")
	if err != nil {
		return "", failed("git status failed: %s", gitSaid(err, 300))
	}
	if len(status) > 0 {
		return "", failed("this checkout has uncommitted changes or untracked files (`git status` lists them): commit them, "+
			"or %s", instead)
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	old, _, err := cardbinding.Current(ctx, here.git)
	if err != nil {
		return "", failed("%v", err)
	}
	if old == "" {
		return "", failed("this checkout's HEAD is detached: --here leaves only a branch whose work is done; %s", instead)
	}
	named, err := where.defaultBranch(where.remote != "")
	if err != nil {
		return "", refused("%v", err)
	}
	if old == named.Short {
		return "", failed("this checkout is on the default branch %s, which --here never leaves; %s", old, instead)
	}
	tip, err := here.line("rev-parse", "--verify", "--quiet", "refs/heads/"+old+"^{commit}")
	if err != nil || tip == "" {
		return "", unexpected("branch %s, checked out here, has no commit git can name", old)
	}
	asked := branchdone.Repo{Dir: where.root}
	if _, why, done := branchdone.ByGit(ctx, asked, asked.Defaults(ctx, named), tip); done {
		fmt.Fprintf(stdout, "branch %s is finished (%s)\n", old, why)
		return old, nil
	}
	if unmoved(here, old, tip) {
		fmt.Fprintf(stdout, "branch %s has no commit since it was made\n", old)
		return old, nil
	}
	return "", failed("branch %s has commits that are not on %s, and merging it would change files: its work is not landed. "+
		"Land it first (then `jst sync` or a fetch shows it merged), or %s", old, named.Ref, instead)
}

// unmoved says whether branch is still at the commit it was made on: the oldest entry of its
// reflog is its making (git's "branch: Created from …") at tip. Without that entry (no reflog, or
// one expired) it is not shown, and false.
func unmoved(here repo, branch, tip string) bool {
	out, err := here.run("reflog", "show", "--format=%H%x00%gs", "refs/heads/"+branch, "--")
	if err != nil {
		return false
	}
	entries := strings.Split(strings.TrimSpace(string(out)), "\n")
	hash, subject, _ := strings.Cut(entries[len(entries)-1], "\x00")
	return hash == tip && strings.HasPrefix(subject, "branch: Created from ")
}

// newWorktree is the start that makes NAME in a new worktree instead of --here.
func newWorktree(request startRequest) string {
	words := []string{"jst start", request.name}
	for _, id := range request.cards {
		words = append(words, "--card", id)
	}
	return strings.Join(words, " ")
}

// sameFolder says whether two paths name one folder, links followed (false when one is "").
func sameFolder(one, other string) bool {
	if one == "" || other == "" {
		return false
	}
	return realFolder(one) == realFolder(other)
}

func realFolder(place string) string {
	if resolved, err := filepath.EvalSymlinks(place); err == nil {
		return resolved
	}
	return filepath.Clean(place)
}
