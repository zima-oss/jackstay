package review

import (
	"bytes"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/testrepo"
)

// Without --task, a review and its check belong to the checked-out branch, whatever cards the
// branch is bound to (`jst start --card`).
func TestTheTaskIsTheBranchWhateverItIsBoundTo(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	repository := testrepo.New(t, map[string]string{"jackstay.json": `{"jackstay_schema":3,"project":"branch-task"}`, "a.txt": "a\n"})
	repository.Git("switch", "-q", "-c", "feat")
	repository.Commit("change", map[string]string{"a.txt": "b\n"})
	repository.Git("config", "branch.feat.jstCard", "T-1")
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
