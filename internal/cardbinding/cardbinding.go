// Package cardbinding is a branch's binding to the cards it is work for, which `jst start NAME
// --card ID` and `jst cards bind` write (docs/design/implementation.md, section 8.5): one file per
// bound branch in the clone folder, `<git common dir>/jackstay/bindings/<hash of the branch's name>.json`, holding
// `{"branch": NAME, "cards": [ID, ...]}`. It lives there and nowhere else, never in git's
// configuration, which a harness's sandbox often may not write. It is written and removed only by
// the holder of the name's Lock. `jst land` and `jst batch add` read it for the `Card:` lines, and the
// board of cards (internal/stage) to say who holds a card.
package cardbinding

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/flock"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/series"
	"github.com/zima-oss/jackstay/internal/strictjson"
)

// Git asks git a question (internal/gitcli.Git is one).
type Git interface {
	Run(ctx context.Context, args ...string) ([]byte, error)
}

// Binding is a branch and the cards it is bound to, as its file holds them.
type Binding struct {
	Branch string   `json:"branch"`
	Cards  []string `json:"cards"`
}

// The folders of the clone folder this package keeps.
const (
	bindingsFolder = "bindings"
	locksFolder    = "locks"
)

// cloneFolder is `<git common dir>/jackstay`, the folder every worktree of the clone shares.
func cloneFolder(ctx context.Context, git Git) (string, error) {
	out, err := git.Run(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", fmt.Errorf("the clone's git folder cannot be read: %w", err)
	}
	return filepath.Join(strings.TrimSuffix(string(out), "\n"), flock.RepositoryFolder), nil
}

// hashOf names a branch or a card in a file name: the first 24 hex digits of its SHA-256.
func hashOf(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:12])
}

// unwritable is a write to the clone folder that failed: what jackstay needs, and what grants it in
// the one harness jackstay can set up itself.
func unwritable(folder string, err error) error {
	return fmt.Errorf("jackstay must be able to write %s (%w); in Claude Code, `jst setup`, run once outside the sandbox, grants it", folder, err)
}

// plainWord is a word a shell reads back as it is.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9@%+=:,./_-]+$`)

// UnbindCommand is the command that removes ids (none: the whole binding, whatever its file holds)
// from branch's binding, for a message: a name a shell would read otherwise is quoted.
func UnbindCommand(branch string, ids ...string) string {
	words := "jst cards unbind"
	for _, word := range append(slices.Clone(ids), "--branch", branch) {
		if !plainWord.MatchString(word) {
			word = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
		}
		words += " " + word
	}
	return words
}

// Spelling is how a clone tells branch names apart: whether names that differ only by case are one.
type Spelling struct{ folds bool }

// SpellingOf reads the spelling of the clone git asks: names fold where git's core.ignorecase says the
// file system does. A loose ref is a file there, so git takes `fix-parser` for `Fix-Parser`, makes
// `feature/two` as `Feature/two` beside `Feature/one`, and leaves HEAD spelled as it was asked.
func SpellingOf(ctx context.Context, git Git) (Spelling, error) {
	out, err := git.Run(ctx, "config", "--type=bool", "--get", "core.ignorecase")
	var exitErr *gitcli.ExitError
	if err != nil && (!errors.As(err, &exitErr) || exitErr.Code != 1) { // 1: not set
		return Spelling{}, fmt.Errorf("whether this clone folds the case of branch names cannot be read: %w", err)
	}
	return Spelling{folds: strings.TrimSpace(string(out)) == "true"}, nil
}

// Key is what a branch is kept under, its binding and its lock: one for all spellings of a name.
// Whatever compares branch names for a binding compares their keys.
func (spelling Spelling) Key(branch string) string {
	if !spelling.folds || !utf8.ValidString(branch) {
		return branch
	}
	return strings.Map(func(char rune) rune { // the least of its simple folds, as strings.EqualFold pairs them
		least := char
		for next := unicode.SimpleFold(char); next != char; next = unicode.SimpleFold(next) {
			least = min(least, next)
		}
		return least
	}, branch)
}

