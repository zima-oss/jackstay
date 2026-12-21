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
	if len(request.cards) > 0 {
		_, loaded, err := config.Load(where.main, []string{"cards"})
		if err != nil {
			return refused("%v", err)
		}
		if err := knownCards(main, loaded.Section("cards"), base, request.cards); err != nil {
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
	if _, err := main.run("worktree", "add", "--quiet", "--no-track", "-b", request.name, path, base); err != nil {
		return failed("git worktree add failed: %s", gitSaid(err, 300))
	}
	short, _ := main.line("rev-parse", "--short", base)
	fmt.Fprintf(stdout, "branch %s on %s (%s), worktree %s\n", request.name, base, short, path)
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	// Set even without --card: a binding a deleted branch of this name left behind is not this one's.
	if err := cardbinding.Set(ctx, main.git, request.name, request.cards); err != nil {
		return failed("%v", err)
	}
	if len(request.cards) > 0 {
		fmt.Fprintf(stdout, "branch %s is work for %s (jst land, jst review and jst brief read it)\n", request.name, strings.Join(request.cards, ", "))
	}
	rememberClone(where.main, stdout)
	fmt.Fprintf(stdout, "cd %s\n", path)
	return nil
}

// knownCards refuses (exit 2) a card that has no card file at base by the `cards` section: a
// branch is bound only to cards that exist where it starts.
func knownCards(main repo, section map[string]any, base string, ids []string) error {
	if section == nil {
		return refused("--card needs a `cards` section in jackstay.json: this project has not taken up the Card line")
	}
	rules, err := cards.FromSection(section)
	if err != nil {
		return refused("cards: %v", err)
	}
	listed, err := main.run("ls-tree", "-r", "-z", "--name-only", "--full-tree", base, "--", rules.Dir)
	if err != nil {
		return refused("the card files at %s cannot be read: %s", base, gitSaid(err, 300))
	}
	known := rules.Known(splitNames(listed))
	for _, id := range ids {
		if !known[id] {
			return refused("card %q has no card file in %s at %s", id, rules.Dir, base)
		}
	}
	return nil
}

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
