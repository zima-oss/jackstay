package runstate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func commitName(number int) string { return fmt.Sprintf("%040d", number) }

// setup points the cache at a folder of the test and returns the project's folder.
func setup(t *testing.T) string {
	t.Helper()
	cache := t.TempDir()
	t.Setenv("JACKSTAY_CACHE", cache)
	return filepath.Join(cache, "run-state", "demo")
}

func dead(string) bool { return false }

func TestTheFolderIsKeyedByProjectAndCommitAndIsPrivate(t *testing.T) {
	project := setup(t)
	first, err := Make(Request{Project: "demo", Commit: commitName(1), Alive: dead})
	if err != nil {
		t.Fatal(err)
	}
	second, err := Make(Request{Project: "demo", Commit: commitName(1), Alive: dead})
	if err != nil {
		t.Fatal(err)
	}
	if first.Folder != second.Folder || first.Folder != filepath.Join(project, commitName(1)) {
		t.Fatalf("folders %q and %q", first.Folder, second.Folder)
	}
	if info, err := os.Stat(first.Folder); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("folder: %v %v", info, err)
	}
	other, err := Make(Request{Project: "demo", Commit: commitName(2), Alive: dead})
	if err != nil || other.Folder == first.Folder {
		t.Fatalf("another commit shares the folder: %v %v", other, err)
	}
}

func TestEachRunWritesAnOwnerFileAndReleaseRemovesIt(t *testing.T) {
	setup(t)
	first, _ := Make(Request{Project: "demo", Commit: commitName(1), Alive: func(string) bool { return true }})
	second, _ := Make(Request{Project: "demo", Commit: commitName(1), Alive: func(string) bool { return true }})
	owners := filepath.Join(first.Folder, "owners")
	if entries, _ := os.ReadDir(owners); len(entries) != 2 {
		t.Fatalf("owner files: %v", entries)
	}
	first.Release()
	entries, _ := os.ReadDir(owners)
	if len(entries) != 1 {
		t.Fatalf("after release: %v", entries)
	}
	second.Release()
	if _, err := os.Stat(first.Folder); err != nil {
		t.Fatalf("the folder must stay for the next run: %v", err)
	}
}

// age makes the folders older than any later one, the first the oldest.
func age(t *testing.T, project string, numbers ...int) {
	t.Helper()
	base := time.Now().Add(-time.Hour)
	for index, number := range numbers {
		when := base.Add(time.Duration(index) * time.Minute)
		if err := os.Chtimes(filepath.Join(project, commitName(number)), when, when); err != nil {
			t.Fatal(err)
		}
	}
}

func TestThe21stFolderRemovesTheOldestWithoutALiveOwner(t *testing.T) {
	project := setup(t)
	numbers := []int{}
	for number := 1; number <= MaxCommitFolders; number++ {
		state, err := Make(Request{Project: "demo", Commit: commitName(number), Alive: dead})
		if err != nil {
			t.Fatal(err)
		}
		state.Release()
		numbers = append(numbers, number)
	}
	age(t, project, numbers...)
	if _, err := Make(Request{Project: "demo", Commit: commitName(21), Alive: dead}); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(project)
	if len(entries) != MaxCommitFolders {
		t.Fatalf("%d folders kept", len(entries))
	}
	if _, err := os.Stat(filepath.Join(project, commitName(1))); !os.IsNotExist(err) {
		t.Fatalf("the oldest stays: %v", err)
	}
	if _, err := os.Stat(filepath.Join(project, commitName(2))); err != nil {
		t.Fatalf("the second oldest went: %v", err)
	}
}

func TestAFolderWithALiveOwnerIsKeptAndADeadOwnerIsRemoved(t *testing.T) {
	project := setup(t)
	everyone := func(string) bool { return true }
	var numbers []int
	for number := 1; number <= MaxCommitFolders; number++ {
		// The owner files stay behind, as when a run is killed; only the oldest names a live one.
		if _, err := Make(Request{Project: "demo", Commit: commitName(number), Alive: everyone}); err != nil {
			t.Fatal(err)
		}
		words := "gone\n"
		if number == 1 {
			words = "live\n"
		}
		file := firstOwner(t, filepath.Join(project, commitName(number)))
		if err := os.WriteFile(file, []byte(words), 0o600); err != nil {
			t.Fatal(err)
		}
		numbers = append(numbers, number)
	}
	age(t, project, numbers...)
	alive := func(words string) bool { return words == "live\n" }
	if _, err := Make(Request{Project: "demo", Commit: commitName(21), Alive: alive}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(project, commitName(1))); err != nil {
		t.Fatalf("the folder with a live owner went: %v", err)
	}
	if _, err := os.Stat(filepath.Join(project, commitName(2))); !os.IsNotExist(err) {
		t.Fatalf("the oldest folder with only a dead owner stays: %v", err)
	}
	if entries, _ := os.ReadDir(project); len(entries) != MaxCommitFolders {
		t.Fatalf("%d folders", len(entries))
	}
	if owners, _ := os.ReadDir(filepath.Join(project, commitName(1), "owners")); len(owners) != 1 {
		t.Fatalf("the live owner file went: %v", owners)
	}
}

func TestADeadOwnerFileOfTheFolderMadeIsRemoved(t *testing.T) {
	project := setup(t)
	if _, err := Make(Request{Project: "demo", Commit: commitName(1), Alive: func(string) bool { return true }}); err != nil {
		t.Fatal(err)
	}
	stale := firstOwner(t, filepath.Join(project, commitName(1)))
	if _, err := Make(Request{Project: "demo", Commit: commitName(1), Alive: func(words string) bool { return !strings.Contains(words, "jst run-state") }}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("the dead owner file stays: %v", err)
	}
}

func firstOwner(t *testing.T, folder string) string {
	t.Helper()
	owners, err := os.ReadDir(filepath.Join(folder, "owners"))
	if err != nil || len(owners) == 0 {
		t.Fatalf("no owner file: %v", err)
	}
	return filepath.Join(folder, "owners", owners[0].Name())
}

func TestAReadOnlyCacheRootIsAnError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JACKSTAY_CACHE", file)
	if state, err := Make(Request{Project: "demo", Commit: commitName(1), Alive: dead}); err == nil || state != nil {
		t.Fatalf("made %v: %v", state, err)
	}
}

func TestACommitThatIsAPathIsRefused(t *testing.T) {
	setup(t)
	for _, commit := range []string{"", "..", "a/b"} {
		if _, err := Make(Request{Project: "demo", Commit: commit, Alive: dead}); err == nil || !strings.Contains(err.Error(), "not a commit") {
			t.Fatalf("%q: %v", commit, err)
		}
	}
}
