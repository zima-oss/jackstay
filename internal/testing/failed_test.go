package scopes

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/receipts"
)

// fileRunner is a JUnit producer shaped like vitest: one case per file, classname the file. With
// no files it runs a.test.ts, b.test.ts and c.test.ts; a and b fail until $SIDE/fixed exists.
// Each run appends its file arguments to $SIDE/args.
const fileRunner = `report="$1"; shift
printf '[%s]\n' "$*" >> "$SIDE/args"
if [ $# -eq 0 ]; then set -- a.test.ts b.test.ts c.test.ts; fi
cases=""; failures=0
for file; do
	if [ "$file" != c.test.ts ] && [ ! -f "$SIDE/fixed" ]; then
		cases="$cases<testcase classname=\"$file\" name=\"works\"><failure/></testcase>"; failures=$((failures+1))
	else
		cases="$cases<testcase classname=\"$file\" name=\"works\"/>"
	fi
done
printf '<testsuite name="s" tests="%d" failures="%d">%s</testsuite>' $# $failures "$cases" > "$report"
[ $failures -eq 0 ]`

func failedWorld(t *testing.T) *world {
	section := map[string]any{"scopes": map[string]any{
		"x-unit":  map[string]any{"judge": "junit", "report": "tests.xml", "run": argv("sh", "-c", fileRunner, "runner", "{report}", "{files}")},
		"x-plain": map[string]any{"judge": "junit", "report": "tests.xml", "run": argv("sh", "-c", fileRunner, "runner", "{report}")},
		"gate":    map[string]any{"deps": argv("x-unit")},
	}}
	world := newWorld(t, section, nil)
	world.commit()
	return world
}

func (w *world) lastArgs() string {
	w.t.Helper()
	lines := strings.Split(w.read("args"), "\n")
	return lines[len(lines)-1]
}

func recordFiles(record receipts.Record, name string) []string {
	var files []string
	for _, file := range items(record[name]) {
		text, _ := file.(string)
		files = append(files, text)
	}
	return files
}

func TestFailedRerunsOnlyTheFailedFilesAndIsNeverTheScopesPass(t *testing.T) {
	world := failedWorld(t)
	world.expectStatus(world.jst("x-unit", "--failed"), statusRefused)
	world.expectSaid("no run of `x-unit` in this checkout is in the record")

	world.expectStatus(world.jst("x-unit"), 1)
	if got := world.lastArgs(); got != "[]" {
		t.Fatalf("a whole run gave the runner files: %s", got)
	}
	full := world.lastRecord(receipts.EventRun)
	if files := recordFiles(full, "failed_files"); !slices.Equal(files, []string{"a.test.ts", "b.test.ts"}) {
		t.Fatalf("failed files %v; record %v", files, full)
	}

	// Still failing: the rerun runs exactly the two files, and is recorded as partial.
	world.expectStatus(world.jst("x-unit", "--failed"), 1)
	if got := world.lastArgs(); got != "[a.test.ts b.test.ts]" {
		t.Fatalf("the rerun gave the runner %s", got)
	}
	world.expectSaid("rerunning 2 failed file(s) of run " + full.Text("run_id"))
	world.expectLast("outcome=failed", "partial: a rerun of 2 failed file(s), not a pass of `x-unit`; next: jst test x-unit")
	partial := world.lastRecord(receipts.EventRun)
	if partial.Text("partial") != partialFailedRerun || partial["narrowed"] != true || partial.Text("failed_from") != full.Text("run_id") ||
		!slices.Equal(recordFiles(partial, "files"), []string{"a.test.ts", "b.test.ts"}) {
		t.Fatalf("partial record %v", partial)
	}

	// The fix, committed on top: the set still holds, and the rerun passes, as a partial run.
	world.flag("fixed", true)
	world.repo.Write(map[string]string{"Sources/a.swift": "let a = 2\n"})
	world.commit()
	world.expectStatus(world.jst("x-unit", "--failed"), 0)
	world.expectSaid("(at " + short(full.Text("head")) + "; 1 commit(s) since)")
	world.expectLast("outcome=passed", "partial:", "next: jst test x-unit")
	passed := world.lastRecord(receipts.EventRun)
	if passed.Text("partial") != partialFailedRerun || passed["stored"] != false || passed.Text("not_stored_kind") != receipts.NotStoredPartial {
		t.Fatalf("a partial pass stored a receipt or was not marked: %v", passed)
	}
	if strings.Contains(world.stderr.String(), "receipt stored") {
		t.Fatal("a partial pass said it stored a receipt")
	}
	// Partial evidence is never the scope's pass.
	world.stderr.Reset()
	if status := world.tester().passed([]string{"--scope", "x-unit"}); status != 1 {
		t.Fatalf("jst test passed counted a partial rerun: %d", status)
	}

	// The last run passed: nothing to rerun.
	world.expectStatus(world.jst("x-unit", "--failed"), statusRefused)
	world.expectSaid("passed: there is nothing to rerun; run `jst test x-unit` for the scope's pass")
	world.expectStatus(world.jst("x-unit"), 0)
	world.expectLast("outcome=passed")
	if strings.Contains(world.lastLine(), "partial") {
		t.Fatalf("a whole run said partial: %s", world.lastLine())
	}
}

