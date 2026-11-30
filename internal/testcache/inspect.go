package testcache

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/zima-oss/jackstay/internal/durable"
)

// ErrNotFound is an Inspect of a hash that has neither an entry nor a failure marker.
var ErrNotFound = errors.New("no entry and no failure marker for this hash")

// Inspection is what the store holds of one hash, read without touching it.
type Inspection struct {
	Entry *Entry `json:"entry,omitempty"`
	// Failed and FailedRun are the failure marker's time and run; zero without one.
	Failed    time.Time `json:"failed,omitzero"`
	FailedRun string    `json:"failed_run,omitempty"`
	// Why is the reason the entry could not be used now ("" when it could, by age and marker; the
	// jackstay version is the caller's to compare).
	Why string `json:"why,omitempty"`
}

// Inspect is the entry and the failure marker of hash, for `jst cache show HASH`: it never
// touches the entry's mtime. ErrNotFound when the store holds neither.
func (store *Store) Inspect(hash string) (Inspection, error) {
	var found Inspection
	if !hashForm.MatchString(hash) {
		return found, fmt.Errorf("not a hash: %q (64 hexadecimal digits)", hash)
	}
	data, err := durable.ReadLimited(store.entryPath(hash), entryLimit)
	switch {
	case err == nil:
		var entry Entry
		if err := json.Unmarshal(data, &entry); err != nil || entry.Hash != hash {
			return found, fmt.Errorf("the entry of %s cannot be read", hash)
		}
		found.Entry = &entry
	case !errors.Is(err, os.ErrNotExist):
		return found, fmt.Errorf("the entry of %s cannot be read: %w", hash, err)
	}
	if failed, readable := store.readMarker(hash); readable {
		found.Failed, found.FailedRun = failed.Failed, failed.RunID
	} else if _, err := os.Lstat(store.markerPath(hash)); err == nil {
		return found, fmt.Errorf("the failure marker of %s cannot be read", hash)
	}
	if found.Entry == nil && found.Failed.IsZero() {
		return found, ErrNotFound
	}
	if entry := found.Entry; entry != nil {
		now := store.now()
		switch {
		case entry.Outcome != Passed && entry.Outcome != ExitedZero:
			found.Why = fmt.Sprintf("the outcome %q is not a pass", entry.Outcome)
		case now.Sub(entry.Ended) > store.maxAge():
			found.Why = "older than the age limit"
		case !found.Failed.IsZero() && now.Sub(found.Failed) <= store.maxAge()+MarkerExtra && !entry.Started.After(found.Failed):
			found.Why = "a failure of this hash is newer than the entry"
		}
	}
	return found, nil
}

// KindUsage is what the files of one kind take in the `test/` folder.
type KindUsage struct {
	Kind  string `json:"kind"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

// Usage is the count and bytes of the entries, the failure markers and the leftovers of writes
// that never finished, in that order. A folder that does not exist holds nothing.
func (store *Store) Usage() ([]KindUsage, error) {
	var usage []KindUsage
	for _, kind := range []struct{ name, suffix string }{{"entries", ".json"}, {"failure markers", ".failed"}, {"partial writes", ".partial"}} {
		names, err := store.named(kind.suffix)
		if err != nil {
			return nil, err
		}
		each := KindUsage{Kind: kind.name, Files: len(names)}
		for _, name := range names {
			if info, err := name.Info(); err == nil {
				each.Bytes += info.Size()
			}
		}
		usage = append(usage, each)
	}
	return usage, nil
}
