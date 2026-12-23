package procs

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/zima-oss/jackstay/internal/telemetry"
)

func TestSessionProcessIsTheNearestThatMayBeOne(t *testing.T) {
	table := map[int]Process{
		300: {Parent: 200, Start: 2, Name: "zsh"},
		200: {Parent: 1, Start: 1, Name: "claude"},
		100: {Parent: 1, Start: 1, Name: "zsh"},
	}
	for pid, want := range map[int]int{300: 200, 200: 200, 100: 0, 400: 0} {
		if above, found := SessionProcess(table, pid); above.PID != want || found != (want != 0) {
			t.Errorf("of %d: %+v %v, not %d", pid, above, found, want)
		}
	}
}

// The session Claude Code named to the command counts before a note that is not written yet; the
// variable of an MCP server, or of a session further up, does not.
func TestOwnSessionIsTheOneTheCommandWasGiven(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	table := map[int]Process{
		500: {Parent: 400, Start: 5, Name: "jst"},
		400: {Parent: 300, Start: 4, Name: "make"},
		300: {Parent: 200, Start: 3, Name: "claude"},
		200: {Parent: 1, Start: 2, Name: "claude"},
	}
	place, err := NotePath(300, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(place), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(place, []byte(`{"session":"before-clear"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, given := range map[string]struct {
		session, claude, want string
		pid                   int
	}{
		"the command's own":                      {"after-clear", "300", "after-clear", 300},
		"an MCP server's, with no process":       {"stale", "", "before-clear", 300},
		"a session around the noted one":         {"outer", "200", "before-clear", 300},
		"a process this one does not run under":  {"elsewhere", "900", "before-clear", 300},
		"a process without a session, as before": {"", "300", "before-clear", 300},
	} {
		t.Setenv(telemetry.ClaudeSessionVariable, given.session)
		t.Setenv(claudeProcessVariable, given.claude)
		if own := OwnSession(table, 500); own.Session != given.want || own.PID != given.pid || own.Start != 3 || own.Name != "claude" || !own.Found {
			t.Errorf("%s: %+v, not session %q of process %d", name, own, given.want, given.pid)
		}
	}
}

func TestTableHasThisProcess(t *testing.T) {
	table := Table()
	if !tableIsRead {
		if table != nil {
			t.Fatal("a process table where none is read")
		}
		return
	}
	if _, ok := table[os.Getpid()]; !ok {
		t.Fatal("this process is not in the table")
	}
}

func TestTableRowsCarryIdentityAccountAndSession(t *testing.T) {
	if !tableIsRead {
		if _, err := ReadTable(); err == nil {
			t.Fatal("a process table where none is read")
		}
		return
	}
	table, err := ReadTableWithSessions()
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := ReadTable(); err != nil || plain[os.Getpid()].Session != 0 {
		t.Fatalf("the plain table asks for sessions (the guard's hook pays for it): %v", err)
	}
	own, ok := table[os.Getpid()]
	if !ok {
		t.Fatal("this process is not in the table")
	}
	session, err := unix.Getsid(0)
	if err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		name string
		good bool
	}{
		{"pid", own.PID == os.Getpid()},
		{"parent", own.Parent == os.Getppid()},
		{"uid", own.UID == os.Getuid()},
		{"group", own.Group == unix.Getpgrp()},
		{"session", own.Session == session},
		{"whole seconds", own.StartMicros/1_000_000 == own.Start},
		{"running", !own.Zombie},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			if !check.good {
				t.Fatalf("row %+v", own)
			}
		})
	}
	row, found, err := Row(os.Getpid())
	if err != nil || !found || row.StartMicros != own.StartMicros {
		t.Fatalf("row %+v found %v err %v, table %+v", row, found, err, own)
	}
}

func TestRowOfNoProcess(t *testing.T) {
	if !tableIsRead {
		t.Run("not read", func(t *testing.T) {
			if _, _, err := Row(os.Getpid()); err == nil {
				t.Fatal("a row where none is read")
			}
		})
		return
	}
	for _, pid := range []int{0, -1, 99_999_999} {
		row, found, err := Row(pid)
		if err != nil || found {
			t.Fatalf("pid %d: row %+v found %v err %v", pid, row, found, err)
		}
	}
}

// tableIsRead says whether this system's process table is read (macOS and Linux).
var tableIsRead = runtime.GOOS == "darwin" || runtime.GOOS == "linux"