// Listed is the one of names that is branch ("" for none), the exact name first.
func (spelling Spelling) Listed(names []string, branch string) string {
	if slices.Contains(names, branch) {
		return branch
	}
	if index := slices.IndexFunc(names, func(name string) bool { return spelling.Key(name) == spelling.Key(branch) }); index >= 0 {
		return names[index]
	}
	return ""
}

// bindingFile is the name of the file that holds branch's binding.
func (spelling Spelling) bindingFile(branch string) string {
	return hashOf(spelling.Key(branch)) + ".json"
}

// Path is the file that holds branch's binding, there or not.
func Path(ctx context.Context, git Git, branch string) (string, error) {
	place, _, err := pathOf(ctx, git, branch)
	return place, err
}

func pathOf(ctx context.Context, git Git, branch string) (string, Spelling, error) {
	folder, err := cloneFolder(ctx, git)
	if err != nil {
		return "", Spelling{}, err
	}
	spelling, err := SpellingOf(ctx, git)
	return filepath.Join(folder, bindingsFolder, spelling.bindingFile(branch)), spelling, err
}

// holdable says whether a binding can hold a card's ID: a `Card:` line joins IDs by commas.
func holdable(id string) bool {
	return id != "" && utf8.ValidString(id) && !strings.ContainsFunc(id, func(char rune) bool { return char == ',' || unicode.IsSpace(char) })
}

// UnreadableError is a binding, or several, whose file cannot be read or is not one jackstay wrote.
type UnreadableError struct {
	Files   []string
	Message string
}

func (unread *UnreadableError) Error() string { return unread.Message }

func unreadable(place, format string, values ...any) error {
	return &UnreadableError{Files: []string{place}, Message: fmt.Sprintf(format, values...)}
}

// read is the binding in the file at place (nil: no file). A file that is not one jackstay wrote
// for the branch its name stands for is an error.
func read(place string, spelling Spelling) (*Binding, error) {
	data, err := durable.ReadLimited(place, strictjson.DefaultLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, unreadable(place, "the binding %s cannot be read: %v", place, err)
	}
	var found Binding
	if err := strictjson.Unmarshal(data, &found); err != nil {
		return nil, unreadable(place, "the binding %s is not one jackstay wrote: %v", place, err)
	}
	if spelling.bindingFile(found.Branch) != filepath.Base(place) {
		return nil, unreadable(place, "the binding %s names branch %q, whose binding has another file name", place, found.Branch)
	}
	if len(found.Cards) == 0 || slices.ContainsFunc(found.Cards, func(id string) bool { return !holdable(id) }) {
		return nil, unreadable(place, "the binding %s holds %q, not a list of card IDs", place, found.Cards)
	}
	return &found, nil
}

// Cards are the cards branch is bound to, in the order they were bound (nil: none). It reads the
// branch's file and does not ask whether the branch exists. A file at the branch's name that does
// not parse, or names another branch, is an error naming it, never read as no card.
func Cards(ctx context.Context, git Git, branch string) ([]string, error) {
	if branch == "" {
		return nil, nil
	}
	place, spelling, err := pathOf(ctx, git, branch)
	if err != nil {
		return nil, fmt.Errorf("the cards of branch %s cannot be read: %w", branch, err)
	}
	found, err := read(place, spelling)
	if err != nil {
		return nil, fmt.Errorf("the cards of branch %s cannot be read: %w (`%s` removes it)", branch, err, UnbindCommand(branch))
	}
	if found == nil {
		return nil, nil
	}
	return found.Cards, nil
}

// files are the names in the clone's bindings folder (none without the folder).
func files(ctx context.Context, git Git) (string, map[string]bool, error) {
	folder, err := cloneFolder(ctx, git)
	if err != nil {
		return "", nil, err
	}
	folder = filepath.Join(folder, bindingsFolder)
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", nil, fmt.Errorf("the bindings of this clone cannot be listed: %w", err)
	}
	names := make(map[string]bool, len(entries))
	for _, entry := range entries {
		names[entry.Name()] = true
	}
	return folder, names, nil
}

