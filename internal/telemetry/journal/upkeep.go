package journal

import (
	"cmp"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Retention is a folder's `telemetry` settings (section 10).
type Retention struct {
	KeepDays          int
	CompressAfterDays int
}

// DefaultRetention is the retention of a folder whose project says nothing (W-056).
var DefaultRetention = Retention{KeepDays: 180, CompressAfterDays: 14}

// UpkeepBound is the most time one upkeep works before it starts no further file, and the most a
// command waits for its own; the rest waits for the next try.
const UpkeepBound = 2 * time.Second

// upkeepRetry is how long an upkeep that did not finish is left alone before another process tries.
const upkeepRetry = time.Hour

// upkeepLock is the lock of a folder's upkeep and its record: its time is when the last try began,
// and it holds the date of the last one that finished.
const upkeepLock = ".upkeep.lock"

// Due says a folder's upkeep has not finished today and was not tried within upkeepRetry.
func Due(folder string, now time.Time) bool {
	place := filepath.Join(folder, upkeepLock)
	finished, err := os.ReadFile(place) // #nosec G304 -- jackstay's own journal
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	if string(finished) == now.Format(time.DateOnly) {
		return false
	}
	info, err := os.Stat(place)
	if err != nil {
		return false
	}
	// A date is an earlier day's finished upkeep: nothing was left undone to wait for.
	since := now.Sub(info.ModTime())
	return len(finished) > 0 || since < 0 || since >= upkeepRetry
}

// Upkeep gzips the day files older than CompressAfterDays and deletes those older than KeepDays,
// under a lock tried once (held: another process is at it). now is the clock.
func Upkeep(folder string, retention Retention, now time.Time) {
	UpkeepWithin(folder, retention, now, UpkeepBound)
}

// UpkeepWithin is Upkeep that starts no further file once it has worked longer than bound (a test
// gives a long one, so a loaded machine cannot leave its files undone). The smallest files go first,
// so one that takes too long, or cannot be compressed, holds up no other.
func UpkeepWithin(folder string, retention Retention, now time.Time, bound time.Duration) {
	started := time.Now()
	lockFile, err := os.OpenFile(filepath.Join(folder, upkeepLock), os.O_RDWR|os.O_CREATE, 0o600) // #nosec G304 -- jackstay's own journal
	if err != nil {
		return
	}
	defer func() { _ = lockFile.Close() }()
	if unix.Flock(int(lockFile.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil { // #nosec G115 -- a descriptor
		return
	}
	defer func() { _ = unix.Flock(int(lockFile.Fd()), unix.LOCK_UN) }() // #nosec G115 -- a descriptor
	// Said before the work: a process that ends in the middle of it has still tried.
	if lockFile.Truncate(0) != nil || os.Chtimes(lockFile.Name(), now, now) != nil {
		return
	}
	expired, old := overdue(folder, retention, now)
	finished := true
	for _, plain := range expired {
		if time.Since(started) > bound {
			return
		}
		for _, place := range []string{plain, plain + ".gz", plain + ".gz.partial"} {
			if err := os.Remove(place); err != nil && !errors.Is(err, os.ErrNotExist) {
				finished = false
			}
		}
	}
	for _, plain := range old {
		if time.Since(started) > bound {
			return
		}
		finished = compress(plain, plain+".gz") && finished
	}
	if finished {
		_, _ = lockFile.WriteAt([]byte(now.Format(time.DateOnly)), 0)
	}
}

// overdue are the plain names of a folder's day files past KeepDays, and the plain files past
// CompressAfterDays, the smallest first.
func overdue(folder string, retention Retention, now time.Time) (expired, old []string) {
	today := dayStart(now)
	sizes := map[string]int64{}
	for _, day := range Days(folder) {
		age := int(today.Sub(day).Hours() / 24)
		plain := filepath.Join(folder, FileName(day.Format(time.DateOnly)))
		if age > retention.KeepDays {
			expired = append(expired, plain)
			continue
		}
		if age <= retention.CompressAfterDays {
			continue
		}
		if info, err := os.Stat(plain); err == nil {
			old, sizes[plain] = append(old, plain), info.Size()
		}
	}
	slices.SortStableFunc(old, func(one, other string) int { return cmp.Compare(sizes[one], sizes[other]) })
	return expired, old
}

func dayStart(moment time.Time) time.Time {
	year, month, day := moment.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, moment.Location())
}

// Days lists the dates of a folder's day files, plain or compressed, oldest first.
func Days(folder string) []time.Time {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var days []time.Time
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".gz")
		if !strings.HasSuffix(name, Suffix) {
			continue
		}
		date := strings.TrimSuffix(name, Suffix)
		day, err := time.ParseInLocation(time.DateOnly, date, time.Local)
		if err != nil || seen[date] {
			continue
		}
		seen[date] = true
		days = append(days, day)
	}
	return days
}

// compress makes plain's .gz and removes plain only once the .gz decodes whole; false when plain is
// still there. A .gz left by a stopped upkeep is checked the same way; a .gz that does not decode is
// made again.
func compress(plain, packed string) bool {
	if !decodesWhole(packed) {
		if err := writeGzip(plain, packed); err != nil || !decodesWhole(packed) {
			return false
		}
	}
	return os.Remove(plain) == nil
}

func writeGzip(plain, packed string) (err error) {
	source, err := os.Open(plain) // #nosec G304 -- jackstay's own journal
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	partial := packed + ".partial"
	target, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) // #nosec G304 -- jackstay's own journal
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = target.Close()
			_ = os.Remove(partial)
		}
	}()
	writer := gzip.NewWriter(target)
	if _, err = io.Copy(writer, source); err != nil {
		return err
	}
	if err = writer.Close(); err != nil {
		return err
	}
	if err = target.Sync(); err != nil {
		return err
	}
	if err = target.Close(); err != nil {
		return err
	}
	return os.Rename(partial, packed)
}

func decodesWhole(packed string) bool {
	file, err := os.Open(packed) // #nosec G304 -- jackstay's own journal
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	reader, err := gzip.NewReader(file)
	if err != nil {
		return false
	}
	// A day file is a few MB; the bound only stops a file that is not jackstay's from reading forever.
	_, err = io.CopyN(io.Discard, reader, 4<<30)
	return err == nil || errors.Is(err, io.EOF)
}
