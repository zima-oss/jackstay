package wait

import (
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

	"github.com/zima-oss/jackstay/internal/telemetry"
)

// A caller that loops on a wrong request spins: each call ends at once with 2, and a loop that
// throws the answer away calls again (#194). jst wait counts the same wrong request from the same
// parent process; past repeatLimit in a row, each no more than repeatWindow after the last, it
// says a loop is calling it, marks its span `looping`, and pauses repeatPause before answering. A
// fixed back-off, as service managers apply past a start limit: such a loop slows to a few calls a
// minute instead of dozens a second. A person or an agent correcting a request calls from a new
// shell each time, a new parent, and is never counted.
const (
	repeatLimit  = 5
	repeatWindow = time.Minute
	repeatPause  = 10 * time.Second
	// repeatKept bounds the record: the newest wrong requests, one entry each.
	repeatKept = 64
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

// hint names what to give instead of the first option jst wait does not have and knows a better
// spelling for.
func hint(args []string, stderr io.Writer) {
	for _, word := range args {
		if word == "--" {
			return
		}
		if !strings.HasPrefix(word, "-") {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(word, "-"), "=")
		if instead, known := guesses[name]; known {
			fmt.Fprintf(stderr, "jst wait: %s is not an option of jst wait; %s\n", word, instead)
			return
		}
	}
}

// repeatEntry is one wrong request: how many times in a row it came, and when last.
type repeatEntry struct {
	Key   string    `json:"key"`
	Count int       `json:"count"`
	Last  time.Time `json:"last"`
}

// repeatPath is the record of wrong requests: in the temporary folder, which an agent's sandbox
// lets it write, one per account.
func repeatPath() string {
	return filepath.Join(os.TempDir(), "jackstay-wait-wrong-"+strconv.Itoa(os.Getuid())+".json")
}

// repeatKey is a wrong request from one parent process.
func repeatKey(parent int, args []string) string {
	sum := sha256.Sum256([]byte(strconv.Itoa(parent) + "\x00" + strings.Join(args, "\x00")))
	return hex.EncodeToString(sum[:])
}

// countWrong records one more wrong request of key and says how many times in a row it has come.
// The record is best effort: one that cannot be read starts empty, one that cannot be written
// counts this call alone.
func countWrong(path, key string, now time.Time) int {
	var entries []repeatEntry
	if data, err := os.ReadFile(path); err == nil { // #nosec G304 -- jackstay's own record
		_ = json.Unmarshal(data, &entries)
	}
	kept := make([]repeatEntry, 0, len(entries)+1)
	count := 1
	for _, entry := range entries {
		if now.Sub(entry.Last) > repeatWindow || entry.Last.After(now) {
			continue
		}
		if entry.Key == key {
			count = entry.Count + 1
			continue
		}
		kept = append(kept, entry)
	}
	kept = append(kept, repeatEntry{Key: key, Count: count, Last: now})
	if len(kept) > repeatKept {
		kept = kept[len(kept)-repeatKept:]
	}
	if data, err := json.Marshal(kept); err == nil {
		writeRecord(path, data)
	}
	return count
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
	times := countWrong(path, repeatKey(os.Getppid(), args), now)
	if times > repeatLimit {
		fmt.Fprintf(stderr, "jst wait: the same wrong request came %d times in a row from one caller: a loop is calling it and it cannot succeed; fix the call (answering after a %s pause)\n",
			times, repeatPause)
		telemetry.Outcome("looping")
		telemetry.Annotate(attribute.Int("jackstay.wait.repeats", times))
		pause(repeatPause)
	}
	return 2
}
