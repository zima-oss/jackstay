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
	"slices"
	"strings"
	"unicode"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/clonestate"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/doctor"
	"github.com/zima-oss/jackstay/internal/flock"
)

const startUsage = "usage: jst start NAME [--card ID]... [--from REF] [--path DIR | --here] [--no-fetch]"

// notInSlug is what a branch name loses in its worktree folder's name.
var notInSlug = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// startRequest is what `jst start` was asked.
type startRequest struct {
	name, from, path string
	noFetch          bool
	// here moves the checkout the command runs in to the new branch, in place of a new worktree
	// (startHere).
	here bool
	// reuse is the checkout --here moves: a card held only by its branch is not held elsewhere.
	reuse string
	// cards are the cards the new branch is work for: its binding (internal/cardbinding).
	cards []string
	// marker, when set, is the message of an empty commit the branch starts with, on the start
	// commit (`jst batch new` gives `Batch: NAME`).
	marker string
}

func runStart(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	var request startRequest
	positional, err := parseArgs(args, map[string]*bool{"--no-fetch": &request.noFetch, "--here": &request.here},
		map[string]*string{"--from": &request.from, "--path": &request.path}, map[string]*[]string{"--card": &request.cards})
	switch {
	case errors.Is(err, errHelp):
		fmt.Fprintln(stdout, startUsage)
		return 0
	case err == nil && len(positional) != 1:
		err = fmt.Errorf("one branch name, not %d", len(positional))
	case err == nil && request.here && request.path != "":
		err = errors.New("--here keeps this checkout, so it takes no --path")
	}
	if err != nil {
		fmt.Fprintf(stderr, "jst start: %v\n%s\n", err, startUsage)
		return 2
	}
	request.name = positional[0]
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
	if main.succeeds("rev-parse", "--verify", "--quiet", "refs/heads/"+request.name) {
		return refused("the branch %s is already there (`jst tidy --branch %s` says whether it is finished)", request.name, request.name)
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
	if len(request.cards) > 0 {
		if err := knownCards(main, pinned, request.cards); err != nil {
			return err
		}
	}
	if request.here {
		return startHere(where, main, request, base, pinned, stdout)
	}
	commit := pinned
	if request.marker != "" {
		// Made before the branch, so the branch is born holding it: no worktree, nothing checked out.
		if commit, err = main.line("commit-tree", pinned+"^{tree}", "-p", pinned, "-m", request.marker); err != nil {
			return failed("the commit %q cannot be made: %s", request.marker, gitSaid(err, 300))
		}
		if !treeID.MatchString(commit) {
			return unexpected("git commit-tree gave %q, not a commit", commit)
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
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	held, err := lockName(ctx, main.git, request.name)
	if err != nil {
		return failed("%v", err)
	}
	defer held.Release()
	// With --card, each card's clone-wide lock too, after the name's and held to the worktree: the
	// card is judged free and its new holder checked out while no other start of it can look.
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
	short, _ := main.line("rev-parse", "--short", pinned)
	fmt.Fprintf(stdout, "branch %s on %s (%s)\n", request.name, base, short)
	if request.marker != "" {
		marked, _ := main.line("rev-parse", "--short", commit)
		fmt.Fprintf(stdout, "%s: its first commit %s\n", request.marker, marked)
	}
	if len(request.cards) > 0 {
		fmt.Fprintf(stdout, "branch %s is work for %s (jst land, jst review and jst brief read it)\n", request.name, strings.Join(request.cards, ", "))
	}
	bound(request.name)
	// The worktree on the branch, still holding the locks, which git inherits: a start that ends
	// while git goes on (git runs in a group of its own) leaves them held until git and its hooks
	// have ended too, so no other start finds the card free, or tidy the name, before the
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
					"cannot be unset (%v); %s", gitSaid(err, 300), request.name, unsetErr, left)
			}
			return failed("git worktree add failed: %s\nbranch %s is gone (deleted since it was made); its binding is unset, "+
				"and %s: start again", gitSaid(err, 300), request.name, left)
		}
		return failed("git worktree add failed: %s\nbranch %s is kept with its binding, and %s: finish it there, or "+
			"`jst tidy --fix --branch %s` removes what is finished", gitSaid(err, 300), request.name, left, request.name)
	}
	fmt.Fprintf(stdout, "worktree %s\n", path)
	checkedOut(request.name)
	rememberClone(where.main, stdout)
	fmt.Fprintf(stdout, "cd %s\n", path)
	return nil
}

// makeBranch makes the branch at commit and writes its binding; the caller holds the name's lock
// (cardbinding.Lock) and the cards' (cardbinding.LockCards):
//  1. a branch of the name already there (made by another start) is refused, nothing written; so
//     is a card another branch holds (cardsFree);
//  2. a binding a deleted branch of the name left (a tidy stopped between the two) is unset: no
//     branch has the name, and this start holds it;
//  3. the branch alone (`git branch`);
//  4. with --card, the whole list in one write.
//
// Stopped between 3 and 4, the branch has no binding, never part of one or another's.
func makeBranch(ctx context.Context, main repo, request startRequest, commit string) error {
	if main.succeeds("rev-parse", "--verify", "--quiet", "refs/heads/"+request.name) {
		return refused("the branch %s is already there (`jst tidy --branch %s` says whether it is finished)", request.name, request.name)
	}
	if err := cardsFree(ctx, main, request.cards, request.reuse); err != nil {
		return err
	}
	if err := cardbinding.Set(ctx, main.git, request.name, nil); err != nil {
		return failed("%v", err)
	}
	if _, err := main.run("branch", "--no-track", request.name, commit); err != nil {
		return failed("git branch %s failed: %s", request.name, gitSaid(err, 300))
	}
	if len(request.cards) > 0 {
		if err := bindCards(ctx, main.git, request.name, request.cards); err != nil {
			return failed("branch %s is made but bound to no card (%v): `jst tidy --fix --branch %s` removes it, then start again",
				request.name, err, request.name)
		}
	}
	return nil
}

