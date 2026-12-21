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
// end is still being written, or was abandoned. Retention is receipts.PruneKept's rule with the
// complete captures counted: the newest receipts.KeepOutputs complete ones stay; an incomplete or
// unfinished one never takes a complete one's place and goes after receipts.KeepUnfinished without
// a change, so one still being written stays. The store is pruned when a capture starts and when
// one is recorded complete, so after any jst out it holds at most receipts.KeepOutputs complete.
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
	kept.prune(now)
	return id, file, nil
}

// finish records a capture's end: complete, or incomplete with why. A complete one prunes the store.
func (kept store) finish(id, problem string, now time.Time) error {
	text := endComplete
	if problem != "" {
		text = stateIncomplete + ": " + problem
	}
	if err := durable.WriteAtomic(kept.path(id, endSuffix), []byte(text+"\n"), 0o600, 0); err != nil {
		return err
	}
	if problem == "" {
		kept.prune(now)
	}
	return nil
}

// prune applies the retention rule, complete captures counted.
func (kept store) prune(now time.Time) {
	receipts.PruneKept(kept.folder, receipts.KeepOutputs, func(id string) bool {
		state, _ := kept.state(id)
		return state == stateComplete
	}, now)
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
