package scopes

import (
	"strings"
	"testing"
)

// prePRSection is whereSection (CI on linux covers x-docs and x-go, x-ios runs only on darwin) with
// a check CI never covers and a benchmark that the gate lists and the project skips before a pull
// request. Its file is schema 6, where the selection rule names a path set (prePRPaths).
func prePRSection(skip bool) map[string]any {
	section := whereSection()
	section["selection"] = map[string]any{"order": argv("x-docs", "gate"), "rules": []any{map[string]any{"set": "docs", "scope": "x-docs"}}}
	section = with(section, "scopes", "x-lint", counting("x-lint", nil))
	section = with(section, "scopes", "x-bench", counting("x-bench", nil))
	section = with(section, "scopes", "gate", map[string]any{"deps": argv("x-docs", "x-go", "x-ios", "x-lint", "x-bench")})
	if skip {
		section["pre_pr"] = map[string]any{"skip": argv("x-bench")}
	}
	return section
}

// prePRPaths are the path sets prePRSection's selection names.
var prePRPaths = map[string]any{"paths": map[string]any{"sets": map[string]any{"docs": []any{"docs/**"}}}}

// On a Mac, with CI on Linux, `pre-pr` runs the darwin-only scope and the check CI covers on no
// system, never what Linux CI covers nor what the project skips, even when the gate lists it.
func TestPrePRRunsWhatCICoversOnNoSystemLessTheSkippedScopes(t *testing.T) {
	mac := newWorld(t, prePRSection(true), prePRPaths)
	mac.system = "darwin"
	mac.expectStatus(mac.jst(prePRCommand), 0)
	mac.expectLast("outcome=passed (pre-pr, ", "here: x-build=passed, x-ios=passed, x-lint=passed; ci: x-docs, x-go")
	mac.expectCounters("x-ios x-lint x-build x-docs x-go x-bench", 1, 1, 1, 0, 0, 0)
	if record := mac.lastRecord("gate"); record.Text("scope") != prePRCommand || record.Text("system") != "darwin" {
		t.Fatalf("the record: %v", record)
	}
	// `jst test list` names what it would run, deps included, in the run's order.
	mac.expectStatus(mac.jst("list"), 0)
	if listed := mac.stdout.String(); !strings.Contains(listed, "`jst test pre-pr` runs what CI covers on no system: x-build, x-ios, x-lint\n") {
		t.Fatalf("the list:\n%s", listed)
	}
}

// Without `test.pre_pr` nothing is skipped (the neutral default), and `uncovered` keeps its own
// meaning: what CI does not cover on this system, skip or not.
func TestPrePRWithoutSkipRunsTheBenchmarkAndUncoveredIgnoresTheSkip(t *testing.T) {
	mac := newWorld(t, prePRSection(false), prePRPaths)
	mac.system = "darwin"
	mac.expectStatus(mac.jst(prePRCommand), 0)
	mac.expectCounters("x-ios x-lint x-bench x-docs x-go", 1, 1, 1, 0, 0)

	skipping := newWorld(t, prePRSection(true), prePRPaths)
	skipping.system = "darwin"
	skipping.expectStatus(skipping.jst(uncoveredCommand), 0)
	skipping.expectLast("outcome=passed (uncovered, ", "x-bench=passed")
	skipping.expectCounters("x-docs x-go x-bench", 1, 1, 1)
}

// On Linux, where CI runs, `pre-pr` leaves the covered scopes to CI and runs the rest.
func TestPrePROnTheCISystemRunsOnlyWhatNoCICovers(t *testing.T) {
	linux := newWorld(t, prePRSection(true), prePRPaths)
	linux.system = "linux"
	linux.expectStatus(linux.jst(prePRCommand), 0)
	linux.expectLast("outcome=passed (pre-pr, ", "here: x-lint=passed; ci: x-docs, x-build, x-go; elsewhere: darwin: x-ios")
	linux.expectCounters("x-lint x-docs x-go x-ios x-bench", 1, 0, 0, 0, 0)
}

