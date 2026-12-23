package telemetry

import (
	"os"
	"time"
)

// Handoff is a command span that another process writes: what the process that began it knew of it.
// The guard's hook hands its span over so that it ends without touching the journal
// (docs/design/guard.md, section 7).
type Handoff struct {
	Command string
	Args    []string
	// Started and Ended are when the span began and when it was handed over, which is its end.
	Started, Ended time.Time
	// PID and ParentPID are the process that began the span and its parent.
	PID, ParentPID int
	// Parent and State are the TRACEPARENT and TRACESTATE it was started with; Own is the
	// TRACEPARENT it gave its children.
	Parent, State, Own string
	Session            string
}

// HandOver gives this process's command span away: from now on the process records nothing, and
// Finish writes nothing.
func HandOver() Handoff {
	state := current
	state.lock.Lock()
	defer state.lock.Unlock()
	handed := Handoff{Command: state.command, Args: state.args, Started: state.started, Ended: state.clock(),
		PID: state.pid, ParentPID: state.parentPID, Parent: state.givenParent, State: state.givenState, Session: state.session}
	if state.ids != nil {
		handed.Own = traceparent(state.ids.firstTrace, state.ids.firstSpan)
	}
	state.off = true
	return handed
}

// Resume makes a span handed over this process's command span, in place of its own: the ids, the
// parent, the times and the process it names are those of the process that began it. Whatever is
// recorded on it from here on carries the time it was handed over.
func Resume(handed Handoff) {
	state := current
	state.lock.Lock()
	defer state.lock.Unlock()
	state.begun = true
	state.command, state.args, state.started = handed.Command, handed.Args, handed.Started
	state.pid, state.parentPID, state.session = handed.PID, handed.ParentPID, handed.Session
	state.givenParent, state.givenState = handed.Parent, handed.State
	state.now = func() time.Time { return handed.Ended }
	state.readParent()
	state.ids = newIDSource(state.parent)
	if own := spanContextOf(handed.Own, ""); own.IsValid() {
		state.ids.firstTrace, state.ids.firstSpan = own.TraceID(), own.SpanID()
	}
	state.off = os.Getenv(SwitchVariable) == "off"
}
