package scopes

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/zima-oss/jackstay/internal/receipts"
)

// swiftRunner stands in for `swift test`: it appends its arguments to $SIDE/args and prints a
// passing SwiftPM run.
const swiftRunner = `printf '[%s]\n' "$*" >> "$SIDE/args"; cat "$SIDE/pkg-filtered-xctest.log"`

func focusWorld(t *testing.T) *world {
	section := map[string]any{"judge": "swift-test", "scopes": map[string]any{
		"x-swift": map[string]any{"run": argv("sh", "-c", swiftRunner, "swift"), "focus": argv("--filter", "{pattern}")},
		"x-plain": map[string]any{"run": argv("sh", "-c", swiftRunner, "swift")},
		"gate":    map[string]any{"deps": argv("x-swift")},
	}}
	world := newWorld(t, section, nil)
	world.commit()
	return world
}

func TestAFocusedRunPassesTheRunnersFilterAndIsNeverTheScopesPass(t *testing.T) {
	world := focusWorld(t)
	world.expectStatus(world.jst("x-swift", "--filter", "ParserTests", "--filter=Lexer.*/testEmpty"), 0)
	if got := world.lastArgs(); got != "[--filter ParserTests --filter Lexer.*/testEmpty]" {
		t.Fatalf("the runner was given %s", got)
	}
	world.expectLast("outcome=passed",
		"partial: a focused run (--filter ParserTests --filter 'Lexer.*/testEmpty'), not a pass of `x-swift`; next: jst test x-swift")
	focused := world.lastRecord(receipts.EventRun)
	if focused.Text("partial") != partialFocused || focused["narrowed"] != true || focused["stored"] != false ||
		focused.Text("not_stored_kind") != receipts.NotStoredPartial ||
		!slices.Equal(recordFiles(focused, "focus"), []string{"ParserTests", "Lexer.*/testEmpty"}) {
		t.Fatalf("the focused record: %v", focused)
	}
	if strings.Contains(world.stderr.String(), "receipt stored") {
		t.Fatal("a focused pass said it stored a receipt")
	}
	world.stderr.Reset()
	if status := world.tester().passed([]string{"--scope", "x-swift"}); status != 1 {
		t.Fatalf("jst test passed counted a focused run: %d", status)
	}

	// The plan shows the focused words; a whole run gets none of them and is the scope's pass.
	world.expectStatus(world.jst("plan", "x-swift", "--filter", "ParserTests"), 0)
	if !strings.Contains(world.stdout.String(), "--filter ParserTests") {
		t.Fatalf("the plan: %s", world.stdout.String())
	}
	world.expectStatus(world.jst("x-swift"), 0)
	if got := world.lastArgs(); got != "[]" {
		t.Fatalf("a whole run gave the runner %s", got)
	}
	if strings.Contains(world.lastLine(), "partial") || world.lastRecord(receipts.EventRun)["partial"] != nil {
		t.Fatalf("a whole run is partial: %s", world.lastLine())
	}
	world.stderr.Reset()
	if status := world.tester().passed([]string{"--scope", "x-swift"}); status != 0 {
		t.Fatalf("jst test passed did not count the whole run: %d", status)
	}
}

func TestAPatternIsGivenAsItIsWithoutPlaceholders(t *testing.T) {
	const junitRunner = `printf '[%s]\n' "$*" >> "$SIDE/args"
printf '<testsuite tests="1"><testcase classname="a" name="b"/></testsuite>' > "$1"`
	world := newWorld(t, map[string]any{"scopes": map[string]any{
		"x-unit": map[string]any{"judge": "junit", "report": "tests.xml", "run": argv("sh", "-c", junitRunner, "runner", "{report}"),
			"focus": argv("-t", "{pattern}")},
	}}, nil)
	world.commit()
	world.expectStatus(world.jst("x-unit", "--filter", "{report} works"), 0)
	if got := world.lastArgs(); !strings.HasSuffix(got, " -t {report} works]") || strings.Count(got, "tests.xml") != 1 {
		t.Fatalf("the runner was given %s", got)
	}
}

func TestFocusRefusals(t *testing.T) {
	world := focusWorld(t)
	for _, each := range []struct {
		args []string
		said string
	}{
		{[]string{"x-plain", "--filter", "A"}, "`x-plain` declares no `focus`"},
		{[]string{"gate", "--filter", "A"}, "--filter focuses one scope asked for by name, not `gate`"},
		{[]string{"x-swift", "--filter", "A", "--failed"}, "give one of them"},
		{[]string{"x-swift", "--filter", "A", "B"}, "--filter takes no test names or --base"},
		{[]string{"x-swift", "--filter="}, "an empty one names no test"},
		{[]string{"x-swift", "--filter"}, "unknown option --filter"},
		{[]string{"plan", "x-plain", "--filter", "A"}, "declares no `focus`"},
		{[]string{"uncovered", "--filter", "A"}, "usage: jst test uncovered"},
	} {
		world.expectStatus(world.jst(each.args...), statusRefused)
		world.expectSaid(each.said)
	}
	if _, err := os.Stat(world.at("args")); err == nil {
		t.Fatalf("a refused call ran the runner: %s", world.read("args"))
	}
}
