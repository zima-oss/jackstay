package testcache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/homedir"
)

// clock is a settable clock for a store.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time           { return c.now }
func (c *clock) advance(by time.Duration) { c.now = c.now.Add(by) }

func newStore(t *testing.T) (*Store, *clock) {
	t.Helper()
	// Long before the real clock, so a file the store writes is newer than every planted one.
	at := &clock{now: time.Date(2020, 6, 1, 12, 0, 0, 0, time.UTC)}
	return &Store{Dir: filepath.Join(t.TempDir(), "test"), Now: at.Now}, at
}

func hashOf(n int) string { return fmt.Sprintf("%064x", n) }

func entryOf(hash string, started time.Time) Entry {
	return Entry{Hash: hash, Outcome: Passed, Seconds: 1, Jackstay: "1.0.0", RunID: "run-1", Head: "h",
		Started: started, Ended: started.Add(time.Second)}
}

func TestWriteThenLookup(t *testing.T) {
	store, at := newStore(t)
	hash := hashOf(1)
	if err := store.Write(entryOf(hash, at.now)); err != nil {
		t.Fatal(err)
	}
	got, ok, why := store.Lookup(hash, "1.0.0")
	if !ok || got.RunID != "run-1" {
		t.Fatalf("lookup: ok=%v why=%q", ok, why)
	}
	cases := []struct {
		name    string
		prepare func()
		version string
		want    string
	}{
		{"another version", func() {}, "1.0.1", "written by jackstay 1.0.0"},
		{"too old", func() { at.advance(DefaultMaxAge + time.Minute) }, "1.0.0", "older than the age limit"},
	}
	for _, each := range cases {
		each.prepare()
		if _, ok, why := store.Lookup(hash, each.version); ok || !strings.Contains(why, each.want) {
			t.Errorf("%s: ok=%v why=%q", each.name, ok, why)
		}
	}
	if _, ok, why := store.Lookup(hashOf(2), "1.0.0"); ok || why != "no entry" {
		t.Errorf("missing: ok=%v why=%q", ok, why)
	}
	if _, ok, _ := store.Lookup("../escape", "1.0.0"); ok {
		t.Error("a path that is not a hash was looked up")
	}
}

func TestWriteRefusesWhatIsNotAPass(t *testing.T) {
	store, at := newStore(t)
	entry := entryOf(hashOf(1), at.now)
	entry.Outcome = "failed"
	var notWritten *NotWritten
	if err := store.Write(entry); !errors.As(err, &notWritten) {
		t.Fatalf("a failure was written: %v", err)
	}
	if err := store.Write(entryOf("not-a-hash", at.now)); !errors.As(err, &notWritten) {
		t.Fatalf("a bad hash was written: %v", err)
	}
}

func TestFailureMarker(t *testing.T) {
	store, at := newStore(t)
	hash := hashOf(7)
	started := at.now
	if err := store.Write(entryOf(hash, started)); err != nil {
		t.Fatal(err)
	}
	at.advance(time.Hour)
	if err := store.Fail(hash, "run-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.entryPath(hash)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the failure left the entry: %v", err)
	}
	// An entry that started before the failure (a concurrent run writing back) is refused, and so
	// is any write while the marker lives (W-013).
	if err := store.Write(entryOf(hash, started)); !errors.Is(err, ErrFailureLives) {
		t.Fatalf("a write during the marker's life: %v", err)
	}
	if err := store.Write(entryOf(hash, at.now.Add(time.Minute))); !errors.Is(err, ErrFailureLives) {
		t.Fatalf("a rerun's pass during the marker's life: %v", err)
	}
	// An entry planted before the marker, as by a writer that checked just before it, is not used.
	writeRaw(t, store, entryOf(hash, started))
	at.advance(time.Hour)
	if _, ok, why := store.Lookup(hash, "1.0.0"); ok || !strings.Contains(why, "failure") {
		t.Fatalf("an entry older than the marker was used: %q", why)
	}
	// The marker lives max_age_hours + 1 day from the failure.
	at.now = started.Add(time.Hour + DefaultMaxAge + MarkerExtra)
	if err := store.Write(entryOf(hash, started)); !errors.Is(err, ErrFailureLives) {
		t.Fatalf("a write at the last moment of the marker's life: %v", err)
	}
	at.advance(time.Second)
	fresh := entryOf(hash, at.now)
	if err := store.Write(fresh); err != nil {
		t.Fatalf("a write after the marker expired: %v", err)
	}
	if _, ok, why := store.Lookup(hash, "1.0.0"); !ok {
		t.Fatalf("the new entry is not used: %q", why)
	}
}

