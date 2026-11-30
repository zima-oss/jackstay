package judge

import (
	"fmt"
	"strings"
	"testing"
)

// bundleOutput is SwiftPM's output for one test bundle under a filter: the bundle's cases (all
// passing, but the failing ones), its nested suite and its own aggregate. wrapped puts the bundle
// in a "Selected tests" block of its own (macOS), else the caller wraps all bundles in one (Linux).
func bundleOutput(name string, passing, failing, skipped int, wrapped bool) string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	if wrapped {
		add("Test Suite 'Selected tests' started at 2026-01-02 12:52:16.831.")
	}
	add("Test Suite '%s.xctest' started at 2026-01-02 12:52:16.832.", name)
	total := passing + failing + skipped
	if total > 0 {
		add("Test Suite 'Core%sTests' started at 2026-01-02 12:52:16.832.", name)
		for index := range passing {
			add("Test Case '-[%s.Core%sTests testPass%d]' started.", name, name, index)
			add("Test Case '-[%s.Core%sTests testPass%d]' passed (0.001 seconds).", name, name, index)
		}
		for index := range failing {
			add("Test Case '-[%s.Core%sTests testFail%d]' started.", name, name, index)
			add("/tmp/pkg/Tests/%s/Core.swift:9: error: -[%s.Core%sTests testFail%d] : XCTAssertEqual failed: (\"1\") is not equal to (\"2\")", name, name, name, index)
			add("Test Case '-[%s.Core%sTests testFail%d]' failed (0.002 seconds).", name, name, index)
		}
		for index := range skipped {
			add("Test Case '-[%s.Core%sTests testSkip%d]' started.", name, name, index)
			add("Test Case '-[%s.Core%sTests testSkip%d]' skipped (0.001 seconds).", name, name, index)
		}
		how := "passed"
		if failing > 0 {
			how = "failed"
		}
		add("Test Suite 'Core%sTests' %s at 2026-01-02 12:52:16.853.", name, how)
		add("\t Executed %s", aggregate(total, skipped, failing))
	}
	how := "passed"
	if failing > 0 {
		how = "failed"
	}
	add("Test Suite '%s.xctest' %s at 2026-01-02 12:52:16.854.", name, how)
	add("\t Executed %s", aggregate(total, skipped, failing))
	if wrapped {
		add("Test Suite 'Selected tests' %s at 2026-01-02 12:52:16.854.", how)
		add("\t Executed %s", aggregate(total, skipped, failing))
	}
	return strings.Join(out, "\n")
}

func aggregate(total, skipped, failures int) string {
	noun := "tests"
	if total == 1 {
		noun = "test"
	}
	skips := ""
	if skipped > 0 {
		skips = fmt.Sprintf("%d test%s skipped and ", skipped, map[bool]string{true: "", false: "s"}[skipped == 1])
	}
	return fmt.Sprintf("%d %s, with %s%d failure%s (%d unexpected) in 0.020 (0.021) seconds", total, noun, skips, failures, map[bool]string{true: "", false: "s"}[failures == 1], failures)
}

type bundleSpec struct {
	name                      string
	passing, failing, skipped int
}

// multiBundle is the output of a filtered run over several bundles. Linux wraps them all in one
// "Selected tests" block, whose final aggregate is the last one printed.
func multiBundle(wrapped bool, specs []bundleSpec) string {
	var parts []string
	total, skipped, failing := 0, 0, 0
	for _, spec := range specs {
		parts = append(parts, bundleOutput(spec.name, spec.passing, spec.failing, spec.skipped, wrapped))
		total += spec.passing + spec.failing + spec.skipped
		skipped += spec.skipped
		failing += spec.failing
	}
	text := strings.Join(parts, "\n")
	if wrapped {
		return text
	}
	how := "passed"
	if failing > 0 {
		how = "failed"
	}
	return "Test Suite 'Selected tests' started at 2026-01-02 12:52:16.831.\n" + text +
		"\nTest Suite 'Selected tests' " + how + " at 2026-01-02 12:52:16.900.\n\t Executed " + aggregate(total, skipped, failing)
}