// branches are the clone's local branches, asked of git once, and the spelling of their names.
func branches(ctx context.Context, git Git) ([]string, Spelling, error) {
	spelling, err := SpellingOf(ctx, git)
	if err != nil {
		return nil, Spelling{}, err
	}
	out, err := git.Run(ctx, "for-each-ref", "--format=%(refname)", "refs/heads")
	if err != nil {
		return nil, Spelling{}, fmt.Errorf("the branches of this clone cannot be listed: %w", err)
	}
	var found []string
	for _, ref := range strings.Split(string(out), "\n") {
		if name, isBranch := strings.CutPrefix(ref, "refs/heads/"); isBranch {
			found = append(found, name)
		}
	}
	return found, spelling, nil
}

// Bound are the bindings of the branches this clone has, by branch. The binding of a branch that is
// gone reads as none, and a file at no branch's name (a write cut short, a stray file) is not read.
func Bound(ctx context.Context, git Git) ([]Binding, error) {
	folder, names, err := files(ctx, git)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	local, spelling, err := branches(ctx, git)
	if err != nil {
		return nil, err
	}
	var found []Binding
	for _, branch := range local {
		name := spelling.bindingFile(branch)
		if !names[name] {
			continue
		}
		one, err := read(filepath.Join(folder, name), spelling)
		if err != nil {
			return nil, fmt.Errorf("the cards of branch %s cannot be read: %w (`%s` removes it)", branch, err, UnbindCommand(branch))
		}
		if one != nil {
			found = append(found, Binding{Branch: branch, Cards: one.Cards})
		}
	}
	slices.SortFunc(found, func(one, other Binding) int { return strings.Compare(one.Branch, other.Branch) })
	return found, nil
}

// Gone are the branches a binding names that this clone does not have, sorted. A deleted branch
// keeps its binding, so one made again under its name is bound as before, until an unscoped
// `jst tidy --fix` sweeps it (RemoveIfGone). Files jackstay did not write are left alone.
func Gone(ctx context.Context, git Git) ([]string, error) {
	folder, names, err := files(ctx, git)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	local, spelling, err := branches(ctx, git)
	if err != nil {
		return nil, err
	}
	for _, branch := range local {
		delete(names, spelling.bindingFile(branch))
	}
	var gone []string
	for name := range names {
		if strings.HasPrefix(name, ".") || filepath.Ext(name) != ".json" {
			continue
		}
		if one, err := read(filepath.Join(folder, name), spelling); err == nil && one != nil {
			gone = append(gone, one.Branch)
		}
	}
	slices.Sort(gone)
	return gone, nil
}

// RemoveIfGone removes the binding of branch if this clone still has no such branch; removed
// is false when it has one again. The caller holds the name's Lock, which keeps `jst start` out; a
// branch git makes without that lock between this look and the removal loses the binding.
func RemoveIfGone(ctx context.Context, git Git, branch string) (removed bool, err error) {
	if listed, err := Listed(ctx, git, branch); err != nil || listed != "" {
		return false, err
	}
	return true, Set(ctx, git, branch, nil)
}

// Listed is the name git lists for branch, "" when this clone has no such branch.
func Listed(ctx context.Context, git Git, branch string) (string, error) {
	local, spelling, err := branches(ctx, git)
	return spelling.Listed(local, branch), err
}

// Lock takes the clone-wide lock of a branch name, waiting until ctx ends: an exclusive flock on
// `<git common dir>/jackstay/locks/branch-<hash of the name's Key>.lock`, which the kernel gives back
// when the process ends however it ends. The error is ErrBusy when ctx ended first. `jst start` holds
// it while it makes the branch and writes its binding, `jst cards bind` and `jst cards unbind` while
// they change the binding, and `jst tidy --fix` while it deletes the branch and removes the binding,
// so none sees another half done: a binding is only ever written or removed by the one holding the
// name.
func Lock(ctx context.Context, git Git, branch string) (*flock.File, error) {
	held, _, err := LockWaited(ctx, git, branch)
	return held, err
}

// ErrBusy is a lock another process still held when the time to wait for it ended.
var ErrBusy = flock.ErrBusy

