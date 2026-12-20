//go:build integration

package out

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/telemetry"
	"github.com/zima-oss/jackstay/internal/telemetry/telemetrytest"
)

// jst out runs the command, keeps the whole output, prints its head and tail within the project's
// limit and ends with the command's status; jst out last prints what was kept, and both are in the
// journal.
func TestOutRunsKeepsAndCuts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("JACKSTAY_HOME", home)
	t.Setenv(telemetry.FinishWaitVariable, telemetrytest.GenerousFinishWait)
	folder := t.TempDir()
	t.Chdir(folder)
	if err := os.WriteFile(filepath.Join(folder, "jackstay.json"),
		[]byte(`{"jackstay_schema": 6, "project": "sample", "guard": {"output": {"mode": "rewrite", "limit_kb": 1}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	telemetry.Reset()
	t.Cleanup(telemetry.Reset)
	telemetry.Begin("out", nil)
	var stdout, stderr bytes.Buffer
	code := command([]string{"--", "sh", "-c", `i=1; while [ $i -le 500 ]; do echo "line $i"; i=$((i+1)); done; exit 3`},
		nil, &stdout, &stderr)
	if code != 3 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	text := stdout.String()
	if len(text) > 1024+200 || !strings.HasPrefix(text, "line 1\n") || !strings.HasSuffix(text, "line 500\n") ||
		!strings.Contains(text, " lines cut (") {
		t.Fatalf("printed:\n%s", text)
	}
	stdout.Reset()
	if code := last(nil, nil, &stdout, &stderr); code != 0 || !strings.HasPrefix(stdout.String(), "line 1\nline 2\n") ||
		strings.Count(stdout.String(), "\n") != 500 || !strings.Contains(stdout.String(), "line 250\n") {
		t.Fatalf("last: %d %q", code, stderr.String())
	}
	stdout.Reset()
	if code := last([]string{"--lines", "249-250"}, nil, &stdout, &stderr); code != 0 || stdout.String() != "line 249\nline 250\n" {
		t.Fatalf("last --lines: %d %q", code, stdout.String())
	}
	telemetry.Finish(0)
	var names []string
	for _, span := range telemetrytest.Spans(t, home) {
		for _, event := range span.Events {
			names = append(names, event.Name)
		}
	}
	joined := strings.Join(names, " ")
	if !strings.Contains(joined, telemetry.EventOutRun) || strings.Count(joined, telemetry.EventOutReread) != 2 {
		t.Fatalf("events: %v", names)
	}
}

// Both streams are kept; a short output is printed whole; a command that cannot be started is 127.
func TestOutShortAndMissing(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	var stdout, stderr bytes.Buffer
	code := command([]string{"--", "sh", "-c", "echo hello; echo there >&2"}, nil, &stdout, &stderr)
	if text := stdout.String(); code != 0 || len(text) != len("hello\nthere\n") || !strings.Contains(text, "hello\n") ||
		!strings.Contains(text, "there\n") {
		t.Fatalf("echo: %d %q %q", code, stdout.String(), stderr.String())
	}
	if code := command([]string{"--", "no-such-program-here"}, nil, &stdout, &stderr); code != statusCannotStart {
		t.Fatalf("missing: %d %q", code, stderr.String())
	}
}
