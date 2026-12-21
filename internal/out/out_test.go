package out

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/receipts"
)

func numbered(count int) string {
	var built strings.Builder
	for index := 1; index <= count; index++ {
		fmt.Fprintf(&built, "line %d\n", index)
	}
	return built.String()
}

func written(t *testing.T, content string) string {
	t.Helper()
	place := filepath.Join(t.TempDir(), "id-1.log")
	if err := os.WriteFile(place, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return place
}

var cutLine = regexp.MustCompile(`(?m)^jst out: (\d+) lines cut \((\d+) to (\d+) of (\d+)\); jst out show 1-2 --lines (\d+)-(\d+)\n`)

// The head and tail are whole lines within the limit; the cut line names the run and the exact
// lines left out, which the head, the cut and the tail add up to.
func TestPrintShortKeepsHeadAndTail(t *testing.T) {
	place := written(t, numbered(1000))
	var printed bytes.Buffer
	lines, cut, err := printShort(place, "1-2", 1024, &printed)
	if err != nil || lines != 1000 {
		t.Fatalf("lines %d, %v", lines, err)
	}
	text := printed.String()
	match := cutLine.FindStringSubmatch(text)
	if match == nil || len(text) > 1024+100 || !strings.HasPrefix(text, "line 1\n") || !strings.HasSuffix(text, "line 1000\n") {
		t.Fatalf("printed %d bytes:\n%s", len(text), text)
	}
	from, _ := strconv.Atoi(match[2])
	to, _ := strconv.Atoi(match[3])
	if match[1] != strconv.Itoa(cut) || match[5] != match[2] || match[6] != match[3] || to-from+1 != cut ||
		!strings.Contains(text, fmt.Sprintf("line %d\njst out:", from-1)) || !strings.Contains(text, fmt.Sprintf("\nline %d\n", to+1)) {
		t.Fatalf("cut %d:\n%s", cut, text)
	}
	printed.Reset()
	if lines, cut, _ := printShort(place, "1-2", 1<<20, &printed); lines != 1000 || cut != 0 || printed.String() != numbered(1000) {
		t.Fatalf("within the limit: %d %d", lines, cut)
	}
}

// Line ends are kept as they are: nothing is added to an unterminated last line, and one exactly at
// the limit is not cut (r1-codex-F4).
func TestPrintShortKeepsLineEnds(t *testing.T) {
	var printed bytes.Buffer
	if lines, cut, err := printShort(written(t, "hello"), "1-2", 5, &printed); err != nil || lines != 1 || cut != 0 || printed.String() != "hello" {
		t.Fatalf("hello: %d %d %v %q", lines, cut, err, printed.String())
	}
	printed.Reset()
	content := strings.TrimSuffix(numbered(300), "\n")
	if _, cut, _ := printShort(written(t, content), "1-2", 1024, &printed); cut == 0 || !strings.HasSuffix(printed.String(), "\nline 300") {
		t.Fatalf("unterminated tail: %q", printed.String())
	}
}

func TestPrintLinesStreamsARange(t *testing.T) {
	long := strings.Repeat("y", 10000) // longer than the reader's buffer
	place := written(t, "one\n"+long+"\nthree\nfour")
	for given, want := range map[[2]int]string{{1, 1}: "one\n", {2, 3}: long + "\nthree\n", {3, 9}: "three\nfour", {5, 6}: "", {4, 4}: "four"} {
		var printed bytes.Buffer
		count, err := printLines(place, given[0], given[1], &printed)
		if err != nil || printed.String() != want || count != strings.Count(want, "\n")+boolInt(want != "" && !strings.HasSuffix(want, "\n")) {
			t.Errorf("%v: %d %v %q", given, count, err, printed.String())
		}
	}
}

// An unterminated last line of exactly the reader's buffer size is counted (r2-codex-F3).
func TestPrintLinesCountsALastLineOnABufferBoundary(t *testing.T) {
	for _, content := range []string{strings.Repeat("z", 4096), "a\n" + strings.Repeat("z", 8192)} {
		var printed bytes.Buffer
		count, err := printLines(written(t, content), 1, 1<<30, &printed)
		if err != nil || printed.String() != content || count != strings.Count(content, "\n")+1 {
			t.Errorf("%d bytes: %d %v", len(content), count, err)
		}
	}
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func TestLineRange(t *testing.T) {
	for text, want := range map[string]string{"3-7": "3 7 true", "1-1": "1 1 true", "0-2": "0 0 false", "5-2": "0 0 false",
		"x": "0 0 false", "4-": "0 0 false"} {
		first, final, ok := lineRange(text)
		if got := fmt.Sprint(first, final, ok); got != want {
			t.Errorf("%s: %s, want %s", text, got, want)
		}
	}
}

// writeCapture puts a capture of content in the store, with an end ("" for none).
func writeCapture(t *testing.T, kept store, id, content, end string) {
	t.Helper()
	if err := os.MkdirAll(kept.folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept.path(id, logSuffix), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if end != "" {
		if err := os.WriteFile(kept.path(id, endSuffix), []byte(end+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// A capture still being written survives any number of newer ones; ended ones beyond the newest
// 30 go with their end, and an abandoned one goes after a week (r2-codex-F1).
func TestPruningNeverTouchesAnOpenCapture(t *testing.T) {
	kept := store{folder: t.TempDir()}
	now := time.Now()
	open, file, err := kept.start(now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	writeCapture(t, kept, "0000000000000001-1", "old", "")
	old := now.Add(-receipts.KeepUnfinished - time.Hour)
	if err := os.Chtimes(kept.path("0000000000000001-1", logSuffix), old, old); err != nil {
		t.Fatal(err)
	}
	for index := range receipts.KeepOutputs + 5 {
		id, newer, err := kept.start(now.Add(time.Duration(index) * time.Second))
		if err != nil {
			t.Fatal(err)
		}
		_ = newer.Close()
		if err := kept.finish(id, "", now); err != nil {
			t.Fatal(err)
		}
	}
	if state, _ := kept.state(open); state != stateUnfinished {
		t.Fatalf("the open capture: %s", state)
	}
	// The old capture finishes last: it completed newest, so it stays and last gives it.
	if err := kept.finish(open, "", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if state, _ := kept.state(open); state != stateComplete || kept.newestComplete() != open {
		t.Fatalf("the long capture after it finished: %s, newest %s", state, kept.newestComplete())
	}
	if state, _ := kept.state("0000000000000001-1"); state != stateMissing {
		t.Errorf("the abandoned capture: %s", state)
	}
	ends, _ := filepath.Glob(filepath.Join(kept.folder, "*"+endSuffix))
	logs, _ := filepath.Glob(filepath.Join(kept.folder, "*"+logSuffix))
	// The 30 that completed last, the long one among them.
	if len(logs) != receipts.KeepOutputs || len(ends) != receipts.KeepOutputs {
		t.Errorf("%d logs, %d ends", len(logs), len(ends))
	}
}

// 30 complete captures stay when an interrupted, an incomplete and a new capture are added: what
// does not count never evicts what does.
func TestCapturesThatDoNotCountEvictNone(t *testing.T) {
	kept := store{folder: t.TempDir()}
	now := time.Now()
	for index := range receipts.KeepOutputs {
		writeCapture(t, kept, fmt.Sprintf("%016x-1", index+1), "done\n", endComplete)
	}
	writeCapture(t, kept, "1000000000000000-1", "half", "")                         // interrupted: no end
	writeCapture(t, kept, "1000000000000001-1", "part", stateIncomplete+": unread") // ended incomplete
	_, file, err := kept.start(now)
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	for index := range receipts.KeepOutputs {
		if state, _ := kept.state(fmt.Sprintf("%016x-1", index+1)); state != stateComplete {
			t.Fatalf("capture %d: %s", index+1, state)
		}
	}
	for id, want := range map[string]string{"1000000000000000-1": stateUnfinished, "1000000000000001-1": stateIncomplete} {
		if state, _ := kept.state(id); state != want {
			t.Errorf("%s: %s", id, state)
		}
	}
}

// After a complete capture finishes the store holds exactly 30 complete: the oldest went.
func TestFinishingACompleteCaptureKeepsThirty(t *testing.T) {
	kept := store{folder: t.TempDir()}
	now := time.Now()
	for index := range receipts.KeepOutputs {
		writeCapture(t, kept, fmt.Sprintf("%016x-1", index+1), "done\n", endComplete)
	}
	id, file, err := kept.start(now)
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if err := kept.finish(id, "", time.Now().Add(time.Second)); err != nil { // after the 30 were written
		t.Fatal(err)
	}
	ends, _ := filepath.Glob(filepath.Join(kept.folder, "*"+endSuffix))
	logs, _ := filepath.Glob(filepath.Join(kept.folder, "*"+logSuffix))
	if len(logs) != receipts.KeepOutputs || len(ends) != receipts.KeepOutputs {
		t.Fatalf("%d logs, %d ends", len(logs), len(ends))
	}
	if state, _ := kept.state(fmt.Sprintf("%016x-1", 1)); state != stateMissing {
		t.Errorf("the oldest: %s", state)
	}
	if state, _ := kept.state(id); state != stateComplete {
		t.Errorf("the new one: %s", state)
	}
}

// A capture that is not whole is not printed and offers no reread (r2-codex-F2); show refuses it.
func TestAnIncompleteCaptureIsNotPrinted(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	kept, _, err := storeOf()
	if err != nil {
		t.Fatal(err)
	}
	writeCapture(t, kept, "a-1", numbered(1000), "")
	var stdout, stderr bytes.Buffer
	conclude(kept, "a-1", "the output was not read to its end", 1024, &stdout, &stderr)
	if stdout.Len() != 0 || !strings.Contains(stderr.String(), "run a-1 is not whole") || strings.Contains(stderr.String(), "show") {
		t.Fatalf("printed %q, said %q", stdout.String(), stderr.String())
	}
	if code := show([]string{"a-1"}, nil, &stdout, &stderr); code != 1 || stdout.Len() != 0 {
		t.Fatalf("show: %d %q", code, stdout.String())
	}
	writeCapture(t, kept, "b-1", numbered(1000), "")
	stderr.Reset()
	conclude(kept, "b-1", "", 1024, &stdout, &stderr)
	if !strings.Contains(stdout.String(), "jst out show b-1 --lines ") || stderr.Len() != 0 {
		t.Fatalf("whole: %q %q", stdout.String(), stderr.String())
	}
}

// show and last print only a complete capture: an unfinished or incomplete one is named, never
// shown as an output, and show reads one run by its id.
func TestShowAndLastReadOnlyCompleteCaptures(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	kept, _, err := storeOf()
	if err != nil {
		t.Fatal(err)
	}
	writeCapture(t, kept, "a-1", "first\nsecond\n", endComplete)
	writeCapture(t, kept, "b-1", "newest\n", endComplete)
	writeCapture(t, kept, "c-1", "half", "")
	writeCapture(t, kept, "d-1", "broken", "incomplete: unread")
	call := func(run func([]string, io.Reader, io.Writer, io.Writer) int, args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := run(args, nil, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	for _, each := range []struct {
		args   []string
		code   int
		out    string
		saying string
	}{
		{[]string{"a-1", "--lines", "2-2"}, 0, "second\n", ""},
		{[]string{"a-1"}, 0, "first\nsecond\n", ""},
		{[]string{"c-1"}, 1, "", "has not finished"},
		{[]string{"d-1"}, 1, "", "without its whole output kept (unread)"},
		{[]string{"e-1"}, 1, "", "no output of run e-1"},
		{[]string{"../a-1"}, 2, "", showUsage},
		{[]string{"a-1", "--lines", "3-1"}, 2, "", showUsage},
	} {
		code, out, said := call(show, each.args...)
		if code != each.code || out != each.out || !strings.Contains(said, each.saying) {
			t.Errorf("show %v: %d %q %q", each.args, code, out, said)
		}
	}
	if code, out, said := call(last); code != 0 || out != "newest\n" || !strings.Contains(said, "run b-1") {
		t.Errorf("last: %d %q %q", code, out, said)
	}
}

func TestRequestsOutOfShape(t *testing.T) {
	for _, args := range [][]string{nil, {"--"}, {"git", "log"}} {
		var stdout, stderr bytes.Buffer
		if code := command(args, nil, &stdout, &stderr); code != statusRequest || !strings.Contains(stderr.String(), usage) {
			t.Errorf("%v: %d %q", args, code, stderr.String())
		}
	}
	for _, args := range [][]string{{"--lines"}, {"--lines", "9-1"}, {"x"}} {
		var stdout, stderr bytes.Buffer
		if code := last(args, nil, &stdout, &stderr); code != statusRequest || !strings.Contains(stderr.String(), lastUsage) {
			t.Errorf("last %v: %d %q", args, code, stderr.String())
		}
	}
}
