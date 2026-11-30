package receipts

import (
	"context"
	"testing"

	"github.com/zima-oss/jackstay/internal/testrepo"
)

// WhereOf records whether the tree was clean and the default branch it knew, which `jst land`
// binds a `jst test changed` pass to.
func TestWhereOfRecordsCleanBaseAndMergeBase(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"a.txt": "one\n"})
	base := repo.Git("rev-parse", "HEAD")
	repo.Git("update-ref", "refs/remotes/origin/main", base)
	repo.Git("symbolic-ref", DefaultRef, "refs/remotes/origin/main")
	repo.Git("checkout", "-q", "-b", "feat")
	head := repo.Commit("feature", map[string]string{"b.txt": "two\n"})
	where := WhereOf(context.Background(), repo.Root)
	if !where.Clean || where.Head != head || where.Base != base || where.MergeBase != base {
		t.Fatalf("clean checkout: %+v (head %s, base %s)", where, head, base)
	}
	repo.Write(map[string]string{"c.txt": "untracked\n"})
	if where := WhereOf(context.Background(), repo.Root); where.Clean {
		t.Fatalf("an untracked file is not a clean tree: %+v", where)
	}
	repo.Git("symbolic-ref", "--delete", DefaultRef)
	if where := WhereOf(context.Background(), repo.Root); where.Base != "" || where.MergeBase != "" {
		t.Fatalf("no default branch, yet a base: %+v", where)
	}
}
