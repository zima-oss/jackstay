package branch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/clonestate"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/doctor"
)

const startUsage = "usage: jst start NAME [--card ID]... [--exclusive | --shared] [--from REF] [--path DIR] [--no-fetch]"

// notInSlug is what a branch name loses in its worktree folder's name.
var notInSlug = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// startRequest is what `jst start` was asked.
type startRequest struct {
	name, from, path string
	noFetch          bool
	// cards are the cards the new branch is work for: its binding (internal/cardbinding).
	cards []string
	// exclusive refuses a card another branch holds, and shared binds it with a warning, whatever
	// cards.exclusive says.
	exclusive, shared bool
	// marker, when set, begins the message of an empty commit the branch starts with, on the start
	// commit; the branch's name follows it (`jst batch new` gives `Batch: `).
	marker string
}

func runStart(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	var request startRequest
	positional, err := parseArgs(args, map[string]*bool{"--no-fetch": &request.noFetch, "--exclusive": &request.exclusive, "--shared": &request.shared},
		map[string]*string{"--from": &request.from, "--path": &request.path}, map[string]*[]string{"--card": &request.cards})
	switch {
	case errors.Is(err, errHelp):
		fmt.Fprintln(stdout, startUsage)
		return 0
	case err == nil && len(positional) != 1:
		err = fmt.Errorf("one branch name, not %d", len(positional))
	case err == nil && request.exclusive && request.shared:
		err = errBothModes
	}
	if err != nil {
		fmt.Fprintf(stderr, "jst start: %v\n%s\n", err, startUsage)
		return 2
	}
	request.name, request.cards = positional[0], unique(request.cards)
	workDir, err := os.Getwd()
	if err != nil {
		return finish("start", refused("%v", err), stderr)
	}
	return finish("start", start(request, workDir, stdout), stderr)
}

// slug is a branch name as a folder's name (`feat/new-thing` is `feat-new-thing`).
func slug(name string) string {
	if made := strings.Trim(notInSlug.ReplaceAllString(name, "-"), "-."); made != "" {
		return made
	}
	return "work"
}