// LockWaited is Lock, and says whether it had to wait: another start or tidy held the name.
func LockWaited(ctx context.Context, git Git, branch string) (*flock.File, bool, error) {
	return lock(ctx, git, "branch "+branch, branchLock, branch, func() { LockWaiting(branch) })
}

// LockWaiting is called when Lock finds the name's lock held and is about to wait for it: tests
// of start and tidy learn from it, with no clock, that one is waiting for the other.
var LockWaiting = func(branch string) {}

// LockCards takes the clone-wide lock of each card in ids (`card-<hash of the ID>.lock` beside the
// names' locks), in sorted order, waiting until ctx ends, and returns them for the caller to
// release; when one cannot be taken, those taken are given back. `jst start --card` holds them,
// after the name's Lock, from its look at the held cards (Held) to its worktree on the new branch,
// so of two starts of one card under different names, the later sees the earlier as a holder; an
// exclusive `jst cards bind` holds them from that look to its write. Every holder of more than one
// of these locks takes the name's first and the cards' in sorted order: none waits for a lock while
// holding one that a waiter for its own holds.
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

// branchLock begins the file name of a branch name's lock.
const branchLock = "branch-"

// lock takes `<git common dir>/jackstay/locks/<prefix><hash of name>.lock` (a branch's by its Key),
// calling waiting before it waits for another holder.
func lock(ctx context.Context, git Git, what, prefix, name string, waiting func()) (*flock.File, bool, error) {
	folder, err := cloneFolder(ctx, git)
	if err == nil && prefix == branchLock {
		var spelling Spelling
		spelling, err = SpellingOf(ctx, git)
		name = spelling.Key(name)
	}
	if err != nil {
		if ctx.Err() != nil { // the time went on the locks before this one
			err = ErrBusy
		}
		return nil, false, fmt.Errorf("the lock of %s: %w", what, err)
	}
	place := filepath.Join(folder, locksFolder, prefix+hashOf(name)+".lock")
	held, err := flock.TryFile(place)
	waited := errors.Is(err, flock.ErrBusy)
	if waited {
		waiting()
		held, err = flock.WaitFile(ctx, place)
	}
	if ctx.Err() != nil { // a lock that came free after the time was over is given back too
		held.Release()
		return nil, waited, fmt.Errorf("the lock of %s (%s) was not free in time: %w", what, place, ErrBusy)
	}
	if err != nil {
		err = unwritable(folder, err)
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
// its branch checked out). A worktree whose branch has no commit (deleted under it, or not born yet)
// holds nothing. The branch is named as git lists it. The hold is not stored: removing the worktree (`jst tidy --fix`) ends it. Other
// clones of the repository have their own worktrees and bindings, and are not seen. A binding that
// cannot be read is an UnreadableError naming its file, never read as no card; the holders that could
// be read come with it.
func Held(ctx context.Context, git Git) ([]Holding, error) {
	listed, err := git.Run(ctx, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, fmt.Errorf("the worktrees of this clone cannot be listed: %w", err)
	}
	local, spelling, err := branches(ctx, git)
	if err != nil {
		return nil, err
	}
	var found []Holding
	var unread *UnreadableError
	worktree, born := "", false
	for _, field := range strings.Split(string(listed), "\x00") {
		keyword, value, _ := strings.Cut(field, " ")
		switch keyword {
		case "worktree":
			worktree, born = value, false
		case "HEAD":
			born = strings.Trim(value, "0") != ""
		case "branch":
			branch, isBranch := strings.CutPrefix(value, "refs/heads/")
			if !isBranch || !born {
				continue
			}
			if listed := spelling.Listed(local, branch); listed != "" {
				branch = listed
			}
			ids, err := Cards(ctx, git, branch)
			var one *UnreadableError
			switch {
			case err == nil:
			case !errors.As(err, &one):
				return nil, err
			case unread == nil:
				unread = &UnreadableError{Files: one.Files, Message: err.Error()}
			case !slices.Contains(unread.Files, one.Files[0]):
				unread = &UnreadableError{Files: append(slices.Clone(unread.Files), one.Files...), Message: unread.Message + "; " + err.Error()}
			}
			for _, id := range ids {
				found = append(found, Holding{Card: id, Branch: branch, Worktree: worktree})
			}
		}
	}
	slices.SortFunc(found, func(one, other Holding) int {
		return cmp.Or(strings.Compare(one.Card, other.Card), strings.Compare(one.Worktree, other.Worktree))
	})
	if unread != nil {
		return found, unread
	}
	return found, nil
}

// Set makes ids (an ID given twice once) the cards branch is bound to: its file is written whole or
// not at all; none removes it, whatever it holds. The caller holds the name's Lock. Deleting a branch
// leaves its binding, so tidy removes it after the ref it deletes, and start clears it before it
// makes a branch of the name.
func Set(ctx context.Context, git Git, branch string, ids []string) error {
	place, err := Path(ctx, git, branch)
	if err != nil {
		return err
	}
	folder := filepath.Dir(place)
	if len(ids) == 0 {
		err := os.Remove(place)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the binding of branch %s cannot be removed: %w", branch, unwritable(filepath.Dir(folder), err))
		}
		_ = durable.SyncFolder(folder) // the file is gone; an unsynced folder matters only if the machine stops now
		return nil
	}
	binding := Binding{Branch: branch}
	for _, id := range ids {
		if !holdable(id) {
			return fmt.Errorf("%q is not a card ID a binding holds", id)
		}
		if !slices.Contains(binding.Cards, id) {
			binding.Cards = append(binding.Cards, id)
		}
	}
	data, err := json.Marshal(binding)
	if err != nil {
		return err
	}
	if err := Ready(ctx, git, branch); err != nil {
		return err
	}
	err = durable.WriteAtomic(place, append(data, '\n'), 0o600, strictjson.DefaultLimit)
	if err != nil && !errors.Is(err, durable.ErrNotSynced) { // not synced: written all the same
		return fmt.Errorf("branch %s cannot be bound to %s: %w", branch, strings.Join(binding.Cards, ", "), unwritable(filepath.Dir(folder), err))
	}
	return nil
}

// Ready says whether branch can be bound, before anything is made for it: its name is text a
// binding can hold, and the bindings folder (made when missing) can be written.
func Ready(ctx context.Context, git Git, branch string) error {
	if !utf8.ValidString(branch) {
		return fmt.Errorf("branch %q cannot be bound to a card: its name is not UTF-8", branch)
	}
	place, err := Path(ctx, git, branch)
	if err != nil {
		return err
	}
	folder := filepath.Dir(place)
	if err := durable.MakeFolder(folder, 0o700); err != nil {
		return fmt.Errorf("branch %s cannot be bound: %w", branch, unwritable(filepath.Dir(folder), err))
	}
	probe, err := os.CreateTemp(folder, ".ready.*.partial")
	if err != nil {
		return fmt.Errorf("branch %s cannot be bound: %w", branch, unwritable(filepath.Dir(folder), err))
	}
	_ = probe.Close()
	_ = os.Remove(probe.Name())
	return nil
}

// Current is the checked-out branch ("" when HEAD is detached) and the cards it is bound to.
func Current(ctx context.Context, git Git) (string, []string, error) {
	branch, err := CheckedOut(ctx, git)
	if err != nil {
		return "", nil, err
	}
	ids, err := Cards(ctx, git, branch)
	return branch, ids, err
}

// CheckedOut is the checked-out branch ("" when HEAD is detached). A detached HEAD is no error; git
// failing to say is one. The name is the full ref less exactly `refs/heads/`: git's short name of a
// branch a tag shares its name with is `heads/NAME`, not the name its binding is kept under.
func CheckedOut(ctx context.Context, git Git) (string, error) {
	out, err := git.Run(ctx, "symbolic-ref", "--quiet", "HEAD")
	var exitErr *gitcli.ExitError
	if errors.As(err, &exitErr) && exitErr.Code == 1 { // --quiet: 1 is a detached HEAD
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("the checked-out branch cannot be read: %w", err)
	}
	branch, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "refs/heads/")
	if !ok {
		return "", nil // HEAD names no branch
	}
	return branch, nil
}

// Title is a card's `title` member, else the text of its body's first `# ` heading.
func Title(matter series.FrontMatter) string {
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
