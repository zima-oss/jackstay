package review

import (
	"bytes"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/cardbinding"
	"github.com/zima-oss/jackstay/internal/gitcli"
	"github.com/zima-oss/jackstay/internal/testrepo"
)

// Without --task, a review and its check belong to the checked-out branch, whatever cards the
// branch is bound to (`jst start --card`).
func TestTheTaskIsTheBranchWhateverItIsBoundTo(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	repository := testrepo.New(t, map[string]string{"jackstay.json": `{"jackstay_schema":3,"project":"branch-task"}`, "a.txt": "a\n"})
	repository.Git("switch", "-q", "-c", "feat")
	repository.Commit("change", map[string]string{"a.txt": "b\n"})
	if err := cardbinding.Set(t.Context(), gitcli.Git{Dir: repository.Root}, "feat", []string{"T-1"}); err != nil {
		t.Fatal(err)
	}
	inFolder(t, repository.Root)
	original := launchDetached
	launchDetached = func([]string, string, string) (int, int64, <-chan struct{}, error) {
		done := make(chan struct{})
		close(done)
		return 0, 0, done, nil
	}
	t.Cleanup(func() { launchDetached = original })
	var stdout, stderr bytes.Buffer
	if status := runReview([]string{"--background", "--reviewer", "codex", "HEAD^..HEAD"}, nil, &stdout, &stderr); status != 0 ||
		!strings.Contains(stdout.String(), "of task feat (request ") {
		t.Errorf("jst review: exit %d: %s %s", status, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if status := runCheck([]string{"HEAD^..HEAD"}, nil, &stdout, &stderr); status != 1 ||
		!strings.Contains(stdout.String()+stderr.String(), `task "feat" has no round`) {
		t.Errorf("jst review check: exit %d: %s %s", status, stdout.String(), stderr.String())
	}
}

// A branch that shares its name with a tag is named by its full ref: git's short name for it is
// `heads/feat`, which would file the rounds under another task.
func TestTheTaskOfABranchThatSharesItsNameWithATag(t *testing.T) {
	repository := testrepo.New(t, map[string]string{"a.txt": "a\n"})
	repository.Git("switch", "-q", "-c", "team/feat")
	repository.Git("tag", "team/feat")
	repo := RepositoryAt(repository.Root)
	if name, err := repo.Branch(t.Context()); err != nil || name != "team/feat" {
		t.Errorf("the branch is %q, %v", name, err)
	}
	repository.Git("checkout", "-q", "--detach")
	if name, err := repo.Branch(t.Context()); err != nil || name != "" {
		t.Errorf("a detached HEAD is %q, %v", name, err)
	}
}
