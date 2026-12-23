package guard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/telemetry"
	"github.com/zima-oss/jackstay/internal/telemetry/telemetrytest"
)

// panickingReader is a fault of the guard's own code: reading the call panics.
type panickingReader struct{}

func (panickingReader) Read([]byte) (int, error) { panic("the reader broke") }

// A fault, and a call given no answer in time, reach the recorder as data and are recorded from it.
func TestAFailedOpenCallIsHandedOverWhole(t *testing.T) {
	stalled, end, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = end.Close(); _ = stalled.Close() })
	slow := generousBudgets
	slow.answer = time.Millisecond
	for name, given := range map[string]struct {
		after     func(stdout *lockedBuffer) aftermath
		errorType string
	}{
		"panic": {func(stdout *lockedBuffer) aftermath {
			return hookWith(generousBudgets, panickingReader{}, stdout, &lockedBuffer{})
		}, "panic"},
		"no answer in time": {func(stdout *lockedBuffer) aftermath {
			return hookWith(slow, stalled, stdout, &lockedBuffer{})
		}, outcomeFailedOpen},
	} {
		t.Run(name, func(t *testing.T) {
			home := telemetrytest.Begin(t, "guard", nil, nil)
			var stdout lockedBuffer
			after := given.after(&stdout)
			if !strings.Contains(string(stdout.snapshot()), "did NOT check") {
				t.Fatalf("answer %q", stdout.snapshot())
			}
			after.Span = telemetry.HandOver()
			after.nameCaller(os.Getppid())
			data, err := json.Marshal(after)
			if err != nil {
				t.Fatal(err)
			}
			telemetry.Finish(0) // the hook's own exit writes nothing
			if spans := telemetrytest.Spans(t, home); len(spans) != 0 {
				t.Fatalf("a span handed over was written by its process: %+v", spans)
			}

			telemetry.Reset()
			telemetry.Begin("guard", []string{recordWord})
			recordCall(strings.NewReader(string(data)))
			telemetry.Finish(0)
			spans := telemetrytest.Spans(t, home)
			if len(spans) != 1 {
				t.Fatalf("%d spans for one call: %+v", len(spans), spans)
			}
			span := spans[0]
			if span.Text(telemetry.AttrGuardOutcome) != outcomeFailedOpen || span.Text(telemetry.AttrErrorType) != given.errorType ||
				strings.Join(span.Texts(telemetry.AttrArgs), " ") != "jst guard" || len(span.Texts(telemetry.AttrCallerArgv)) == 0 {
				t.Fatalf("span %+v", span)
			}
			if given.errorType != "panic" {
				return
			}
			if len(span.Events) != 1 || span.Events[0].Name != telemetry.EventException ||
				!strings.Contains(span.Events[0].Text(telemetry.AttrExceptionStack), "panickingReader") {
				t.Fatalf("no exception with its stack: %+v", span.Events)
			}
		})
	}
}

// A recorder that never reads holds the hook for the bound, not for the recorder's life.
func TestARecorderThatDoesNotReadIsNotWaitedFor(t *testing.T) {
	folder := realFolder(t)
	keep := filepath.Join(folder, "keep") // its removal with the folder ends the recorder
	if err := os.WriteFile(keep, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(folder, "recorder")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nwhile [ -e '"+keep+"' ]; do sleep 0.05; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	after := aftermath{Judged: judged{Command: strings.Repeat("a", maxInputBytes)}}
	if err := startRecorder(program, after, 50*time.Millisecond); !os.IsTimeout(err) {
		t.Fatalf("a call no one reads: %v", err)
	}
}

// What a recorder cannot read whole it does not record: a hook that ran out of time wrote a part.
func TestAPartOfACallIsNotRecorded(t *testing.T) {
	home := telemetrytest.Begin(t, "guard", []string{recordWord}, nil)
	if code := recordCall(strings.NewReader(`{"AnswerMillis": 3, "Judged": {"Outcome": "allow`)); code != 0 {
		t.Fatalf("exit %d", code)
	}
	telemetry.Finish(0)
	if spans := telemetrytest.Spans(t, home); len(spans) != 0 {
		t.Fatalf("recorded %+v", spans)
	}
}