func TestUnreadableMarkerBlocks(t *testing.T) {
	store, at := newStore(t)
	hash := hashOf(8)
	if err := os.MkdirAll(store.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.markerPath(hash), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Write(entryOf(hash, at.now)); !errors.Is(err, ErrFailureLives) {
		t.Fatalf("an unreadable marker let a write through: %v", err)
	}
}

func writeRaw(t *testing.T, store *Store, entry Entry) {
	t.Helper()
	marker := store.markerPath(entry.Hash)
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := store.Write(entry); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadOnlyFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	store, at := newStore(t)
	hash := hashOf(3)
	if err := store.Write(entryOf(hash, at.now)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(store.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(store.Dir, 0o700) })
	if _, ok, why := store.Lookup(hash, "1.0.0"); !ok {
		t.Fatalf("a read-only folder gave no hit: %q", why)
	}
	err := store.Write(entryOf(hashOf(4), at.now))
	var notWritten *NotWritten
	if !errors.As(err, &notWritten) || !strings.HasPrefix(err.Error(), "cache: not written (") {
		t.Fatalf("a write into a read-only folder: %v", err)
	}
	if err := store.Fail(hash, "run-2"); !errors.As(err, &notWritten) {
		t.Fatalf("a marker into a read-only folder: %v", err)
	}
}

func TestHitTouchesTheEntry(t *testing.T) {
	store, at := newStore(t)
	hash := hashOf(5)
	if err := store.Write(entryOf(hash, at.now)); err != nil {
		t.Fatal(err)
	}
	old := at.now.Add(-48 * time.Hour)
	if err := os.Chtimes(store.entryPath(hash), old, old); err != nil {
		t.Fatal(err)
	}
	at.advance(time.Hour)
	if _, ok, why := store.Lookup(hash, "1.0.0"); !ok {
		t.Fatal(why)
	}
	info, err := os.Stat(store.entryPath(hash))
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(at.now) {
		t.Fatalf("mtime %v, want %v", info.ModTime(), at.now)
	}
}

func TestWriteIsAtomic(t *testing.T) {
	store, at := newStore(t)
	hash := hashOf(6)
	// A folder in the entry's place makes the rename fail.
	blocker := filepath.Join(store.entryPath(hash), "inside")
	if err := os.MkdirAll(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	var notWritten *NotWritten
	if err := store.Write(entryOf(hash, at.now)); !errors.As(err, &notWritten) {
		t.Fatalf("a failed rename was not reported: %v", err)
	}
	names, err := os.ReadDir(store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0].Name() != hash+".json" || !names[0].IsDir() {
		t.Fatalf("the failed write left %v", names)
	}
}

func TestBound(t *testing.T) {
	if Bound != 10000 || BoundAfter != 9000 {
		t.Fatalf("the bound is %d down to %d, want 10000 down to 9000", Bound, BoundAfter)
	}
	// The same rule on a folder a hundred times smaller: past 100 entries, 90 are left.
	store, at := newStore(t)
	store.scaledBound = Bound / 100
	most, after := store.scaledBound, BoundAfter/100
	if err := os.MkdirAll(store.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	start := at.now.Add(-time.Duration(most) * time.Minute)
	for index := range most {
		path := store.entryPath(hashOf(index))
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		modified := start.Add(time.Duration(index) * time.Minute)
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	// The folder at the bound is left as it is.
	if removed, err := store.bound(); removed != 0 || err != nil {
		t.Fatalf("a folder at the bound lost %d entries: %v", removed, err)
	}
	newest := hashOf(most + 1)
	if err := store.Write(entryOf(newest, at.now)); err != nil {
		t.Fatal(err)
	}
	entries, err := store.listed(".json")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != after {
		t.Fatalf("%d entries after the bound, want %d", len(entries), after)
	}
	removed := most + 1 - after
	for index, want := range map[int]bool{0: false, removed - 1: false, removed: true, most - 1: true} {
		if _, err := os.Stat(store.entryPath(hashOf(index))); (err == nil) != want {
			t.Errorf("entry %d kept=%v, want %v", index, err == nil, want)
		}
	}
	if _, err := os.Stat(store.entryPath(newest)); err != nil {
		t.Error("the new entry was removed")
	}
}

func TestPrune(t *testing.T) {
	store, at := newStore(t)
	stale, fresh, expired, living := hashOf(1), hashOf(2), hashOf(3), hashOf(4)
	for _, hash := range []string{stale, fresh} {
		if err := store.Write(entryOf(hash, at.now)); err != nil {
			t.Fatal(err)
		}
	}
	untouched := at.now.Add(-(KeepDays*24 + 1) * time.Hour)
	if err := os.Chtimes(store.entryPath(stale), untouched, untouched); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(store.entryPath(fresh), at.now, at.now); err != nil {
		t.Fatal(err)
	}
	if err := store.Fail(expired, "run"); err != nil {
		t.Fatal(err)
	}
	at.advance(DefaultMaxAge + MarkerExtra + time.Second)
	if err := store.Fail(living, "run"); err != nil {
		t.Fatal(err)
	}
	partial := filepath.Join(store.Dir, "."+fresh+".json.123.partial")
	if err := os.WriteFile(partial, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	leftover := at.now.Add(-2 * partialAge)
	if err := os.Chtimes(partial, leftover, leftover); err != nil {
		t.Fatal(err)
	}
	removed, err := store.Prune()
	if err != nil || removed != 3 {
		t.Fatalf("removed %d, %v; want 3", removed, err)
	}
	for path, want := range map[string]bool{
		store.entryPath(stale): false, store.entryPath(fresh): true,
		store.markerPath(expired): false, store.markerPath(living): true, partial: false,
	} {
		if _, err := os.Stat(path); (err == nil) != want {
			t.Errorf("%s kept=%v, want %v", filepath.Base(path), err == nil, want)
		}
	}
}

func TestToolchainMemo(t *testing.T) {
	var mutex sync.Mutex
	runs := map[string]int{}
	fake := func(_ context.Context, argv []string, dir string, environ []string) (string, error) {
		mutex.Lock()
		defer mutex.Unlock()
		runs[strings.Join(argv, " ")+"@"+dir]++
		if argv[0] == "broken" {
			return "", errors.New("failed")
		}
		return "v1 in " + dir, nil
	}
	toolchain := NewToolchain(fake)
	ctx := context.Background()
	ask := func(argv []string, dir string, environ ...string) (string, error) {
		return toolchain.Say(ctx, argv, dir, environ)
	}
	swift := []string{"swift", "--version"}
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() { _, _ = ask(swift, "a", "A=1", "B=2") })
	}
	group.Wait()
	if said, _ := ask(swift, "a", "B=2", "A=1"); said != "v1 in a" {
		t.Fatalf("said %q", said)
	}
	if runs["swift --version@a"] != 1 {
		t.Fatalf("one key ran %d times", runs["swift --version@a"])
	}
	_, _ = ask(swift, "b", "A=1", "B=2")
	_, _ = ask(swift, "a", "A=1", "B=3")
	if runs["swift --version@b"] != 1 || runs["swift --version@a"] != 2 {
		t.Fatalf("another cwd or environ was not its own key: %v", runs)
	}
	for range 2 {
		if _, err := ask([]string{"broken"}, "a"); err == nil {
			t.Fatal("a failure was not given back")
		}
	}
	if runs["broken@a"] != 1 {
		t.Fatalf("a failure ran %d times", runs["broken@a"])
	}
	outputs, err := toolchain.Outputs(ctx, [][]string{swift}, "a", []string{"A=1", "B=2"})
	if err != nil || len(outputs) != 1 || outputs[0].Said != "v1 in a" || runs["swift --version@a"] != 2 {
		t.Fatalf("outputs %v, %v, runs %v", outputs, err, runs)
	}
}

func TestCacheRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("JACKSTAY_HOME", home)
	t.Setenv("JACKSTAY_CACHE", "")
	if root, err := homedir.CacheRoot(); err != nil || root != filepath.Join(home, "cache") {
		t.Fatalf("default: %q, %v", root, err)
	}
	chosen := t.TempDir()
	t.Setenv("JACKSTAY_CACHE", chosen)
	store, err := Open(nil, 0)
	if err != nil || store.Dir != filepath.Join(chosen, "test") {
		t.Fatalf("JACKSTAY_CACHE: %+v, %v", store, err)
	}
	t.Setenv("JACKSTAY_CACHE", "relative/cache")
	if _, err := homedir.CacheRoot(); err == nil {
		t.Fatal("a relative JACKSTAY_CACHE was taken")
	}
}

func TestEntryWithManyInputsIsSmall(t *testing.T) {
	store, at := newStore(t)
	material := Material{Jackstay: "1.0.0", Definition: map[string]any{"words": []string{"swift", "test"}}}
	for index := range 20000 {
		material.Inputs = append(material.Inputs, Blob{Mode: "100644", ID: fmt.Sprintf("%040x", index), Path: fmt.Sprintf("Sources/file%05d.swift", index)})
	}
	hash, hashed, err := Hash(material, "")
	if err != nil {
		t.Fatal(err)
	}
	entry := entryOf(hash, at.now)
	entry.Material = Explain(hashed)
	if err := store.Write(entry); err != nil {
		t.Fatalf("an entry of 20,000 inputs: %v", err)
	}
	got, ok, why := store.Lookup(hash, "1.0.0")
	if !ok || got.Material.Inputs.Count != 20000 || got.Material.Inputs.Digest == "" || got.Material.Material.Inputs != nil {
		t.Fatalf("lookup: ok=%v why=%q material=%+v", ok, why, got.Material.Inputs)
	}
	info, err := os.Stat(store.entryPath(hash))
	if err != nil || info.Size() > 4096 {
		t.Fatalf("the entry takes %d bytes: %v", info.Size(), err)
	}
	reordered := slices.Clone(hashed.Inputs)
	slices.Reverse(reordered)
	hashed.Inputs = reordered
	if Explain(hashed).Inputs != got.Material.Inputs {
		t.Fatal("the inputs' summary depends on their order")
	}
}

func TestToolchainForgetsACancelledRun(t *testing.T) {
	runs := 0
	fake := func(ctx context.Context, _ []string, _ string, _ []string) (string, error) {
		runs++
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return "v1", nil
	}
	toolchain := NewToolchain(fake)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := toolchain.Say(cancelled, []string{"swift", "--version"}, "a", nil); err == nil {
		t.Fatal("a cancelled run gave an answer")
	}
	if said, err := toolchain.Say(context.Background(), []string{"swift", "--version"}, "a", nil); err != nil || said != "v1" || runs != 2 {
		t.Fatalf("after a cancelled run: %q, %v, %d runs", said, err, runs)
	}
}
