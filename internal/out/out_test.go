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

// A capture is written as ID.part, published as ID.log when whole and ID.partial when not; only the
// newest captures are kept, whatever their state.
func TestCapturesArePublishedWhole(t *testing.T) {
	folder := t.TempDir()
	for index := range keep + 5 {
		suffix := []string{suffixComplete, suffixRunning, suffixPartial}[index%3]
		if err := os.WriteFile(filepath.Join(folder, fmt.Sprintf("%016x-1%s", index, suffix)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	file, err := keepFile(folder, "ffffffffffffffff-1")
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	names := keptNames(folder, suffixComplete, suffixRunning, suffixPartial)
	if len(names) != keep || names[len(names)-1] != "ffffffffffffffff-1.part" {
		t.Fatalf("kept %v", names)
	}
	if place, err := publish(folder, "ffffffffffffffff-1", true); err != nil || filepath.Base(place) != "ffffffffffffffff-1.log" {
		t.Fatalf("whole: %s %v", place, err)
	}
	if _, err := keepFile(folder, "fffffffffffffffe-1"); err != nil {
		t.Fatal(err)
	}
	if place, err := publish(folder, "fffffffffffffffe-1", false); err != nil || filepath.Base(place) != "fffffffffffffffe-1.partial" {
		t.Fatalf("not whole: %s %v", place, err)
	}
}

// show and last print only a published capture: an unfinished or incomplete one is named, never
// shown as an output (r1-codex-F1), and show reads one run by its id (r1-codex-F2).
func TestShowAndLastReadOnlyCompleteCaptures(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	folder, _, err := folderOf()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"a-1.log": "first\nsecond\n", "b-1.log": "newest\n", "c-1.part": "half",
		"d-1.partial": "broken"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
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
		{[]string{"d-1"}, 1, "", "without its whole output kept"},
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
