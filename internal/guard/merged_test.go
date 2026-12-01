package guard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// dirtyGit is NoGit with worktrees as git status lists them: untracked files only in "wt",
// a staged edit in "edited", and no answer elsewhere.
type dirtyGit struct{ NoGit }

func (dirtyGit) Changed(folder string, _ []string, _ string) ([]string, bool) {
	switch path.Base(folder) {
	case "wt":
		return []string{"?? notes.txt", "?? build/"}, true
	case "edited":
		return []string{"M  main.go", "?? notes.txt"}, true
	}
	return nil, false
}

// Force-deleting a branch or worktree whose pull request the host merged with its tip warns where
// it would be refused; one the host does not answer for is refused as before.
func TestWorkTheHostMergedIsWarned(t *testing.T) {
	folder := "/Users/someone/project"
	asked := map[string]int{"feature": 12, "/Users/someone/wt": 13, "/Users/someone/edited": 14, "/Users/someone/x": 15}
	merged := func(where, branch string) int {
		if branch == "" {
			return asked[where]
		}
		return asked[branch]
	}
	settings := Settings{Folder: folder, Home: "/Users/someone", Git: dirtyGit{}, Deadline: testBudget, Merged: merged}
	for command, row := range map[string]string{
		"git branch -D feature":                         "git-branch-force-delete",
		"git worktree remove --force /Users/someone/wt": "git-worktree-force",
	} {
		decision := Decide(command, settings)
		if len(decision.Findings) != 0 || len(decision.Warned) != 1 || decision.Warned[0].Rule != row ||
			!strings.Contains(decision.Warned[0].Why, "#1") {
			t.Errorf("%q: %+v", command, decision)
		}
		off := settings
		off.Guard = map[string]any{"rules": withLevel(nil, row, "off")}
		if decision := Decide(command, off); len(decision.Findings)+len(decision.Warned) != 0 {
			t.Errorf("%q off: %+v", command, decision)
		}
		strict := settings
		strict.Guard = map[string]any{"rules": withLevel(nil, row, "refuse")}
		if got := Decide(command, strict).Rules(); !slices.Equal(got, []string{row}) {
			t.Errorf("%q set to refuse: %v", command, got)
		}
	}
	for command, row := range map[string]string{
		"git branch -D feature other":                       "git-branch-force-delete",
		"git branch -D other":                               "git-branch-force-delete",
		"git branch -D $B":                                  "git-branch-force-delete",
		"git worktree remove --force /Users/someone/x":      "git-worktree-force",
		"git worktree remove --force /Users/someone/edited": "git-worktree-force",
	} {
		if got := Decide(command, settings).Rules(); !slices.Equal(got, []string{row}) {
			t.Errorf("%q: %v", command, got)
		}
	}
	settings.Merged = nil
	if got := Decide("git branch -D feature", settings).Rules(); !slices.Equal(got, []string{"git-branch-force-delete"}) {
		t.Errorf("not asked: %v", got)
	}
}

// MergedOnHost asks GitHub for the closed pull requests from the branch and takes one merged with
// the branch's tip as its head.
func TestMergedOnHostAsksForTheBranchsTip(t *testing.T) {
	folder := realFolder(t)
	gitIn(t, folder, "init", "-q", "-b", "main")
	gitIn(t, folder, "commit", "-q", "--allow-empty", "-m", "one")
	gitIn(t, folder, "branch", "feature")
	write(t, filepath.Join(folder, "jackstay.json"), `{"jackstay_schema": 2, "github": {"account": "someone", "repository": "owner/repo"}}`)
	out, err := exec.Command("git", "-C", folder, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	tip := strings.TrimSpace(string(out))
	var lock sync.Mutex
	head := tip
	setHead := func(sha string) {
		lock.Lock()
		defer lock.Unlock()
		head = sha
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/repos/owner/repo/pulls" || request.URL.Query().Get("head") != "owner:feature" ||
			request.URL.Query().Get("state") != "closed" {
			http.NotFound(writer, request)
			return
		}
		lock.Lock()
		defer lock.Unlock()
		_ = json.NewEncoder(writer).Encode([]map[string]any{{"number": 41, "state": "closed",
			"merged_at": "2026-01-02T03:04:05Z", "head": map[string]any{"ref": "feature", "sha": head}}})
	}))
	defer server.Close()
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GH_TOKEN", "test-token")
	t.Setenv("JACKSTAY_GITHUB_API_URL", server.URL+"/")
	if got := MergedOnHost(folder, "feature"); got != 41 {
		t.Errorf("merged with the tip: %d", got)
	}
	if got := MergedOnHost(folder, ""); got != 0 {
		t.Errorf("main has no pull request: %d", got)
	}
	setHead(strings.Repeat("0", 40))
	if got := MergedOnHost(folder, "feature"); got != 0 {
		t.Errorf("merged with another head: %d", got)
	}
	setHead(tip)
	write(t, filepath.Join(folder, "jackstay.json"), `{"jackstay_schema": 2, "github": {"repository": "owner/repo"}}`)
	if got := MergedOnHost(folder, "feature"); got != 0 {
		t.Errorf("no github.account: %d", got)
	}
}
