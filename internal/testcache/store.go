package testcache

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/homedir"
)

const (
	// DefaultMaxAge is how long an entry is used when receipts.max_age_hours is not set.
	DefaultMaxAge = 72 * time.Hour
	// MarkerExtra is how much longer than the entries' age limit a failure marker lives.
	MarkerExtra = 24 * time.Hour
	// entryLimit bounds an entry or marker file read back.
	entryLimit = 1 << 20
	// Passed is a judged pass, an outcome an entry may hold.
	Passed = "passed"
	// ExitedZero is exit 0 of a node judged by its exit status, the other outcome an entry may hold.
	ExitedZero = "exited-0"
)

// Entry is one node's pass, stored as `<hash>.json`.
type Entry struct {
	Hash     string  `json:"hash"`
	Outcome  string  `json:"outcome"`
	Seconds  float64 `json:"seconds"`
	Evidence any     `json:"evidence,omitempty"`
	Jackstay string  `json:"jackstay"`
	RunID    string  `json:"run_id"`
	Head     string  `json:"head"`
	Worktree string  `json:"worktree"`
	// Started and Ended are when the node ran; a failure marker blocks an entry started before it.
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended"`
	// Material is what the hash covered (Explain), so the entry can be explained.
	Material *Explanation `json:"material,omitempty"`
}

// marker is a failure of a hash, stored as `<hash>.failed`.
type marker struct {
	Hash   string    `json:"hash"`
	Failed time.Time `json:"failed"`
	RunID  string    `json:"run_id"`
}

// NotWritten is a write of the cache that did not happen; the run's outcome does not change, and
// the caller says it on one line (`cache: not written (…)`).
type NotWritten struct {
	Hash string
	Err  error
}

func (notWritten *NotWritten) Error() string {
	return fmt.Sprintf("cache: not written (%v)", notWritten.Err)
}

func (notWritten *NotWritten) Unwrap() error { return notWritten.Err }

// ErrFailureLives is a write refused because a failure marker of the hash still lives (W-013): a
// node that failed is cached on no pass until the marker expires.
var ErrFailureLives = errors.New("a failure of this hash is recorded and still lives")

var hashForm = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Store is the `test/` folder of a cache root. Now is the clock (time.Now when nil); MaxAge is
// receipts.max_age_hours (DefaultMaxAge when zero).
type Store struct {
	Dir    string
	Now    func() time.Time
	MaxAge time.Duration
	// scaledBound, when set, replaces Bound (and BoundAfter in proportion): a test's smaller folder.
	scaledBound int
}

// Open is the store under the machine's cache root (homedir.CacheRoot). Nothing is made yet: a
// write makes the folder.
func Open(now func() time.Time, maxAge time.Duration) (*Store, error) {
	root, err := homedir.CacheRoot()
	if err != nil {
		return nil, err
	}
	return &Store{Dir: filepath.Join(root, "test"), Now: now, MaxAge: maxAge}, nil
}

func (store *Store) now() time.Time {
	if store.Now == nil {
		return time.Now()
	}
	return store.Now()
}

func (store *Store) maxAge() time.Duration {
	if store.MaxAge <= 0 {
		return DefaultMaxAge
	}
	return store.MaxAge
}

func (store *Store) entryPath(hash string) string  { return filepath.Join(store.Dir, hash+".json") }
func (store *Store) markerPath(hash string) string { return filepath.Join(store.Dir, hash+".failed") }

// Lookup is the entry of hash when it may be used, else the reason it may not ("" with ok).
// It may be used when it holds an allowed outcome, its jackstay version is jackstay, it ended at
// most MaxAge ago, and no living failure marker is newer than its start. A hit touches the
// entry's mtime (which the bound and pruning read); a read-only folder still gives hits.
func (store *Store) Lookup(hash, jackstay string) (entry Entry, ok bool, why string) {
	if !hashForm.MatchString(hash) {
		return Entry{}, false, "not a hash"
	}
	path := store.entryPath(hash)
	data, err := durable.ReadLimited(path, entryLimit)
	if errors.Is(err, os.ErrNotExist) {
		return Entry{}, false, "no entry"
	}
	if err != nil {
		return Entry{}, false, fmt.Sprintf("the entry cannot be read: %v", err)
	}
	if err := json.Unmarshal(data, &entry); err != nil || entry.Hash != hash {
		return Entry{}, false, "the entry is not one of this hash"
	}
	now := store.now()
	switch {
	case entry.Outcome != Passed && entry.Outcome != ExitedZero:
		return entry, false, fmt.Sprintf("the entry's outcome %q is not a pass", entry.Outcome)
	case entry.Jackstay != jackstay:
		return entry, false, fmt.Sprintf("the entry was written by jackstay %s", entry.Jackstay)
	case now.Sub(entry.Ended) > store.maxAge():
		return entry, false, "the entry is older than the age limit"
	}
	if failed, lives := store.livingMarker(hash, now); lives && !entry.Started.After(failed.Failed) {
		return entry, false, "a failure of this hash is newer than the entry"
	}
	_ = os.Chtimes(path, now, now)
	return entry, true, ""
}

