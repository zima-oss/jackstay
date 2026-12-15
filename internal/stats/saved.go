package stats

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/zima-oss/jackstay/internal/receipts"
	"github.com/zima-oss/jackstay/internal/telemetry/query"
)

// noLookups begins the cache_miss of a step whose lookup was refused (internal/testing's lookUpCache).
const noLookups = "no lookups: "

// topMisses is how many cache-miss reasons a row names.
const topMisses = 3

// savedNote says what the saved seconds are, under the table.
const savedNote = "saved s are recorded estimates: each hit or reuse counts how long the stored pass it stood in for took " +
	"(the cache entry's or the receipt's), not a measurement; a gate's step lines repeat its nodes' cached lines and are not counted again"

// Saved answers A15: what the test cache and the receipts saved, per project, from the run log. A
// node of a graph run that the cache stood in for writes one `cached` line and a scope a receipt
// stood in for one `reused` line, each with the seconds of the stored pass (saved_seconds); a node
// is never both (a receipt is not looked up inside a gate, the cache only inside one). The gate's
// line repeats each hit in its steps, so only the `cached` lines are summed. A `would-hit` saved
// nothing. Runs are the `run` lines that started a command, less those inside another run of the
// project (their time is the outer run's); misses are the gate steps that looked the cache up and
// found no entry to use, with the reason recorded (cache_miss). A step whose lookup was refused
// (`no lookups: …`: --no-reuse, a branch where the command always runs) did not look: it is
// counted apart, not as a miss.
func Saved(input Input) Report {
	report := Report{Columns: []string{"project", "cached", "cached s", "reused", "reused s", "saved s", "runs", "runs s",
		"missed", "top miss reasons", "not looked up"}}
	type tally struct {
		cached, reused, runs, missed, unlooked    int
		cachedSeconds, reusedSeconds, runsSeconds float64
		reasons                                   map[string]int
	}
	tallies := map[string]*tally{}
	for _, record := range input.Records {
		moment, ok := recordTime(record)
		if !ok || !input.OwnsAt(moment) {
			continue
		}
		project := dash(record.Text("project"))
		if tallies[project] == nil {
			tallies[project] = &tally{reasons: map[string]int{}}
		}
		found := tallies[project]
		seconds := func(name string) float64 { value, _ := record.Number(name); return value }
		switch record.Text("event") {
		case receipts.EventCached:
			found.cached++
			found.cachedSeconds += seconds("saved_seconds")
		case receipts.EventReused:
			found.reused++
			found.reusedSeconds += seconds("saved_seconds")
		case receipts.EventRun:
			switch record.Text("outcome") {
			case receipts.OutcomeGaveUp, receipts.OutcomeStoppedWaiting, receipts.OutcomeNotStarted:
				continue // nothing was started
			}
			if record.Inside() {
				continue
			}
			found.runs++
			found.runsSeconds += seconds("seconds")
		case receipts.EventGate:
			steps, _ := record["steps"].([]any)
			for _, step := range steps {
				line, _ := step.(map[string]any)
				reason, _ := line["cache_miss"].(string)
				switch {
				case strings.HasPrefix(reason, noLookups):
					found.unlooked++
				case reason != "":
					found.missed++
					found.reasons[reason]++
				}
			}
		}
	}
	total := &tally{reasons: map[string]int{}}
	row := func(name string, found *tally) []any {
		return []any{name, found.cached, tenths(found.cachedSeconds), found.reused, tenths(found.reusedSeconds),
			tenths(found.cachedSeconds + found.reusedSeconds), found.runs, tenths(found.runsSeconds), found.missed,
			dash(topReasons(found.reasons)), found.unlooked}
	}
	for _, project := range sortedKeys(tallies) {
		found := tallies[project]
		report.Rows = append(report.Rows, row(project, found))
		total.cached, total.reused, total.runs, total.missed = total.cached+found.cached, total.reused+found.reused,
			total.runs+found.runs, total.missed+found.missed
		total.unlooked += found.unlooked
		total.cachedSeconds += found.cachedSeconds
		total.reusedSeconds += found.reusedSeconds
		total.runsSeconds += found.runsSeconds
		for reason, count := range found.reasons {
			total.reasons[reason] += count
		}
	}
	if len(tallies) > 1 {
		report.Rows = append(report.Rows, row("total", total))
	}
	if len(tallies) > 0 {
		report.Notes = append(report.Notes, savedNote)
	}
	return report
}

// topReasons names the most frequent reasons with their counts, most first.
func topReasons(reasons map[string]int) string {
	names := sortedKeys(reasons)
	sort.SliceStable(names, func(left, right int) bool { return reasons[names[left]] > reasons[names[right]] })
	var said []string
	for _, name := range names[:min(len(names), topMisses)] {
		said = append(said, fmt.Sprintf("%s×%d", name, reasons[name]))
	}
	return strings.Join(said, "; ")
}

func tenths(seconds float64) float64 { return math.Round(seconds*10) / 10 }

// recordTime is the moment a run-log line was written: its epoch, else its `at`.
func recordTime(record receipts.Record) (time.Time, bool) {
	if epoch, ok := record.Number("epoch"); ok && epoch > 0 {
		whole, fraction := math.Modf(epoch)
		return time.Unix(int64(whole), int64(fraction*1e9)), true
	}
	moment, err := time.Parse("2006-01-02T15:04:05-0700", record.Text("at"))
	return moment, err == nil
}

// recordsOf are the run-log lines of a scope: every project's, or the one project it names (none
// outside a project).
func recordsOf(records []receipts.Record, scope query.Scope) []receipts.Record {
	if scope.All {
		return records
	}
	name := query.ProjectName(scope)
	var found []receipts.Record
	for _, record := range records {
		if name != "" && record.Text("project") == name {
			found = append(found, record)
		}
	}
	return found
}
