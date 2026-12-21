package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/zima-oss/jackstay/internal/durable"
	"github.com/zima-oss/jackstay/internal/flock"
)

// A launched run lives in its holder, `jst mcp hold` (not listed: the server starts it): the
// process that takes the run's exclusive lock, without waiting, before anything runs, and records
// the command's end. The locked file is handed down as the command's descriptor 3, not closed on
// exec, so `jst bg`, the command it starts in a session of its own, and everything below inherit
// it: a flock belongs to the open file, so the lock is held until the last of them has ended,
// whether or not the holder is still there. The kernel gives it back however they end, so whether
// a kind of run is running in a worktree is whether its lock is held: no record or process id is
// guessed at. The holder tells the server on descriptor 3: "held", or "busy" and
// it runs nothing.
const (
	reportHeld = "held"
	reportBusy = "busy"
	// exitBusy is the holder's exit status when the lock was held by another process.
	exitBusy = 75
	// exitNotRun is a run that did not run its command, or whose end could not be told.
	exitNotRun = 125
	// lockSettle is how long taking a lock rides out a status look holding it for an instant.
	lockSettle = 150 * time.Millisecond
	// holdWait bounds the server's wait for a holder's report.
	holdWait = 5 * time.Second
)

// lockFile is the lock of one kind of run (key) in one worktree, in the project's run store.
func (store runStore) lockFile(worktree, key string) string {
	sum := sha256.Sum256([]byte(worktree + "\n" + key))
	return filepath.Join(store.folder, "locks", hex.EncodeToString(sum[:12])+".lock")
}

// takeLock takes a kind's lock without waiting for a run that holds it; it only rides out, within
// lockSettle, a look at whether a run holds it (holds), which takes the lock for an instant.
func takeLock(path string) (*flock.File, error) {
	ctx, cancel := context.WithTimeoutCause(context.Background(), lockSettle, flock.ErrBusy)
	defer cancel()
	return flock.WaitFile(ctx, path)
}

// nameHolder writes the run's id in the lock file it holds, in place: the file is the lock.
func nameHolder(held *flock.File, id string) error {
	file := held.Inherited()
	if err := file.Truncate(0); err != nil {
		return err
	}
	_, err := file.WriteAt([]byte(id+"\n"), 0)
	return err
}

// holdMain is `jst mcp hold --lock PATH --pid PATH --end PATH -- COMMAND…`.
func holdMain(args []string, diagnostics io.Writer) int {
	flags := flag.NewFlagSet("jst mcp hold", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	lock := flags.String("lock", "", "the run's lock file")
	id := flags.String("id", "", "the run's id, written in the lock file while it is held")
	end := flags.String("end", "", "where the command's end is written")
	if err := flags.Parse(args); err != nil || *lock == "" || *id == "" || *end == "" || flags.NArg() == 0 {
		fmt.Fprintln(diagnostics, "usage: jst mcp hold --lock PATH --id ID --end PATH -- COMMAND...")
		return 2
	}
	report := os.NewFile(3, "report")
	say := func(word string) {
		if report != nil {
			_, _ = fmt.Fprintln(report, word) // a server gone meanwhile reads nothing: the run goes on
			_ = report.Close()
			report = nil
		}
	}
	defer say("failed")
	held, err := takeLock(*lock)
	if errors.Is(err, flock.ErrBusy) {
		say(reportBusy)
		return exitBusy
	}
	if err != nil {
		fmt.Fprintf(diagnostics, "jst mcp hold: %v\n", err)
		return exitNotRun
	}
	defer held.Release()
	if err := nameHolder(held, *id); err != nil {
		fmt.Fprintf(diagnostics, "jst mcp hold: %v\n", err)
		return exitNotRun
	}
	say(reportHeld)
	command := exec.Command(flags.Arg(0), flags.Args()[1:]...) // #nosec G204 -- the server's own jst words
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	command.ExtraFiles = []*os.File{held.Inherited()} // descriptor 3 of the command and all below it
	status := exitNotRun
	if err := command.Run(); err == nil {
		status = 0
	} else if failed, ok := errors.AsType[*exec.ExitError](err); ok && failed.ExitCode() >= 0 {
		status = failed.ExitCode()
	} else {
		fmt.Fprintf(diagnostics, "jst mcp hold: %v\n", err)
	}
	data, _ := json.Marshal(runEnd{ExitStatus: status, Ended: time.Now().UTC().Format(time.RFC3339)})
	if err := durable.WriteAtomic(*end, append(data, '\n'), 0o600, recordBytes); err != nil {
		fmt.Fprintf(diagnostics, "jst mcp hold: %v\n", err)
	}
	return status
}
