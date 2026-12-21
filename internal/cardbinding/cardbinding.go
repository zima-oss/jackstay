// Package cardbinding is a branch's binding to the cards it is work for: the git config key
// `branch.<name>.jstCard`, one value, the IDs joined by commas, which `jst start NAME --card ID` writes
// (docs/design/implementation.md, section 4.1). The binding lives in the clone's git config and
// nowhere else; `jst tidy` unsets it with the branch, and both hold the name's Lock while they do.
// `jst land`, `jst review` and `jst brief` read it for their defaults.
package cardbinding

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/flock"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/project"
	"github.com/zima-oss/jackstay/internal/series"
)

// Key is the name of the binding in a branch's git config section.
const Key = "jstCard"

// Git asks git a question (internal/gitcli.Git is one).
type Git interface {
	Run(ctx context.Context, args ...string) ([]byte, error)
}

func configKey(branch string) string { return "branch." + branch + "." + Key }

// separator joins the IDs in the binding's one value: `T-1,T-2`.
const separator = ","

// Cards are the cards branch is bound to, in the order they were bound (nil: none). The binding
// is one value, the IDs joined by commas, written in one git operation (Set); a key with more than
// one value, an empty item or an item with a space is not one jackstay wrote, and is an error,
// never read as part of a binding.
func Cards(ctx context.Context, git Git, branch string) ([]string, error) {
	if branch == "" {
		return nil, nil
	}
	out, err := git.Run(ctx, "config", "-z", "--get-all", configKey(branch))
	var exitErr *gitcli.ExitError
	if errors.As(err, &exitErr) && exitErr.Code == 1 {
		return nil, nil // the key is not set
	}
	if err != nil {
		return nil, fmt.Errorf("the cards of branch %s cannot be read: %w", branch, err)
	}
	values := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(values) != 1 {
		return nil, fmt.Errorf("git config %s has %d values, not the one list of cards `jst start --card` writes", configKey(branch), len(values))
	}
	ids := strings.Split(values[0], separator)
	for _, id := range ids {
		if id == "" || strings.ContainsFunc(id, unicode.IsSpace) {
			return nil, fmt.Errorf("git config %s is %q, not a list of card IDs joined by %q", configKey(branch), values[0], separator)
		}
	}
	return ids, nil
}

// Lock takes the clone-wide lock of a branch name, waiting until ctx ends: an exclusive flock on
// `<git common dir>/jackstay/locks/branch-<hash of the name>.lock`, which the kernel gives back
// when the process ends however it ends. `jst start` holds it while it makes the branch and writes
// its binding, and `jst tidy --fix` while it deletes the branch and unsets the binding, so neither
// sees the other half done: a binding is only ever written or unset by the one holding the name.
func Lock(ctx context.Context, git Git, branch string) (*flock.File, error) {
	held, _, err := LockWaited(ctx, git, branch)
	return held, err
}

// LockWaited is Lock, and says whether it had to wait: another start or tidy held the name.
func LockWaited(ctx context.Context, git Git, branch string) (*flock.File, bool, error) {
	return lock(ctx, git, "branch "+branch, "branch-", branch, func() { LockWaiting(branch) })
}

// LockWaiting is called when Lock finds the name's lock held and is about to wait for it: tests
// of start and tidy learn from it, with no clock, that one is waiting for the other.
var LockWaiting = func(branch string) {}

// LockCards takes the clone-wide lock of each card in ids (`card-<hash of the ID>.lock` beside the
// names' locks), in sorted order, waiting until ctx ends, and returns them for the caller to
// release; when one cannot be taken, those taken are given back. `jst start --card` holds them,
// after the name's Lock, from its look at the held cards (Held) to its worktree on the new branch,
// so two starts of one card under different names cannot both find it free. Every holder of more
// than one of these locks takes the name's first and the cards' in sorted order: none waits for a
// lock while holding one that a waiter for its own holds.
func LockCards(ctx context.Context, git Git, ids []string) ([]*flock.File, error) {
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	var taken []*flock.File
	for _, id := range sorted {
		held, _, err := lock(ctx, git, "card "+id, "card-", id, func() { CardLockWaiting(id) })
		if err != nil {
			for _, one := range taken {
				one.Release()
			}
			return nil, err
		}
		taken = append(taken, held)
	}
	return taken, nil
}

