//go:build integration

package guard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/procs"
	"github.com/zima-oss/jackstay/internal/telemetry"
	"github.com/zima-oss/jackstay/internal/telemetry/telemetrytest"
)

// builtGuard is the jst binary built once for these tests, called as Claude Code's hook calls it.
var builtGuard string

func TestMain(m *testing.M) {
	folder, err := os.MkdirTemp("", "jackstay-guard-")
	if err != nil {
		panic(err)
	}
	builtGuard = filepath.Join(folder, "jst-guard")
	if output, err := exec.Command("go", "build", "-trimpath", "-o", builtGuard, "../../cmd/jst").CombinedOutput(); err != nil {
		panic(string(output))
	}
	status := m.Run()
	_ = os.RemoveAll(folder)
	os.Exit(status)
}

// hookProcess is a hook to be run as Claude Code runs it: a process with pipes for its streams. Its
// Run returns once the process ended and nobody holds its standard output or error.
func hookProcess(t *testing.T, program, home string, call map[string]any) (command *exec.Cmd, stdout, stderr *bytes.Buffer) {
	t.Helper()
	input, err := json.Marshal(call)
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr = &bytes.Buffer{}, &bytes.Buffer{}
	command = exec.Command(program)
	command.Dir = t.TempDir()
	command.Stdin, command.Stdout, command.Stderr = bytes.NewReader(input), stdout, stderr
	for _, pair := range os.Environ() {
		if !strings.HasPrefix(pair, "TRACEPARENT=") && !strings.HasPrefix(pair, "TRACESTATE=") &&
			!strings.HasPrefix(pair, "JACKSTAY_") && !strings.HasPrefix(pair, "CLAUDE_CODE_SESSION_ID=") {
			command.Env = append(command.Env, pair)
		}
	}
	command.Env = append(command.Env, "JACKSTAY_HOME="+home)
	return command, stdout, stderr
}

func refusedOn(t *testing.T, stdout *bytes.Buffer) {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil || decisionOf(out) != "deny" {
		t.Fatalf("no refusal on standard output: %q %v", stdout, err)
	}
}

