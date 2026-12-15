# Maven Surefire test reports

Your Maven tests count as a pass only when Surefire's JUnit XML reports prove it: jackstay requires
every report file you declare to be present and valid. Checked with Maven 3.9.11, Surefire 3.5.4
and TestNG 7.11.0.

## Judge one test class

First let jackstay choose where Surefire writes its reports, in the project's `pom.xml`:

```xml
<properties>
  <jackstay.reportsDirectory>${project.build.directory}/surefire-reports</jackstay.reportsDirectory>
</properties>
<build>
  <plugins>
    <plugin>
      <groupId>org.apache.maven.plugins</groupId>
      <artifactId>maven-surefire-plugin</artifactId>
      <version>3.5.4</version>
      <configuration>
        <reportsDirectory>${jackstay.reportsDirectory}</reportsDirectory>
      </configuration>
    </plugin>
  </plugins>
</build>
```

Then declare a scope for one test class in `jackstay.json`. A single selected class writes one
`TEST-<class>.xml` report:

```json
{
  "test": {
    "scopes": {
      "full": {
        "run": ["mvn", "-B", "-ntp", "-Djackstay.reportsDirectory={report_dir}",
                "-Dtest=FirstTest", "test"],
        "judge": "junit",
        "reports": ["TEST-example.FirstTest.xml"],
        "when": "before handing over"
      }
    }
  }
}
```

Use your own class and report name. `reports` takes exact file names, not globs, so each name must
be known before the run. `{report_dir}` gives Maven a fresh folder for each attempt. Run the scope
with `jst test full --no-reuse`.

## Judge two test classes

With this pinned TestNG provider, `-Dtest=FirstTest,SecondTest` aggregates both classes into one
`TEST-TestSuite.xml` report. To keep two class reports, invoke Maven once per selected class with
different `-Dsurefire.reportNameSuffix` values. A wrapper can receive the directory as its first
argument or through `JACKSTAY_TEST_REPORT_DIR`:

```sh
#!/bin/sh
set -eu
report_dir=$1
mvn -B -ntp -Djackstay.reportsDirectory="$report_dir" -Dtest=FirstTest \
  -Dsurefire.reportNameSuffix=first test
mvn -B -ntp -Djackstay.reportsDirectory="$report_dir" -Dtest=SecondTest \
  -Dsurefire.reportNameSuffix=second test
```

```json
"full": {
  "run": ["./scripts/run-two-test-classes.sh", "{report_dir}"],
  "judge": "junit",
  "reports": ["TEST-example.FirstTest-first.xml", "TEST-example.SecondTest-second.xml"]
}
```

This works for a fixed set of classes. A full suite whose classes change needs a way to declare every
report name before the run. jackstay's own producer test runs these two Maven calls and checks both
files.

Independently selected classes can also run as separate scopes; either way each declared file must
come from its intended selection.

## Empty and failed runs

In the pinned producer, a passed case and a skipped case produce a passing report; an all-skipped
class is `nothing-run`; a failed case produces XML and Maven exits 1. When a `-Dtest` selection
matches no class, Surefire normally fails. With `-Dsurefire.failIfNoSpecifiedTests=false`, it
exits 0 but writes no XML, so jackstay marks the missing declared report `unjudged`. Do not use
an empty selection as evidence of a completed test run.

## Tests that pass on retry

With `-Dsurefire.rerunFailingTestsCount=N`, Surefire runs a failed test again up to N times. The
pinned producer test checks this with JUnit 5 (JUnit Jupiter 5.13.4) and these results:

- A test that fails and then passes keeps one test case. Its failed attempts appear as
  `flakyFailure` or `flakyError` records. jackstay counts the case and judges the run
  `passed-on-retry` (exit 78).
- A test that fails every rerun keeps its `failure` or `error`, followed by `rerunFailure` or
  `rerunError` records. The run is `failed`.

`passed-on-retry` is not a clean pass. jackstay stores no receipt for it, and a gate whose step
ends `passed-on-retry` fails. The last `jst test:` line says how many tests passed only on retry.
The report directory is removed when the run ends, but jackstay keeps Maven's output
(`jst test last` names the file). Surefire prints each failed attempt there with its stack trace,
and its summary lists the attempts of each flaky test (`Run 1: …`). To keep the XML as well,
copy it out of `{report_dir}` in a wrapper. Fix the test, then run the scope again.

When a suite has rerun records, Surefire writes its `tests`, `failures`, `errors` and `skipped`
totals from the last rerun only. jackstay therefore does not compare that suite's totals with its
cases. It still counts every case and checks the results inside each one.

TestNG's `retryAnalyzer` works differently. The pinned producer test also covers a TestNG retry that
fails once and then passes. Surefire 3.5.4 writes both attempts under the same test case identity,
with the first attempt skipped. JUnit XML cannot tell that from a test name repeated inside one
suite, so jackstay counts each attempt as its own case: the run above is `passed`, with one case
counted and one skipped. The retry is not silent: jackstay says `1 test case repeats inside its
suite with a skipped occurrence: a retry (a TestNG retryAnalyzer) looks the same, so the first
attempt may have failed`, and the run record and the receipt hold `repeats_with_skip: 1`. Do not
use TestNG retries in a scope that requires a first-attempt pass.

## Not covered yet

Multi-module aggregation and other Surefire versions need their own producer proof and report
inventory. Each module needs declared report paths and a completion rule before it can be treated
as one test scope. The [Surefire plugin reference](https://maven.apache.org/surefire/maven-surefire-plugin/)
documents its report files and [test goal options](https://maven.apache.org/surefire/maven-surefire-plugin/test-mojo.html),
including `reportsDirectory` and no-test selection behavior.
