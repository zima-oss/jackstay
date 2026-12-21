package doctor

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/testcache"
)

func quotedList(paths ...string) string { return `"` + strings.Join(paths, `", "`) + `"` }

// TestTheCacheTestFolderIsEvidenceTheSandboxMayOnlyRead: a grant that lets the sandbox write the
// cache's test/ folder is reported, however the folder is reached; the grants jst needs are not.
func TestTheCacheTestFolderIsEvidenceTheSandboxMayOnlyRead(t *testing.T) {
	home := filepath.Join(realPath(t.TempDir()), ".jackstay")
	cache := filepath.Join(realPath(t.TempDir()), "cache", "test")
	settings := filepath.Join(t.TempDir(), "settings.json")
	grants := SandboxGrants(home, []string{"app"}, CloneScope{})
	write(t, settings, `{"sandbox": {"enabled": true, "filesystem": {"allowWrite": [`+quotedList(grants...)+`]}}}`)
	if exposed, _, _ := SandboxWritesEvidence(settings, home, []string{"app"}, cache); exposed != "" {
		t.Fatalf("the jst grants expose the cache: %s", exposed)
	}
	for _, entry := range []string{filepath.Dir(cache), cache, cache + "/*.json"} {
		write(t, settings, `{"sandbox": {"enabled": true, "filesystem": {"allowWrite": [`+quotedList(append(grants, entry)...)+`]}}}`)
		exposed, fix, entries := SandboxWritesEvidence(settings, home, []string{"app"}, cache)
		if !strings.Contains(exposed, cache) || len(entries) != 1 || entries[0] != entry || fix == "" {
			t.Errorf("%s: %q %q %v", entry, exposed, fix, entries)
		}
		if without, _, _ := SandboxWritesEvidence(settings, home, []string{"app"}); without != "" {
			t.Errorf("%s: the cache counts without being named: %s", entry, without)
		}
	}
	write(t, settings, `{"sandbox": {"enabled": true, "filesystem": {"allowWrite": [`+quotedList(append(grants, filepath.Dir(cache))...)+
		`], "denyWrite": [`+quotedList(cache)+`]}}}`)
	if exposed, _, _ := SandboxWritesEvidence(settings, home, []string{"app"}, cache); exposed != "" {
		t.Fatalf("a denied cache counted as exposed: %s", exposed)
	}
}

func TestDiagnoseReportsASandboxThatWritesTheCache(t *testing.T) {
	given := inputs(t, t.TempDir())
	cache := filepath.Join(given.Home, "cache", "test")
	given.CacheTest = cache
	given.Settings = filepath.Join(t.TempDir(), "settings.json")
	write(t, given.Settings, `{"sandbox": {"enabled": true, "filesystem": {"allowWrite": [`+quotedList(SandboxGrants(given.Home, SandboxProjects(given.Home, nil), CloneScope{})...)+
		`, "`+filepath.Join(given.Home, "cache")+`"]}}}`)
	var found bool
	for _, problem := range Diagnose(given).Problems {
		found = found || (problem.Kind == "sandbox-writes-evidence" && strings.Contains(problem.Text, cache) && problem.Fix != "")
	}
	if !found {
		t.Fatal("the grant over the cache was not reported")
	}
}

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

// A project folder with an older, empty mark gets no grant, but its evidence is still guarded: an
// entry letting the sandbox write its receipts is reported (#183).
func TestDiagnoseGuardsTheEvidenceOfAFolderWithAnOlderMark(t *testing.T) {
	given := inputs(t, t.TempDir())
	receipts := filepath.Join(given.Home, "widgets", "receipts")
	given.Settings = filepath.Join(t.TempDir(), "settings.json")
	write(t, given.Settings, `{"sandbox": {"enabled": true, "filesystem": {"allowWrite": [`+
		quotedList(append(SandboxGrants(given.Home, SandboxProjects(given.Home, nil), CloneScope{}), receipts)...)+`]}}}`)
	report := Diagnose(given)
	var exposed bool
	for _, problem := range report.Problems {
		if problem.Kind == "sandbox-blocks-state" {
			t.Fatalf("a folder with an older mark asked for grants: %s", problem.Text)
		}
		exposed = exposed || (problem.Kind == "sandbox-writes-evidence" && strings.Contains(problem.Text, receipts))
	}
	if !exposed {
		t.Fatalf("the writable receipts were not reported: %+v", report.Problems)
	}
}
