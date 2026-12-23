package cli

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFind(t *testing.T) {
	Register(Command{Name: "x y", Run: func([]string, io.Reader, io.Writer, io.Writer) int { return 0 }})
	defer delete(commands, "x y")
	if c, n, ok := Find([]string{"x", "y", "z"}); !ok || c.Name != "x y" || n != 2 {
		t.Fatalf("got %q %d %v", c.Name, n, ok)
	}
	if c, n, ok := Find([]string{"version"}); !ok || c.Name != "version" || n != 1 {
		t.Fatalf("got %q %d %v", c.Name, n, ok)
	}
	if _, _, ok := Find([]string{"x"}); ok {
		t.Fatal("a first word alone found a two-word command")
	}
}

// child runs Main in a fresh process of this test binary, in a jackstay home of its own (or env's),
// and returns its exit, stdout and stderr.
func child(t *testing.T, env []string, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestChild$") // #nosec G204 -- this test's own binary
	cmd.Env = append(append(os.Environ(), "JACKSTAY_HOME="+t.TempDir(), "JACKSTAY_CLI_CHILD="+strings.Join(args, "\x1f")), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	}
	return code, stdout.String(), stderr.String()
}

func TestChild(t *testing.T) {
	words, ok := os.LookupEnv("JACKSTAY_CLI_CHILD")
	if !ok {
		t.Skip("run by the tests below")
	}
	var args []string
	if words != "" {
		args = strings.Split(words, "\x1f")
	}
	Register(Command{Name: "read-only-sample", SkipTelemetry: true, Run: func([]string, io.Reader, io.Writer, io.Writer) int { return 0 }})
	os.Exit(Main("jst", args))
}

func TestReadOnlyCommandDoesNotCreateAJournal(t *testing.T) {
	home := filepath.Join(t.TempDir(), "uncreated-state")
	env := []string{"JACKSTAY_HOME=" + home, "JACKSTAY_TELEMETRY=on"}
	if code, _, diagnostics := child(t, env, "read-only-sample"); code != 0 {
		t.Fatalf("read-only command exit %d: %s", code, diagnostics)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("read-only command touched jackstay home: %v", err)
	}
	if code, _, diagnostics := child(t, env, "version"); code != 0 {
		t.Fatalf("ordinary command exit %d: %s", code, diagnostics)
	}
	if _, err := os.Stat(home); err != nil {
		t.Fatalf("control command did not initialize telemetry: %v", err)
	}
}

func TestMain_(t *testing.T) {
	inherited := t.TempDir()
	t.Setenv("JACKSTAY_HOME", inherited)
	defer func() {
		if entries, err := os.ReadDir(inherited); err != nil || len(entries) != 0 {
			t.Errorf("the tests wrote to the jackstay home they were run with: %v %v", entries, err)
		}
	}()
	if code, _, stderr := child(t, nil, "no-such-command"); code != 2 || !strings.Contains(stderr, "no command") {
		t.Fatalf("an unknown command: %d %q", code, stderr)
	}
	if code, _, stderr := child(t, nil); code != 2 || !strings.Contains(stderr, "usage: jst") {
		t.Fatalf("no command: %d %q", code, stderr)
	}
	if code, stdout, _ := child(t, nil, "help"); code != 0 || !strings.Contains(stdout, "jst version") {
		t.Fatalf("help: %d %q", code, stdout)
	}
	if code, stdout, _ := child(t, nil, "version"); code != 0 || !strings.HasPrefix(stdout, "jackstay ") {
		t.Fatalf("version: %d %q", code, stdout)
	}
}

// #7: --version and -V, as the first word, are the version command (Dispatch: no child, no journal).
func TestVersionFlags(t *testing.T) {
	for _, word := range []string{"--version", "-V"} {
		var stdout, stderr strings.Builder
		if code := Dispatch([]string{word}, nil, &stdout, &stderr); code != 0 || !strings.HasPrefix(stdout.String(), "jackstay ") {
			t.Fatalf("%s: %d %q %q", word, code, stdout.String(), stderr.String())
		}
	}
	var stdout, stderr strings.Builder
	if code := Dispatch([]string{"--version", "extra"}, nil, &stdout, &stderr); code != 2 {
		t.Fatalf("--version with a word after it: %d", code)
	}
}

func TestHelpFlags(t *testing.T) {
	for _, flag := range []string{"-h", "--help"} {
		if entry, _, found := Find([]string{"help"}); !found || entry.Name != "help" {
			t.Fatal("help is in the table")
		}
		if code := Main("jst", []string{flag}); code != 0 {
			t.Errorf("%s: %d", flag, code)
		}
	}
}

// A command removed in 0.6.0 is unknown: the error names its replacement and nothing runs.
func TestRemovedCommandsNameTheirReplacement(t *testing.T) {
	cases := map[string][]string{
		"`jst gh pr-land` was removed in 0.6.0: use `jst land`":        {"gh", "pr-land", "--dry-run"},
		"`jst gh ci-wait` was removed in 0.6.0: use `jst checks wait`": {"gh", "ci-wait", "12"},
		"`jst gh` was removed in 0.6.0":                                {"gh"},
		"`jst queue` was removed in 0.6.0":                             {"queue", "status"},
		"`jst receipts verify-ci` was removed in 0.6.0":                {"receipts", "verify-ci"},
	}
	for want, args := range cases {
		var stdout, stderr strings.Builder
		if code := Dispatch(args, nil, &stdout, &stderr); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), want) {
			t.Errorf("%v: %d %q, want %q", args, code, stderr.String(), want)
		}
	}
}
