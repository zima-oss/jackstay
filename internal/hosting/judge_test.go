package hosting

import (
	"slices"
	"strings"
	"testing"
)

func check(name string, state State) Check {
	return Check{Name: name, State: state, Commit: "head"}
}

func onMerge(name string, state State) Check {
	return Check{Name: name, State: state, Commit: "merge", OnTestMerge: true}
}

func required(names ...string) []RequiredCheck {
	var out []RequiredCheck
	for _, name := range names {
		out = append(out, RequiredCheck{Name: name})
	}
	return out
}

func TestRequiredChecksPassFailPendingAndMissing(t *testing.T) {
	judged := Judge([]Check{check("test", Pass), check("lint", Skipped)}, required("test", "lint"))
	if judged.Passed != 2 || len(judged.Pending) != 0 || len(judged.Failed) != 0 {
		t.Fatalf("passed and skipped: %+v", judged)
	}
	judged = Judge([]Check{check("test", Fail)}, required("test"))
	if len(judged.Failed) != 1 {
		t.Fatalf("a failed required check: %+v", judged)
	}
	judged = Judge([]Check{check("test", Cancelled)}, required("test"))
	if len(judged.Failed) != 1 {
		t.Fatalf("a cancelled required check stops: %+v", judged)
	}
	judged = Judge([]Check{check("test", Pending)}, required("test", "lint"))
	if !slices.Equal(judged.Pending, []string{"test", "lint (not registered yet)"}) {
		t.Fatalf("pending and missing: %+v", judged.Pending)
	}
}

// Section 4: a check that is not required is never waited for and never blocks (0.5.11 stopped
// on any failing check); its failure is reported.
func TestAFailingCheckThatIsNotRequiredNeverBlocks(t *testing.T) {
	judged := Judge([]Check{check("test", Pass), check("flaky", Fail), check("slow", Pending)},
		required("test"))
	if len(judged.Failed) != 0 || len(judged.Pending) != 0 || judged.Passed != 1 {
		t.Fatalf("an optional check counted: %+v", judged)
	}
	if len(judged.Reported) != 2 {
		t.Fatalf("optional failures are reported: %+v", judged.Reported)
	}
}

// Required checks are judged on the test merge once it has results, as the host judges them.
func TestRequiredChecksAreJudgedOnTheTestMergeOnceItHasResults(t *testing.T) {
	judged := Judge([]Check{check("test", Pass), onMerge("other", Pass)}, required("test"))
	if !judged.OnMerge || !slices.Equal(judged.Pending, []string{"test (not registered yet)"}) {
		t.Fatalf("the head's pass counted though the test merge has results: %+v", judged)
	}
	judged = Judge([]Check{check("test", Fail), onMerge("test", Pass)}, required("test"))
	if judged.Passed != 1 || len(judged.Failed) != 0 {
		t.Fatalf("judged on the head: %+v", judged)
	}
	judged = Judge([]Check{check("test", Pass)}, required("test"))
	if judged.OnMerge || judged.Passed != 1 {
		t.Fatalf("no test merge results: judged on the head: %+v", judged)
	}
}

func TestARequiredCheckNamingAnAppNeedsThatApp(t *testing.T) {
	wanted := []RequiredCheck{{Name: "test", App: 15368}}
	other := Check{Name: "test", App: 7, State: Pass}
	if judged := Judge([]Check{other}, wanted); len(judged.Pending) != 1 {
		t.Fatalf("another app's check satisfied it: %+v", judged)
	}
	right := Check{Name: "test", App: 15368, State: Pass}
	if judged := Judge([]Check{right}, wanted); judged.Passed != 1 {
		t.Fatalf("the app's check did not: %+v", judged)
	}
}

func TestWithNoGateEveryCheckIsWaitedForAndNoneBlocks(t *testing.T) {
	judged := Judge([]Check{check("a", Fail), check("b", Pending), check("c", Pass)}, nil)
	if len(judged.Failed) != 0 || !slices.Equal(judged.Pending, []string{"b"}) || len(judged.Reported) != 1 {
		t.Fatalf("%+v", judged)
	}
}

func TestRequiredChecksFromTheRulesAndTheBasesFile(t *testing.T) {
	rules := Rules{ChecksRead: true, Required: required("test")}
	got, gate := RequiredChecks(rules, []string{"docs", "test"})
	if gate != "" || len(got) != 2 || got[1].Name != "docs" {
		t.Fatalf("rules plus land.checks, no duplicate: %v %q", got, gate)
	}
	// Rules read and requiring none, checks empty: CI is not a gate.
	if got, gate := RequiredChecks(Rules{ChecksRead: true}, nil); got != nil || !strings.Contains(gate, "require no check") {
		t.Fatalf("rules requiring none: %v %q", got, gate)
	}
	// Rules unread: the listed checks are required, every other check is only reported.
	unread := Rules{Unread: "the plan does not include rulesets"}
	if got, gate := RequiredChecks(unread, []string{"test"}); gate != "" || len(got) != 1 {
		t.Fatalf("rules unread with checks: %v %q", got, gate)
	}
	if got, gate := RequiredChecks(unread, nil); got != nil || !strings.Contains(gate, "cannot be read (the plan") {
		t.Fatalf("rules unread without checks: %v %q", got, gate)
	}
}

// Rulesets and classic protection may require one name twice, once with an app and once without:
// each requirement is judged on every row that satisfies it.
func TestOverlappingRequirementsOfOneNameAreEachSatisfied(t *testing.T) {
	wanted := []RequiredCheck{{Name: "test"}, {Name: "test", App: 15368}}
	passed := Check{Name: "test", App: 15368, State: Pass}
	if judged := Judge([]Check{passed}, wanted); judged.Passed != 2 || len(judged.Pending) != 0 {
		t.Fatalf("the app's pass satisfies both: %+v", judged)
	}
	other := Check{Name: "test", App: 7, State: Pass}
	if judged := Judge([]Check{other}, wanted); judged.Passed != 1 || len(judged.Pending) != 1 {
		t.Fatalf("another app's pass satisfies only the unrestricted one: %+v", judged)
	}
}
