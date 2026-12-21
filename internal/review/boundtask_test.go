package review

import (
	"io"
	"os/exec"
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
	git("config", "--add", "branch.feat.jstCard", "T-2")
	if task := boundTask(root); task != "" {
		t.Fatalf("two cards: %q", task)
	}
}
