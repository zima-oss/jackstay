package out

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func numbered(count int) string {
	var built strings.Builder
	for index := 1; index <= count; index++ {
		fmt.Fprintf(&built, "line %d\n", index)
	}
	return built.String()
}

func TestPrintShortKeepsHeadAndTail(t *testing.T) {
	place := filepath.Join(t.TempDir(), "kept.log")
	if err := os.WriteFile(place, []byte(numbered(1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	var printed bytes.Buffer
	lines, cut, err := printShort(place, 1024, &printed)
	if err != nil || lines != 1000 {
		t.Fatalf("lines %d, %v", lines, err)
	}
	text := printed.String()
	if len(text) > 1024+200 || !strings.HasPrefix(text, "line 1\n") || !strings.HasSuffix(text, "line 1000\n") {
		t.Fatalf("printed %d bytes:\n%s", len(text), text)
	}
	want := fmt.Sprintf("jst out: %d lines cut (", cut)
	if cut == 0 || !strings.Contains(text, want) || !strings.Contains(text, "of 1000); jst out last [--lines A-B]") {
		t.Fatalf("cut %d:\n%s", cut, text)
	}
	printed.Reset()
	if lines, cut, _ := printShort(place, 1<<20, &printed); lines != 1000 || cut != 0 || printed.String() != numbered(1000) {
		t.Fatalf("within the limit: %d %d", lines, cut)
	}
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

// Only the newest outputs are kept.
func TestKeepFileKeepsTheNewest(t *testing.T) {
	folder := t.TempDir()
	for index := range keep + 5 {
		if err := os.WriteFile(filepath.Join(folder, fmt.Sprintf("%016x-1.log", index)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	file, err := keepFile(folder, timeOf(1<<60))
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	names := keptNames(folder)
	if len(names) != keep || names[len(names)-1] != filepath.Base(file.Name()) || names[0] != fmt.Sprintf("%016x-1.log", 6) {
		t.Fatalf("kept %v", names)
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

func timeOf(nanos int64) time.Time { return time.Unix(0, nanos) }
