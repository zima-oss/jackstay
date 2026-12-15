package judge

import (
	"encoding/xml"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
)

const (
	junitReportLimit   = 16 << 20
	junitCaseLimit     = 100000
	junitDepthLimit    = 32
	junitIdentityLimit = 4096
	junitDurationLimit = 512
	// junitFailedFileLimit bounds the failed files a run records for `jst test SCOPE --failed`.
	junitFailedFileLimit = 1000
)

// JUnitCaseDuration is a measured testcase from a completed JUnit report.
type JUnitCaseDuration struct {
	Suite   []string `json:"suite"`
	Class   string   `json:"class"`
	Test    string   `json:"test"`
	Seconds float64  `json:"seconds"`
}

type junitCounts struct {
	tests    int
	failures int
	errors   int
	skipped  int
	retried  int
	// repeatsWithSkip is how many identities repeat inside one suite with both a skipped and a
	// run occurrence.
	repeatsWithSkip int
}

type junitElement struct {
	name     string
	suite    string
	counts   junitCounts
	declared map[string]int
	status   string
	timing   *JUnitCaseDuration
	// flaky and rerun are a test case's Surefire rerun records: a failed attempt before a pass
	// (flakyFailure, flakyError), or a failed rerun of a case that failed (rerunFailure, rerunError).
	flaky bool
	rerun bool
	// identity is a test case's identity, for its occurrences once its result is known.
	identity string
	// file is a test case's file: its `file` attribute, else its `classname` ("" when it has neither).
	file string
	// reran is a suite holding rerun records: Surefire's totals then count only the last rerun.
	reran bool
}

type junitParser struct {
	stack            []*junitElement
	cases            map[string]struct{}
	total            junitCounts
	sawRoot          bool
	complete         bool
	withTimings      bool
	timings          []JUnitCaseDuration
	timingsTruncated bool
	// occurrences holds, for each identity of this report, the suite it belongs to and what its
	// occurrences there ended as.
	occurrences map[string]*junitOccurrences
	// failedFiles are the files of the failed or errored cases; failedUnnamed says some such case
	// named no file, or there were more than junitFailedFileLimit.
	failedFiles   map[string]struct{}
	failedUnnamed bool
}

// junitOccurrences is one identity's occurrences inside its one <testsuite> element.
type junitOccurrences struct {
	suite            *junitElement
	skipped, ran     bool
	repeatedWithSkip bool
}

// readJUnit decodes one bounded JUnit XML report. It only trusts a complete document whose
// suite summaries agree with its test cases. Diagnostics never contain report text.
func readJUnit(report io.Reader) Facts {
	return readJUnitCases(report, make(map[string]struct{}))
}

func readJUnitCases(report io.Reader, cases map[string]struct{}) Facts {
	facts, _, _ := readJUnitReport(report, cases, false)
	return facts
}

// readJUnitTimed returns validated case durations when the caller requests them.
func readJUnitTimed(report io.Reader, cases map[string]struct{}) (Facts, []JUnitCaseDuration, bool) {
	return readJUnitReport(report, cases, true)
}

