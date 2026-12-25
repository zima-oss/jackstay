package receipts

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/homedir"
	"github.com/zima-oss/jackstay/internal/supervise"
)

// Kept outputs (docs/design/implementation.md section 9.1).
const (
	// KeepOutputs is how many outputs each project keeps, the newest by run id.
	KeepOutputs = 30
	// KeepUnfinished is how long the output of a run that never closed it is kept.
	KeepUnfinished = 7 * 24 * time.Hour
	// NotableMax is how many lines of what went wrong are shown.
	NotableMax = 40
)

// notable are lines that say what went wrong.
var notable = regexp.MustCompile(`(?:^|\s)error:|\bFAIL(?:ED|URE)?\b|\bfailed\b|✘|\b[1-9][0-9]* failures?\b|\bfatal\b|Assertion failed|panic:`)

// RunID is a run's id: the time it started in nanoseconds (hex), and the process.
func RunID(now time.Time, pid int) string { return fmt.Sprintf("%x-%d", now.UnixNano(), pid) }

// OutputsFolder is `<jackstay home>/<project>/outputs`, and `<jackstay home>/.all/outputs` for
// project "" (config.StateProject: a run outside any project makes no project's folder).
func OutputsFolder(project string) (string, error) {
	if project == "" {
		return homedir.SharedPath("outputs")
	}
	return homedir.ProjectPath(project, "outputs")
}

// Kept is a run's output being kept.
type Kept struct {
	Path   string
	file   *os.File
	broken bool
	// unfinished is the mark Close removes.
	unfinished string
}

// unfinishedSuffix is of the empty file (RUN_ID.unfinished) beside an output whose run has not
// closed it: one still going, or one that died. The run record cannot say it, since it turns over.
const unfinishedSuffix = ".unfinished"

// KeepOutput opens the file a run's output is kept in and removes the project's older outputs
// beyond KeepOutputs — by run id, and only those whose run closed them (one still going is kept,
// unless its output has not changed for a week). An error when it cannot be made: the run goes on
// without.
func KeepOutput(project, runID string, now time.Time) (*Kept, error) {
	folder, err := OutputsFolder(project)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	unfinished := filepath.Join(folder, runID+unfinishedSuffix)
	if err := os.WriteFile(unfinished, nil, 0o600); err != nil {
		return nil, err
	}
	place := filepath.Join(folder, runID+".log")
	file, err := os.OpenFile(place, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		_ = os.Remove(unfinished)
		return nil, err
	}
	// A run that closed its output counts, in the order of its id (its start).
	PruneKept(folder, KeepOutputs, func(runID string) (time.Time, bool) { return time.Time{}, closed(folder, runID) }, now)
	return &Kept{Path: place, file: file, unfinished: unfinished}, nil
}

// closed says a run closed its output. The output is looked for after the mark: another command that
// removes both (removeRun) takes the output first.
func closed(folder, runID string) bool {
	if _, err := os.Lstat(filepath.Join(folder, runID+unfinishedSuffix)); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	_, err := os.Lstat(filepath.Join(folder, runID+".log"))
	return err == nil
}

// PruneKept applies the kept outputs' retention rule to the outputs (RUN_ID.log) in folder; the
// caller says which runs count, and when each counted (the zero time orders by run id). Of the runs
// that count, the newest keep by that time stay and the older go. A run that does not count never
// takes a counted one's place: it goes only once its output has not changed for KeepUnfinished, so
// one still being written stays. A removed output's other files (RUN_ID.*) go with it.
func PruneKept(folder string, keep int, counts func(runID string) (time.Time, bool), now time.Time) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return
	}
	type countedRun struct {
		runID string
		at    time.Time
	}
	var counted []countedRun
	for _, entry := range entries {
		runID, ok := strings.CutSuffix(entry.Name(), ".log")
		if !ok {
			continue
		}
		if at, yes := counts(runID); yes {
			counted = append(counted, countedRun{runID: runID, at: at})
			continue
		}
		if status, err := os.Stat(filepath.Join(folder, runID+".log")); err == nil && now.Sub(status.ModTime()) > KeepUnfinished {
			removeRun(folder, runID)
		}
	}
	sort.Slice(counted, func(left, right int) bool {
		if !counted[left].at.Equal(counted[right].at) {
			return counted[left].at.Before(counted[right].at)
		}
		return counted[left].runID < counted[right].runID
	})
	for _, run := range counted[:max(0, len(counted)-keep)] {
		removeRun(folder, run.runID)
	}
}

// removeRun removes a run's output and its other files.
func removeRun(folder, runID string) {
	_ = os.Remove(filepath.Join(folder, runID+".log"))
	others, _ := filepath.Glob(filepath.Join(folder, runID+".*"))
	for _, other := range others {
		_ = os.Remove(other)
	}
}

// Line keeps one line; a failed write is remembered (the kept output is then not whole).
func (kept *Kept) Line(text string) {
	if kept == nil || kept.file == nil {
		return
	}
	if _, err := kept.file.WriteString(text + "\n"); err != nil {
		kept.broken = true
	}
}

// Close ends the kept output; it says whether the output is whole.
func (kept *Kept) Close() bool {
	if kept == nil {
		return false
	}
	if kept.file != nil {
		if err := kept.file.Close(); err != nil {
			kept.broken = true
		}
		kept.file = nil
		_ = os.Remove(kept.unfinished)
	}
	return !kept.broken
}

// NotableLines are the lines of a kept output that say what went wrong (a veto's line too), each
// once, at most NotableMax, and how many more there were.
func NotableLines(place string, veto *regexp.Regexp) ([]string, int) {
	file, err := os.Open(place)
	if err != nil {
		return nil, 0
	}
	defer func() { _ = file.Close() }()
	var found []string
	seen := map[string]bool{}
	more := 0
	reader := bufio.NewReader(file)
	for {
		raw, readErr := reader.ReadString('\n')
		text := strings.TrimRight(supervise.Clean(raw), " \t\r\n")
		if text != "" && !seen[text] && (notable.MatchString(text) || (veto != nil && veto.MatchString(text))) {
			seen[text] = true
			if len(found) < NotableMax {
				found = append(found, cut(text, 300))
			} else {
				more++
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return nil, 0
			}
			return found, more
		}
	}
}

// WriteNotable says the notable lines as `jst test` and `jst test last` do.
func WriteNotable(out io.Writer, prefix string, lines []string, more int) {
	if len(lines) == 0 {
		return
	}
	first := ""
	if more > 0 {
		first = fmt.Sprintf(", the first %d", len(lines))
	}
	fmt.Fprintf(out, "%swhat the output says went wrong (%d lines%s):\n", prefix, len(lines)+more, first)
	for _, text := range lines {
		fmt.Fprintf(out, "%s| %s\n", prefix, text)
	}
}

// tee passes the command's output on to jackstay's own streams, keeps it and feeds the judge.
type tee struct {
	stdout, stderr io.Writer
	kept           *Kept
	judge          supervise.Sink
}

func (sink *tee) Line(stream supervise.Stream, text string) error {
	target := sink.stdout
	if stream == supervise.Stderr {
		target = sink.stderr
	}
	_, _ = io.WriteString(target, text+"\n") // a closed reader does not stop the run (A7)
	sink.kept.Line(text)
	return sink.judge.Line(stream, text)
}
