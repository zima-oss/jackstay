package judge

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/testreport"
)

func TestJUnitReadsPytestCasesAndEmptySelection(t *testing.T) {
	cases := []struct {
		name, xml string
		count     int
		skipped   int
		outcome   Outcome
	}{
		{"pass and skip", `<?xml version="1.0" encoding="utf-8"?>
<testsuites><testsuite name="pytest" errors="0" failures="0" skipped="1" tests="2">
<testcase classname="test_sample" name="test_pass" time="0.000" />
<testcase classname="test_sample" name="test_skip" time="0.000">
<skipped type="pytest.skip" message="example">example</skipped></testcase>
</testsuite></testsuites>`, 1, 1, Passed},
		{"no tests collected", `<?xml version="1.0" encoding="utf-8"?>
<testsuites><testsuite name="pytest" errors="0" failures="0" skipped="0" tests="0" /></testsuites>`,
			0, 0, NothingRun},
		{"all skipped", `<testsuite name="pytest" tests="1" skipped="1">
<testcase classname="x" name="skip"><skipped /></testcase></testsuite>`, 0, 1, NothingRun},
		{"failure and setup error", `<testsuites tests="2" failures="1" errors="1">
<testsuite name="pytest" tests="2" failures="1" errors="1">
<testcase name="f"><failure message="assertion"/></testcase>
<testcase name="e"><error message="setup"/></testcase>
</testsuite></testsuites>`, 2, 0, Failed},
		{"nested suites", `<testsuite name="outer" tests="2" skipped="1">
<testsuite name="a" tests="1"><testcase classname="C" name="same"/></testsuite>
<testsuite name="b" tests="1" skipped="1"><testcase classname="C" name="same"><skipped/></testcase></testsuite>
</testsuite>`, 1, 1, Passed},
	}
	for _, sample := range cases {
		t.Run(sample.name, func(t *testing.T) {
			facts := readJUnit(strings.NewReader(sample.xml))
			if len(facts.Unjudged) != 0 || facts.Kind != JUnit ||
				!facts.Counts.Counting || facts.Counts.Counted != sample.count ||
				facts.Counts.Skipped != sample.skipped {
				t.Fatalf("facts %+v", facts)
			}
			verdict := Evaluate(facts, End{}, ScopePolicy)
			if verdict.Outcome != sample.outcome {
				t.Fatalf("verdict %+v", verdict)
			}
		})
	}
}

func TestJUnitRefusesAmbiguousOrIncompleteReports(t *testing.T) {
	invalid := map[string]string{
		"empty":            "",
		"truncated":        `<testsuites><testsuite name="a"><testcase name="x"/>`,
		"unsupported root": `<coverage><testcase name="x"/></coverage>`,
		"second root":      `<testsuite name="a"/><testsuite name="b"/>`,
		"doctype":          `<!DOCTYPE testsuite [<!ENTITY x "test">]><testsuite name="x"/>`,
		"entity":           `<testsuite name="x"><testcase name="&unknown;"/></testsuite>`,
		"count mismatch":   `<testsuite name="x" tests="2"><testcase name="a"/></testsuite>`,
		"invalid count":    `<testsuite name="x" tests="-1"/>`,
		"duplicate count":  `<testsuite tests="0" tests="0"/>`,
		"case in two suites": `<testsuites><testsuite name="x"><testcase name="a"/></testsuite>` +
			`<testsuite name="x"><testcase name="a"/></testsuite></testsuites>`,
		"conflicting outcome":   `<testsuite name="x"><testcase name="a"><failure/><skipped/></testcase></testsuite>`,
		"unknown case outcome":  `<testsuite name="x"><testcase name="a"><xfail/></testcase></testsuite>`,
		"missing case name":     `<testsuite name="x"><testcase/></testsuite>`,
		"unexpected case child": `<testsuite name="x"><testcase name="a"><testcase name="b"/></testcase></testsuite>`,
		"unexpected text":       `<testsuite name="x">surprise</testsuite>`,
		"namespaced root":       `<x:testsuite xmlns:x="urn:other"/>`,
		"processing instruction": `<?xml version="1.0"?>
<testsuite name="x"><?other processing?></testsuite>`,
	}
	for name, report := range invalid {
		t.Run(name, func(t *testing.T) {
			facts := readJUnit(strings.NewReader(report))
			if len(facts.Unjudged) == 0 || facts.Failure != "" ||
				facts.Counts.Counted != 0 ||
				Evaluate(facts, End{}, ScopePolicy).Outcome != Unjudged {
				t.Fatalf("invalid report accepted: %+v", facts)
			}
		})
	}
}

