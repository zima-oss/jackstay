package cardbinding

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/gitcli"
)

func newRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, arguments := range [][]string{{"init", "--quiet", "-b", "feat", root},
		{"-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--quiet", "--allow-empty", "-m", "initial"}} {
		if output, err := exec.Command("git", arguments...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", arguments, output, err)
		}
	}
	return root
}

func TestSetCardsAndCurrent(t *testing.T) {
	ctx := context.Background()
	git := gitcli.Git{Dir: newRepo(t)}
	if branch, ids, err := Current(ctx, git); err != nil || branch != "feat" || ids != nil {
		t.Fatalf("unbound: %q %q %v", branch, ids, err)
	}
	if err := Set(ctx, git, "feat", []string{"T-1", "T-2", "T-1"}); err != nil {
		t.Fatal(err)
	}
	if out, err := git.Run(ctx, "config", "--get-all", "branch.feat.jstCard"); err != nil || string(out) != "T-1,T-2\n" {
		t.Fatalf("written as %q %v, want one value", out, err)
	}
	if err := Set(ctx, git, "feat", []string{"T-1", "a,b"}); err == nil {
		t.Fatal("an ID with a comma was written")
	}
	if _, ids, err := Current(ctx, git); err != nil || !slices.Equal(ids, []string{"T-1", "T-2"}) {
		t.Fatalf("bound: %q %v", ids, err)
	}
	if err := Set(ctx, git, "feat", []string{"T-3"}); err != nil {
		t.Fatal(err)
	}
	if ids, err := Cards(ctx, git, "feat"); err != nil || !slices.Equal(ids, []string{"T-3"}) {
		t.Fatalf("set again: %q %v", ids, err)
	}
	if err := Set(ctx, git, "feat", nil); err != nil {
		t.Fatal(err)
	}
	if err := Set(ctx, git, "feat", nil); err != nil {
		t.Fatalf("unset twice: %v", err)
	}
	if ids, err := Cards(ctx, git, "feat"); err != nil || ids != nil {
		t.Fatalf("unbound again: %q %v", ids, err)
	}
	// A key jackstay did not write is an error, never read as a binding.
	for _, values := range [][]string{{"T-1", "T-2"}, {"T-1,"}, {"T-1, T-2"}, {""}} {
		if err := Set(ctx, git, "feat", nil); err != nil {
			t.Fatal(err)
		}
		for _, value := range values {
			if _, err := git.Run(ctx, "config", "--add", "branch.feat.jstCard", value); err != nil {
				t.Fatal(err)
			}
		}
		if ids, err := Cards(ctx, git, "feat"); err == nil {
			t.Errorf("%q read as %q", values, ids)
		}
	}
	// A value with a line end is one value jackstay did not write, said as such.
	if _, err := git.Run(ctx, "config", "--replace-all", "branch.feat.jstCard", "T-1\nT-2"); err != nil {
		t.Fatal(err)
	}
	if ids, err := Cards(ctx, git, "feat"); err == nil || !strings.Contains(err.Error(), "not a list of card IDs") {
		t.Errorf("a value with a line end: %q %v", ids, err)
	}
	if _, err := git.Run(ctx, "checkout", "--quiet", "--detach"); err != nil {
		t.Fatal(err)
	}
	if branch, ids, err := Current(ctx, git); err != nil || branch != "" || ids != nil {
		t.Fatalf("detached: %q %q %v", branch, ids, err)
	}
	// Outside a repository git fails: that is an error, not a detached HEAD.
	if _, _, err := Current(ctx, gitcli.Git{Dir: t.TempDir()}); err == nil {
		t.Fatal("a git failure was taken for a detached HEAD")
	}
}

// A tag with the branch's name makes git's short name `heads/feat`; the binding is still feat's.
func TestBranches(t *testing.T) {
	ctx := context.Background()
	git := gitcli.Git{Dir: newRepo(t)}
	if found, err := Branches(ctx, git, "T-1"); err != nil || found != nil {
		t.Fatalf("no binding: %q %v", found, err)
	}
	for _, name := range []string{"b.dotted", "a", "c"} {
		if _, err := git.Run(ctx, "branch", name); err != nil {
			t.Fatal(err)
		}
	}
	for branch, ids := range map[string][]string{"b.dotted": {"T-2", "T-1"}, "a": {"T-1"}, "c": {"T-10"}} {
		if err := Set(ctx, git, branch, ids); err != nil {
			t.Fatal(err)
		}
	}
	if found, err := Branches(ctx, git, "T-1"); err != nil || strings.Join(found, " ") != "a b.dotted" {
		t.Fatalf("bound to T-1: %q %v", found, err)
	}
	if _, err := git.Run(ctx, "config", "--add", "branch.c.jstCard", "T-3"); err != nil {
		t.Fatal(err)
	}
	if _, err := Branches(ctx, git, "T-1"); err == nil {
		t.Fatal("a binding of two values was read")
	}
}