// Write stores entry as the pass of entry.Hash, whole or not at all, then holds the folder to
// the bound. A *NotWritten says why it was not stored: a living failure marker (ErrFailureLives),
// an outcome that is not a pass, or a folder that cannot be written.
func (store *Store) Write(entry Entry) error {
	refuse := func(err error) error { return &NotWritten{Hash: entry.Hash, Err: err} }
	switch {
	case !hashForm.MatchString(entry.Hash):
		return refuse(fmt.Errorf("not a hash: %q", entry.Hash))
	case entry.Outcome != Passed && entry.Outcome != ExitedZero:
		return refuse(fmt.Errorf("the outcome %q is not a pass", entry.Outcome))
	}
	if _, lives := store.livingMarker(entry.Hash, store.now()); lives {
		return refuse(ErrFailureLives)
	}
	data, err := json.MarshalIndent(entry, "", "  ")
	if err != nil {
		return refuse(err)
	}
	if err := durable.MakeFolder(store.Dir, 0o700); err != nil {
		return refuse(err)
	}
	if err := durable.WriteAtomic(store.entryPath(entry.Hash), append(data, '\n'), 0o600, entryLimit); err != nil &&
		!errors.Is(err, durable.ErrNotSynced) {
		return refuse(err)
	}
	_, _ = store.bound()
	return nil
}

// Fail records a failure of hash (`failed` or `passed-on-retry`): its entry is removed and a
// marker written, which blocks the entries that started before it and every write of the hash
// for MaxAge + MarkerExtra. A *NotWritten when the marker could not be written.
func (store *Store) Fail(hash, runID string) error {
	if !hashForm.MatchString(hash) {
		return &NotWritten{Hash: hash, Err: fmt.Errorf("not a hash: %q", hash)}
	}
	if err := durable.MakeFolder(store.Dir, 0o700); err != nil {
		return &NotWritten{Hash: hash, Err: err}
	}
	// The marker first: an entry removed with no marker could be written back by a run that
	// started before the failure.
	data, err := json.Marshal(marker{Hash: hash, Failed: store.now(), RunID: runID})
	if err != nil {
		return &NotWritten{Hash: hash, Err: err}
	}
	if err := durable.WriteAtomic(store.markerPath(hash), append(data, '\n'), 0o600, entryLimit); err != nil &&
		!errors.Is(err, durable.ErrNotSynced) {
		return &NotWritten{Hash: hash, Err: err}
	}
	if err := os.Remove(store.entryPath(hash)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return &NotWritten{Hash: hash, Err: err}
	}
	return nil
}

// livingMarker is hash's failure marker when it still lives at now. A marker that cannot be read
// is taken as living: an unreadable failure must not let a pass through.
func (store *Store) livingMarker(hash string, now time.Time) (marker, bool) {
	failed, readable := store.readMarker(hash)
	if !readable {
		if _, err := os.Lstat(store.markerPath(hash)); errors.Is(err, os.ErrNotExist) {
			return marker{}, false
		}
		return marker{Hash: hash, Failed: now}, true
	}
	return failed, now.Sub(failed.Failed) <= store.maxAge()+MarkerExtra
}

// readMarker is hash's failure marker; false when there is none or it cannot be read.
func (store *Store) readMarker(hash string) (marker, bool) {
	data, err := durable.ReadLimited(store.markerPath(hash), entryLimit)
	var failed marker
	if err != nil || json.Unmarshal(data, &failed) != nil || failed.Hash != hash {
		return marker{}, false
	}
	return failed, true
}
