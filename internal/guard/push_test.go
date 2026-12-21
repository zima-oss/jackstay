package guard

import (
	"path/filepath"
	"slices"
	"strings"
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

// The branches protected are those of the project the push runs in (`git -C`, a `cd`), not only
// the hook's: from a project protecting `trunk`, a push in one protecting `stable` protects
// `stable`, and the other way round.
func TestPushDeletionFollowsTheProjectThePushRunsIn(t *testing.T) {
	parent := realFolder(t)
	trunk, stable := filepath.Join(parent, "trunk"), filepath.Join(parent, "stable")
	write(t, filepath.Join(trunk, "jackstay.json"), `{"jackstay_schema": 5, "release": {"base": "trunk"}}`)
	write(t, filepath.Join(stable, "jackstay.json"), `{"jackstay_schema": 5, "release": {"base": "stable"}}`)
	decide := func(command, folder string) Decision {
		return Decide(command, Settings{Folder: folder, Home: "/Users/someone", Git: testGit(), Deadline: testBudget,
			Branches: BranchesOf(folder), BranchesAt: BranchesOf})
	}
	for _, each := range []struct {
		command, folder string
		refused         bool
	}{
		{"git -C ../stable push origin --delete stable", trunk, true},
		{"cd ../stable && git push origin --delete stable", trunk, true},
		{"git -C ../stable push origin --delete trunk", trunk, false},
		{"git -C ../trunk push origin --delete trunk", stable, true},
		{"git push origin --delete trunk", trunk, true},
		{"git push origin --delete stable", trunk, false},
		{"cd ../trunk && git push origin --delete trunk", stable, true},
		{"cd ../trunk && git push origin --delete stable", stable, false},
		// A folder not known: the hook's project's branches, and main and master.
		{"git -C \"$X\" push origin --delete trunk", trunk, true},
		{"git -C \"$X\" push origin --delete stable", trunk, false},
		{"git -C \"$X\" push origin --delete master", trunk, true},
		// The repository set elsewhere names no folder: the hook's project's branches, whatever
		// folder -C or cd names, in both directions.
		{"git -C ../stable --git-dir=../stable/.git push origin --delete trunk", trunk, true},
		{"git -C ../trunk --git-dir=../trunk/.git push origin --delete stable", stable, true},
		{"git -C ../stable --work-tree=../stable push origin --delete trunk", trunk, true},
		{"cd ../stable && GIT_DIR=.git git push origin --delete trunk", trunk, true},
		{"GIT_WORK_TREE=../trunk git -C ../trunk push origin --delete stable", stable, true},
		{"git -c core.worktree=../stable -C ../stable push origin --delete trunk", trunk, true},
		{"git -C ../stable --git-dir=../stable/.git push origin --delete main", trunk, true},
	} {
		got := slices.Contains(decide(each.command, each.folder).Rules(), "git-push-delete-protected")
		if got != each.refused {
			t.Errorf("%q in %s: refused %v, want %v", each.command, filepath.Base(each.folder), got, each.refused)
		}
	}
}

// The refusal names the configured branches, so it does not read as if only main and master were kept.
func TestPushDeletionRefusalNamesTheConfiguredBranches(t *testing.T) {
	settings := Settings{Folder: realFolder(t), Home: "/Users/someone", Git: testGit(), Deadline: testBudget, Branches: []string{"trunk"}}
	decision := Decide("git push origin --delete trunk", settings)
	if len(decision.Findings) == 0 {
		t.Fatal("not refused")
	}
	text := Refusal(decision.Findings)
	for _, want := range []string{"it deletes the branch trunk on the remote", "cards.branch and release.base name"} {
		if !strings.Contains(text, want) {
			t.Errorf("refusal lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "main and master are not deleted from a session; another branch") {
		t.Errorf("refusal keeps the old guidance:\n%s", text)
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
