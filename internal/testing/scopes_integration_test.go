//go:build integration

package scopes

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/zima-oss/jackstay/internal/procs"
)

// guard only ends a broken test; no outcome is decided by it (W-013).
const guard = 120 * time.Second

// scopeTimeout is the timeout of the scope that hangs: the gated clock fires it when the test says.
const scopeTimeout = 7777 * time.Second

// gatedClock is the machine's clock, except that the scope's timeout fires when the test closes
// fire: the timeout is an event of the test (the command is ready), not a race with the machine.
type gatedClock struct {
	fire chan time.Time
}

func (clock gatedClock) Now() time.Time            { return time.Now() }
func (clock gatedClock) Sleep(pause time.Duration) { time.Sleep(pause) }
func (clock gatedClock) After(pause time.Duration) <-chan time.Time {
	if pause == scopeTimeout {
		return clock.fire
	}
	return time.After(pause)
}

// realWorld is a world whose commands really run under supervise, in sessions of their own.
func realWorld(t *testing.T, test map[string]any) (*world, gatedClock) {
	w := newWorld(t, test, nil)
	clock := gatedClock{fire: make(chan time.Time, 1)}
	w.launcher, w.machineClock = superviseLaunch, clock
	return w, clock
}

// waitFor waits for a file to appear (the command's acknowledgement), the guard ending a broken test.
func waitFor(t *testing.T, place string) string {
	t.Helper()
	deadline := time.Now().Add(guard)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(place); err == nil && len(strings.TrimSpace(string(data))) > 0 {
			return strings.TrimSpace(string(data))
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("waited %s for %s", guard, place)
	return ""
}

// gone says a process no longer runs (it may linger as a zombie no one reaps yet).
func gone(pid int) bool {
	row, found, err := procs.Row(pid)
	if err != nil {
		return unix.Kill(pid, 0) == unix.ESRCH
	}
	return !found || row.Zombie
}

func TestIntegrationAScopePassesWithTheStepsJudge(t *testing.T) {
	w, _ := realWorld(t, map[string]any{"timeout": 600, "scopes": map[string]any{
		"changed": map[string]any{"run": argv("sh", "-c", `echo "ran 3 tests"; echo "$JACKSTAY_RUN_ID" > "$SIDE/id"`), "judge": "steps",
			"evidence": "ran ([0-9]+) tests"}}})
	w.expectStatus(w.jst("changed"), 0)
	w.expectLast("outcome=passed", "counted=3")
	run := w.lastRecord("run")
	if run.Text("run_id") != w.read("id") || run.Text("outcome") != "passed" {
		t.Fatalf("the record: %v", run)
	}
	if output := run.Text("output"); output == "" {
		t.Fatal("the output was not kept")
	} else if data, err := os.ReadFile(output); err != nil || !strings.Contains(string(data), "ran 3 tests") {
		t.Fatalf("the kept output: %q %v", data, err)
	}
}

// A veto at the end of a line longer than 1 MiB fails the scope: the line is not cut off.
func TestIntegrationAVetoBeyondOneMiBFails(t *testing.T) {
	w, _ := realWorld(t, map[string]any{"timeout": 600, "scopes": map[string]any{
		"changed": map[string]any{"run": argv("sh", "-c", `echo "ran 3 tests"; head -c 1048600 /dev/zero | tr '\0' x; echo FATAL`),
			"judge": "steps", "evidence": "ran ([0-9]+) tests", "veto": "FATAL"}}})
	w.expectStatus(w.jst("changed"), 1)
	w.expectLast("outcome=failed", "FATAL")
}

func TestIntegrationATimeoutEndsTheWholeSessionTree(t *testing.T) {
	// The child ignores TERM, so only the KILL after the grace ends it; the shell waits for it.
	w, clock := realWorld(t, map[string]any{"timeout": scopeTimeout.Seconds(), "judge": "exit", "scopes": map[string]any{
		"full": map[string]any{"run": argv("sh", "-c",
			`(trap "" TERM; echo $(exec sh -c 'echo $PPID') > "$SIDE/child.tmp"; mv "$SIDE/child.tmp" "$SIDE/child"; exec sleep 100000) & `+
				`echo $$ > "$SIDE/shell"; wait`)}}})
	statusOf := make(chan int, 1)
	go func() { statusOf <- w.jst("full") }()
	child, err := strconv.Atoi(waitFor(t, w.at("child")))
	if err != nil {
		t.Fatal(err)
	}
	shell, err := strconv.Atoi(waitFor(t, w.at("shell")))
	if err != nil {
		t.Fatal(err)
	}
	clock.fire <- time.Now()
	select {
	case status := <-statusOf:
		if status != StatusTimedOut {
			t.Fatalf("status %d; stderr:\n%s", status, w.stderr.String())
		}
	case <-time.After(guard):
		t.Fatal("jst test did not end")
	}
	w.expectLast("outcome=timed-out (exit 124")
	for _, pid := range []int{child, shell} {
		if !gone(pid) {
			_ = unix.Kill(pid, unix.SIGKILL)
			t.Fatalf("%d still runs after the timeout's stop", pid)
		}
	}
	run := w.lastRecord("run")
	killed := run.Text("killed")
	if run["timed_out"] != true || !strings.Contains(killed, "["+strconv.Itoa(shell)+"]") {
		t.Fatalf("the record: %v", run)
	}
	for _, match := range regexp.MustCompile(`\[(\d+)\]`).FindAllStringSubmatch(killed, -1) {
		if pid, _ := strconv.Atoi(match[1]); !gone(pid) {
			t.Fatalf("%d was named as killed and runs", pid)
		}
	}
}

func TestIntegrationAGateFailsFastAndRunsEveryNodeAgain(t *testing.T) {
	w, _ := realWorld(t, gateSection())
	w.repo.Git("branch", "base-ref")
	w.flag("middle-fails", true)
	w.expectStatus(w.jst("gate"), 1)
	w.expectLast("gate failed at middle")
	w.expectCounters("cheap middle full", 1, 1, 0)
	w.flag("middle-fails", false)
	w.expectStatus(w.jst("gate"), 0)
	w.expectCounters("cheap middle full", 2, 2, 1)
}

func TestIntegrationALeftoverAttributedByTheRunID(t *testing.T) {
	w, _ := realWorld(t, nil)
	w.configure(map[string]any{"judge": "swift-test", "timeout": 600,
		"scopes": map[string]any{"full": map[string]any{"run": argv("sh", "-c",
			`touch "$TMPDIR/left-$JACKSTAY_RUN_ID.plist"; cat "$SIDE/pkg-filtered-xctest.log"`)}},
		"leftovers": []any{map[string]any{"glob": "$TMPDIR/left-{run_id}.plist", "fail": true}}}, nil)
	w.expectStatus(w.jst("full"), 1)
	w.expectLast("outcome=failed", "left behind")
	run := w.lastRecord("run")
	wanted := filepath.Join(w.tmp, "left-"+run.Text("run_id")+".plist")
	leftovers, _ := run["leftovers"].(map[string]any)
	if failed, _ := leftovers["failed"].([]any); len(failed) != 1 || failed[0] != wanted {
		t.Fatalf("the record's leftovers: %v, want %s", run["leftovers"], wanted)
	}
	if _, err := os.Stat(wanted); err != nil {
		t.Fatal("jackstay deleted the leftover")
	}
	// Under run_tmpdir, $TMPDIR in the glob is the command's: the run's own folder, then kept.
	w.configure(map[string]any{"judge": "swift-test", "timeout": 600,
		"scopes": map[string]any{"full": map[string]any{"run": argv("sh", "-c",
			`touch "$TMPDIR/left-$JACKSTAY_RUN_ID.plist"; cat "$SIDE/pkg-filtered-xctest.log"`), "run_tmpdir": true}},
		"leftovers": []any{map[string]any{"glob": "$TMPDIR/left-{run_id}.plist", "fail": true}}}, nil)
	w.expectStatus(w.jst("full"), 1)
	w.expectLast("outcome=failed", "left behind")
	run = w.lastRecord("run")
	wanted = filepath.Join(run.Text("run_tmp"), "left-"+run.Text("run_id")+".plist")
	leftovers, _ = run["leftovers"].(map[string]any)
	if failed, _ := leftovers["failed"].([]any); len(failed) != 1 || failed[0] != wanted || run.Text("run_tmp_kept") != run.Text("run_tmp") {
		t.Fatalf("the record under run_tmpdir: %v, want %s", run, wanted)
	}
	if _, err := os.Stat(wanted); err != nil {
		t.Fatal("jackstay deleted the leftover in the run's own folder")
	}
}

// A scope unsets a variable, sets its umask and runs with TMPDIR its own folder: no wrapper.
func TestIntegrationAScopeUnsetsAVariableSetsItsUmaskAndGetsItsOwnTmpdir(t *testing.T) {
	w, _ := realWorld(t, map[string]any{"timeout": 600, "scopes": map[string]any{
		"x-env": map[string]any{"run": argv("sh", "-c", `umask > "$SIDE/mask"; echo "${DEMO_SECRET-unset}" > "$SIDE/secret"; `+
			`echo "$TMPDIR" > "$SIDE/tmp"; ls -ld "$TMPDIR" | cut -c1-10 > "$SIDE/mode"; printf '%s|%s' "$1" "$2" > "$SIDE/words"; `+
			`echo "ran 1 tests"`, "sh", `an "argument" with spaces`, `it's $HOME; *`),
			"judge": "steps", "evidence": "ran ([0-9]+) tests",
			"env_unset": argv("DEMO_SECRET"), "umask": "027", "run_tmpdir": true},
		"x-plain": map[string]any{"run": argv("sh", "-c", `echo "${DEMO_SECRET-unset}" > "$SIDE/secret"; echo "$TMPDIR" > "$SIDE/tmp"; `+
			`echo "ran 1 tests"`), "judge": "steps", "evidence": "ran ([0-9]+) tests"}}})
	w.env["DEMO_SECRET"] = "from the shell"
	own := unix.Umask(0o022)
	unix.Umask(own)
	w.expectStatus(w.jst("x-env"), 0)
	run := w.lastRecord("run")
	if mask := w.read("mask"); mask != "0027" && mask != "027" {
		t.Fatalf("the umask: %q", mask)
	}
	if got := w.read("secret"); got != "unset" {
		t.Fatalf("DEMO_SECRET reached the command: %q", got)
	}
	tmp := w.read("tmp")
	if tmp != run.Text("run_tmp") || w.read("mode") != "drwx------" {
		t.Fatalf("TMPDIR %q (%s), the run's folder %q", tmp, w.read("mode"), run.Text("run_tmp"))
	}
	if _, err := os.Stat(tmp); err == nil {
		t.Fatal("the run's TMPDIR was not removed")
	}
	if name := filepath.Base(tmp); !strings.HasPrefix(name, "jst-") || len(name) > 14 {
		t.Fatalf("the run's folder is not short: %s", name)
	}
	if words := w.read("words"); words != `an "argument" with spaces|it's $HOME; *` {
		t.Fatalf("the words under the umask: %q", words)
	}
	if run.Text("umask") != "027" || run["run_tmpdir"] != true || !strings.Contains(strings.Join(textsOf(run["env_unset"]), ","), "DEMO_SECRET") {
		t.Fatalf("the record does not hold the settings: %v", run)
	}
	if now := unix.Umask(own); now != own {
		t.Fatalf("jackstay's own umask changed: %o, was %o", now, own)
	}
	w.expectStatus(w.jst("x-plain"), 0)
	if w.read("secret") != "from the shell" || w.read("tmp") != w.tmp+"/" {
		t.Fatalf("a scope without the keys changed: %q %q", w.read("secret"), w.read("tmp"))
	}
}

// Under a umask the program is still found as supervise finds it: an implicit relative one from
// PATH, or one with no PATH at all, does not start (the shell would have found them).
func TestIntegrationAUmaskScopeFindsItsProgramAsAnyOther(t *testing.T) {
	w, _ := realWorld(t, map[string]any{"timeout": 600, "judge": "exit", "scopes": map[string]any{
		"x-relative": map[string]any{"run": argv("tool"), "umask": "022", "env": map[string]any{"PATH": "bin"}},
		"x-no-path":  map[string]any{"run": argv("sh", "-c", `: > "$SIDE/ran"`), "umask": "022", "env_unset": argv("PATH")}}})
	w.repo.Write(map[string]string{"bin/tool": "#!/bin/sh\n: > \"$SIDE/ran\"\n"})
	if err := os.Chmod(filepath.Join(w.repo.Root, "bin", "tool"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"x-relative", "x-no-path"} {
		w.expectStatus(w.jst(scope), 127)
		if _, err := os.Stat(w.at("ran")); err == nil {
			t.Fatalf("%s ran a program supervise would not start", scope)
		}
	}
}
