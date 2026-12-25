package guard

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/zima-oss/jackstay/internal/procs"
	"github.com/zima-oss/jackstay/internal/procs/sessions"
	"github.com/zima-oss/jackstay/internal/telemetry"
)

// What follows the answer (section 7): the marks, the session note and the span are written by a
// recorder, `jst guard record`, a process nobody waits for. Claude Code waits for the hook's process
// to end and, past its timeout, drops the answer it already has; a system call that stalls on a
// loaded machine holds a process past any deadline of its own, so the hook makes none of them.

// recordWord is the word that makes `jst guard` the recorder; no help names it.
const recordWord = "record"

const (
	// handOverBound is the most the hook gives to starting its recorder; past it the hook ends and
	// the record may be lost.
	handOverBound = 2 * time.Second
	// recordBound is how long a recorder lives: long enough to outlast a loaded machine's stall,
	// short enough that recorders held by one do not add up.
	recordBound = 30 * time.Second
)

// aftermath is what a hook leaves to be written once it has answered, as its recorder reads it.
type aftermath struct {
	Span         telemetry.Handoff
	AnswerMillis float64
	// Caller is the arguments of the hook's parent, for a call that was let through unchecked.
	Caller []string
	// Call holds the fields of the call its span carries.
	Call          map[string]any
	Project, Root string
	// Policy is how the project's journal keeps the call, as its jackstay.json said when the call was
	// judged: the command may change the file before the recorder writes. nil: a call of no project.
	Policy *telemetry.Policy
	// NoteSession says the call was judged as a session's command.
	NoteSession bool
	// Told is the name of the mark of a session told of an unusable jackstay.json, or "".
	Told   string
	Judged judged
	// Fault is the panic the guard answered for, in place of a judgement.
	Fault *fault
}

// fault is a recovered panic.
type fault struct {
	Type, Message, Stack string
}

// handOver starts the recorder of a hook's call. It never fails the hook, and takes no longer than
// handOverBound.
func handOver(after aftermath) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }() // a record is never worth failing the hook for
		after.Span = telemetry.HandOver()
		after.nameCaller(after.Span.ParentPID)
		if program, err := os.Executable(); err == nil {
			_ = startRecorder(program, after, handOverBound)
		}
	}()
	select {
	case <-done:
	case <-time.After(handOverBound):
	}
}

// startRecorder starts program as the recorder of after, in a session of its own and with none of
// this process's streams: Claude Code also waits for whoever holds the hook's output. A pipe
// holds a usual call whole; a larger one is written as the recorder reads it, for up to within.
func startRecorder(program string, after aftermath, within time.Duration) error {
	data, err := json.Marshal(after)
	if err != nil {
		return err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = writer.Close() }()
	recorder := exec.Command(program, "guard", recordWord)
	recorder.Args[0] = "jst" // not jst-guard, which is `jst guard` already
	recorder.Stdin = reader
	recorder.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = recorder.Start()
	_ = reader.Close()
	if err != nil {
		return err
	}
	if err := writer.SetWriteDeadline(time.Now().Add(within)); err != nil {
		return err
	}
	_, err = writer.Write(data)
	return err
}

// recordCall is the recorder: it writes what a hook left on standard input. What it cannot read
// whole, or not write within recordBound, is not recorded. The span comes first: a mark or a note
// that is held up does not cost it. The journal's upkeep comes last: it holds up neither.
func recordCall(stdin io.Reader) int {
	_ = telemetry.HandOver() // the recorder has no span of its own
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		var after aftermath
		if json.NewDecoder(stdin).Decode(&after) != nil {
			return
		}
		telemetry.Resume(after.Span)
		after.annotate()
		telemetry.FinishWithin(0, recordBound)
		after.mark(after.Span.ParentPID, after.Span.Started)
		telemetry.Upkeep()
	}()
	select {
	case <-done:
	case <-time.After(recordBound):
	}
	return 0
}

// recordHere writes what a hook left in the hook's own process, on its own span.
func recordHere(after aftermath) {
	after.nameCaller(os.Getppid())
	after.annotate()
	after.mark(os.Getppid(), time.Now())
}

// nameCaller reads who ran the hook, when the call was let through unchecked. The hook reads it: its
// parent may end with it. A judged call never waits for this.
func (after *aftermath) nameCaller(parent int) {
	if after.Fault != nil || after.Judged.Outcome == outcomeFailedOpen {
		after.Caller = telemetry.CallerArgv(parent)
	}
}

// mark writes the marks, then the session's note, which may wait for another recorder's lock; parent
// is the hook's, and began when it started.
func (after aftermath) mark(parent int, began time.Time) {
	session := call{fields: after.Call}.text("session_id")
	if session != "" {
		markSeen(after.Project, after.Root)
	}
	if after.Told != "" {
		markTold(after.Project, after.Told, time.Now())
	}
	if after.NoteSession {
		_ = sessions.Note(context.Background(), session, procs.Table(), parent, began)
	}
}

// annotate puts the call on the command span.
func (after aftermath) annotate() {
	if after.Policy != nil {
		telemetry.SetPolicy(*after.Policy)
	}
	telemetry.Annotate(attribute.Float64(telemetry.AttrGuardMillis, after.AnswerMillis))
	if len(after.Caller) > 0 {
		telemetry.Annotate(attribute.StringSlice(telemetry.AttrCallerArgv, after.Caller))
	}
	if after.Fault != nil {
		recordFault(*after.Fault)
		return
	}
	record(call{fields: after.Call}, after.Project, after.Root, after.Judged)
}
