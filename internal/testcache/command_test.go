package testcache

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/runstate"
)

func runCache(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(args, strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// cacheAt points the cache root at a folder of the test and returns a store on its test/ folder.
func cacheAt(t *testing.T, at *clock) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("JACKSTAY_CACHE", root)
	return &Store{Dir: filepath.Join(root, "test"), Now: at.Now}, root
}

func TestShowPrintsAHashsMaterialAndItsFailure(t *testing.T) {
	at := &clock{now: time.Date(2020, 6, 1, 12, 0, 0, 0, time.UTC)}
	store, _ := cacheAt(t, at)
	hash := hashOf(7)
	entry := entryOf(hash, at.now)
	entry.Material = &Explanation{Material: Material{Definition: map[string]any{"K": "v"}}, Inputs: InputsSummary{Count: 3, Digest: "abc"}}
	if err := store.Write(entry); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCache(t, "show", hash)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, want := range []string{"hash: " + hash, "outcome: passed in 1.0s", "run: run-1", `"count": 3`, `"digest": "abc"`, `"K": "v"`} {
		if !strings.Contains(stdout, want) {
			t.Errorf("show lacks %q:\n%s", want, stdout)
		}
	}
	if err := store.Fail(hashOf(8), "run-9"); err != nil {
		t.Fatal(err)
	}
	if _, stdout, _ := runCache(t, "show", hashOf(8)); !strings.Contains(stdout, "failure: ") || !strings.Contains(stdout, "run run-9") {
		t.Fatalf("the marker is not shown:\n%s", stdout)
	}
	_, asJSON, _ := runCache(t, "show", hash, "--json")
	var decoded Inspection
	if err := json.Unmarshal([]byte(asJSON), &decoded); err != nil || decoded.Entry == nil || decoded.Entry.RunID != "run-1" {
		t.Fatalf("json: %v\n%s", err, asJSON)
	}
}

func TestShowSaysWhyAnEntryCannotBeUsedAndDoesNotTouchIt(t *testing.T) {
	at := &clock{now: time.Date(2020, 6, 1, 12, 0, 0, 0, time.UTC)}
	store, _ := cacheAt(t, at)
	hash := hashOf(1)
	if err := store.Write(entryOf(hash, at.now)); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(store.entryPath(hash), old, old); err != nil {
		t.Fatal(err)
	}
	at.advance(DefaultMaxAge + time.Hour)
	found, err := store.Inspect(hash)
	if err != nil || !strings.Contains(found.Why, "age limit") {
		t.Fatalf("%+v %v", found, err)
	}
	if info, _ := os.Stat(store.entryPath(hash)); !info.ModTime().Equal(old) {
		t.Fatalf("show touched the entry: %v", info.ModTime())
	}
}

func TestShowRefusesWhatIsNotAHashAndFindsNothingForAnUnknownOne(t *testing.T) {
	cacheAt(t, &clock{now: time.Now()})
	if code, _, stderr := runCache(t, "show", "nope"); code != 2 || !strings.Contains(stderr, "not a hash") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if code, _, stderr := runCache(t, "show", hashOf(5)); code != 1 || !strings.Contains(stderr, "no entry") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, args := range [][]string{{}, {"other"}, {"prune", "x"}, {"show", "a", "b"}} {
		if code, _, _ := runCache(t, args...); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

func TestShowWithoutAHashGivesSizesByKind(t *testing.T) {
	at := &clock{now: time.Date(2020, 6, 1, 12, 0, 0, 0, time.UTC)}
	store, root := cacheAt(t, at)
	if err := store.Write(entryOf(hashOf(1), at.now)); err != nil {
		t.Fatal(err)
	}
	if err := store.Fail(hashOf(2), "run-2"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.Dir, "x.partial"), []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "run-state", "demo", "abc"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "run-state", "demo", "abc", "log"), make([]byte, 2048), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCache(t, "show")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, want := range []string{"cache: " + root, "test: 1 entries, ", "test: 1 failure markers, ", "test: 1 partial writes, 5 B",
		"run-state: demo: 1 folders, 2.0 KiB"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("show lacks %q:\n%s", want, stdout)
		}
	}
}

func TestPruneMachineRemovesByAgeAndByCapWithAnInjectedClockAndSizes(t *testing.T) {
	at := &clock{now: time.Date(2020, 6, 1, 12, 0, 0, 0, time.UTC)}
	root := t.TempDir()
	store := &Store{Dir: filepath.Join(root, "test"), Now: at.Now}
	for _, number := range []int{1, 2} {
		if err := store.Write(entryOf(hashOf(number), at.now)); err != nil {
			t.Fatal(err)
		}
	}
	// Entry 1 is untouched for 31 days, entry 2 for 29 (by mtime, which a hit would refresh).
	for number, age := range map[int]int{1: 31, 2: 29} {
		stamp := at.now.Add(-time.Duration(age) * 24 * time.Hour)
		if err := os.Chtimes(store.entryPath(hashOf(number)), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(root, "run-state")
	for name, age := range map[string]int{"old": 2, "new": 1} {
		folder := filepath.Join(state, "demo", name)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		stamp := at.now.Add(-time.Duration(age) * 24 * time.Hour)
		if err := os.Chtimes(folder, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	machine := Machine{Store: store, State: runstate.Folders{Root: state, Now: at.Now, Alive: func(string) bool { return false },
		Size: func(string) int64 { return 1 << 30 }}}
	pruned, err := PruneMachine(machine)
	if err != nil {
		t.Fatal(err)
	}
	// Two folders of 1 GiB hold exactly the 2 GiB cap: nothing is over it.
	if pruned.Files != 1 || pruned.RunState.Capped != 0 {
		t.Fatalf("%+v", pruned)
	}
	if _, err := os.Stat(store.entryPath(hashOf(1))); !os.IsNotExist(err) {
		t.Fatal("the 31-day-old entry is still there")
	}
	if _, err := os.Stat(store.entryPath(hashOf(2))); err != nil {
		t.Fatal("the 29-day-old entry went")
	}
	machine.State.Size = func(string) int64 { return 1<<30 + 1 }
	if pruned, _ = PruneMachine(machine); pruned.RunState.Capped != 1 {
		t.Fatalf("over the cap: %+v", pruned)
	}
	if _, err := os.Stat(filepath.Join(state, "demo", "old")); !os.IsNotExist(err) {
		t.Fatal("the oldest folder was kept")
	}
}

func TestPruneCommandReportsWhatItRemoved(t *testing.T) {
	cacheAt(t, &clock{now: time.Now()})
	code, stdout, stderr := runCache(t, "prune")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "test: removed 0 files") ||
		!strings.Contains(stdout, "run-state: removed 0 folders untouched for 30 days and 0 over the 2.0 GiB") {
		t.Fatalf("exit %d: %s %s", code, stdout, stderr)
	}
	if code, stdout, _ := runCache(t, "prune", "--json"); code != 0 || !strings.Contains(stdout, `"run_state"`) {
		t.Fatalf("json: %d %s", code, stdout)
	}
}

func TestSize(t *testing.T) {
	for bytes, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 1536: "1.5 KiB", 2 << 30: "2.0 GiB"} {
		if got := Size(bytes); got != want {
			t.Errorf("%d: %q, want %q", bytes, got, want)
		}
	}
}