// CardLockWaiting is called when LockCards finds a card's lock held and is about to wait for it
// (a test of start learns from it that one start waits for another).
var CardLockWaiting = func(id string) {}

// lock takes `<git common dir>/jackstay/locks/<prefix><hash of name>.lock`, calling waiting before
// it waits for another holder.
func lock(ctx context.Context, git Git, what, prefix, name string, waiting func()) (*flock.File, bool, error) {
	out, err := git.Run(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, false, fmt.Errorf("the lock of %s: the clone's git folder cannot be read: %w", what, err)
	}
	sum := sha256.Sum256([]byte(name))
	place := filepath.Join(strings.TrimSpace(string(out)), "jackstay", "locks", prefix+hex.EncodeToString(sum[:12])+".lock")
	held, err := flock.TryFile(place)
	waited := errors.Is(err, flock.ErrBusy)
	if waited {
		waiting()
		held, err = flock.WaitFile(ctx, place)
	}
	if err != nil {
		return nil, waited, fmt.Errorf("the lock of %s (%s) cannot be taken: %w", what, place, err)
	}
	return held, waited, nil
}

// Holding is a card held in this clone: a branch bound to it is checked out in a worktree.
type Holding struct {
	Card     string `json:"card"`
	Branch   string `json:"branch"`
	Worktree string `json:"worktree"`
}

// Held are the cards held in this clone, by card and then worktree: a card is held while a branch
// whose binding names it is checked out in a worktree `git worktree list` gives (the main checkout
// included, and one whose folder is gone until `git worktree prune`, as git itself still counts
// its branch checked out). Nothing is stored: removing the worktree (`jst tidy --fix`) frees the
// card. Other clones of the repository have their own worktrees and config, and are not seen. A
// binding that cannot be read is an error, never read as no card.
func Held(ctx context.Context, git Git) ([]Holding, error) {
	listed, err := git.Run(ctx, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, fmt.Errorf("the worktrees of this clone cannot be listed: %w", err)
	}
	var found []Holding
	worktree := ""
	for _, field := range strings.Split(string(listed), "\x00") {
		keyword, value, _ := strings.Cut(field, " ")
		switch keyword {
		case "worktree":
			worktree = value
		case "branch":
			branch, isBranch := strings.CutPrefix(value, "refs/heads/")
			if !isBranch || worktree == "" {
				continue
			}
			ids, err := Cards(ctx, git, branch)
			if err != nil {
				return nil, err
			}
			for _, id := range ids {
				found = append(found, Holding{Card: id, Branch: branch, Worktree: worktree})
			}
		}
	}
	slices.SortFunc(found, func(one, other Holding) int {
		return cmp.Or(strings.Compare(one.Card, other.Card), strings.Compare(one.Worktree, other.Worktree))
	})
	return found, nil
}

// Branches are the branches of this clone bound to card, sorted, whether checked out or not: each
// branch whose binding names it (a binding that cannot be read is an error, as in Cards).
func Branches(ctx context.Context, git Git, card string) ([]string, error) {
	// git config keys are case-insensitive in their last part, which it prints in lower case.
	out, err := git.Run(ctx, "config", "-z", "--get-regexp", `^branch\..*\.`+strings.ToLower(Key)+`$`)
	var exitErr *gitcli.ExitError
	if errors.As(err, &exitErr) && exitErr.Code == 1 {
		return nil, nil // no branch is bound
	}
	if err != nil {
		return nil, fmt.Errorf("the bound branches cannot be read: %w", err)
	}
	var found []string
	for _, entry := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		key, _, _ := strings.Cut(entry, "\n")
		rest, hasPrefix := strings.CutPrefix(key, "branch.")
		branch, hasSuffix := strings.CutSuffix(rest, "."+strings.ToLower(Key))
		if !hasPrefix || !hasSuffix || branch == "" || slices.Contains(found, branch) {
			continue
		}
		ids, err := Cards(ctx, git, branch)
		if err != nil {
			return nil, err
		}
		if slices.Contains(ids, card) {
			found = append(found, branch)
		}
	}
	slices.Sort(found)
	return found, nil
}