func TestFailedTakesTheSetFromAGateStep(t *testing.T) {
	world := failedWorld(t)
	world.expectStatus(world.jst("gate"), 1)
	if got := world.lastArgs(); got != "[]" {
		t.Fatalf("the gate gave its step files: %s", got)
	}
	world.expectStatus(world.jst("x-unit", "--failed"), 1)
	if got := world.lastArgs(); got != "[a.test.ts b.test.ts]" {
		t.Fatalf("the rerun gave the runner %s", got)
	}
}

func TestFailedRefusals(t *testing.T) {
	world := failedWorld(t)
	for _, each := range []struct {
		args []string
		said string
	}{
		{[]string{"gate", "--failed"}, "--failed does not rerun the gate"},
		{[]string{"x-plain", "--failed"}, "`x-plain` takes no files: --failed needs {files} in its words"},
		{[]string{"x-unit", "--failed", "a.test.ts"}, "--failed takes no test names or --base"},
		{[]string{"x-unit", "--failed", "--commit", "HEAD"}, "--failed reruns in the working tree, without --commit"},
		{[]string{"changed", "--failed"}, "--failed reruns one scope asked for by name, not `changed`"},
		{[]string{"ci", "--failed"}, "not `ci`"},
		{[]string{"plan", "x-unit", "--failed"}, "`jst test plan` takes no --failed"},
		{[]string{"uncovered", "--failed"}, "usage: jst test uncovered"},
	} {
		world.expectStatus(world.jst(each.args...), statusRefused)
		world.expectSaid(each.said)
	}

	// A run whose failure the report does not place in a case names no file to rerun.
	world.expectStatus(world.jst("x-unit"), 1)
	failed := world.lastRecord(receipts.EventRun)
	appendRecord := func(change func(map[string]any)) {
		t.Helper()
		record := map[string]any{}
		for name, value := range failed {
			record[name] = value
		}
		change(record)
		data, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		path, err := receipts.RunLogPath()
		if err != nil {
			t.Fatal(err)
		}
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600) // #nosec G304 -- the test's own run log
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = file.Close() }()
		if _, err := file.Write(append(data, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	for _, each := range []struct {
		change func(map[string]any)
		said   string
	}{
		{func(record map[string]any) { delete(record, "failed_files") }, "has no structured report that names its failed files"},
		{func(record map[string]any) { record["failed_files_unnamed"] = true }, "failed in a case whose report names no file"},
		{func(record map[string]any) { record["failed_files"] = []any{} }, "failed outside the test cases its report names"},
		{func(record map[string]any) { record["outcome"] = receipts.OutcomeUnjudged }, "ended unjudged, not failed"},
		{func(record map[string]any) { record["failed_files"] = []any{"--config=other.ts"} }, "names a failed file that is empty or starts with -"},
	} {
		appendRecord(each.change)
		world.expectStatus(world.jst("x-unit", "--failed"), statusRefused)
		world.expectSaid(each.said)
	}

	// A run on a commit outside HEAD's history: the set was measured on another tree.
	before := world.repo.Git("rev-parse", "HEAD")
	world.repo.Write(map[string]string{"Sources/a.swift": "let a = 3\n"})
	world.commit()
	world.expectStatus(world.jst("x-unit"), 1)
	world.repo.Git("reset", "-q", "--hard", strings.TrimSpace(before))
	world.expectStatus(world.jst("x-unit", "--failed"), statusRefused)
	world.expectSaid("was on a commit that is not in HEAD's history (another branch, a rebase or a reset)")
}

func TestFilesPlaceholderBelongsToAJUnitScopeAsAWordOfItsOwn(t *testing.T) {
	for _, each := range []struct {
		kind  string
		entry map[string]any
		said  string
	}{
		{"scopes", map[string]any{"judge": "exit", "run": argv("vitest", "run", "{files}")}, "needs judge `junit`"},
		{"scopes", map[string]any{"judge": "junit", "report": "r.xml", "run": argv("vitest", "--reporter=junit", "--outputFile={report}", "--only={files}")},
			"inside a word"},
		{"scopes", map[string]any{"judge": "junit", "report": "r.xml", "run": argv("{files}", "{report}")}, "in its program"},
		{"steps", map[string]any{"judge": "junit", "report": "r.xml", "run": argv("vitest", "{report}", "{files}")}, "only a scope's words take"},
	} {
		section := map[string]any{each.kind: map[string]any{"x-one": each.entry}}
		if each.kind == "steps" {
			section["scopes"] = map[string]any{"gate": map[string]any{"steps": argv("x-one")}}
		}
		problems := joinProblems(Problems(section))
		if !strings.Contains(problems, each.said) {
			t.Fatalf("%v: problems %q, want %q", each.entry, problems, each.said)
		}
	}
	section := map[string]any{"scopes": map[string]any{"x-one": map[string]any{"judge": "junit", "report": "r.xml",
		"run": argv("vitest", "run", "--outputFile={report}", "{files}")}}}
	if problems := Problems(section); len(problems) > 0 {
		t.Fatalf("a JUnit scope with {files} as a word: %v", problems)
	}
}