func TestJUnitBoundsSizeDepthAndNumberOfCases(t *testing.T) {
	deep := strings.Repeat("<testsuite>", junitDepthLimit+1) +
		strings.Repeat("</testsuite>", junitDepthLimit+1)
	overLimit := "<testsuite>" + strings.Repeat(" ", junitReportLimit) + "</testsuite>"
	var many strings.Builder
	many.WriteString("<testsuite>")
	for index := 0; index <= junitCaseLimit; index++ {
		many.WriteString(`<testcase name="case-`)
		many.WriteString(strconv.Itoa(index))
		many.WriteString(`"/>`)
	}
	many.WriteString("</testsuite>")
	for name, report := range map[string]string{
		"depth": deep, "bytes": overLimit, "cases": many.String(),
	} {
		t.Run(name, func(t *testing.T) {
			facts := readJUnit(strings.NewReader(report))
			if len(facts.Unjudged) == 0 || facts.Counts.Counted != 0 {
				t.Fatalf("limit not enforced: %+v", facts)
			}
		})
	}
}

type failingJUnitReader struct{}

func (failingJUnitReader) Read([]byte) (int, error) {
	return 0, errors.New("sensitive data from report path")
}

func TestJUnitDoesNotExposeReadDiagnostics(t *testing.T) {
	facts := readJUnit(failingJUnitReader{})
	if len(facts.Unjudged) == 0 || strings.Contains(facts.Unjudged[0], "sensitive") {
		t.Fatalf("read error leaked report diagnostics: %+v", facts)
	}
	if verdict := Evaluate(facts, End{Status: 1}, ScopePolicy); verdict.Outcome != Failed {
		t.Fatalf("process failure precedence changed: %+v", verdict)
	}
	if verdict := Evaluate(facts, End{Signal: "SIGTERM"}, ScopePolicy); verdict.Outcome != Stopped {
		t.Fatalf("stop precedence changed: %+v", verdict)
	}
}

var _ io.Reader = failingJUnitReader{}

func TestJUnitRejectsAnOversizedCaseIdentity(t *testing.T) {
	report := `<testsuite name="` + strings.Repeat("a", junitIdentityLimit) + `"><testcase name="case"/></testsuite>`
	facts := readJUnit(strings.NewReader(report))
	if len(facts.Unjudged) != 1 || !strings.Contains(facts.Unjudged[0], "oversized test identity") {
		t.Fatalf("facts = %+v", facts)
	}
}

func TestJUnitTimingsFromPytestAndNestedSuites(t *testing.T) {
	const report = `<?xml version="1.0" encoding="utf-8"?>
<testsuites><testsuite name="pytest" errors="0" failures="0" skipped="1" tests="2">
<testsuite name="module" tests="2" skipped="1">
<testcase classname="test_sample" name="test_pass" time="0.125" />
<testcase classname="test_sample" name="test_skip" time="1.000"><skipped/></testcase>
</testsuite></testsuite></testsuites>`
	facts, samples, truncated := readJUnitTimed(strings.NewReader(report), make(map[string]struct{}))
	if len(facts.Unjudged) != 0 || facts.Counts.Counted != 1 || facts.Counts.Skipped != 1 || truncated || len(samples) != 1 {
		t.Fatalf("facts=%+v, samples=%+v, truncated=%t", facts, samples, truncated)
	}
	sample := samples[0]
	if !slices.Equal(sample.Suite, []string{"pytest", "module"}) || sample.Class != "test_sample" ||
		sample.Test != "test_pass" || sample.Seconds != 0.125 {
		t.Fatalf("sample=%+v", sample)
	}
	legacy := readJUnit(strings.NewReader(report))
	if legacy.Counts != facts.Counts || legacy.Failure != facts.Failure || len(legacy.Unjudged) != 0 {
		t.Fatalf("legacy facts=%+v, timed facts=%+v", legacy, facts)
	}
}

func TestJUnitTimingsOmitMissingAndInvalidMeasurements(t *testing.T) {
	const report = `<testsuite tests="5">
<testcase name="missing"/><testcase name="negative" time="-1"/>
<testcase name="nan" time="NaN"/><testcase name="infinite" time="+Inf"/>
<testcase name="measured" time="0"/></testsuite>`
	facts, samples, truncated := readJUnitTimed(strings.NewReader(report), make(map[string]struct{}))
	if len(facts.Unjudged) != 0 || facts.Counts.Counted != 5 || truncated || len(samples) != 1 ||
		samples[0].Test != "measured" || samples[0].Seconds != 0 {
		t.Fatalf("facts=%+v, samples=%+v, truncated=%t", facts, samples, truncated)
	}
}

