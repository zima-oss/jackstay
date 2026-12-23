package doctor

import (
	"errors"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/testcache"
)

func TestFixPrunesTheCacheAndSaysWhatItRemoved(t *testing.T) {
	report := Report{Facts: map[string]any{}}
	fixCache(&report, func() (testcache.Pruned, error) {
		pruned := testcache.Pruned{Files: 3}
		pruned.RunState.Aged, pruned.RunState.Capped, pruned.RunState.Bytes = 1, 2, 3<<30
		pruned.RunState.Over = []string{"demo"}
		return pruned, nil
	})
	if len(report.Problems) != 0 || len(report.Notes) != 2 ||
		report.Notes[0].Text != "pruned the cache: 3 files of test/, 3 run-state folders (3.0 GiB)" ||
		!strings.Contains(report.Notes[1].Text, "demo") {
		t.Fatalf("%+v", report)
	}
	failed := Report{Facts: map[string]any{}}
	fixCache(&failed, func() (testcache.Pruned, error) { return testcache.Pruned{}, errors.New("read-only") })
	if len(failed.Problems) != 1 || failed.Problems[0].Kind != "cache-prune-failed" || failed.Problems[0].Fix == "" {
		t.Fatalf("%+v", failed)
	}
}
