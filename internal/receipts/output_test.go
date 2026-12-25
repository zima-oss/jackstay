package receipts

import (
	"fmt"
	"math"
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
	for index := range 35 {
		id := fmt.Sprintf("%02d-1", index)
		place := filepath.Join(folder, id+".log")
		if err := os.WriteFile(place, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(place, now, now)
		if index == 1 || index == 2 {
			if err := os.WriteFile(filepath.Join(folder, id+unfinishedSuffix), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	// 02's run has no end but is a week old: it goes; 01's has no end and is recent: it stays.
	old := now.Add(-8 * 24 * time.Hour)
	_ = os.Chtimes(filepath.Join(folder, "02-1.log"), old, old)
	kept, err := KeepOutput("demo", "99-1", now)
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

// What ended is told without the run record: a project idle while others filled the shared run log
// keeps its newest outputs, however old, and a run that died among them takes no place (#279).
func TestKeptOutputsDoNotDependOnTheRunRecord(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	now := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	begin := func(started time.Time) *Kept {
		t.Helper()
		kept, err := KeepOutput("idle", RunID(started, 1), started)
		if err != nil {
			t.Fatal(err)
		}
		return kept
	}
	age := func(kept *Kept, started time.Time) string {
		if err := os.Chtimes(kept.Path, started, started); err != nil {
			t.Fatal(err)
		}
		return kept.Path
	}
	start := now.Add(-60 * 24 * time.Hour)
	var ended []string
	for index := range KeepOutputs {
		started := start.Add(time.Duration(index) * time.Hour)
		kept := begin(started)
		if !kept.Close() {
			t.Fatal("not whole")
		}
		ended = append(ended, age(kept, started))
	}
	died := start.Add(100 * time.Hour)
	interrupted := age(begin(died), died)
	going := begin(now.Add(-time.Hour))
	age(going, now.Add(-time.Hour))

	begin(now).Close()
	for index, place := range ended {
		if _, err := os.Stat(place); err != nil {
			t.Errorf("ended output %d: %v", index, err)
		}
	}
	if left, _ := filepath.Glob(strings.TrimSuffix(interrupted, ".log") + ".*"); len(left) != 0 {
		t.Errorf("a run that died two months ago left %v", left)
	}
	if _, err := os.Stat(going.Path); err != nil {
		t.Errorf("a run still going lost its output: %v", err)
	}
	begin(now.Add(time.Second)).Close()
	if _, err := os.Stat(ended[0]); !os.IsNotExist(err) {
		t.Errorf("the oldest of 31 ended outputs was kept: %v", err)
	}
	if _, err := os.Stat(ended[1]); err != nil {
		t.Errorf("the second oldest: %v", err)
	}
}

// An output another command removed meanwhile is not a closed one, though its mark is gone too.
func TestARemovedOutputIsNotAClosedOne(t *testing.T) {
	folder := t.TempDir()
	if closed(folder, "1-1") {
		t.Fatal("an output that is not there counts")
	}
	if err := os.WriteFile(filepath.Join(folder, "1-1.log"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !closed(folder, "1-1") {
		t.Fatal("a closed output does not count")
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

// A stop between the two leaves an output that is closed, not one that is deleted within a week (#279).
func TestTheOutputIsClosedBeforeTheRunIsRecordedAsEnded(t *testing.T) {
	w := newWorld(t, configFile)
	w.fake = passing("3")
	folder, err := OutputsFolder("demo")
	if err != nil {
		t.Fatal(err)
	}
	marks := map[int64]int{} // by the time a line of the record may carry, in milliseconds
	w.clock.read = func(at time.Time) {
		unfinished, _ := filepath.Glob(filepath.Join(folder, "*.unfinished"))
		marks[at.UnixMilli()] = len(unfinished)
	}
	if status := w.test("--", "make", "test"); status != 0 {
		t.Fatalf("status %d: %s", status, w.stderr.String())
	}
	at := func(event string) int {
		epoch, _ := w.lastRecord(event).Number("epoch")
		found, known := marks[int64(math.Round(epoch*1000))]
		if !known {
			t.Fatalf("no time of the clock is the %s line's, %v", event, epoch)
		}
		return found
	}
	if started, ended := at(EventStart), at(EventRun); started != 1 || ended != 0 {
		t.Fatalf("unfinished outputs when the start was recorded %d, and when the end was %d", started, ended)
	}
}
