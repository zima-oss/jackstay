package out

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/receipts"
)

// The capture store, on the rules of jst test's kept outputs (internal/receipts/output.go): a run's
// output is RUN_ID.log, written while the command runs; its end is recorded beside it in RUN_ID.end
// ("complete", or "incomplete: why"), written atomically once the command ended. A capture with no
// end is still being written, or was abandoned. Pruning (receipts.PruneKept) keeps the newest
// receipts.KeepOutputs, removes an older one only once it has an end or has had none for
// receipts.KeepUnfinished, and never touches one still being written.
type store struct{ folder string }

const (
	logSuffix   = ".log"
	endSuffix   = ".end"
	endComplete = "complete"
)

// The states of a capture.
const (
	stateMissing    = "missing"
	stateUnfinished = "unfinished"
	stateIncomplete = "incomplete"
	stateComplete   = "complete"
)

// start reserves a run id, opens its capture for writing and prunes the store.
func (kept store) start(now time.Time) (string, *os.File, error) {
	if err := os.MkdirAll(kept.folder, 0o700); err != nil {
		return "", nil, err
	}
	id := receipts.RunID(now, os.Getpid())
	file, err := os.OpenFile(kept.path(id, logSuffix), // #nosec G304 -- jackstay's own folder
		os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", nil, err
	}
	receipts.PruneKept(kept.folder, id+logSuffix, kept.ended, now)
	return id, file, nil
}

// finish records a capture's end: complete, or incomplete with why.
func (kept store) finish(id, problem string) error {
	text := endComplete
	if problem != "" {
		text = stateIncomplete + ": " + problem
	}
	return durable.WriteAtomic(kept.path(id, endSuffix), []byte(text+"\n"), 0o600, 0)
}

// state is a capture's state and, when incomplete, why.
func (kept store) state(id string) (string, string) {
	if _, err := os.Stat(kept.path(id, logSuffix)); err != nil {
		return stateMissing, ""
	}
	data, err := os.ReadFile(kept.path(id, endSuffix)) // #nosec G304 -- jackstay's own folder
	if errors.Is(err, os.ErrNotExist) {
		return stateUnfinished, ""
	}
	text := strings.TrimSpace(string(data))
	if err != nil || text != endComplete {
		return stateIncomplete, strings.TrimPrefix(text, stateIncomplete+": ")
	}
	return stateComplete, ""
}

// ended says which of the run ids have an end recorded.
func (kept store) ended(runIDs []string) map[string]bool {
	found := map[string]bool{}
	for _, id := range runIDs {
		if _, err := os.Stat(kept.path(id, endSuffix)); err == nil {
			found[id] = true
		}
	}
	return found
}

// newestComplete is the newest complete capture's run id, or "".
func (kept store) newestComplete() string {
	entries, err := os.ReadDir(kept.folder)
	if err != nil {
		return ""
	}
	var ids []string
	for _, entry := range entries {
		if id, ok := strings.CutSuffix(entry.Name(), logSuffix); ok && entry.Type().IsRegular() {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for index := len(ids) - 1; index >= 0; index-- {
		if state, _ := kept.state(ids[index]); state == stateComplete {
			return ids[index]
		}
	}
	return ""
}

func (kept store) path(id, suffix string) string { return filepath.Join(kept.folder, id+suffix) }
