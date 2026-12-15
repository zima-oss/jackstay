package wait

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/zima-oss/jackstay/internal/flock"
	"github.com/zima-oss/jackstay/internal/telemetry"
)

// A caller that loops on a wrong request spins: each call ends at once with 2, and a loop that
// throws the answer away calls again (#194). jst wait counts the same wrong request from the same
// parent process, with no other request between; past repeatLimit in a row, each no more than
// repeatWindow after the last, it says a loop is calling it, marks its span `looping`, and pauses repeatPause before answering. A
// fixed back-off, as service managers apply past a start limit: such a loop slows to a few calls a
// minute instead of dozens a second. A person or an agent correcting a request calls from a new
// shell each time, a new parent, and is never counted.
const (
	repeatLimit  = 5
	repeatWindow = time.Minute
	repeatPause  = 10 * time.Second
	// repeatKept bounds the record: the newest callers, one entry each.
	repeatKept = 64
	// repeatLockWait bounds the wait for the record's lock.
	repeatLockWait = time.Second
)

// guesses are options reached for that jst wait spells otherwise, with what to give instead.
var guesses = map[string]string{
	"log":     "the file to read is --in PATH",
	"path":    "the file to read is --in PATH",
	"match":   "a line to wait for is --line REGEX (with --in PATH)",
	"pattern": "a line to wait for is --line REGEX (with --in PATH)",
	"regex":   "a line to wait for is --line REGEX (with --in PATH)",
	"grep":    "a line to wait for is --line REGEX (with --in PATH)",
	"process": "a process to wait for is --pid PID",
	"sleep":   "jst wait has no plain pause: wait for what you are waiting on (--pid, --line, --gone)",
	"for":     "jst wait has no plain pause: wait for what you are waiting on (--pid, --line, --gone)",
}

// undefinedPrefix starts the flag package's error for an option that is not defined.
const undefinedPrefix = "flag provided but not defined: -"

// hint names what to give instead of the option the flag package refused, when jst wait knows a
// better spelling for it.
func hint(err error, stderr io.Writer) {
	name, refused := strings.CutPrefix(err.Error(), undefinedPrefix)
	if !refused {
		return
	}
	if instead, known := guesses[strings.TrimLeft(name, "-")]; known {
		fmt.Fprintf(stderr, "jst wait: --%s is not an option of jst wait; %s\n", strings.TrimLeft(name, "-"), instead)
	}
}

// repeatEntry is a caller's last wrong request: how many times in a row it came, and when last.
type repeatEntry struct {
	Caller  int       `json:"caller"`
	Request string    `json:"request"`
	Count   int       `json:"count"`
	Last    time.Time `json:"last"`
}

// repeatPath is the record of wrong requests: in the temporary folder, which an agent's sandbox
// lets it write, one per account.
func repeatPath() string {
	return filepath.Join(os.TempDir(), "jackstay-wait-wrong-"+strconv.Itoa(os.Getuid())+".json")
}

// requestDigest names a request's arguments.
func requestDigest(args []string) string {
	sum := sha256.Sum256([]byte(strings.Join(args, "\x00")))
	return hex.EncodeToString(sum[:])
}

// readRecord reads the record; one that cannot be read is empty (the record is best effort).
func readRecord(path string) []repeatEntry {
	var entries []repeatEntry
	if data, err := os.ReadFile(path); err == nil { // #nosec G304 -- jackstay's own record
		_ = json.Unmarshal(data, &entries)
	}
	return entries
}

// updateRecord changes the record under its lock, so that two callers' changes do not undo each
// other; change returns nil to leave it as it is. A lock not had within repeatLockWait leaves the
// record alone.
func updateRecord(path string, change func([]repeatEntry) []repeatEntry) {
	ctx, cancel := context.WithTimeout(context.Background(), repeatLockWait)
	defer cancel()
	held, err := flock.WaitFile(ctx, path+".lock")
	if err != nil {
		return
	}
	defer held.Release()
	if changed := change(readRecord(path)); changed != nil {
		if data, err := json.Marshal(changed); err == nil {
			writeRecord(path, data)
		}
	}
}

// countWrong records a wrong request from caller and says how many times in a row the caller has
// sent it: a different request, a good one (forgetCaller) or a gap over repeatWindow starts again
// at 1. A record that cannot be changed counts this call alone.
func countWrong(path string, caller int, request string, now time.Time) int {
	count := 1
	updateRecord(path, func(entries []repeatEntry) []repeatEntry {
		kept := make([]repeatEntry, 0, len(entries)+1)
		for _, entry := range entries {
			// An entry newer than now was written by a caller that took the lock first: kept.
			if now.Sub(entry.Last) > repeatWindow {
				continue
			}
			if entry.Caller == caller {
				if entry.Request == request {
					count = entry.Count + 1
				}
				continue
			}
			kept = append(kept, entry)
		}
		kept = append(kept, repeatEntry{Caller: caller, Request: request, Count: count, Last: now})
		if len(kept) > repeatKept {
			kept = kept[len(kept)-repeatKept:]
		}
		return kept
	})
	return count
}

// forgetCaller ends caller's streak of wrong requests: it has sent a good one. A record without
// the caller is neither locked nor written.
func forgetCaller(path string, caller int) {
	holds := func(entries []repeatEntry) bool {
		for _, entry := range entries {
			if entry.Caller == caller {
				return true
			}
		}
		return false
	}
	if !holds(readRecord(path)) {
		return
	}
	updateRecord(path, func(entries []repeatEntry) []repeatEntry {
		if !holds(entries) {
			return nil
		}
		kept := make([]repeatEntry, 0, len(entries))
		for _, entry := range entries {
			if entry.Caller != caller {
				kept = append(kept, entry)
			}
		}
		return kept
	})
}

// writeRecord replaces the record whole, so that a reader never sees half of it.
func writeRecord(path string, data []byte) {
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return
	}
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil || os.Rename(file.Name(), path) != nil {
		_ = os.Remove(file.Name())
	}
}

// wrongAgain answers a wrong request with 2, after a pause when the same caller keeps sending it.
func wrongAgain(args []string, stderr io.Writer, path string, now time.Time, pause func(time.Duration)) int {
	times := countWrong(path, os.Getppid(), requestDigest(args), now)
	if times > repeatLimit {
		fmt.Fprintf(stderr, "jst wait: the same wrong request came %d times in a row from one caller: a loop is calling it and it cannot succeed; fix the call (answering after a %s pause)\n",
			times, repeatPause)
		telemetry.Outcome("looping")
		telemetry.Annotate(attribute.Int("jackstay.wait.repeats", times))
		pause(repeatPause)
	}
	return 2
}
