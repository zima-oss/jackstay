// Package sessions writes the note of which Claude Code session a process serves
// (docs/design/implementation.md section 5.1), which package procs reads. It is apart from procs
// because the lock it writes under (internal/durable) is built on procs.
package sessions

import (
	"context"
	"encoding/json"
	"path/filepath"
	"time"

	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/procs"
)

// noteLimit bounds a note, in bytes.
const noteLimit = 1 << 16

// decided runs between a writer's decision to replace the note and the replacement; a test holds a
// writer there.
var decided = func() {}

// Note notes that the process pid, or the nearest above it when it is a shell, serves session since
// began, when the call that says so began. The guard gives its hook's parent: the process that writes
// the note is no descendant of the session's. The note changes only when the session does, and the
// latest call wins: reading, comparing and replacing are one step under the note's own lock, which is
// waited for up to durable.LockTimeout. Nothing is written without a session or a process to note.
func Note(ctx context.Context, session string, table map[int]procs.Process, pid int, began time.Time) error {
	above, found := procs.SessionProcess(table, pid)
	if session == "" || !found {
		return nil
	}
	place, err := procs.NotePath(above.PID, above.Start)
	if err != nil {
		return err
	}
	// The usual call: its session is noted already, so it takes no lock and writes nothing. A writer
	// still pending with another session cannot undo that when its call began before the noted one:
	// it finds the later `at` under the lock and leaves the note. Only a session switched to and
	// back again while its recorder is held up (30 s at most) gets past: its call began after the
	// noted one and before this, which leaves no trace, so its late note stays until this session's
	// next call, which replaces it. A trace would cost every call a locked write.
	if current, err := durable.ReadLimited(place, noteLimit); err == nil && read(current).Session == session {
		return nil
	}
	return durable.Update(ctx, place, 0o600, noteLimit, func(current []byte) ([]byte, error) {
		noted := read(current)
		later := noted.At > began.UnixNano() && noted.At <= time.Now().UnixNano() // one from the future is the clock's doing
		if noted.Session == session || later {
			return nil, nil
		}
		decided()
		return json.Marshal(procs.SessionNote{Session: session, PID: above.PID, Start: above.Start,
			Name: filepath.Base(above.Name), At: began.UnixNano()})
	})
}

// read is the note in data, empty when there is none to be read.
func read(data []byte) procs.SessionNote {
	var noted procs.SessionNote
	if json.Unmarshal(data, &noted) != nil {
		return procs.SessionNote{}
	}
	return noted
}
