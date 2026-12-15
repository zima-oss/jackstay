package stats_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/receipts"
	"github.com/zima-oss/jackstay/internal/stats"
)

// runLog writes lines as the run log holds them, each at its moment, and reads them back.
func runLog(t *testing.T, path string, lines ...map[string]any) []receipts.Record {
	t.Helper()
	var text strings.Builder
	for _, line := range lines {
		data, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		text.Write(append(data, '\n'))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return receipts.ReadRecords([]string{path})
}

func line(at time.Time, project, event string, fields map[string]any) map[string]any {
	found := map[string]any{"epoch": float64(at.UnixMilli()) / 1000, "event": event, "project": project, "version": "1.0.0"}
	for name, value := range fields {
		found[name] = value
	}
	return found
}

// savingLines are two projects' runs: cache hits (each repeated in its gate's steps), a receipt
// reuse, a would-hit, a nested run, a run that never started and gate steps that missed the cache.
func savingLines(at time.Time) []map[string]any {
	return []map[string]any{
		line(at, "demo", receipts.EventRun, map[string]any{"outcome": "passed", "seconds": 40.0}),
		line(at, "demo", receipts.EventRun, map[string]any{"outcome": "passed", "seconds": 30.0, "inside": "outer-run"}),
		line(at, "demo", receipts.EventRun, map[string]any{"outcome": receipts.OutcomeGaveUp, "seconds": 0.0}),
		line(at, "demo", receipts.EventCached, map[string]any{"saved_seconds": 12.5, "step": "unit"}),
		line(at, "demo", receipts.EventCached, map[string]any{"saved_seconds": 7.5, "step": "lint"}),
		line(at, "demo", receipts.EventGate, map[string]any{"seconds": 3.0, "steps": []any{
			map[string]any{"step": "unit", "cached": "run-1", "saved_seconds": 12.5},
			map[string]any{"step": "lint", "cached": "run-2", "saved_seconds": 7.5},
			map[string]any{"step": "docs", "cache_miss": "no entry", "seconds": 3.0},
			map[string]any{"step": "build", "cache_miss": "no entry"},
			map[string]any{"step": "e2e", "cache_miss": "the entry was written by jackstay 0.9.0"},
			map[string]any{"step": "smoke", "cache_miss": "no lookups: the branch is main, where the command always runs"},
		}}),
		line(at, "demo", receipts.EventReused, map[string]any{"saved_seconds": 100.0}),
		line(at, "demo", receipts.EventWouldHit, map[string]any{"saved_seconds": 500.0}),
		line(at, "other", receipts.EventCached, map[string]any{"saved_seconds": 2.0}),
		line(at.Add(-48*time.Hour), "other", receipts.EventCached, map[string]any{"saved_seconds": 1000.0}),
	}
}

// A15: what the cache and the receipts saved, per project and in all, from the logged
// saved_seconds; a gate's step lines and a would-hit add nothing, a nested run's time is the
// outer run's.
func TestSavedSumsTheLoggedSeconds(t *testing.T) {
	at := time.Now()
	records := runLog(t, filepath.Join(t.TempDir(), "runs.jsonl"), savingLines(at)...)
	report, _ := stats.Compute("saved", stats.Input{Records: records, From: at.Add(-time.Hour), To: at.Add(time.Hour)})
	want := [][]any{
		{"demo", 2, 20.0, 1, 100.0, 120.0, 1, 40.0, 3, "no entry×2; the entry was written by jackstay 0.9.0×1", 1},
		{"other", 1, 2.0, 0, 0.0, 2.0, 0, 0.0, 0, "-", 0},
		{"total", 3, 22.0, 1, 100.0, 122.0, 1, 40.0, 3, "no entry×2; the entry was written by jackstay 0.9.0×1", 1},
	}
	if len(report.Rows) != len(want) {
		t.Fatalf("rows %v", report.Rows)
	}
	for index, row := range want {
		for column, cell := range row {
			if report.Rows[index][column] != cell {
				t.Fatalf("row %d column %s: %v, want %v (%v)", index, report.Columns[column], report.Rows[index][column], cell,
					report.Rows[index])
			}
		}
	}
	if len(report.Notes) != 1 || !strings.Contains(report.Notes[0], "recorded estimates") {
		t.Fatalf("notes %v", report.Notes)
	}
}

func TestSavedByDayAndProject(t *testing.T) {
	at := time.Now()
	records := runLog(t, filepath.Join(t.TempDir(), "runs.jsonl"), savingLines(at)...)
	input := stats.Input{Records: records, From: at.Add(-72 * time.Hour), To: at.Add(time.Hour)}
	byDay, err := stats.By("saved", "day", input)
	if err != nil {
		t.Fatal(err)
	}
	days := map[string]bool{}
	for _, row := range byDay.Rows {
		days[row[0].(string)] = true
	}
	if !days[at.Add(-48*time.Hour).Format(time.DateOnly)] || !days[at.Format(time.DateOnly)] {
		t.Fatalf("by day %v", byDay.Rows)
	}
	byProject, err := stats.By("saved", "project", input)
	if err != nil {
		t.Fatal(err)
	}
	if len(byProject.Rows) != 2 || byProject.Rows[1][0] != "other" || byProject.Rows[1][3] != 1002.0 {
		t.Fatalf("by project %v", byProject.Rows)
	}
}

func TestSavedCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("JACKSTAY_HOME", home)
	at := time.Now()
	runLog(t, filepath.Join(home, ".all", "runs.jsonl"), savingLines(at)...)
	var out, errors bytes.Buffer
	if status := cli.Dispatch([]string{"stats", "saved", "--all-projects", "--since", "1d", "--json"}, nil, &out, &errors); status != 0 {
		t.Fatalf("status %d: %s", status, errors.String())
	}
	var parsed struct {
		Rows [][]any `json:"rows"`
	}
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil || len(parsed.Rows) != 3 || parsed.Rows[2][5] != 122.0 {
		t.Fatalf("%s %v", out.String(), err)
	}
	out.Reset()
	if status := cli.Dispatch([]string{"stats", "saved", "--project", "other", "--since", "1d"}, nil, &out, &errors); status != 0 ||
		!strings.Contains(out.String(), "other") || strings.Contains(out.String(), "demo") {
		t.Fatalf("status %d: %s", status, out.String())
	}
	errors.Reset()
	if status := cli.Dispatch([]string{"stats", "saved", "--session", "s-1"}, nil, &out, &errors); status != 2 ||
		!strings.Contains(errors.String(), "--session does not apply") {
		t.Fatalf("status %d: %s", status, errors.String())
	}
}