func TestSeveralBundles(t *testing.T) {
	cases := []struct {
		name    string
		specs   []bundleSpec
		outcome Outcome
		detail  string
		failure string
	}{
		{"one bundle with tests, the rest at 0",
			[]bundleSpec{{"AppTests", 5, 0, 0}, {"LibTests", 0, 0, 0}, {"CoreTests", 0, 0, 0}, {"UITests", 0, 0, 0}},
			Passed, "counted=5 bundles=4/4 xctest=5 swift-testing=0 skipped=0", ""},
		{"tests in the first and the third bundle, skips counted apart",
			[]bundleSpec{{"AppTests", 4, 0, 1}, {"LibTests", 0, 0, 0}, {"CoreTests", 3, 0, 0}, {"UITests", 0, 0, 0}},
			Passed, "counted=7 bundles=4/4 xctest=7 swift-testing=0 skipped=1", ""},
		{"a failure in a middle bundle, the last at 0",
			[]bundleSpec{{"AppTests", 3, 0, 0}, {"LibTests", 2, 1, 0}, {"CoreTests", 0, 0, 0}},
			Failed, "counted=6 bundles=3/3 xctest=6 swift-testing=0 skipped=0", "LibTests"},
		{"every bundle at 0",
			[]bundleSpec{{"AppTests", 0, 0, 0}, {"LibTests", 0, 0, 0}, {"CoreTests", 0, 0, 0}},
			NothingRun, "counted=0 bundles=3/3 xctest=0 swift-testing=0 skipped=0", ""},
	}
	for _, tc := range cases {
		for _, wrapped := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/wrapped=%t", tc.name, wrapped), func(t *testing.T) {
				text := multiBundle(wrapped, tc.specs)
				verdict := judgeText(t, swift(), text, End{Status: map[bool]int{true: 1, false: 0}[tc.outcome == Failed]})
				if verdict.Outcome != tc.outcome || verdict.Detail() != tc.detail {
					t.Fatalf("got %s %s (%s), want %s %s\n%s", verdict.Outcome, verdict.Detail(), verdict.Why, tc.outcome, tc.detail, text)
				}
				if !strings.Contains(verdict.Failure, tc.failure) || (tc.failure == "") != (verdict.Failure == "") {
					t.Errorf("failure %q, want one with %q", verdict.Failure, tc.failure)
				}
			})
		}
	}
}

// A filtered run recorded from SwiftPM over three test bundles (two executed 0 tests, one 2).
func TestRecordedThreeBundles(t *testing.T) {
	verdict := judgeText(t, swift(), fixture(t, "pkg-three-bundles"), End{})
	if verdict.Outcome != Passed || verdict.Detail() != "counted=2 bundles=3/3 xctest=2 swift-testing=0 skipped=0" {
		t.Fatalf("got %s %s (%s)", verdict.Outcome, verdict.Detail(), verdict.Why)
	}
}

// With ExpectEither (a command nobody configured), a package that uses only Swift Testing, as
// recorded from SwiftPM, is counted; so is an XCTest-only run; a run with neither stays unjudged.
func TestExpectEither(t *testing.T) {
	either := Options{Kind: SwiftTest, ExpectEither: true}
	for name, tc := range map[string]struct {
		text    string
		outcome Outcome
		counted int
	}{
		"swift testing only": {fixture(t, "pkg-swift-testing-two"), Passed, 2},
		"xctest only":        {fixture(t, "pkg-three-bundles"), Passed, 2},
		"neither":            {"Building for debugging...", Unjudged, 0},
	} {
		t.Run(name, func(t *testing.T) {
			verdict := judgeText(t, either, tc.text, End{})
			if verdict.Outcome != tc.outcome || verdict.Counted != tc.counted {
				t.Fatalf("got %s counted=%d (%s), want %s counted=%d", verdict.Outcome, verdict.Counted, verdict.Why, tc.outcome, tc.counted)
			}
		})
	}
}
