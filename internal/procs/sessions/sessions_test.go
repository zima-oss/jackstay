package sessions

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/procs"
)

// table has a session's process, 200, a shell under it, and a process of no session.
var table = map[int]procs.Process{ // the writer of the note is in none of these lines
	300: {Parent: 200, Start: 2, Name: "zsh"},
	200: {Parent: 1, Start: 1, Name: "claude"},
}

// newHome gives a fresh jackstay home and the place of 200's note in it.
func newHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("JACKSTAY_HOME", home)
	return filepath.Join(home, ".all", "procs", "sessions", "200-1")
}

func write(t *testing.T, session string, began time.Time) {
	t.Helper()
	if err := Note(context.Background(), session, table, 300, began); err != nil {
		t.Fatal(err)
	}
}

func noted(t *testing.T, place string) string {
	t.Helper()
	data, err := os.ReadFile(place)
	if err != nil {
		t.Fatal(err)
	}
	return read(data).Session
}

func TestNoteNamesTheNearestSessionProcess(t *testing.T) {
	place := newHome(t)
	for name, nothing := range map[string]error{
		"no session": Note(context.Background(), "", table, 300, time.Now()),
		"no table":   Note(context.Background(), "one", nil, 300, time.Now()),
		"no process": Note(context.Background(), "one", table, 400, time.Now()),
	} {
		if _, err := os.Stat(filepath.Dir(place)); nothing != nil || !os.IsNotExist(err) {
			t.Fatalf("%s: noted, %v %v", name, nothing, err)
		}
	}
	write(t, "one", time.Unix(5, 0))
	if text, err := os.ReadFile(place); err != nil || string(text) != `{"session":"one","pid":200,"start":1,"name":"claude","at":5000000000}` {
		t.Fatalf("note %q %v", text, err)
	}
}

// The note changes only when the session does, and a call that began earlier never replaces a later one's.
func TestTheLatestCallWins(t *testing.T) {
	place := newHome(t)
	for index, step := range []struct {
		session string
		began   int64
		want    string
		at      int64
	}{{"one", 1, "one", 1}, {"one", 9, "one", 1}, {"two", 12, "two", 12}, {"one", 11, "two", 12}, {"one", 13, "one", 13}} {
		write(t, step.session, time.Unix(step.began, 0))
		data, err := os.ReadFile(place)
		if note := read(data); err != nil || note.Session != step.want || note.At != time.Unix(step.at, 0).UnixNano() {
			t.Fatalf("step %d: %s %v, not %q since %d", index, data, err, step.want, step.at)
		}
	}
	write(t, "ahead", time.Now().Add(time.Hour))
	write(t, "now", time.Now())
	if got := noted(t, place); got != "now" {
		t.Fatalf("a note from the future stays: %q", got)
	}
}

// A call of the session already noted waits for no lock.
func TestAnOrdinaryCallTakesNoLock(t *testing.T) {
	place := newHome(t)
	write(t, "one", time.Unix(1, 0))
	held, err := durable.Lock(context.Background(), place)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Note(ended, "one", table, 300, time.Unix(2, 0)); err != nil {
		t.Fatalf("the same session: %v", err)
	}
	if err := Note(ended, "two", table, 300, time.Unix(3, 0)); err == nil || noted(t, place) != "one" {
		t.Fatalf("another session wrote past the lock: %v", err)
	}
}

// Two writers at once, the older held between its decision and its replacement: the newer cannot
// write meanwhile, and its note is the one that stays.
func TestAnOlderWriterHeldBeforeItPublishesDoesNotReplaceANewerNote(t *testing.T) {
	place := newHome(t)
	write(t, "first", time.Unix(1, 0))
	reached, release := make(chan struct{}), make(chan struct{})
	decided = func() { close(reached); <-release }
	t.Cleanup(func() { decided = func() {} })
	older := make(chan error, 1)
	go func() { older <- Note(context.Background(), "older", table, 300, time.Unix(5, 0)) }()
	<-reached
	decided = func() {}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	early := Note(ended, "newer", table, 300, time.Unix(9, 0))
	newer := make(chan error, 1)
	go func() { newer <- Note(context.Background(), "newer", table, 300, time.Unix(9, 0)) }()
	close(release)
	if err := <-older; err != nil {
		t.Fatal(err)
	}
	if err := <-newer; err != nil {
		t.Fatal(err)
	}
	if early == nil {
		t.Error("the newer writer replaced the note while the older one was at it")
	}
	if got := noted(t, place); got != "newer" {
		t.Fatalf("the note names %q", got)
	}
}
