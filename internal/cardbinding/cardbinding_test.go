package cardbinding

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/series"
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

// current is the checked-out branch and the cards it is bound to.
func current(ctx context.Context, git Git) (string, []string, error) {
	branch, err := CheckedOut(ctx, git)
	if err != nil {
		return "", nil, err
	}
	ids, err := Cards(ctx, git, branch)
	return branch, ids, err
}

func TestSetCardsAndCheckedOut(t *testing.T) {
	ctx := context.Background()
	git := gitcli.Git{Dir: newRepo(t)}
	if branch, ids, err := current(ctx, git); err != nil || branch != "feat" || ids != nil {
		t.Fatalf("unbound: %q %q %v", branch, ids, err)
	}
	if err := Set(ctx, git, "feat", []string{"T-1", "T-2", "T-1"}); err != nil {
		t.Fatal(err)
	}
	place, err := Path(ctx, git, "feat")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(place); err != nil || string(data) != `{"branch":"feat","cards":["T-1","T-2"]}`+"\n" {
		t.Fatalf("written as %q %v", data, err)
	}
	if err := Set(ctx, git, "feat", []string{"T-1", "a,b"}); err == nil {
		t.Fatal("an ID with a comma was written")
	}
	if _, ids, err := current(ctx, git); err != nil || !slices.Equal(ids, []string{"T-1", "T-2"}) {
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
	// A file jackstay did not write is an error naming it, never read as a binding or as none; Set
	// removes it whatever it holds.
	for _, data := range []string{``, `{"branch":"feat","cards":["T-1"`, `{"branch":"other","cards":["T-1"]}`, `{"branch":"feat","cards":[]}`,
		`{"branch":"feat"}`, `{"branch":"feat","cards":["T-1, T-2"]}`, `{"branch":"feat","cards":[""]}`, `{"branch":"feat","cards":["T-1"]} {}`} {
		write(t, place, data)
		if ids, err := Cards(ctx, git, "feat"); err == nil || !strings.Contains(err.Error(), place) {
			t.Errorf("%q read as %q, %v", data, ids, err)
		}
	}
	if err := Set(ctx, git, "feat", nil); err != nil {
		t.Fatal(err)
	}
	if ids, err := Cards(ctx, git, "feat"); err != nil || ids != nil {
		t.Fatalf("a broken file removed: %q %v", ids, err)
	}
	if _, err := git.Run(ctx, "checkout", "--quiet", "--detach"); err != nil {
		t.Fatal(err)
	}
	if branch, ids, err := current(ctx, git); err != nil || branch != "" || ids != nil {
		t.Fatalf("detached: %q %q %v", branch, ids, err)
	}
	// Outside a repository git fails: that is an error, not a detached HEAD.
	if _, _, err := current(ctx, gitcli.Git{Dir: t.TempDir()}); err == nil {
		t.Fatal("a git failure was taken for a detached HEAD")
	}
}

// A tag with the branch's name makes git's short name `heads/feat`; the binding is still feat's.
func TestCurrentWithATagOfTheBranchsName(t *testing.T) {
	ctx := context.Background()
	git := gitcli.Git{Dir: newRepo(t)}
	if _, err := git.Run(ctx, "tag", "feat"); err != nil {
		t.Fatal(err)
	}
	if err := Set(ctx, git, "feat", []string{"T-1"}); err != nil {
		t.Fatal(err)
	}
	if branch, ids, err := current(ctx, git); err != nil || branch != "feat" || !slices.Equal(ids, []string{"T-1"}) {
		t.Fatalf("with a tag feat: %q %q %v, want feat bound to T-1", branch, ids, err)
	}
}

func TestTitle(t *testing.T) {
	for text, want := range map[string]string{
		"---\n{\"id\": \"T-1\", \"title\": \" Parse dates \"}\n---\n# Other\n": "Parse dates",
		"---\n{\"id\": \"T-2\", \"title\": \"\"}\n---\nText.\n# Empty state\n": "Empty state",
		"---\n{\"id\": \"T-3\"}\n---\nText.\n":                                 "",
	} {
		matter, err := series.ReadFrontMatter(text)
		if err != nil {
			t.Fatal(err)
		}
		if got := Title(matter); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

// A card is held by a branch bound to it that a worktree has checked out (the main checkout's
// included); a bound branch with no worktree holds nothing; a binding jackstay did not write is an
// error naming its file.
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
	// What is at no existing branch's name is not read: a write cut short, a stray file.
	place, err := Path(ctx, git, "work")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(filepath.Dir(place), "."+filepath.Base(place)+".1234.partial"), `{"bra`)
	write(t, filepath.Join(filepath.Dir(place), "0123456789abcdef01234567.json"), `{"bra`)
	if found, err := Held(ctx, git); err != nil || !slices.Equal(found, want) {
		t.Fatalf("beside stray files: %v %v, want %v", found, err, want)
	}
	for _, broken := range []string{`{"branch":"wo`, `{"branch":"feat","cards":["T-9"]}`} {
		write(t, place, broken)
		if found, err := Held(ctx, git); err == nil || !strings.Contains(err.Error(), place) || !slices.Equal(found, want[1:2]) {
			t.Fatalf("%q read as %v, %v", broken, found, err)
		}
	}
	// A branch deleted under its worktree holds nothing.
	if _, err := git.Run(ctx, "update-ref", "-d", "refs/heads/work"); err != nil {
		t.Fatal(err)
	}
	if found, err := Held(ctx, git); err != nil || !slices.Equal(found, want[1:2]) {
		t.Fatalf("with work gone: %v %v, want %v", found, err, want[1:2])
	}
}

func write(t *testing.T, place, data string) {
	t.Helper()
	if err := os.WriteFile(place, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Bound lists the bindings of the branches that exist, and Gone the branches of the others. A
// deleted branch keeps its binding for one made again under its name, until RemoveIfGone; a renamed
// one leaves it on the old name.
func TestBoundAndGone(t *testing.T) {
	ctx := context.Background()
	git := gitcli.Git{Dir: newRepo(t)}
	run := func(arguments ...string) {
		t.Helper()
		if _, err := git.Run(ctx, arguments...); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(when string, bound, gone []string) {
		t.Helper()
		bindings, err := Bound(ctx, git)
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		var names []string
		for _, one := range bindings {
			names = append(names, one.Branch+"="+strings.Join(one.Cards, ","))
		}
		missing, err := Gone(ctx, git)
		if err != nil || !slices.Equal(names, bound) || !slices.Equal(missing, gone) {
			t.Fatalf("%s: bound %q, gone %q, %v; want %q and %q", when, names, missing, err, bound, gone)
		}
	}
	expect("no folder", nil, nil)
	run("branch", "team/b")
	if err := Set(ctx, git, "team/b", []string{"T-1", "T-2"}); err != nil {
		t.Fatal(err)
	}
	expect("bound", []string{"team/b=T-1,T-2"}, nil)
	if removed, err := RemoveIfGone(ctx, git, "team/b"); err != nil || removed {
		t.Fatalf("removed the binding of a branch that is there: %v %v", removed, err)
	}
	run("branch", "-D", "team/b")
	expect("deleted", nil, []string{"team/b"})
	run("branch", "team/b")
	expect("made again", []string{"team/b=T-1,T-2"}, nil)
	run("branch", "-m", "team/b", "c")
	expect("renamed", nil, []string{"team/b"})
	if ids, err := Cards(ctx, git, "c"); err != nil || ids != nil {
		t.Fatalf("the new name is bound to %q, %v", ids, err)
	}
	place, err := Path(ctx, git, "feat")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(filepath.Dir(place), "0123456789abcdef01234567.json"), `{"branch":"lost","cards":["T-1"]}`)
	write(t, filepath.Join(filepath.Dir(place), ".x.json.1234.partial"), "")
	expect("beside stray files", nil, []string{"team/b"})
	if removed, err := RemoveIfGone(ctx, git, "team/b"); err != nil || !removed {
		t.Fatalf("not removed: %v %v", removed, err)
	}
	run("branch", "team/b")
	expect("made again after the removal", nil, nil)
	write(t, place, `{"branch":"feat"`)
	if found, err := Bound(ctx, git); err == nil || !strings.Contains(err.Error(), place) || !strings.Contains(err.Error(), "`jst cards unassign --branch feat`") {
		t.Fatalf("a broken file of an existing branch: %v %v", found, err)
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

// Where git's core.ignorecase is true, the spellings of a name are one name to every reader and writer
// of a binding, and to its lock; elsewhere two names are two bindings.
func TestTheSpellingsOfANameAreOneBindingWhereCaseFolds(t *testing.T) {
	for _, folds := range []bool{true, false} {
		t.Run(fmt.Sprint(folds), func(t *testing.T) {
			ctx := context.Background()
			root, err := filepath.EvalSymlinks(newRepo(t))
			if err != nil {
				t.Fatal(err)
			}
			git := gitcli.Git{Dir: root}
			run := func(args ...string) {
				t.Helper()
				if _, err := git.Run(ctx, args...); err != nil {
					t.Fatal(err)
				}
			}
			run("config", "core.ignorecase", fmt.Sprint(folds))
			run("branch", "Fix-Parser")
			if err := Set(ctx, git, "fix-PARSER", []string{"T-1"}); err != nil {
				t.Fatal(err)
			}
			// one is value where the spellings are one name, else other.
			one := func(value, other string) string {
				if folds {
					return value
				}
				return other
			}
			for name, want := range map[string]string{"Fix-Parser": "Fix-Parser", "fix-parser": one("Fix-Parser", ""), "Fix-Parser~0": "", "fix": ""} {
				if listed, err := Listed(ctx, git, name); err != nil || listed != want {
					t.Errorf("%s is listed as %q, %v; want %q", name, listed, err, want)
				}
			}
			for _, name := range []string{"Fix-Parser", "fix-parser"} {
				if ids, err := Cards(ctx, git, name); err != nil || strings.Join(ids, ",") != one("T-1", "") {
					t.Errorf("%s is bound to %q, %v", name, ids, err)
				}
			}
			bound, err := Bound(ctx, git)
			if err != nil || folds != (len(bound) == 1 && bound[0].Branch == "Fix-Parser") || (!folds && len(bound) != 0) {
				t.Errorf("bound %v, %v", bound, err)
			}
			if gone, err := Gone(ctx, git); err != nil || strings.Join(gone, ",") != one("", "fix-PARSER") {
				t.Errorf("gone %q, %v", gone, err)
			}
			held, err := Lock(ctx, git, "Fix-Parser")
			if err != nil {
				t.Fatal(err)
			}
			saved := LockWaiting
			t.Cleanup(func() { LockWaiting = saved })
			waited := ""
			LockWaiting = func(name string) { waited = name; held.Release() }
			other, err := Lock(ctx, git, "fix-parser")
			if err != nil || waited != one("fix-parser", "") {
				t.Errorf("a lock of the other spelling waited for %q, %v", waited, err)
			}
			other.Release()
			held.Release()

			// HEAD keeps the spelling `git switch` was given. Where the file system does not fold case,
			// it is then on a branch not born yet, which holds nothing.
			run("symbolic-ref", "HEAD", "refs/heads/fix-parser")
			if branch, ids, err := current(ctx, git); err != nil || branch != "fix-parser" || strings.Join(ids, ",") != one("T-1", "") {
				t.Errorf("current %s, %q, %v", branch, ids, err)
			}
			var want []Holding
			if _, err := git.Run(ctx, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil && folds {
				want = []Holding{{"T-1", "Fix-Parser", root}}
			}
			if found, err := Held(ctx, git); err != nil || !slices.Equal(found, want) {
				t.Errorf("held %v %v, want %v", found, err, want)
			}
			if removed, err := RemoveIfGone(ctx, git, "fix-PARSER"); err != nil || removed == folds {
				t.Errorf("a sweep removed the binding: %v, %v", removed, err)
			}
		})
	}
}
