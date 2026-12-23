package procs

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/zima-oss/jackstay/internal/telemetry"
)

func TestNoteSessionNotesTheNearestSessionProcess(t *testing.T) {
	home := t.TempDir()
	t.Setenv("JACKSTAY_HOME", home)
	table := map[int]Process{ // the writer of the note is in none of these lines
		300: {Parent: 200, Start: 2, Name: "zsh"},
		200: {Parent: 1, Start: 1, Name: "claude"},
	}
	place := NoteSession("s1", table, 300, time.Unix(5, 0))
	if place != filepath.Join(home, ".all", "procs", "sessions", "200-1") {
		t.Fatalf("noted %q", place)
	}
	text, err := os.ReadFile(place)
	if err != nil || string(text) != `{"session":"s1","pid":200,"start":1,"name":"claude","at":5000000000}` {
		t.Fatalf("note %q %v", text, err)
	}
	if NoteSession("s1", table, 200, time.Unix(5, 0)) != place {
		t.Fatal("the session's own process, given itself, is not noted")
	}
	if NoteSession("", table, 300, time.Now()) != "" || NoteSession("s1", nil, 300, time.Now()) != "" || NoteSession("s1", table, 400, time.Now()) != "" {
		t.Fatal("a note without a session, a table or the process")
	}
}

// A writer held up past a /clear leaves the note of the session that came after its own, whatever
// was noted in between.
func TestALateNoteDoesNotReplaceANewerOne(t *testing.T) {
	t.Setenv("JACKSTAY_HOME", t.TempDir())
	t.Setenv(claudeProcessVariable, "")
	table := map[int]Process{300: {Parent: 200, Start: 2, Name: "jst"}, 200: {Parent: 1, Start: 1, Name: "claude"}}
	noted := func(session string, began int64) string {
		NoteSession(session, table, 200, time.Unix(began, 0))
		return OwnSession(table, 300).Session
	}
	for index, step := range []struct {
		session string
		began   int64
		want    string
	}{{"one", 1, "one"}, {"one", 9, "one"}, {"two", 5, "one"}, {"two", 12, "two"}, {"one", 11, "two"}} {
		if got := noted(step.session, step.began); got != step.want {
			t.Fatalf("step %d: the note names %q, not %q", index, got, step.want)
		}
	}
	NoteSession("ahead", table, 200, time.Now().Add(time.Hour))
	if got := noted("now", time.Now().Unix()); got != "now" {
		t.Fatalf("a note from the future stays: %q", got)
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
	NoteSession("before-clear", table, 300, time.Unix(1, 0))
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
