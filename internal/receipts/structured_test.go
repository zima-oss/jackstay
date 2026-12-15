package receipts

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/testreport"
)

func TestDirectStructuredReportsRecordAndKeyTheEvidence(t *testing.T) {
	const settings = `{"jackstay_schema":3,"project":"demo","receipts":{"inputs":["src"],"toolchain":[],"env":[],"commands":[
		{"argv":["go","test","-json"],"judge":"go-json","reuse":true},
		{"argv":["pytest-wrapper"],"judge":"junit","report":"report.xml","empty_exit":5,"reuse":true}]}}`
	world := newWorld(t, settings)
	world.fake = &fakeRun{stdout: []string{`{"Action":"start","Package":"demo"}`, `{"Action":"run","Package":"demo","Test":"TestIt"}`,
		`{"Action":"pass","Package":"demo","Test":"TestIt"}`, `{"Action":"pass","Package":"demo"}`}}
	if status := world.test("--", "go", "test", "-json"); status != 0 {
		t.Fatalf("Go status %d: %s", status, world.stderr.String())
	}
	if record := world.lastRecord(EventRun); record.Text("judge") != "go-json" || record["evidence_count"] != 1.0 || record["stored"] != true {
		t.Fatalf("Go record %v", record)
	}
	world.fake = &fakeRun{}
	var reportPath string
	world.fake.during = func() {
		for _, pair := range world.fake.spec.Env {
			if path, found := strings.CutPrefix(pair, testreport.PathVariable+"="); found {
				reportPath = path
				break
			}
		}
		if err := os.WriteFile(reportPath, []byte(`<testsuite tests="1"><testcase name="case"/></testsuite>`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if status := world.test("--", "pytest-wrapper"); status != 0 {
		t.Fatalf("JUnit status %d: %s", status, world.stderr.String())
	}
	if record := world.lastRecord(EventRun); record.Text("judge") != "junit" || record["evidence_count"] != 1.0 || record["stored"] != true {
		t.Fatalf("JUnit record %v", record)
	}
	junitKey := world.lastRecord(EventRun).Text("key")
	if _, err := os.Stat(reportPath); !os.IsNotExist(err) {
		t.Fatalf("report path survived the attempt: %q (%v)", reportPath, err)
	}
	world.fake = &fakeRun{}
	if status := world.test("--", "pytest-wrapper"); status != 0 || world.fake.calls != 0 {
		t.Fatalf("structured receipt not reused: status %d, calls %d, %s", status, world.fake.calls, world.stderr.String())
	}
	// Simulate the same configuration under a previous decoder version. The file
	// remains readable under its own key, without satisfying the current command.
	store, err := OpenStore("demo", nil, world.clock)
	if err != nil {
		t.Fatal(err)
	}
	previous, why := store.Read(junitKey)
	if previous == nil {
		t.Fatal(why)
	}
	previous.Material.Rules.Adapter["version"] = 0
	material, err := json.Marshal(previous.Material)
	if err != nil {
		t.Fatal(err)
	}
	previous.Key = sha256Text(material)
	if previous.Key == junitKey {
		t.Fatal("the adapter version does not change the receipt key")
	}
	if _, err := store.Write(*previous); err != nil {
		t.Fatal(err)
	}
	if historical, why := store.Read(previous.Key); historical == nil || !historical.matchesMaterial() {
		t.Fatalf("older receipt is no longer readable: %s", why)
	}
	// A stale receipt misplaced in the current slot also fails the content check.
	previous.Key = junitKey
	if _, err := store.Write(*previous); err != nil {
		t.Fatal(err)
	}
	if status := world.test("--", "pytest-wrapper"); status != StatusUnjudged || world.fake.calls != 1 {
		t.Fatalf("older adapter was reused: status %d, calls %d, %s", status, world.fake.calls, world.stderr.String())
	}
	world.fake = &fakeRun{}
	world.repo.Write(map[string]string{"jackstay.json": strings.Replace(settings, "report.xml", "new.xml", 1)})
	if status := world.test("--", "pytest-wrapper"); status != StatusUnjudged || world.fake.calls != 1 {
		t.Fatalf("changed config reused stale evidence: status %d, calls %d, %s", status, world.fake.calls, world.stderr.String())
	}
}

func TestDirectStructuredRunPassedOnRetryIsNoPass(t *testing.T) {
	const settings = `{"jackstay_schema":3,"project":"demo","receipts":{"inputs":["src"],"toolchain":[],"env":[],"commands":[
		{"argv":["surefire-wrapper"],"judge":"junit","report":"report.xml","reuse":true}]}}`
	world := newWorld(t, settings)
	world.fake = &fakeRun{}
	world.fake.during = func() {
		for _, pair := range world.fake.spec.Env {
			if path, found := strings.CutPrefix(pair, testreport.PathVariable+"="); found {
				report := `<testsuite tests="0"><testcase name="case" classname="c"><flakyError/></testcase></testsuite>`
				if err := os.WriteFile(path, []byte(report), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if status := world.test("--", "surefire-wrapper"); status != StatusPassedOnRetry {
		t.Fatalf("status %d: %s", status, world.stderr.String())
	}
	record := world.lastRecord(EventRun)
	if record.Text("outcome") != OutcomePassedOnRetry || record["stored"] == true || !strings.Contains(world.stderr.String(), "1 test passed only on retry") {
		t.Fatalf("record %v: %s", record, world.stderr.String())
	}
	if !strings.Contains(world.stderr.String(), "machine load (1/5/15-minute averages, ") {
		t.Fatalf("a pass only on retry did not say the load: %s", world.stderr.String())
	}
	world.fake = &fakeRun{during: world.fake.during}
	if status := world.test("--", "surefire-wrapper"); status != StatusPassedOnRetry || world.fake.calls != 1 {
		t.Fatalf("a retried pass was reused: status %d, calls %d", status, world.fake.calls)
	}
}

func TestDirectStructuredRunSaysARepeatWithASkippedOccurrence(t *testing.T) {
	const settings = `{"jackstay_schema":3,"project":"demo","receipts":{"inputs":["src"],"toolchain":[],"env":[],"commands":[
		{"argv":["testng-wrapper"],"judge":"junit","report":"report.xml","reuse":true}]}}`
	world := newWorld(t, settings)
	world.fake = &fakeRun{}
	world.fake.during = func() {
		for _, pair := range world.fake.spec.Env {
			if path, found := strings.CutPrefix(pair, testreport.PathVariable+"="); found {
				report := `<testsuite tests="2" skipped="1"><testcase name="case" classname="c"><skipped/></testcase>` +
					`<testcase name="case" classname="c"/></testsuite>`
				if err := os.WriteFile(path, []byte(report), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if status := world.test("--", "testng-wrapper"); status != 0 {
		t.Fatalf("status %d: %s", status, world.stderr.String())
	}
	record := world.lastRecord(EventRun)
	if record.Text("outcome") != OutcomePassed || record["repeats_with_skip"] != 1.0 || record["stored"] != true ||
		!strings.Contains(world.stderr.String(), "1 test case(s) repeat inside their suite with a skipped occurrence: a retry looks the same") {
		t.Fatalf("record %v: %s", record, world.stderr.String())
	}
	store, err := OpenStore("demo", nil, world.clock)
	if err != nil {
		t.Fatal(err)
	}
	if receipt, why := store.Read(record.Text("key")); receipt == nil || receipt.RepeatsWithSkip != 1 {
		t.Fatalf("receipt %+v (%s)", receipt, why)
	}
	world.stderr.Reset()
	world.fake = &fakeRun{}
	if status := world.test("--", "testng-wrapper"); status != 0 || world.fake.calls != 0 ||
		!strings.Contains(world.stderr.String(), "note:    1 test case(s) repeat inside their suite with a skipped occurrence") {
		t.Fatalf("reuse: status %d, calls %d: %s", status, world.fake.calls, world.stderr.String())
	}
}

// A wrapper that runs `swift test` takes the swift-test judge, and the
// bundles of a filtered run (two at 0 tests, one with 2) count as a pass; a command with no runner
// in its words keeps the exit judge.
func TestDirectRunnerAfterAWrapperIsJudgedBySwiftTest(t *testing.T) {
	const settings = `{"jackstay_schema":3,"project":"demo","receipts":{"inputs":["src"],"toolchain":[],"env":[],"commands":[]}}`
	recorded, err := os.ReadFile("../../tests/fixtures/swift-test/pkg-three-bundles.log")
	if err != nil {
		t.Fatal(err)
	}
	swiftTesting, err := os.ReadFile("../../tests/fixtures/swift-test/pkg-swift-testing-two.log")
	if err != nil {
		t.Fatal(err)
	}
	world := newWorld(t, settings)
	world.fake = &fakeRun{stdout: strings.Split(strings.TrimRight(string(recorded), "\n"), "\n")}
	if status := world.test("--", "python3", "run-tests.py", "--lane", "heavy", "--", "swift", "test", "--filter", "^A"); status != 0 {
		t.Fatalf("status %d: %s", status, world.stderr.String())
	}
	if record := world.lastRecord(EventRun); record.Text("judge") != "swift-test" || record.Text("outcome") != OutcomePassed || record["evidence_count"] != 2.0 {
		t.Fatalf("record %v: %s", record, world.stderr.String())
	}
	world.fake = &fakeRun{stdout: strings.Split(strings.TrimRight(string(swiftTesting), "\n"), "\n")}
	if status := world.test("--", "swift", "test"); status != 0 {
		t.Fatalf("a Swift Testing package: status %d: %s", status, world.stderr.String())
	}
	if record := world.lastRecord(EventRun); record.Text("outcome") != OutcomePassed || record["evidence_count"] != 2.0 {
		t.Fatalf("a Swift Testing package: record %v", record)
	}
	world.fake = &fakeRun{stdout: strings.Split(strings.TrimRight(string(recorded), "\n"), "\n")}
	if status := world.test("--", "python3", "run-tests.py", "--", "make", "test"); status != 0 {
		t.Fatalf("status %d: %s", status, world.stderr.String())
	}
	if record := world.lastRecord(EventRun); record.Text("outcome") != OutcomeExited0 {
		t.Fatalf("a command with no runner was judged: %v", record)
	}
}

func TestRunnerKind(t *testing.T) {
	for name, tc := range map[string]struct {
		command []string
		want    string
	}{
		"at the start":       {[]string{"swift", "test"}, "swift-test"},
		"after a wrapper":    {[]string{"python3", "run.py", "--", "swift", "test", "--filter", "X"}, "swift-test"},
		"no runner":          {[]string{"python3", "run.py", "--", "make", "test"}, ""},
		"half a pair":        {[]string{"python3", "swift"}, ""},
		"swift without test": {[]string{"swift", "build"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := string(RunnerKind(tc.command)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// An inferred swift-test judge that cannot read the output (`--parallel` hides the lines a pass
// is proven by; `swift test list` runs no test) leaves the command as it was: `exited-0`, exit 0.
func TestInferredSwiftJudgeFallsBackToTheStatus(t *testing.T) {
	world := newWorld(t, `{"jackstay_schema":3,"project":"demo","receipts":{"inputs":["src"],"toolchain":[],"env":[],"commands":[]}}`)
	for name, tc := range map[string]struct {
		argv   []string
		output []string
	}{
		"parallel":  {[]string{"swift", "test", "--parallel"}, []string{"[1/2] Testing ATests.AT/testOne", "[2/2] Testing ATests.AT/testTwo"}},
		"test list": {[]string{"swift", "test", "list"}, []string{"ATests.AT/testOne", "ATests.AT/testTwo"}},
		"no tests":  {[]string{"swift", "test", "--filter", "X"}, []string{"Building for debugging..."}},
	} {
		t.Run(name, func(t *testing.T) {
			world.fake = &fakeRun{stdout: tc.output}
			if status := world.test(append([]string{"--"}, tc.argv...)...); status != 0 {
				t.Fatalf("status %d: %s", status, world.stderr.String())
			}
			if record := world.lastRecord(EventRun); record.Text("outcome") != OutcomeExited0 {
				t.Fatalf("record %v", record)
			}
		})
	}
}
