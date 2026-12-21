package scopes

import (
	"fmt"
	"strings"

	"github.com/zima-oss/jackstay/internal/judge"
)

// partialFocused is the run line's `partial` of a `jst test SCOPE --filter PATTERN` run.
const partialFocused = "focused"

// focusExample is the `focus` of a scope run by `swift test`, as the refusals show it.
const focusExample = `"focus": ["--filter", "{pattern}"]`

// focusRefusal is why --filter cannot go with the rest of the call, or nil. It focuses one scope
// asked for by name, with nothing else narrowing it.
func focusRefusal(name string, rest []string, chosen options) error {
	switch {
	case len(chosen.filters) == 0:
		return nil
	case chosen.failed:
		return refused("--filter and --failed each run part of a scope; give one of them")
	case name == "gate" || name == "changed" || name == "auto" || name == ciCommand || name == uncoveredCommand || name == prePRCommand:
		return refused("--filter focuses one scope asked for by name, not `" + name + "`")
	case len(rest) > 0 || chosen.base != "":
		return refused("--filter takes no test names or --base: the patterns are the names")
	}
	for _, pattern := range chosen.filters {
		if pattern == "" {
			return refused("--filter takes a pattern: an empty one names no test")
		}
	}
	return nil
}

// focusScopeRefusal is why a scope cannot be focused, or nil: it runs one command here and says,
// in `focus`, the words a pattern becomes.
func focusScopeRefusal(name string, entry map[string]any, system string) error {
	switch {
	case len(depsOf(entry)) > 0 || !runsOn(entry, system):
		return refused("--filter focuses a scope that runs one command here; `" + name + "` has deps, lists steps or does not run on " + system)
	case !has(entry, "focus"):
		return refused("`" + name + "` declares no `focus`, the words a --filter pattern becomes for its runner (for `swift test`, " +
			focusExample + ")")
	}
	return nil
}

// focusWords are the words the patterns add to a scope's: its `focus` once per pattern, {pattern}
// replaced by the pattern as given (a pattern for the runner, never escaped).
func focusWords(focus, patterns []string) []string {
	var words []string
	for _, pattern := range patterns {
		for _, word := range focus {
			words = append(words, replacePlaceholders(word, map[string]string{"pattern": pattern}))
		}
	}
	return words
}

// focusedWords is an outcome line that says it is a focused run and names the next step: the
// scope's whole run, the only one that counts for it.
func focusedWords(words, scope string, patterns []string) string {
	quoted := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		quoted = append(quoted, "--filter "+shellQuote(pattern))
	}
	note := fmt.Sprintf("partial: a focused run (%s), not a pass of `%s`; next: jst test %s", strings.Join(quoted, " "), scope, scope)
	if trimmed, closed := strings.CutSuffix(words, ")"); closed {
		return trimmed + "; " + note + ")"
	}
	return words + " (" + note + ")"
}

// focusProblems are what is wrong with a scope's `focus` (config takes it on a scope only, and a
// list of steps refuses it): words holding {pattern} and no other placeholder, for a scope whose
// words take no names.
func focusProblems(here, judgeName string, entry map[string]any) []string {
	focus, present := entry["focus"]
	if !present {
		return nil
	}
	words := textsOf(focus)
	var found []string
	if needsTestArguments(entry) {
		found = append(found, fmt.Sprintf("`%s.focus`: its words already need test names ({tests}, {test_args} or a selector)", here))
	}
	if judgeName == string(judge.GoJSON) {
		// go test runs a parent to look for its subtests: a pattern naming a missing subtest would
		// pass on the parent alone. The go-test selector checks the ID against what ran.
		found = append(found, fmt.Sprintf("`%s.focus` is not for judge `go-json`: a -run pattern that names no subtest still "+
			"runs and passes its parent; select one test with a scope that has `selector: \"go-test\"`", here))
	}
	pattern := false
	for _, token := range placeholdersOf(words) {
		if token == "pattern" {
			pattern = true
			continue
		}
		found = append(found, fmt.Sprintf("`%s.focus` holds {%s}: its one placeholder is {pattern}", here, token))
	}
	if !pattern {
		found = append(found, fmt.Sprintf("`%s.focus` holds no {pattern}, where the --filter pattern goes (%s)", here, focusExample))
	}
	return found
}

// focused says this run is the scope asked for, focused by --filter.
func (did *ran) focused() bool {
	return len(did.options.filters) > 0 && did.leaf.scope != "" && did.gate == ""
}