func readJUnitReport(report io.Reader, cases map[string]struct{}, withTimings bool) (Facts, []JUnitCaseDuration, bool) {
	invalid := func(reason string) Facts {
		return Facts{Kind: JUnit, Counts: Counts{Counting: true}, Unjudged: []string{reason}}
	}
	limited := &io.LimitedReader{R: report, N: junitReportLimit + 1}
	decoder := xml.NewDecoder(limited)
	parser := junitParser{cases: cases, occurrences: make(map[string]*junitOccurrences), withTimings: withTimings,
		failedFiles: make(map[string]struct{})}
	for {
		token, err := decoder.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return invalid("the JUnit XML report is unreadable or incomplete"), nil, false
		}
		switch value := token.(type) {
		case xml.StartElement:
			if err := parser.start(value); err != nil {
				return invalid(err.Error()), nil, false
			}
		case xml.EndElement:
			if err := parser.end(value); err != nil {
				return invalid(err.Error()), nil, false
			}
		case xml.CharData:
			if len(parser.stack) == 0 && len(strings.TrimSpace(string(value))) != 0 {
				return invalid("the JUnit XML report has content outside its root"), nil, false
			}
			if len(parser.stack) > 0 {
				switch parser.stack[len(parser.stack)-1].name {
				case "testsuites", "testsuite", "testcase", "properties":
					if len(strings.TrimSpace(string(value))) != 0 {
						return invalid("the JUnit XML report has unexpected text"), nil, false
					}
				}
			}
		case xml.Directive:
			return invalid("the JUnit XML report contains a forbidden directive"), nil, false
		case xml.ProcInst:
			if parser.sawRoot || value.Target != "xml" {
				return invalid("the JUnit XML report contains a forbidden instruction"), nil, false
			}
		}
	}
	if limited.N == 0 {
		return invalid("the JUnit XML report exceeds the size limit"), nil, false
	}
	if !parser.sawRoot || !parser.complete || len(parser.stack) != 0 {
		return invalid("the JUnit XML report is incomplete"), nil, false
	}
	facts := Facts{Kind: JUnit, Counts: Counts{
		Counting: true, Counted: parser.total.tests - parser.total.skipped,
		Skipped: parser.total.skipped,
	}}
	if parser.total.failures+parser.total.errors > 0 {
		facts.Failure = "the JUnit XML report contains failed or errored test cases"
	}
	facts.Retried = parser.total.retried
	facts.Counts.RepeatsWithSkip = parser.total.repeatsWithSkip
	for file := range parser.failedFiles {
		facts.FailedFiles = append(facts.FailedFiles, file)
	}
	facts.FailedFilesUnnamed = parser.failedUnnamed
	return facts, parser.timings, parser.timingsTruncated
}

func (parser *junitParser) start(element xml.StartElement) error {
	if len(parser.stack) >= junitDepthLimit {
		return errors.New("the JUnit XML report exceeds the nesting limit")
	}
	name := element.Name.Local
	if element.Name.Space != "" {
		return errors.New("the JUnit XML report uses an unsupported namespace")
	}
	if len(parser.stack) == 0 {
		if parser.sawRoot || (name != "testsuites" && name != "testsuite") {
			return errors.New("the JUnit XML report has an unsupported root")
		}
		parser.sawRoot = true
	} else if !junitChildAllowed(parser.stack[len(parser.stack)-1].name, name) {
		return errors.New("the JUnit XML report has an unsupported element")
	}
	node := &junitElement{name: name}
	if name == "testsuites" || name == "testsuite" {
		declared, err := junitDeclaredCounts(element.Attr)
		if err != nil {
			return err
		}
		node.declared = declared
		if name == "testsuite" {
			for _, attribute := range element.Attr {
				if attribute.Name.Local == "name" {
					node.suite = attribute.Value
				}
			}
		}
	}
	if name == "testcase" {
		if parser.total.tests >= junitCaseLimit {
			return errors.New("the JUnit XML report exceeds the test case limit")
		}
		identity, err := parser.caseIdentity(element.Attr)
		if err != nil {
			return err
		}
		// A case's parent is always a <testsuite> (junitChildAllowed). Runners repeat a name inside
		// one suite (parameterised titles without placeholders, truncated values), so each repeat
		// there is another occurrence with its own outcome. The same identity in another suite
		// element is a merged or doubled report.
		suite := parser.stack[len(parser.stack)-1]
		occurrences := parser.occurrences[identity]
		if _, seen := parser.cases[identity]; seen && (occurrences == nil || occurrences.suite != suite) {
			return errors.New("the JUnit XML report repeats a test case across suites")
		}
		parser.cases[identity] = struct{}{}
		if occurrences == nil {
			parser.occurrences[identity] = &junitOccurrences{suite: suite}
		}
		node.identity = identity
		node.file = junitCaseFile(element.Attr)
		if parser.withTimings {
			var value string
			seen := false
			valid := true
			var class, test string
			for _, attribute := range element.Attr {
				switch attribute.Name.Local {
				case "classname":
					class = attribute.Value
				case "name":
					test = attribute.Value
				case "time":
					valid = valid && !seen
					seen = true
					value = attribute.Value
				}
			}
			if seen && valid {
				seconds, err := strconv.ParseFloat(value, 64)
				if err == nil && !math.IsNaN(seconds) && !math.IsInf(seconds, 0) && seconds >= 0 {
					var suites []string
					for _, parent := range parser.stack {
						if parent.name == "testsuite" {
							suites = append(suites, parent.suite)
						}
					}
					node.timing = &JUnitCaseDuration{Suite: suites, Class: class, Test: test, Seconds: seconds}
				}
			}
		}
	}
	if name == "failure" || name == "error" || name == "skipped" {
		parent := parser.stack[len(parser.stack)-1]
		if parent.status != "" {
			return errors.New("the JUnit XML report gives one test case conflicting results")
		}
		parent.status = name
	}
	if junitRerunRecord(name) {
		parent := parser.stack[len(parser.stack)-1]
		if strings.HasPrefix(name, "flaky") {
			parent.flaky = true
		} else {
			parent.rerun = true
		}
		for _, ancestor := range parser.stack {
			ancestor.reran = true
		}
	}
	parser.stack = append(parser.stack, node)
	return nil
}

