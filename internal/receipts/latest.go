package receipts

import (
	"bytes"
	"errors"
	"fmt"
	"os"

	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/strictjson"
)

// runLogReadLimit bounds what LatestRuns reads of one file of the run record: twice what a log
// written before runLogLimit was its bound may hold.
const runLogReadLimit = 64 << 20

// ErrNoRunLog is LatestRuns' answer when no run has been logged on this machine.
var ErrNoRunLog = errors.New("no run log")

// LatestRuns are the newest gate line and the newest stored pass of a checkout (project and
// worktree as the run log records them), each nil when there is none. Lines of an outer run are
// skipped. Unlike ReadRecords it reads strictly: a line that is not a JSON object, an unfinished
// last line, a file that is not regular or one larger than 64 MiB is an error, so a reader never
// reports a partial log as complete.
func LatestRuns(project, worktree string) (gate, pass Record, err error) {
	current, err := RunLogPath()
	if err != nil {
		return nil, nil, err
	}
	paths := RunLogPaths()
	readUnrotated(paths, func() { gate, pass, err = latestRuns(paths, current, project, worktree) })
	return gate, pass, err
}

func latestRuns(paths []string, current, project, worktree string) (gate, pass Record, err error) {
	var gateEpoch, passEpoch float64
	found := false
	for _, path := range paths {
		data, err := durable.ReadLimited(path, runLogReadLimit)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		found = true
		if len(data) > 0 && data[len(data)-1] != '\n' {
			return nil, nil, errors.New("run log ends with an incomplete line")
		}
		for index, line := range bytes.Split(data, []byte{'\n'}) {
			if len(line) == 0 {
				continue
			}
			var record Record
			if err := strictjson.UnmarshalOpen(line, &record); err != nil || record == nil {
				if path != current {
					return nil, nil, fmt.Errorf("line %d of the run log before is invalid", index+1)
				}
				return nil, nil, fmt.Errorf("run log line %d is invalid", index+1)
			}
			if record.Text("project") != project || record.Text("worktree") != worktree || record.Inside() {
				continue
			}
			epoch, _ := record.Number("ended_epoch")
			if epoch == 0 {
				epoch, _ = record.Number("epoch")
			}
			if record.Text("event") == EventGate && epoch >= gateEpoch {
				gate, gateEpoch = record, epoch
			}
			if record.Text("event") == EventRun && record.Text("outcome") == OutcomePassed && record["stored"] == true && epoch >= passEpoch {
				pass, passEpoch = record, epoch
			}
		}
	}
	if !found {
		return nil, nil, ErrNoRunLog
	}
	return gate, pass, nil
}