func TestPrePRTakesNoTestNamesOrBase(t *testing.T) {
	w := newWorld(t, prePRSection(true), prePRPaths)
	w.system = "darwin"
	w.expectStatus(w.jst(prePRCommand, "x-ios"), statusRefused)
	w.expectSaid("`jst test pre-pr` takes no test names or --base")
	w.expectStatus(w.jst(prePRCommand, "--base", "main"), statusRefused)
	w.expectStatus(w.jst(prePRCommand, "--failed"), statusRefused)
}

// `pre-pr` is the command's: no scope has the name, and a skip names declared scopes only.
func TestPrePRNamesAreChecked(t *testing.T) {
	reserved := with(whereSection(), "scopes", prePRCommand, counting("pre", nil))
	if found := joinProblems(Problems(reserved)); !strings.Contains(found, "`test.scopes.pre-pr`: a scope is one of") {
		t.Fatalf("a scope named pre-pr: %q", found)
	}
	unknown := prePRSection(false)
	unknown["pre_pr"] = map[string]any{"skip": argv("x-bench", "x-nope")}
	if found := joinProblems(Problems(unknown)); found != "`test.pre_pr.skip` names undeclared scope `x-nope`" {
		t.Fatalf("an undeclared skip: %q", found)
	}
}

// A skipped scope that a scope with `run` needs as a dep is refused at load: `pre-pr` would have to
// run it after all, or run the scope without it. Skipping both is fine, and so is a composite that
// lists a skipped scope.
func TestPrePRRefusesASkipThatARunnableScopeNeeds(t *testing.T) {
	section := prePRSection(false)
	section["pre_pr"] = map[string]any{"skip": argv("x-build")}
	want := "`test.pre_pr.skip` names `x-build`, which `x-go` needs to run: skip `x-go` too, or drop `x-build` from the skip; " +
		"`test.pre_pr.skip` names `x-build`, which `x-ios` needs to run: skip `x-ios` too, or drop `x-build` from the skip"
	if found := joinProblems(Problems(section)); found != want {
		t.Fatalf("a skip a runnable scope needs: %q", found)
	}
	mac := newWorld(t, section, prePRPaths)
	mac.system = "darwin"
	mac.expectStatus(mac.jst(prePRCommand), statusRefused)
	mac.expectSaid("which `x-ios` needs to run")
	mac.expectCounters("x-build x-ios x-lint", 0, 0, 0)

	section["pre_pr"] = map[string]any{"skip": argv("x-build", "x-go", "x-ios", "x-bench")}
	if found := Problems(section); len(found) != 0 {
		t.Fatalf("a closed skip: %q", found)
	}
}

// A step only a skipped scope reaches never runs under `pre-pr`: its own deps may be skipped. The
// same step reached from a scope that is not skipped is checked.
func TestPrePRChecksAStepOnlyWhenAScopeNotSkippedReachesIt(t *testing.T) {
	section := with(whereSection(), "steps", "bench", map[string]any{"run": counted("bench", "true"), "judge": "exit",
		"deps": argv("x-build")})
	section = with(section, "scopes", "x-bench", map[string]any{"steps": argv("bench")})
	section["pre_pr"] = map[string]any{"skip": argv("x-bench", "x-build", "x-go", "x-ios")}
	if found := Problems(section); len(found) != 0 {
		t.Fatalf("a step only a skipped scope reaches: %q", found)
	}
	section = with(section, "scopes", "x-perf", map[string]any{"steps": argv("bench")})
	want := "`test.pre_pr.skip` names `x-build`, which `bench` needs to run: skip the scopes that reach step `bench` too, or drop `x-build` from the skip"
	if found := joinProblems(Problems(section)); found != want {
		t.Fatalf("a step a scope not skipped reaches: %q", found)
	}
}
