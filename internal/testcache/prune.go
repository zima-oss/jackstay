package testcache

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// Bound is the most entries a `test/` folder holds, for every project of the machine: a write
	// that finds more removes the oldest (by mtime, which a hit touches) down to BoundAfter.
	Bound = 10000
	// BoundAfter is how many entries are left when a write finds more than Bound.
	BoundAfter = 9000
	// KeepDays is how long an untouched entry is kept by Prune.
	KeepDays = 30
	// partialAge is how old a write's leftover temporary file is before Prune removes it.
	partialAge = 24 * time.Hour
)

type aged struct {
	path     string
	modified time.Time
}

// named are the folder's regular files of one kind: entries (".json"), markers (".failed") or
// the temporary files a write left behind (".partial"). One folder read, no stat.
func (store *Store) named(suffix string) ([]os.DirEntry, error) {
	names, err := os.ReadDir(store.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found []os.DirEntry
	for _, name := range names {
		if name.Type().IsRegular() && strings.HasSuffix(name.Name(), suffix) {
			found = append(found, name)
		}
	}
	return found, nil
}

// listed are the files of one kind (named) with their mtimes.
func (store *Store) listed(suffix string) ([]aged, error) {
	names, err := store.named(suffix)
	if err != nil {
		return nil, err
	}
	return store.aged(names), nil
}

func (store *Store) aged(names []os.DirEntry) []aged {
	var found []aged
	for _, name := range names {
		info, err := name.Info()
		if err != nil {
			continue
		}
		found = append(found, aged{path: filepath.Join(store.Dir, name.Name()), modified: info.ModTime()})
	}
	return found
}

// bound removes the oldest entries down to BoundAfter when the folder holds more than Bound. Under
// the bound it costs one folder read; the entries are stat'ed only past it.
func (store *Store) bound() (removed int, err error) {
	most, after := Bound, BoundAfter
	if store.scaledBound > 0 {
		most, after = store.scaledBound, store.scaledBound*BoundAfter/Bound
	}
	names, err := store.named(".json")
	if err != nil || len(names) <= most {
		return 0, err
	}
	entries := store.aged(names)
	if len(entries) <= after {
		return 0, nil
	}
	slices.SortFunc(entries, func(left, right aged) int {
		if order := left.modified.Compare(right.modified); order != 0 {
			return order
		}
		return strings.Compare(left.path, right.path)
	})
	for _, entry := range entries[:len(entries)-after] {
		if os.Remove(entry.path) == nil {
			removed++
		}
	}
	return removed, nil
}

// Prune removes entries untouched for KeepDays, failure markers that no longer live and the
// temporary files of writes that never finished; then it holds the folder to the bound.
func (store *Store) Prune() (removed int, err error) {
	now := store.now()
	limits := map[string]time.Duration{
		".json":    KeepDays * 24 * time.Hour,
		".failed":  store.maxAge() + MarkerExtra,
		".partial": partialAge,
	}
	for _, suffix := range []string{".json", ".failed", ".partial"} {
		files, err := store.listed(suffix)
		if err != nil {
			return removed, err
		}
		for _, file := range files {
			if store.keep(file, suffix, now, limits[suffix]) {
				continue
			}
			if os.Remove(file.path) == nil {
				removed++
			}
		}
	}
	bounded, err := store.bound()
	return removed + bounded, err
}

// keep says whether Prune leaves a file: a marker while it lives by the time it records (by its
// mtime when it cannot be read), any other file while it is younger than its limit.
func (store *Store) keep(file aged, suffix string, now time.Time, limit time.Duration) bool {
	if suffix == ".failed" {
		hash := strings.TrimSuffix(filepath.Base(file.path), suffix)
		if failed, readable := store.readMarker(hash); readable {
			return now.Sub(failed.Failed) <= limit
		}
	}
	return now.Sub(file.modified) <= limit
}