// cardsFree refuses (exit 1) a card of ids that a branch checked out in a worktree of this clone is
// bound to (cardbinding.Held), naming the branch and the worktree; the caller holds the cards'
// locks, so no other start makes a holder before it is done. A card held in the checkout reuse
// ("" none) is not refused: --here moves that checkout off the branch that holds it.
func cardsFree(ctx context.Context, main repo, ids []string, reuse string) error {
	if len(ids) == 0 {
		return nil
	}
	holdings, err := cardbinding.Held(ctx, main.git)
	if err != nil {
		return failed("the held cards cannot be read: %v", err)
	}
	var taken []string
	for _, holding := range holdings {
		if slices.Contains(ids, holding.Card) && !sameFolder(holding.Worktree, reuse) {
			taken = append(taken, fmt.Sprintf("card %s is held by branch %s, checked out in %s", holding.Card, holding.Branch, holding.Worktree))
		}
	}
	if len(taken) > 0 {
		return failed("%s\na card has one branch at a time in this clone: work there, or once that branch is landed "+
			"`jst tidy --fix` removes its worktree and frees the card (`jst cards held` lists them)", strings.Join(taken, "\n"))
	}
	return nil
}

// bound runs between the binding and the worktree, under the lock (a test runs a tidy there).
var bound = func(string) {}

// checkedOut runs after the worktree is made, still under the lock (a test runs a tidy there).
var checkedOut = func(string) {}

// lockName is cardbinding.Lock (a test runs another start before it).
var lockName = cardbinding.Lock

// bindCards writes the binding (a test makes it stop).
var bindCards = cardbinding.Set

// knownCards refuses (exit 2) an ID a binding cannot hold (a comma or a space), and a card that has no card file at commit, by the `cards` section of
// jackstay.json at that commit (its `extends` applied): a branch is bound only to cards that exist
// where it starts, judged by the rules there.
func knownCards(main repo, commit string, ids []string) error {
	for _, id := range ids {
		if strings.ContainsFunc(id, func(char rune) bool { return char == ',' || unicode.IsSpace(char) }) {
			return refused("card %q has a comma or a space, which a binding cannot hold (branch.NAME.jstCard joins IDs by commas)", id)
		}
	}
	section, err := cardsSectionAt(main, commit)
	if err != nil {
		return refused("jackstay.json at %s cannot be read: %v", short(commit), err)
	}
	if section == nil {
		return refused("--card needs a `cards` section in jackstay.json at %s: this project has not taken up the Card line", short(commit))
	}
	rules, err := cards.FromSection(section)
	if err != nil {
		return refused("cards: %v", err)
	}
	listed, err := main.run("ls-tree", "-r", "-z", "--name-only", "--full-tree", commit, "--", rules.Dir)
	if err != nil {
		return refused("the card files at %s cannot be read: %s", short(commit), gitSaid(err, 300))
	}
	known := rules.Known(splitNames(listed))
	for _, id := range ids {
		if !known[id] {
			return refused("card %q has no card file in %s at %s", id, rules.Dir, short(commit))
		}
	}
	return nil
}

// cardsSectionAt is the `cards` section of jackstay.json at commit, its `extends` read at the same
// commit (nil without the file or the section).
func cardsSectionAt(main repo, commit string) (map[string]any, error) {
	read := func(relative string) ([]byte, bool, error) {
		if !main.succeeds("cat-file", "-e", commit+":"+relative) {
			return nil, false, nil
		}
		data, err := main.run("show", commit+":"+relative)
		return data, err == nil, err
	}
	data, exists, err := read("jackstay.json")
	if err != nil || !exists {
		return nil, err
	}
	loaded, _, err := config.ResolveData(data, read)
	if err != nil {
		return nil, err
	}
	return loaded.Section("cards"), nil
}

// short is a commit's first ten characters.
func short(commit string) string { return commit[:min(10, len(commit))] }

// accountSettings is the Claude Code settings whose sandbox is read (tests give their own).
var accountSettings = doctor.SettingsPath

// rememberClone adds the clone whose main checkout is main to its project's known clones; the
// first time, when the sandbox may not write its clone folder yet, it says that `jst setup` must
// run once outside it. A worktree is made either way: the list only serves the sandbox grant.
func rememberClone(main string, stdout io.Writer) {
	common, added, err := clonestate.RememberHere(main)
	switch {
	case err != nil:
		fmt.Fprintf(stdout, "this clone could not be added to the known clones (%v): `jst setup` adds it, run once outside the sandbox\n", err)
	case added && !doctor.CloneStateGranted(accountSettings(), common):
		fmt.Fprintf(stdout, "the sandbox may not write this clone's folder %s yet: run `jst setup` once outside the sandbox\n",
			clonestate.Folder(common))
	}
}