func start(request startRequest, workDir string, stdout io.Writer) error {
	where, err := locate(workDir)
	if err != nil {
		return err
	}
	main := at(where.main)
	if strings.HasPrefix(request.name, "-") || !main.succeeds("check-ref-format", "--branch", request.name) {
		return refused("%q is not a branch name git accepts", request.name)
	}
	if err := main.nameIsFree(request.name); err != nil {
		return err
	}
	if !request.noFetch {
		if err := where.fetch(stdout); err != nil {
			return err
		}
	}
	base := request.from
	if base == "" {
		// The default branch as fetched, not a local `main` that may be days old; with no remote at
		// all, the local default branch is the only one there is.
		found, err := where.defaultBranch(where.remote != "")
		if err != nil {
			return refused("%v", err)
		}
		base = found.Ref
	} else if strings.HasPrefix(base, "-") || !main.succeeds("rev-parse", "--verify", "--quiet", base+"^{commit}") {
		return refused("%s is not a commit here", base)
	}
	// One commit for the card rules, their files and the worktree: a fetch or a moving ref between
	// them cannot judge the cards by one revision and start the branch on another.
	pinned, err := main.line("rev-parse", "--verify", "--quiet", base+"^{commit}")
	if err != nil || pinned == "" {
		return refused("%s is not a commit here", base)
	}
	exclusive := false
	if len(request.cards) > 0 {
		policy, err := cardPolicy(where.root)
		if err != nil {
			return err
		}
		if err := bindable(policy, main, request.name, pinned, request.cards); err != nil {
			return err
		}
		exclusive = refusesHeld(policy, request.exclusive, request.shared)
	}
	commit := pinned
	if request.marker != "" {
		// Made before the branch, so the branch is born holding it: no worktree, nothing checked out.
		if commit, err = main.markedCommit(pinned, request.marker+request.name); err != nil {
			return err
		}
	}
	path := request.path
	if path == "" {
		_, loaded, err := config.Load(where.main, []string{"worktrees"})
		if err != nil {
			return refused("%v", err)
		}
		// worktrees.dir is relative to the main checkout, and may leave it (`../wt`).
		if dir, _ := loaded.Section("worktrees")["dir"].(string); dir != "" {
			path = filepath.Join(where.main, dir, slug(request.name))
		}
	}
	if path == "" {
		inside := filepath.Join(".claude", "worktrees", slug(request.name))
		if main.succeeds("check-ignore", "-q", inside) {
			path = filepath.Join(where.main, inside)
		} else {
			path = filepath.Join(where.main+"-worktrees", slug(request.name))
		}
	}
	if path, err = absolute(path); err != nil {
		return refused("%v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return refused("%s is already there", path)
	}
	// The branch, its binding and its worktree are made holding the name's clone-wide lock, which
	// `jst tidy --fix` holds from its last look at a branch to its deletion and the binding's: tidy
	// never judges a branch this start has made and not yet checked out.
	// With --card, each card's clone-wide lock too, after the name's and held to the worktree: a
	// card's holders are read and its new holder checked out while no other start of it can look.
	locks, err := takeLocks(startLockTime, main.git, request.name, request.cards)
	if err != nil {
		return err
	}
	defer release(locks)
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	holders, unread, err := makeBranch(ctx, main, request, commit, exclusive)
	if err != nil {
		sayHeld(stdout, holders)
		return err
	}
	// Where refs are files that fold case, git spells a prefix the name shares with another branch as
	// that one does. HEAD, and a batch's first commit, must hold the name git lists: packed refs are
	// read by their exact names.
	made, err := main.listed(request.name)
	if err != nil && codeOf(err) != 2 { // 2: deleted since, which git worktree add says
		return failed("branch %s is made, and its name cannot be read back (%v): `jst tidy --fix --branch %s` removes it, then start again",
			request.name, err, request.name)
	}
	if err == nil && made != request.name {
		request.name = made
		if request.marker != "" {
			before := commit
			if commit, err = main.markedCommit(pinned, request.marker+made); err != nil {
				return err
			}
			if _, err := main.run("update-ref", "refs/heads/"+made, commit, before); err != nil {
				return failed("the first commit of %s cannot be written: %s", made, gitSaid(err, 300))
			}
		}
	}
	short, _ := main.line("rev-parse", "--short", pinned)
	fmt.Fprintf(stdout, "branch %s on %s (%s)\n", request.name, base, short)
	if request.marker != "" {
		marked, _ := main.line("rev-parse", "--short", commit)
		fmt.Fprintf(stdout, "%s: its first commit %s\n", request.marker+request.name, marked)
	}
	bound(request.name)
	// The worktree on the branch, still holding the locks, which git inherits: a start that ends
	// while git goes on (git runs in a group of its own) leaves them held until git and its hooks
	// have ended too, so no other start reads the card's holders, or tidy the name, before the
	// worktree is there. A failure (a post-checkout hook's included) keeps the branch and its
	// binding, and says what is there; a branch deleted by hand since `git branch` takes its
	// binding with it.
	adding := main
	for _, one := range locks {
		adding.git.Inherit = append(adding.git.Inherit, one.Inherited())
	}
	if _, err := adding.run("worktree", "add", "--quiet", path, request.name); err != nil {
		left := "no worktree was made"
		if _, statErr := os.Lstat(path); statErr == nil {
			left = "the worktree " + path + " is there"
		}
		if !main.succeeds("rev-parse", "--verify", "--quiet", "refs/heads/"+request.name) {
			if unsetErr := cardbinding.Set(ctx, main.git, request.name, nil); unsetErr != nil {
				return failed("git worktree add failed: %s\nbranch %s is gone (deleted since it was made), and its binding "+
					"cannot be removed (%v); %s", gitSaid(err, 300), request.name, unsetErr, left)
			}
			return failed("git worktree add failed: %s\nbranch %s is gone (deleted since it was made); its binding is removed, "+
				"and %s: start again", gitSaid(err, 300), request.name, left)
		}
		return failed("git worktree add failed: %s\nbranch %s is kept with its binding, and %s: finish it there, or "+
			"`jst tidy --fix --branch %s` removes what is finished", gitSaid(err, 300), request.name, left, request.name)
	}
	fmt.Fprintf(stdout, "worktree %s\n", path)
	checkedOut(request.name)
	rememberClone(where.main, stdout)
	if len(request.cards) > 0 {
		sayBound(stdout, request.name, request.cards, holders)
		if unread != nil {
			fmt.Fprintln(stdout, unreadHolders(request.cards, unread))
		}
	}
	fmt.Fprintf(stdout, "cd %s\n", path)
	return nil
}

// makeBranch makes the branch at commit and writes its binding; the caller holds the name's lock
// (cardbinding.Lock) and the cards' (cardbinding.LockCards). It gives the cards' other holders and
// why some could not be read, for the caller to say; with exclusive either is a refusal (refuseHeld),
// nothing written.
//  1. a branch of the name already there (made by another start) is refused, nothing written;
//  2. with --card, a clone folder that cannot be written is refused before the branch is made;
//  3. a binding a deleted branch of the name left is removed, whatever its file holds: no branch
//     has the name, and this start holds it;
//  4. the branch alone (`git branch`);
//  5. with --card, the whole binding in one write.
//
// Stopped between 4 and 5, the branch has no binding, never part of one or another's.
func makeBranch(ctx context.Context, main repo, request startRequest, commit string, exclusive bool) (holders []cardbinding.Holding, unread *cardbinding.UnreadableError, err error) {
	if err := main.nameIsFree(request.name); err != nil {
		return nil, nil, err
	}
	if len(request.cards) > 0 {
		if err := cardbinding.Ready(ctx, main.git, request.name); err != nil {
			return nil, nil, failed("%v", err)
		}
		if holders, unread, err = holdersOf(ctx, main, request.name, request.cards); err != nil {
			return nil, nil, err
		}
		if exclusive {
			if err := refuseHeld(request.cards, holders, unread); err != nil {
				return holders, nil, err
			}
		}
	}
	if err := cardbinding.Set(ctx, main.git, request.name, nil); err != nil {
		return nil, nil, failed("%v", err)
	}
	if _, err := main.run("branch", "--no-track", request.name, commit); err != nil {
		return nil, nil, failed("git branch %s failed: %s", request.name, gitSaid(err, 300))
	}
	if len(request.cards) > 0 {
		if err := bindCards(ctx, main.git, request.name, request.cards); err != nil {
			return nil, nil, failed("branch %s is made but bound to no card (%v): `jst tidy --fix --branch %s` removes it, then start again",
				request.name, err, request.name)
		}
	}
	return holders, unread, nil
}

// markedCommit is an empty commit on the commit parent, with message.
func (here repo) markedCommit(parent, message string) (string, error) {
	commit, err := here.line("commit-tree", parent+"^{tree}", "-p", parent, "-m", message)
	if err != nil {
		return "", failed("the commit %q cannot be made: %s", message, gitSaid(err, 300))
	}
	if !treeID.MatchString(commit) {
		return "", unexpected("git commit-tree gave %q, not a commit", commit)
	}
	return commit, nil
}

// nameIsFree refuses (exit 2) a new branch whose name is taken.
func (here repo) nameIsFree(name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	listed, err := cardbinding.Listed(ctx, here.git, name)
	switch {
	case err != nil:
		return failed("%v", err)
	case listed != "":
		return refused("the branch %s is already there (`jst tidy --branch %s` says whether it is finished)", listed, listed)
	}
	return nil
}

// bound runs between the binding and the worktree, under the lock (a test runs a tidy there).
var bound = func(string) {}

// checkedOut runs after the worktree is made, still under the lock (a test runs a tidy there).
var checkedOut = func(string) {}

// short is a commit's first ten characters.
func short(commit string) string { return commit[:min(10, len(commit))] }

// accountSettings is the Claude Code settings whose sandbox is read (tests give their own).
var accountSettings = doctor.SettingsPath

// rememberClone adds the clone whose main checkout is main to its project's known clones, and says
// so when the list cannot be written, or when Claude Code's sandbox, by its settings, may not write
// a clone folder added now. A worktree is made either way: the list only serves that sandbox's grant.
func rememberClone(main string, stdout io.Writer) {
	common, added, err := clonestate.RememberHere(main)
	switch {
	case err != nil:
		fmt.Fprintf(stdout, "this clone could not be added to the known clones: %v; in Claude Code, `jst setup`, run once "+
			"outside the sandbox, adds it\n", err)
	case added && !doctor.CloneStateGranted(accountSettings(), common):
		fmt.Fprintf(stdout, "jackstay must be able to write %s, and Claude Code's sandbox may not yet: in Claude Code, `jst setup`, "+
			"run once outside the sandbox, grants it\n", clonestate.Folder(common))
	}
}
