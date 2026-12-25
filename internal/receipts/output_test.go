package receipts

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/supervise"
)

func TestTheEvidenceJudge(t *testing.T) {
	judge, err := NewEvidence(map[string]any{"evidence": "Executed ([0-9]+) tests?", "veto": "FAILED"})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"Executed 3 tests", supervise.Clean("\x1b[32mExecuted 4 tests\x1b[0m"), "x FAILED y", "FAILED again",
		"Executed 1 test Executed 2 tests"} {
		_ = judge.Line(supervise.Stdout, line)
	}
	reading := judge.Reading()
	if !reading.Counts || reading.Counted != 10 || reading.Veto != "x FAILED y" || reading.Unjudged != "" {
		t.Fatalf("%+v", reading)
	}
	if _, err := NewEvidence(map[string]any{"evidence": "Executed [0-9]+ tests"}); err == nil {
		t.Fatal("an evidence pattern without a group")
	}
	if _, err := NewEvidence(map[string]any{"veto": "("}); err == nil {
		t.Fatal("a veto that cannot be read")
	}
	none, _ := NewEvidence(nil)
	_ = none.Line(supervise.Stdout, "Executed 3 tests")
	if reading := none.Reading(); reading.Counts || reading.NoCount != noEvidence {
		t.Fatalf("%+v", reading)
	}
	vetoOnly, _ := NewEvidence(map[string]any{"veto": "panic:"})
	_ = vetoOnly.Line(supervise.Stderr, "panic: boom")
	if vetoOnly.Reading().Veto != "panic: boom" || vetoOnly.Reading().Counts {
		t.Fatal("a veto stands without evidence")
	}
}