func (parser *junitParser) end(element xml.EndElement) error {
	if len(parser.stack) == 0 || parser.stack[len(parser.stack)-1].name != element.Name.Local {
		return errors.New("the JUnit XML report has mismatched elements")
	}
	node := parser.stack[len(parser.stack)-1]
	parser.stack = parser.stack[:len(parser.stack)-1]
	if node.name == "testcase" {
		switch {
		case node.flaky && (node.rerun || node.status != ""):
			return errors.New("the JUnit XML report gives one test case conflicting results")
		case node.rerun && node.status != "failure" && node.status != "error":
			return errors.New("the JUnit XML report reruns a test case that did not fail")
		case node.flaky:
			parser.total.retried++
		}
		parser.total.tests++
		// A skipped occurrence beside a run one is how a TestNG retry analyzer writes a retried
		// attempt, and also how a parameterised test with a skipped row looks: it is counted as
		// written and reported, so that a retry is never silent.
		occurrences := parser.occurrences[node.identity]
		if node.status == "skipped" {
			occurrences.skipped = true
		} else {
			occurrences.ran = true
		}
		if occurrences.skipped && occurrences.ran && !occurrences.repeatedWithSkip {
			occurrences.repeatedWithSkip = true
			parser.total.repeatsWithSkip++
		}
		if node.timing != nil && node.status != "skipped" {
			if len(parser.timings) < junitDurationLimit {
				parser.timings = append(parser.timings, *node.timing)
			} else {
				parser.timingsTruncated = true
			}
		}
		if node.status == "failure" || node.status == "error" {
			parser.failedFile(node.file)
		}
		switch node.status {
		case "failure":
			parser.total.failures++
		case "error":
			parser.total.errors++
		case "skipped":
			parser.total.skipped++
		}
		for _, parent := range parser.stack {
			if parent.name == "testsuites" || parent.name == "testsuite" {
				parent.counts.tests++
				switch node.status {
				case "failure":
					parent.counts.failures++
				case "error":
					parent.counts.errors++
				case "skipped":
					parent.counts.skipped++
				}
			}
		}
	}
	// Surefire writes a rerun suite's totals from its last rerun alone, so they cannot be checked
	// against its cases; the cases themselves are still counted.
	if node.declared != nil && !node.reran {
		actual := map[string]int{
			"tests": node.counts.tests, "failures": node.counts.failures,
			"errors": node.counts.errors, "skipped": node.counts.skipped,
		}
		for name, expected := range node.declared {
			if actual[name] != expected {
				return errors.New("the JUnit XML report's suite totals disagree with its test cases")
			}
		}
	}
	if len(parser.stack) == 0 {
		parser.complete = true
	}
	return nil
}