func TestJUnitTimingsBoundSamplesAndRejectPartialReport(t *testing.T) {
	var report strings.Builder
	report.WriteString(`<testsuite>`)
	for index := range junitDurationLimit + 1 {
		report.WriteString(`<testcase name="test-`)
		report.WriteString(strconv.Itoa(index))
		report.WriteString(`" time="0.5"/>`)
	}
	report.WriteString(`</testsuite>`)
	facts, samples, truncated := readJUnitTimed(strings.NewReader(report.String()), make(map[string]struct{}))
	if len(facts.Unjudged) != 0 || facts.Counts.Counted != junitDurationLimit+1 ||
		len(samples) != junitDurationLimit || !truncated {
		t.Fatalf("facts=%+v, samples=%d, truncated=%t", facts, len(samples), truncated)
	}
	facts, samples, truncated = readJUnitTimed(strings.NewReader(`<testsuite><testcase name="case" time="0.5"/>`), make(map[string]struct{}))
	if len(facts.Unjudged) != 1 || len(samples) != 0 || truncated {
		t.Fatalf("partial report: facts=%+v, samples=%+v, truncated=%t", facts, samples, truncated)
	}
}

func TestJUnitCountsNamesRepeatedInsideOneSuite(t *testing.T) {
	// Vitest writes `it.each` titles without placeholders, or with values cut to 40 characters,
	// under one name: each repeat is its own occurrence with its own outcome.
	const report = `<testsuites tests="5" failures="1" skipped="1">
<testsuite name="src/sum.test.ts" tests="5" failures="1" skipped="1">
<testcase classname="src/sum.test.ts" name="adds" time="0.25"/>
<testcase classname="src/sum.test.ts" name="adds" time="0.5"><failure message="expected 3"/></testcase>
<testcase classname="src/sum.test.ts" name="adds"><skipped/></testcase>
<testcase classname="src/sum.test.ts" name="subtracts" time="0.125"/>
<testcase classname="src/sum.test.ts" name="adds" time="1"/>
</testsuite></testsuites>`
	cases := make(map[string]struct{})
	facts, samples, truncated := readJUnitTimed(strings.NewReader(report), cases)
	if len(facts.Unjudged) != 0 || facts.Counts.Counted != 4 || facts.Counts.Skipped != 1 || facts.Failure == "" ||
		facts.Counts.RepeatsWithSkip != 1 {
		t.Fatalf("facts %+v", facts)
	}
	if verdict := Evaluate(facts, End{Status: 1}, ScopePolicy); verdict.Outcome != Failed {
		t.Fatalf("verdict %+v", verdict)
	}
	if len(cases) != 2 {
		t.Fatalf("identities %d, want 2", len(cases))
	}
	var tests []string
	for _, sample := range samples {
		tests = append(tests, sample.Test)
	}
	if truncated || !slices.Equal(tests, []string{"adds", "adds", "subtracts", "adds"}) {
		t.Fatalf("samples %+v, truncated=%t", samples, truncated)
	}
	passing := strings.ReplaceAll(strings.ReplaceAll(report, `<failure message="expected 3"/>`, ""), `failures="1"`, `failures="0"`)
	if verdict := Evaluate(readJUnit(strings.NewReader(passing)), End{}, ScopePolicy); verdict.Outcome != Passed || verdict.Counted != 4 {
		t.Fatalf("passing verdict %+v", verdict)
	}
}

func TestJUnitRefusesACaseRepeatedAcrossSuites(t *testing.T) {
	for name, report := range map[string]string{
		"sibling suites of one name": `<testsuites><testsuite name="s"><testcase classname="c" name="a"/><testcase classname="c" name="a"/></testsuite>` +
			`<testsuite name="s"><testcase classname="c" name="a"/></testsuite></testsuites>`,
		"a nested suite of the same path": `<testsuite name="s"><testsuite name="t"><testcase name="a"/></testsuite>` +
			`<testsuite name="t"><testcase name="a"/></testsuite></testsuite>`,
	} {
		t.Run(name, func(t *testing.T) {
			facts := readJUnit(strings.NewReader(report))
			if len(facts.Unjudged) != 1 || facts.Unjudged[0] != "the JUnit XML report repeats a test case across suites" ||
				facts.Counts.Counted != 0 || Evaluate(facts, End{}, ScopePolicy).Outcome != Unjudged {
				t.Fatalf("facts %+v", facts)
			}
		})
	}
}

