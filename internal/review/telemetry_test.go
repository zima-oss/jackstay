package review

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/telemetry"
	"github.com/zima-oss/jackstay/internal/telemetry/telemetrytest"
)

// A task is the caller's text: a token-shaped one reaches no exported span of a round, neither as
// the task nor inside the store's folder.
func TestARoundsSpansMaskATokenShapedTask(t *testing.T) {
	const token = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	home := telemetrytest.Begin(t, "review", nil, nil)
	h := newHarness(t, Answer{Verdict: "approve", Summary: "clear"})
	if result := h.round.Run(context.Background(), Options{Task: token}); result.Status != ExitClear {
		t.Fatalf("the round: %+v", result)
	}
	telemetry.Finish(0)
	spans := telemetrytest.Spans(t, home)
	if len(telemetrytest.Named(spans, "review.attempt")) != 1 {
		t.Fatalf("no review.attempt span among %d", len(spans))
	}
	for _, span := range spans {
		for name, value := range span.Attributes {
			if strings.Contains(fmt.Sprint(value), token) {
				t.Errorf("%s keeps the token: %s=%v", span.Name, name, value)
			}
		}
	}
}