// failedFile keeps the file of a failed case, within the limits.
func (parser *junitParser) failedFile(file string) {
	if _, seen := parser.failedFiles[file]; seen {
		return
	}
	if file == "" || len(file) > junitIdentityLimit || len(parser.failedFiles) >= junitFailedFileLimit {
		parser.failedUnnamed = true
		return
	}
	parser.failedFiles[file] = struct{}{}
}

// junitCaseFile is the file a test case names: its `file` attribute (jest-junit's addFileAttribute,
// pytest's xunit1 family), else its `classname` (vitest writes the file there).
func junitCaseFile(attributes []xml.Attr) string {
	var class string
	for _, attribute := range attributes {
		switch attribute.Name.Local {
		case "file":
			if attribute.Value != "" {
				return attribute.Value
			}
		case "classname":
			class = attribute.Value
		}
	}
	return class
}

func (parser *junitParser) caseIdentity(attributes []xml.Attr) (string, error) {
	var class, name string
	for _, attribute := range attributes {
		switch attribute.Name.Local {
		case "classname":
			class = attribute.Value
		case "name":
			name = attribute.Value
		}
	}
	if name == "" {
		return "", errors.New("the JUnit XML report has a test case without a name")
	}
	size := len(class) + len(name) + 1
	for _, node := range parser.stack {
		if node.name == "testsuite" {
			size += len(node.suite) + 1
		}
	}
	if size > junitIdentityLimit {
		return "", errors.New("the JUnit XML report has an oversized test identity")
	}
	var path strings.Builder
	path.Grow(size)
	for _, node := range parser.stack {
		if node.name == "testsuite" {
			path.WriteString(node.suite)
			path.WriteByte(0)
		}
	}
	path.WriteString(class)
	path.WriteByte(0)
	path.WriteString(name)
	return path.String(), nil
}

func junitChildAllowed(parent, child string) bool {
	switch parent {
	case "testsuites":
		return child == "testsuite"
	case "testsuite":
		return child == "testsuite" || child == "testcase" || child == "properties" ||
			child == "system-out" || child == "system-err"
	case "testcase":
		return child == "failure" || child == "error" || child == "skipped" || junitRerunRecord(child) ||
			child == "properties" || child == "system-out" || child == "system-err"
	case "flakyFailure", "flakyError", "rerunFailure", "rerunError":
		return child == "stackTrace" || child == "system-out" || child == "system-err"
	case "properties":
		return child == "property"
	default:
		return false
	}
}

// junitRerunRecord names Surefire's records of an attempt that failed and was run again
// (`surefire.rerunFailingTestsCount`).
func junitRerunRecord(name string) bool {
	return name == "flakyFailure" || name == "flakyError" || name == "rerunFailure" || name == "rerunError"
}

func junitDeclaredCounts(attributes []xml.Attr) (map[string]int, error) {
	declared := make(map[string]int)
	for _, attribute := range attributes {
		name := attribute.Name.Local
		if name != "tests" && name != "failures" && name != "errors" && name != "skipped" {
			continue
		}
		if _, duplicate := declared[name]; duplicate {
			return nil, errors.New("the JUnit XML report repeats a suite count")
		}
		value := attribute.Value
		if value == "" {
			return nil, errors.New("the JUnit XML report has an invalid suite count")
		}
		for _, digit := range value {
			if digit < '0' || digit > '9' {
				return nil, errors.New("the JUnit XML report has an invalid suite count")
			}
		}
		number, err := strconv.Atoi(value)
		if err != nil || number > junitCaseLimit {
			return nil, errors.New("the JUnit XML report has an invalid suite count")
		}
		declared[name] = number
	}
	return declared, nil
}