// Set makes ids (an ID given twice once) the cards branch is bound to, in one git operation
// (`git config --replace-all` writes the whole list or nothing); none unbinds it. A branch deleted
// by `git update-ref -d` (as `jst tidy` deletes one) leaves its config behind, so a new branch of
// the same name would find a binding it never had: tidy unsets it after the ref is gone, and start
// clears it before it makes a branch of the name, both holding the name's Lock.
func Set(ctx context.Context, git Git, branch string, ids []string) error {
	if len(ids) == 0 {
		_, err := git.Run(ctx, "config", "--unset-all", configKey(branch))
		var exitErr *gitcli.ExitError
		if err != nil && (!errors.As(err, &exitErr) || exitErr.Code != 5) { // 5: the key is not set
			return fmt.Errorf("the cards of branch %s cannot be unset: %w", branch, err)
		}
		return nil
	}
	var unique []string
	for _, id := range ids {
		if id == "" || strings.Contains(id, separator) || strings.ContainsFunc(id, unicode.IsSpace) {
			return fmt.Errorf("%q is not a card ID a binding holds", id)
		}
		if !slices.Contains(unique, id) {
			unique = append(unique, id)
		}
	}
	if _, err := git.Run(ctx, "config", "--replace-all", configKey(branch), strings.Join(unique, separator)); err != nil {
		return fmt.Errorf("branch %s cannot be bound to %s: %w", branch, strings.Join(unique, ", "), err)
	}
	return nil
}

// Current is the checked-out branch ("" when HEAD is detached) and the cards it is bound to. A
// detached HEAD is no error; git failing to say is one. The name is the full ref less exactly
// `refs/heads/`: git's short name of a branch a tag shares its name with is `heads/NAME`, not the
// name its binding is kept under.
func Current(ctx context.Context, git Git) (string, []string, error) {
	out, err := git.Run(ctx, "symbolic-ref", "--quiet", "HEAD")
	var exitErr *gitcli.ExitError
	if errors.As(err, &exitErr) && exitErr.Code == 1 { // --quiet: 1 is a detached HEAD
		return "", nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("the checked-out branch cannot be read: %w", err)
	}
	branch, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "refs/heads/")
	if !ok {
		return "", nil, nil // HEAD names no branch
	}
	ids, err := Cards(ctx, git, branch)
	return branch, ids, err
}

// Describe is the line that names a bound card: `Card: ID — title (state)`, read from the card's
// file in the checkout at root by the `cards` section (its `title` member, else its first `# `
// heading). What cannot be read is left out: `Card: ID (no card file)` when the file is not there.
func Describe(root string, section map[string]any, id string) string {
	rules, err := cards.FromSection(section)
	if err != nil {
		return "Card: " + id
	}
	repo := project.Repo{Root: root}
	entries, err := repo.ReadDir(rules.Dir)
	if err != nil {
		return "Card: " + id + " (no card file)"
	}
	for _, entry := range entries {
		if entry.IsDir() || rules.IDOfFile(entry.Name()) != id {
			continue
		}
		data, err := repo.ReadFile(path.Join(rules.Dir, entry.Name()))
		if err != nil {
			return "Card: " + id
		}
		matter, err := series.ReadFrontMatter(string(data))
		if err != nil {
			return "Card: " + id
		}
		line := "Card: " + id
		if title := titleOf(matter); title != "" {
			line += " — " + title
		}
		if state, _ := matter.Get("state"); state != nil {
			line += fmt.Sprintf(" (%v)", state)
		}
		return line
	}
	return "Card: " + id + " (no card file)"
}

// titleOf is a card's `title` member, else the text of its body's first `# ` heading.
func titleOf(matter series.FrontMatter) string {
	if title, _ := matter.Get("title"); title != nil {
		if text, ok := title.(string); ok && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text)
		}
	}
	for _, line := range strings.Split(matter.Body, "\n") {
		if heading, ok := strings.CutPrefix(line, "# "); ok {
			return strings.TrimSpace(heading)
		}
	}
	return ""
}