func TestCurrentWithATagOfTheBranchsName(t *testing.T) {
	ctx := context.Background()
	git := gitcli.Git{Dir: newRepo(t)}
	if _, err := git.Run(ctx, "tag", "feat"); err != nil {
		t.Fatal(err)
	}
	if err := Set(ctx, git, "feat", []string{"T-1"}); err != nil {
		t.Fatal(err)
	}
	if branch, ids, err := Current(ctx, git); err != nil || branch != "feat" || !slices.Equal(ids, []string{"T-1"}) {
		t.Fatalf("with a tag feat: %q %q %v, want feat bound to T-1", branch, ids, err)
	}
}

func TestDescribe(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "docs", "cards")
	if err := os.MkdirAll(folder, 0o750); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"T-1-a.md": "---\n{\"id\": \"T-1\", \"title\": \"Parse dates\", \"state\": \"active\"}\n---\n# Other\n",
		"T-2-b.md": "---\n{\"id\": \"T-2\", \"state\": \"done\"}\n---\nText.\n# Empty state\n",
		"T-3-c.md": "no front matter\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	section := map[string]any{"dir": "docs/cards", "id": "T-[0-9]+"}
	cases := map[string]string{
		"T-1": "Card: T-1 — Parse dates (active)",
		"T-2": "Card: T-2 — Empty state (done)",
		"T-3": "Card: T-3",
		"T-4": "Card: T-4 (no card file)",
	}
	for id, want := range cases {
		if got := Describe(root, section, id); got != want {
			t.Errorf("%s: got %q, want %q", id, got, want)
		}
	}
	if got := Describe(root, nil, "T-1"); got != "Card: T-1" {
		t.Errorf("no cards section: %q", got)
	}
}

// A card is held by a branch bound to it that a worktree has checked out (the main checkout's
// included); a bound branch with no worktree holds nothing; a binding jackstay did not write is an
// error.
func TestHeld(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(newRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	git := gitcli.Git{Dir: root}
	if found, err := Held(ctx, git); err != nil || len(found) != 0 {
		t.Fatalf("none bound: %v %v", found, err)
	}
	tree := filepath.Join(t.TempDir(), "tree")
	for _, arguments := range [][]string{{"branch", "parked"}, {"worktree", "add", "--quiet", "-b", "work", tree}} {
		if _, err := git.Run(ctx, arguments...); err != nil {
			t.Fatal(err)
		}
	}
	tree, _ = filepath.EvalSymlinks(tree)
	for branch, ids := range map[string][]string{"feat": {"T-2"}, "work": {"T-3", "T-1"}, "parked": {"T-4"}} {
		if err := Set(ctx, git, branch, ids); err != nil {
			t.Fatal(err)
		}
	}
	want := []Holding{{"T-1", "work", tree}, {"T-2", "feat", root}, {"T-3", "work", tree}}
	if found, err := Held(ctx, gitcli.Git{Dir: tree}); err != nil || !slices.Equal(found, want) {
		t.Fatalf("held %v %v, want %v", found, err, want)
	}
	if _, err := git.Run(ctx, "config", "--add", "branch.work.jstCard", "T-5"); err != nil {
		t.Fatal(err)
	}
	if found, err := Held(ctx, git); err == nil {
		t.Fatalf("a binding with two values read as %v", found)
	}
}

// LockCards takes each card's lock once, in sorted order, and gives them all back; a card's lock
// held elsewhere is waited for.
func TestLockCards(t *testing.T) {
	ctx := context.Background()
	git := gitcli.Git{Dir: newRepo(t)}
	taken, err := LockCards(ctx, git, []string{"T-2", "T-1", "T-2"})
	if err != nil || len(taken) != 2 {
		t.Fatalf("%d locks taken, %v", len(taken), err)
	}
	saved := CardLockWaiting
	t.Cleanup(func() { CardLockWaiting = saved })
	waited := make(chan string, 1)
	CardLockWaiting = func(id string) { waited <- id }
	timed, cancel := context.WithCancel(ctx)
	go func() { <-waited; cancel() }()
	if _, err := LockCards(timed, git, []string{"T-3", "T-1"}); err == nil {
		t.Fatal("a held card's lock was taken")
	}
	for _, held := range taken {
		held.Release()
	}
	CardLockWaiting = saved
	again, err := LockCards(ctx, git, []string{"T-1", "T-2", "T-3"})
	if err != nil {
		t.Fatalf("after the release: %v", err)
	}
	for _, held := range again {
		held.Release()
	}
}
