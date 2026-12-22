// Package tidytest lets the tests of other packages run the real `jst tidy` whatever else runs on the
// machine: tidy keeps a worktree while it cannot see every process of the account.
package tidytest

import (
	"context"
	"testing"

	"github.com/zima-oss/jackstay/internal/proctree"
	"github.com/zima-oss/jackstay/internal/tidy/internal/look"
)

// NobodyElse makes this test's `jst tidy` see every process and none of them in a worktree. It holds
// for commands run in the test's own process.
func NobodyElse(t *testing.T) {
	t.Helper()
	saved := look.Folders
	t.Cleanup(func() { look.Folders = saved })
	look.Folders = func(context.Context, string) (proctree.View, error) {
		return proctree.View{Inside: map[int]string{}, Complete: true}, nil
	}
}
