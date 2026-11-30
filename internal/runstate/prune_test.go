package runstate

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

var epoch = time.Date(2021, 3, 1, 12, 0, 0, 0, time.UTC)

// plant makes a commit folder of a project, last touched age before epoch, with a file of size bytes
// and, when owned, an owner file.
func plant(t *testing.T, root, project, name string, age time.Duration, size int, owned bool) string {
	t.Helper()
	folder := filepath.Join(root, project, name)
	if err := os.MkdirAll(filepath.Join(folder, "owners"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "log"), make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	if owned {
		if err := os.WriteFile(filepath.Join(folder, "owners", "run"), []byte("me"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	touched := epoch.Add(-age)
	if err := os.Chtimes(folder, touched, touched); err != nil {
		t.Fatal(err)
	}
	return folder
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func day(days int) time.Duration { return time.Duration(days) * 24 * time.Hour }

func folders(root string, alive bool) Folders {
	return Folders{Root: root, Now: func() time.Time { return epoch }, Alive: func(string) bool { return alive }}
}

func TestPruneRemovesTheFoldersOlderThanThirtyDaysAndKeepsALiveOne(t *testing.T) {
	root := t.TempDir()
	young := plant(t, root, "demo", "young", day(29), 10, false)
	old := plant(t, root, "demo", "old", day(31), 10, false)
	owned := plant(t, root, "demo", "owned", day(40), 10, true)
	pruned, err := folders(root, true).Prune()
	if err != nil {
		t.Fatal(err)
	}
	if exists(old) || !exists(young) || !exists(owned) || pruned.Aged != 1 || pruned.Capped != 0 || pruned.Bytes != 10 {
		t.Fatalf("old %v young %v owned %v: %+v", exists(old), exists(young), exists(owned), pruned)
	}
	// The owner is dead now: its owner file goes and the folder with it.
	if _, err := folders(root, false).Prune(); err != nil || exists(owned) || exists(filepath.Join(root, "demo", "owned")) {
		t.Fatalf("a dead owner kept a folder: %v", err)
	}
}

func TestPruneHoldsAProjectToTheCapRemovingTheOldestFirstByInjectedSizes(t *testing.T) {
	root := t.TempDir()
	oldest := plant(t, root, "demo", "a", day(5), 1, false)
	middle := plant(t, root, "demo", "b", day(3), 1, false)
	newest := plant(t, root, "demo", "c", day(1), 1, false)
	other := plant(t, root, "other", "a", day(5), 1, false)
	sizes := map[string]int64{oldest: 600, middle: 500, newest: 400, other: 900}
	options := folders(root, false)
	options.Cap = 1000
	options.Size = func(folder string) int64 { return sizes[folder] }
	pruned, err := options.Prune()
	if err != nil {
		t.Fatal(err)
	}
	// 1500 over 1000: the oldest goes (900 left, under the cap); the other project is under it.
	if exists(oldest) || !exists(middle) || !exists(newest) || !exists(other) || pruned.Capped != 1 || pruned.Aged != 0 || pruned.Bytes != 600 {
		t.Fatalf("%v %v %v %v: %+v", exists(oldest), exists(middle), exists(newest), exists(other), pruned)
	}
	sizes[middle] = 5000
	pruned, _ = options.Prune()
	if exists(middle) || !exists(newest) || pruned.Capped != 1 {
		t.Fatalf("a second prune: %+v", pruned)
	}
}

func TestPruneNeverRemovesALiveFolderEvenOverTheCap(t *testing.T) {
	root := t.TempDir()
	live := plant(t, root, "demo", "live", day(2), 1, true)
	spare := plant(t, root, "demo", "spare", day(1), 1, false)
	options := folders(root, true)
	options.Cap = 10
	options.Size = func(string) int64 { return 100 }
	options.Alive = func(words string) bool { return words == "me" }
	// Only the folder with an owner file reads as live: the spare one has none.
	pruned, err := options.Prune()
	if err != nil {
		t.Fatal(err)
	}
	if !exists(live) || exists(spare) || pruned.Capped != 1 || !reflect.DeepEqual(pruned.Over, []string{"demo"}) {
		t.Fatalf("%+v", pruned)
	}
}

func TestPruneOfAMissingRootDoesNothingAndMeasureCountsFiles(t *testing.T) {
	missing := folders(filepath.Join(t.TempDir(), "none"), false)
	if pruned, err := missing.Prune(); err != nil || pruned.Aged+pruned.Capped != 0 {
		t.Fatalf("%+v %v", pruned, err)
	}
	root := t.TempDir()
	plant(t, root, "demo", "a", day(1), 7, false)
	plant(t, root, "demo", "b", day(2), 5, false)
	plant(t, root, "zeta", "a", day(2), 3, false)
	usage, err := folders(root, false).Measure()
	want := []Usage{{"demo", 2, 12}, {"zeta", 1, 3}}
	if err != nil || !reflect.DeepEqual(usage, want) {
		t.Fatalf("%+v %v", usage, err)
	}
}
