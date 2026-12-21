package review

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/project"
)

// A review without --task belongs to the card the branch is bound to (`jst start --card`) when it
// is bound to exactly one; else to the branch.
func TestTheTaskIsTheBranchsOneBoundCard(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if output, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", args, output, err)
		}
	}
	git("init", "--quiet", "-b", "feat")
	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--quiet", "--allow-empty", "-m", "initial")
	found := opened{project: project.Project{Root: root}}
	if task, ok := taskOf(found, "", io.Discard, "review check"); !ok || task != "feat" {
		t.Fatalf("unbound: %q %v", task, ok)
	}
	git("config", "--add", "branch.feat.jstCard", "T-1")
	if task, ok := taskOf(found, "", io.Discard, "review check"); !ok || task != "T-1" {
		t.Fatalf("one card: %q %v", task, ok)
	}
	if task, _ := taskOf(found, "given", io.Discard, "review check"); task != "given" {
		t.Fatalf("--task: %q", task)
	}
	git("config", "--replace-all", "branch.feat.jstCard", "T-1,T-2")
	if task, ok := taskOf(found, "", io.Discard, "review check"); !ok || task != "feat" {
		t.Fatalf("two cards: %q %v", task, ok)
	}
	// A binding that cannot be read is said, never taken for none: the review would go to the
	// branch's ledger instead of the card's.
	git("config", "--add", "branch.feat.jstCard", "T-3")
	var said strings.Builder
	if task, ok := taskOf(found, "", &said, "review check"); ok || !strings.Contains(said.String(), "--task") {
		t.Fatalf("an unreadable binding: %q %v %q", task, ok, said.String())
	}
}

// Two branches bound to one card: a review of the second without --task does not continue the
// chain of the first, whose newest reviewed commit it lacks; --fresh, or a commit that holds it,
// does.
func TestABoundChainOfAnotherBranchIsNotContinued(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		output, err := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s: %v", args, output, err)
		}
		return strings.TrimSpace(string(output))
	}
	git("init", "--quiet", "-b", "main")
	git("commit", "--quiet", "--allow-empty", "-m", "initial")
	git("checkout", "--quiet", "-b", "first")
	git("commit", "--quiet", "--allow-empty", "-m", "first's work")
	reviewed := git("rev-parse", "HEAD")
	git("checkout", "--quiet", "-b", "second", "main")
	git("commit", "--quiet", "--allow-empty", "-m", "second's work")
	store := Store{Root: t.TempDir()}
	folder := filepath.Join(store.TaskPath("T-1"), "round-1")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(folder, RecordName), RoundRecord{Task: "T-1", Round: 1, Chain: 1, Commit: reviewed}); err != nil {
		t.Fatal(err)
	}
	found := opened{project: project.Project{Root: root}, store: store}
	err := boundChainFits(found, Options{Task: "T-1"})
	if err == nil || !strings.Contains(err.Error(), "--fresh") || !strings.Contains(err.Error(), "--task") {
		t.Fatalf("another branch's chain: %v", err)
	}
	if err := boundChainFits(found, Options{Task: "T-1", Fresh: true}); err != nil {
		t.Fatalf("--fresh: %v", err)
	}
	if err := boundChainFits(found, Options{Task: "T-1", Revision: "main.." + reviewed}); err != nil {
		t.Fatalf("the reviewed commit itself: %v", err)
	}
	git("checkout", "--quiet", "first")
	git("commit", "--quiet", "--allow-empty", "-m", "more of first's work")
	if err := boundChainFits(found, Options{Task: "T-1"}); err != nil {
		t.Fatalf("a commit after the reviewed one: %v", err)
	}
}