func TestJUnitReportsCountRepeatsInsideASuiteButNotAcrossReports(t *testing.T) {
	const repeated = `<testsuite name="a.test.ts" tests="2"><testcase name="each"/><testcase name="each"/></testsuite>`
	const other = `<testsuite name="b.test.ts" tests="1"><testcase name="each"/></testsuite>`
	folder := t.TempDir()
	report, err := testreport.OpenReports(folder, []string{"one.xml", "two.xml"})
	if err != nil {
		t.Fatal(err)
	}
	defer report.Close()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reader, err := New(Options{Kind: JUnit, JUnitDurations: true})
	if err != nil {
		t.Fatal(err)
	}
	write("one.xml", repeated)
	write("two.xml", other)
	reader.ReadReport(report)
	if verdict := reader.Verdict(End{}); verdict.Outcome != Passed || verdict.Counted != 3 {
		t.Fatalf("repeats inside one suite: %+v", verdict)
	}
	if samples, truncated := reader.JUnitDurations(); len(samples) != 0 || truncated {
		t.Fatalf("untimed cases recorded samples: %+v", samples)
	}
	write("two.xml", repeated)
	reader.ReadReport(report)
	if verdict := reader.Verdict(End{}); verdict.Outcome != Unjudged || !strings.Contains(verdict.Why, "declared JUnit reports repeat a test case") {
		t.Fatalf("a repeat across reports: %+v", verdict)
	}
}

func TestJUnitNotesOnlyARepeatThatMixesSkippedAndRunOccurrences(t *testing.T) {
	for name, sample := range map[string]struct {
		report string
		want   int
	}{
		"no repeat": {`<testsuite tests="2" skipped="1"><testcase name="a"><skipped/></testcase><testcase name="b"/></testsuite>`, 0},
		"run twice": {`<testsuite tests="2"><testcase name="a"/><testcase name="a"/></testsuite>`, 0},
		"skipped twice": {`<testsuite tests="3" skipped="2"><testcase name="a"><skipped/></testcase>` +
			`<testcase name="a"><skipped/></testcase><testcase name="b"/></testsuite>`, 0},
		"a retry": {`<testsuite tests="2" skipped="1"><testcase name="a"><skipped/></testcase><testcase name="a"/></testsuite>`, 1},
		"two cases, one counted once": {`<testsuite tests="5" skipped="2"><testcase name="a"/><testcase name="a"><skipped/></testcase>` +
			`<testcase name="a"/><testcase name="b"><skipped/></testcase><testcase name="b"/></testsuite>`, 2},
	} {
		t.Run(name, func(t *testing.T) {
			facts := readJUnit(strings.NewReader(sample.report))
			verdict := Evaluate(facts, End{}, ScopePolicy)
			if len(facts.Unjudged) != 0 || verdict.Outcome != Passed || verdict.RepeatsWithSkip != sample.want {
				t.Fatalf("facts %+v, verdict %+v", facts, verdict)
			}
		})
	}
	if words := RepeatsWithSkipWords(2); words != "2 test case(s) repeat inside their suite with a skipped occurrence: "+
		"a retry looks the same, so the first attempt may have failed" {
		t.Fatalf("words %q", words)
	}
}

func TestJUnitNamesTheFilesOfFailedCases(t *testing.T) {
	const report = `<testsuites>
<testsuite name="src/a.test.ts" tests="2" failures="1"><testcase classname="src/a.test.ts" name="one"><failure/></testcase>
<testcase classname="src/a.test.ts" name="two"/></testsuite>
<testsuite name="b" tests="2" errors="1" skipped="1"><testcase classname="b.Suite" file="tests/b_test.py" name="three"><error/></testcase>
<testcase classname="src/c.test.ts" name="four"><skipped/></testcase></testsuite>
</testsuites>`
	facts := readJUnit(strings.NewReader(report))
	slices.Sort(facts.FailedFiles)
	if !slices.Equal(facts.FailedFiles, []string{"src/a.test.ts", "tests/b_test.py"}) || facts.FailedFilesUnnamed {
		t.Fatalf("failed files %v (unnamed %v)", facts.FailedFiles, facts.FailedFilesUnnamed)
	}
	unnamed := readJUnit(strings.NewReader(`<testsuite tests="1" failures="1"><testcase name="x"><failure/></testcase></testsuite>`))
	if len(unnamed.FailedFiles) != 0 || !unnamed.FailedFilesUnnamed {
		t.Fatalf("a failed case without a file: %v (unnamed %v)", unnamed.FailedFiles, unnamed.FailedFilesUnnamed)
	}
}