func TestOnlyTheNewestOutputsAreKept(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	folder, _ := OutputsFolder("demo")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	logPath, _ := RunLogPath()
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		t.Fatal(err)
	}
	var ended []string
	for index := range 35 {
		id := fmt.Sprintf("%02d-1", index)
		place := filepath.Join(folder, id+".log")
		if err := os.WriteFile(place, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(place, now, now)
		if index != 1 && index != 2 {
			line, _ := json.Marshal(map[string]any{"event": EventRun, "run_id": id})
			ended = append(ended, string(line))
		}
	}
	// 02's run has no end but is a week old: it goes; 01's has no end and is recent: it stays.
	old := now.Add(-8 * 24 * time.Hour)
	_ = os.Chtimes(filepath.Join(folder, "02-1.log"), old, old)
	if err := os.WriteFile(logPath, []byte(strings.Join(ended, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	kept, err := KeepOutput("demo", "99-1", []string{logPath}, now)
	if err != nil {
		t.Fatal(err)
	}
	kept.Line("hello")
	if !kept.Close() {
		t.Fatal("not whole")
	}
	names, _ := filepath.Glob(filepath.Join(folder, "*.log"))
	have := map[string]bool{}
	for _, name := range names {
		have[filepath.Base(name)] = true
	}
	// Of the 33 ended, the newest 30 stay; unfinished ones are not counted.
	for _, gone := range []string{"00-1.log", "02-1.log", "03-1.log", "04-1.log"} {
		if have[gone] {
			t.Errorf("%s kept", gone)
		}
	}
	for _, stays := range []string{"01-1.log", "05-1.log", "06-1.log", "34-1.log", "99-1.log"} {
		if !have[stays] {
			t.Errorf("%s removed", stays)
		}
	}
	data, _ := os.ReadFile(kept.Path)
	if string(data) != "hello\n" {
		t.Fatalf("kept %q", data)
	}
}

// A run whose end has left the record is no unfinished one: a project idle while others filled the
// shared run log keeps its newest outputs, however old (#279).
func TestOutputsOutliveTheirRunsInTheRecord(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	folder, _ := OutputsFolder("idle")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	output := func(started time.Time) string {
		place := filepath.Join(folder, RunID(started, 1)+".log")
		if err := os.WriteFile(place, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(place, started, started); err != nil {
			t.Fatal(err)
		}
		return place
	}
	var outputs []string
	for index := range KeepOutputs + 2 {
		outputs = append(outputs, output(now.Add(time.Duration(index-24*60)*time.Hour)))
	}
	unfinished := output(now.Add(-9 * 24 * time.Hour))
	logPath, _ := RunLogPath()
	log := RunLog{Path: logPath, Project: "other", Clock: &fakeClock{now: now.Add(-10 * 24 * time.Hour)}}
	if !log.Write(EventRun, "k", map[string]any{"run_id": "another"}) {
		t.Fatal("not written")
	}
	kept, err := KeepOutput("idle", RunID(now, 1), RunLogPaths(), now)
	if err != nil {
		t.Fatal(err)
	}
	kept.Close()
	for index, place := range outputs {
		if _, err := os.Stat(place); (err == nil) != (index >= 2) {
			t.Errorf("output %d of a run no longer in the record: %v", index, err)
		}
	}
	if _, err := os.Stat(unfinished); !os.IsNotExist(err) {
		t.Errorf("a week-old run with no end in the record that covers it was kept: %v", err)
	}
}

// Outputs whose run has no end are not counted: 30 ended outputs, an interrupted run's and a new
// one's leave the 30 ended in place.
func TestUnfinishedOutputsDoNotPushEndedOnesOut(t *testing.T) {
	folder := t.TempDir()
	now := time.Now()
	ended := map[string]bool{}
	for index := range KeepOutputs {
		id := fmt.Sprintf("%02d-1", index)
		ended[id] = true
		if err := os.WriteFile(filepath.Join(folder, id+".log"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"98-1", "99-1"} {
		if err := os.WriteFile(filepath.Join(folder, id+".log"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	PruneKept(folder, KeepOutputs, func(runID string) (time.Time, bool) { return time.Time{}, ended[runID] }, now)
	names, _ := filepath.Glob(filepath.Join(folder, "*.log"))
	if len(names) != KeepOutputs+2 {
		t.Fatalf("kept %d: %v", len(names), names)
	}
}

func TestNotableLines(t *testing.T) {
	place := filepath.Join(t.TempDir(), "out.log")
	var lines []string
	for index := range 45 {
		lines = append(lines, fmt.Sprintf("x.swift:%d: error: broken", index))
	}
	lines = append(lines, "fine", "x.swift:0: error: broken", "custom stop word", "\x1b[31mFAIL\x1b[0m here")
	if err := os.WriteFile(place, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	found, more := NotableLines(place, regexp.MustCompile("stop word"))
	if len(found) != NotableMax || more != 7 {
		t.Fatalf("%d lines, %d more", len(found), more)
	}
	found, _ = NotableLines(place, nil)
	if found[0] != "x.swift:0: error: broken" {
		t.Fatal(found[0])
	}
	var out strings.Builder
	WriteNotable(&out, "p: ", []string{"a"}, 2)
	if out.String() != "p: what the output says went wrong (3 lines, the first 1):\np: | a\n" {
		t.Fatalf("%q", out.String())
	}
	if found, _ := NotableLines(filepath.Join(t.TempDir(), "none"), nil); found != nil {
		t.Fatal("a missing file")
	}
}

func TestRunIDAndTimes(t *testing.T) {
	moment := time.Unix(0, 0x18e82d0f66706158)
	if RunID(moment, 45742) != "18e82d0f66706158-45742" {
		t.Fatal(RunID(moment, 45742))
	}
	if roundTo(1.25, 1) != 1.3 || roundTo(-1.25, 1) != -1.3 || secondsBetween(moment, moment.Add(1549*time.Millisecond)) != 1.5 {
		t.Fatal("rounding")
	}
}

// A run outside any project keeps its output under what every project shares, and no folder of the
// home is made for the directory's name (#183); a project named on the command line keeps its own.
func TestARunOutsideAProjectMakesNoProjectFolder(t *testing.T) {
	w := newWorld(t, configFile)
	if err := os.Remove(filepath.Join(w.repo.Root, "jackstay.json")); err != nil {
		t.Fatal(err)
	}
	folders := func() []string {
		entries, err := os.ReadDir(w.repo.Home)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names
	}
	w.fake = passing("7")
	w.test("--", "make", "test")
	if got := folders(); !slices.Equal(got, []string{".all"}) {
		t.Fatalf("the home holds %v", got)
	}
	records := w.records()
	kept := records[len(records)-1].Text("output")
	if data, err := os.ReadFile(kept); err != nil || filepath.Dir(kept) != filepath.Join(w.repo.Home, ".all", "outputs") ||
		!strings.Contains(string(data), "Executed 7 tests") {
		t.Fatalf("the output kept at %q: %q %v", kept, data, err)
	}
	w.test("--project", "demo", "--", "make", "test")
	if got := folders(); !slices.Equal(got, []string{".all", "demo"}) {
		t.Fatalf("the home holds %v", got)
	}
}
