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
	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/clonestate"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/doctor"
)

const startUsage = "usage: jst start NAME [--card ID]... [--from REF] [--path DIR] [--no-fetch]"

// notInSlug is what a branch name loses in its worktree folder's name.
var notInSlug = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// startRequest is what `jst start` was asked.
type startRequest struct {
	name, from, path string
	noFetch          bool
	// cards are the cards the new branch is work for: its binding (internal/cardbinding).
	cards []string
}

func runStart(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	var request startRequest
	positional, err := parseArgs(args, map[string]*bool{"--no-fetch": &request.noFetch},
		map[string]*string{"--from": &request.from, "--path": &request.path}, map[string]*[]string{"--card": &request.cards})
	switch {
	case errors.Is(err, errHelp):
		fmt.Fprintln(stdout, startUsage)
		return 0
	case err == nil && len(positional) != 1:
		err = fmt.Errorf("one branch name, not %d", len(positional))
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
	// The binding is written whole, in one git operation, before the branch exists: a start stopped
	// at any point leaves either no branch or a branch with its whole binding, never a usable branch
	// bound to part of its cards. Set even without --card: a binding a deleted branch of this name
	// left behind is not this one's.
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	if err := cardbinding.Set(ctx, main.git, request.name, request.cards); err != nil {
		return failed("%v", err)
	}
	if err := addWorktree(main, request.name, path, pinned); err != nil {
		// No branch: the binding names cards for a branch that is not there; the next start of the
		// name sets its own.
		_ = cardbinding.Set(ctx, main.git, request.name, nil)
		return failed("git worktree add failed: %s", gitSaid(err, 300))
	}
	short, _ := main.line("rev-parse", "--short", pinned)
	fmt.Fprintf(stdout, "branch %s on %s (%s), worktree %s\n", request.name, base, short, path)
	if len(request.cards) > 0 {
		fmt.Fprintf(stdout, "branch %s is work for %s (jst land, jst review and jst brief read it)\n", request.name, strings.Join(request.cards, ", "))
	}
	rememberClone(where.main, stdout)
	fmt.Fprintf(stdout, "cd %s\n", path)
	return nil
}

// addWorktree makes the branch at commit and its worktree at path (a test makes it fail).
var addWorktree = func(main repo, name, path, commit string) error {
	_, err := main.run("worktree", "add", "--quiet", "--no-track", "-b", name, path, commit)
	return err
}

// knownCards refuses (exit 2) a card that has no card file at commit, by the `cards` section of
// jackstay.json at that commit (its `extends` applied): a branch is bound only to cards that exist
// where it starts, judged by the rules there.
func knownCards(main repo, commit string, ids []string) error {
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
