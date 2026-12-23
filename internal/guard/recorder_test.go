package guard

import (
	"bytes"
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
			home := telemetrytest.Begin(t, "guard", nil, nil)
			folder := filepath.Join(realFolder(t), "demo") // its name, when the file gives none
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			writeConfig(t, folder, given.before)
			input, err := json.Marshal(bashCall("deploy private-place", folder))
			if err != nil {
				t.Fatal(err)
			}
			after := hookWith(generousBudgets, bytes.NewReader(input), &lockedBuffer{}, &lockedBuffer{})
			after.Span = telemetry.HandOver()
			data, err := json.Marshal(after)
			if err != nil {
				t.Fatal(err)
			}
			if err := given.change(filepath.Join(folder, "jackstay.json")); err != nil {
				t.Fatal(err)
			}

			telemetry.Reset()
			telemetry.Begin("guard", []string{recordWord})
			recordCall(bytes.NewReader(data))
			spans := telemetrytest.Named(telemetrytest.Spans(t, home), "jst guard")
			if len(spans) != 1 {
				t.Fatalf("%d spans for one call", len(spans))
			}
			span := spans[0]
			if text := span.Text(telemetry.AttrGuardCommand); !strings.HasPrefix(text, "deploy") || strings.Contains(text, "private-place") {
				t.Fatalf("a skeleton project's command is kept as %q", text)
			}
			if span.ResourceText(telemetry.AttrProject) != "demo" {
				t.Fatalf("recorded for %q", span.ResourceText(telemetry.AttrProject))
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

// The recorder takes a mark's name, never a path: whatever it is given, it touches and removes
// nothing but marks of the project's guard-told folder.
func TestTheRecorderRemovesOnlyMarks(t *testing.T) {
	home := telemetrytest.Begin(t, "guard", []string{recordWord}, nil)
	long := time.Now().Add(-2 * toldKeep)
	old := func(parts ...string) string {
		t.Helper()
		place := filepath.Join(append([]string{home}, parts...)...)
		if err := os.MkdirAll(filepath.Dir(place), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(place, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(place, long, long); err != nil {
			t.Fatal(err)
		}
		return place
	}
	elsewhere := old("elsewhere", "document")
	stranger := old("demo", "guard-told", "document")
	expired := old("demo", "guard-told", strings.Repeat("a", 32))
	fresh := strings.Repeat("b", 32)
	for _, told := range []string{filepath.Join(home, "elsewhere", fresh), "../../elsewhere/" + fresh, fresh} {
		data, err := json.Marshal(aftermath{Project: "demo", Told: told})
		if err != nil {
			t.Fatal(err)
		}
		recordCall(strings.NewReader(string(data)))
	}
	for _, kept := range []string{elsewhere, stranger, filepath.Join(home, "demo", "guard-told", fresh)} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("not there: %v", err)
		}
	}
	for _, gone := range []string{expired, filepath.Join(home, "elsewhere", fresh)} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s is there: %v", gone, err)
		}
	}
}
