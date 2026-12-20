package guard

import (
	"slices"
	"testing"
)

// A project's configured default branch is protected from deletion on the remote like main and
// master: a project whose default branch is `trunk` loses nothing to `git push --delete`.
func TestPushDeletingAConfiguredDefaultBranchIsRefused(t *testing.T) {
	folder := realFolder(t)
	for _, each := range []struct {
		command  string
		branches []string
		refused  bool
	}{
		{"git push origin --delete trunk", []string{"trunk"}, true},
		{"git push origin :refs/heads/trunk", []string{"trunk"}, true},
		{"git push origin --delete trunk", nil, false},
		{"git push origin --delete main", nil, true},
		{"git push origin --delete topic", []string{"trunk"}, false},
	} {
		settings := Settings{Folder: folder, Home: "/Users/someone", Git: testGit(), Deadline: testBudget, Branches: each.branches}
		got := slices.Contains(Decide(each.command, settings).Rules(), "git-push-delete-protected")
		if got != each.refused {
			t.Errorf("%q with branches %v: refused %v, want %v", each.command, each.branches, got, each.refused)
		}
	}
}

func TestTheProjectsConfiguredBranchesAreRead(t *testing.T) {
	folder := realFolder(t)
	writeConfig(t, folder, `{"jackstay_schema": 5, "cards": {"branch": "trunk", "dir": "docs/cards", "id": "T-[0-9]+", "unit": "pr", "since": "2026-01-01"}, `+
		`"release": {"base": "stable"}}`)
	found := projectOf(folder)
	for _, want := range []string{"trunk", "stable"} {
		if !slices.Contains(found.branches, want) {
			t.Errorf("branches %v lack %s", found.branches, want)
		}
	}
}
