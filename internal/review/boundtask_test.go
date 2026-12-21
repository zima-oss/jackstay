package review

import (
	"io"
	"os/exec"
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
