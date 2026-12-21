//go:build integration

package clonestate

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/testrepo"
)

// The main checkout and a linked worktree of one clone share one clone folder; RememberHere adds the
// clone to its project's list once, and does nothing outside a project.
func TestWorktreesOfOneCloneShareItsFolder(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"jackstay.json": `{"jackstay_schema": 5, "project": "Demo"}`})
	linked := filepath.Join(filepath.Dir(repo.Root), "linked")
	repo.Git("worktree", "add", "-q", "-b", "side", linked)
	main, err := CommonDir(repo.Root)
	if err != nil {
		t.Fatal(err)
	}
	beside, err := CommonDir(linked)
	if err != nil {
		t.Fatal(err)
	}
	if main != beside || main != filepath.Join(repo.Root, ".git") {
		t.Fatalf("common dirs %s and %s", main, beside)
	}
	for index, dir := range []string{linked, repo.Root} {
		common, added, err := RememberHere(dir)
		if err != nil || common != main || added != (index == 0) {
			t.Fatalf("RememberHere(%s): %s %v %v", dir, common, added, err)
		}
	}
	if known := Known(repo.Home, homedir.MarkerName("Demo")); len(known) != 1 || known[0] != main {
		t.Fatalf("known %v", known)
	}
	if info, err := os.Stat(Folder(main)); err != nil || !info.IsDir() {
		t.Fatalf("no clone folder: %v", err)
	}
	outside := t.TempDir()
	if common, added, err := RememberHere(outside); common != "" || added || err != nil {
		t.Fatalf("outside a project: %q %v %v", common, added, err)
	}
	if err := os.WriteFile(filepath.Join(outside, "jackstay.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if common, added, err := RememberHere(outside); common != "" || added || err != nil {
		t.Fatalf("a project outside git: %q %v %v", common, added, err)
	}
}