// holdMarks makes the first mark of project demo, whose checkout is folder, a FIFO: whoever reads it
// waits. The function it gives lets that process go on, and fails when there is none: opening a FIFO
// to write succeeds only while another process waits to read it.
func holdMarks(t *testing.T, home, folder string) (release func()) {
	t.Helper()
	held := filepath.Join(home, "demo", "guard-seen")
	if err := os.MkdirAll(filepath.Dir(held), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(held, 0o600); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		var gate *os.File
		for deadline := time.Now().Add(20 * time.Second); gate == nil; {
			opened, err := os.OpenFile(held, os.O_WRONLY|syscall.O_NONBLOCK, 0)
			if err == nil {
				gate = opened
			} else if !errors.Is(err, syscall.ENXIO) || time.Now().After(deadline) {
				t.Fatalf("no process goes on with the marks after the hook ended: %v", err)
			} else {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if _, err := gate.WriteString(folder); err != nil { // the mark as it should be: nothing to rewrite
			t.Fatal(err)
		}
		if err := gate.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// The process Claude Code waits for ends, its refusal written and its output closed, while the work
// after the answer is still held; that work goes on in another process, which records the call once
// it can (#276). The mark is a FIFO: whoever reads it waits there for as long as nobody opens the
// other end, so what is judged is who waits, never how long.
func TestTheHookEndsWhileItsMarksAreHeld(t *testing.T) {
	home, folder := telemetrytest.Home(t), realFolder(t)
	writeConfig(t, folder, `{"jackstay_schema": 1, "project": "demo"}`)
	release := holdMarks(t, home, folder)
	command, stdout, stderr := hookProcess(t, builtGuard, home, bashCall("git reset --hard", folder))
	command.Env = append(command.Env, "TRACEPARENT=00-0123456789abcdef0123456789abcdef-0123456789abcdef-01")
	before := time.Now()
	if err := command.Run(); err != nil {
		t.Fatalf("%v %s", err, stderr)
	}
	ended := time.Now()
	refusedOn(t, stdout)
	if spans := telemetrytest.Named(telemetrytest.Spans(t, home), "jst guard"); len(spans) != 0 {
		t.Fatalf("the hook wrote a span itself: %+v", spans)
	}
	release()

	span := telemetrytest.WaitFor(t, home, "jst guard", 1)[0]
	if span.Text(telemetry.AttrGuardOutcome) != outcomeRefused || span.Text(telemetry.AttrGuardTool) != "Bash" ||
		span.Text(telemetry.AttrClaudeSession) != "s" || span.Text(telemetry.AttrGuardCommand) != "git reset --hard" ||
		strings.Join(span.Texts(telemetry.AttrGuardRules), " ") != "git-reset-hard" || span.Text(telemetry.AttrCwd) != folder ||
		span.ResourceText(telemetry.AttrProject) != "demo" || len(span.Events) != 1 || span.Events[0].Name != telemetry.EventGuardDecision {
		t.Fatalf("span %+v", span)
	}
	if args := strings.Join(span.Texts(telemetry.AttrArgs), " "); args != "jst guard" {
		t.Fatalf("the span is of %q, not of the hook", args)
	}
	if span.TraceID != "0123456789abcdef0123456789abcdef" || span.ParentID != "0123456789abcdef" {
		t.Fatalf("trace %s, parent %s: not the hook's", span.TraceID, span.ParentID)
	}
	if pid, parent := span.ResourceNumber(telemetry.AttrProcessPID), span.ResourceNumber(telemetry.AttrProcessParentPID); pid != int64(command.Process.Pid) || parent != int64(os.Getpid()) {
		t.Fatalf("pid %d, parent %d: not the hook's %d and %d", pid, parent, command.Process.Pid, os.Getpid())
	}
	answer, _ := span.Attributes[telemetry.AttrGuardMillis].(float64)
	if answer <= 0 || span.Start.Before(before) || span.End.After(ended) || span.Duration() < time.Duration(answer*float64(time.Millisecond)) {
		t.Fatalf("the span runs %v to %v and answered in %v ms; the hook ran %v to %v", span.Start, span.End, answer, before, ended)
	}
	if later := telemetrytest.Named(telemetrytest.Spans(t, home), "jst guard"); len(later) != 1 {
		t.Fatalf("%d spans for one call", len(later))
	}
}

// A call is kept as the project's jackstay.json said when it was judged: the command that then runs may
// change the file, or take it away, before the recorder writes.
func TestACallIsMaskedAsItsProjectSaidWhenItWasJudged(t *testing.T) {
	const skeleton = `{"jackstay_schema": 2, "project": "demo", "telemetry": {"commands": "skeleton"}`
	const badDays = `{"jackstay_schema": 2, "project": "demo", "telemetry": {"commands": "skeleton", "keep_days": -1}}`
	for name, given := range map[string]struct {
		before string
		change func(place string) error
	}{
		"changed": {skeleton + `}`, func(place string) error {
			return os.WriteFile(place, []byte(`{"jackstay_schema": 2, "project": "other"}`), 0o600)
		}},
		"deleted":                     {skeleton + `}`, os.Remove},
		"unusable days beside it":     {badDays, os.Remove},
		"unusable for the guard, too": {skeleton + `, "guard": 1}`, os.Remove},
	} {
		t.Run(name, func(t *testing.T) {
			home, folder := telemetrytest.Home(t), filepath.Join(realFolder(t), "demo") // its name, when the file gives none
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			writeConfig(t, folder, given.before)
			release := holdMarks(t, home, folder)
			command, _, stderr := hookProcess(t, builtGuard, home, bashCall("deploy private-place", folder))
			if err := command.Run(); err != nil {
				t.Fatalf("%v %s", err, stderr)
			}
			if err := given.change(filepath.Join(folder, "jackstay.json")); err != nil {
				t.Fatal(err)
			}
			release()
			span := telemetrytest.WaitFor(t, home, "jst guard", 1)[0]
			if text := span.Text(telemetry.AttrGuardCommand); !strings.HasPrefix(text, "deploy") || strings.Contains(text, "private-place") {
				t.Fatalf("a skeleton project's command is kept as %q", text)
			}
			if span.ResourceText(telemetry.AttrProject) != "demo" {
				t.Fatalf("recorded for %q", span.ResourceText(telemetry.AttrProject))
			}
		})
	}
}

// A call larger than a pipe holds is handed over whole.
func TestAFourMebibyteCallIsAnsweredAndRecorded(t *testing.T) {
	home := telemetrytest.Home(t)
	line := "echo " + strings.Repeat("a", maxInputBytes-4096)
	command, stdout, stderr := hookProcess(t, builtGuard, home, bashCall(line, realFolder(t)))
	if err := command.Run(); err != nil {
		t.Fatalf("%v %s", err, stderr)
	}
	refusedOn(t, stdout)
	digest := sha256.Sum256([]byte(line))
	span := telemetrytest.WaitFor(t, home, "jst guard", 1)[0]
	if span.Text(telemetry.AttrGuardCommandID) != hex.EncodeToString(digest[:]) ||
		strings.Join(span.Texts(telemetry.AttrGuardRules), " ") != ruleTooLong {
		t.Fatalf("span %+v", span)
	}
}

// A recorder that cannot start costs the record only: the hook's own file is gone when it answers.
func TestARecorderThatCannotStartChangesNoAnswer(t *testing.T) {
	home := telemetrytest.Home(t)
	data, err := os.ReadFile(builtGuard)
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "jst-guard")
	if err := os.WriteFile(program, data, 0o700); err != nil {
		t.Fatal(err)
	}
	command, stdout, stderr := hookProcess(t, program, home, bashCall("git reset --hard", realFolder(t)))
	input := command.Stdin.(*bytes.Reader)
	command.Stdin = nil
	pipe, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	// More blanks than a pipe holds: once they are written the hook is reading, so it is up. macOS
	// kills a program whose file goes while it is still being started.
	if _, err := pipe.Write(bytes.Repeat([]byte(" "), 1<<20)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(program); err != nil {
		t.Fatal(err)
	}
	if _, err := input.WriteTo(pipe); err != nil {
		t.Fatal(err)
	}
	if err := pipe.Close(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("%v %s", err, stderr)
	}
	refusedOn(t, stdout)
	if stderr.Len() != 0 {
		t.Fatalf("standard error %q", stderr)
	}
}

// The recorder is no descendant of the session's process, and the note still names it: here the
// process that ran the hook, this test.
func TestTheRecorderNotesTheHooksSession(t *testing.T) {
	home := telemetrytest.Home(t)
	command, _, stderr := hookProcess(t, builtGuard, home, bashCall("git status", realFolder(t)))
	if err := command.Run(); err != nil {
		t.Fatalf("%v %s", err, stderr)
	}
	telemetrytest.WaitFor(t, home, "jst guard", 1) // the note is written before the span
	t.Setenv("JACKSTAY_HOME", home)
	place, err := procs.NotePath(os.Getpid(), procs.Table()[os.Getpid()].Start)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := os.ReadFile(place); err != nil || !strings.Contains(string(text), `"session":"s"`) {
		t.Fatalf("note %q %v", text, err)
	}
}
