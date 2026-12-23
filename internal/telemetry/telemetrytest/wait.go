package telemetrytest

import (
	"os"
	"testing"
	"time"

	"github.com/zima-oss/jackstay/internal/telemetry/journal"
)

// patience is how long WaitFor and Home wait for another process: far above any machine's time.
const patience = 2 * time.Minute

// WaitFor reads the spans of a name under home once there are count of them. A guard's span is
// written by a process of its own after the hook ended (docs/design/guard.md, section 7).
func WaitFor(t *testing.T, home, name string, count int) []journal.Span {
	t.Helper()
	for deadline := time.Now().Add(patience); ; time.Sleep(10 * time.Millisecond) {
		found := Named(Spans(t, home), name)
		if len(found) >= count {
			return found
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d spans named %q, not %d", len(found), name, count)
		}
	}
}

// Home is a jackstay home for processes that may still write to it when the test ends: its removal
// is tried again until they are done.
func Home(t *testing.T) string {
	t.Helper()
	home, err := os.MkdirTemp("", "jackstay-home-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for deadline := time.Now().Add(patience); os.RemoveAll(home) != nil && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
	})
	return home
}
