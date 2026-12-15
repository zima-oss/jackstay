package scopes

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/receipts"
)

// branchNamed is a word that names one of the default branch's names as a ref: `origin/main`,
// `refs/heads/main`, `origin/HEAD`, a range such as `main...` or the bare name; not a path such
// as `cmd/main` or `main.go`.
func branchNamed(branches []string) *regexp.Regexp {
	var names []string
	for _, branch := range branches {
		if branch != "" {
			names = append(names, regexp.QuoteMeta(branch))
		}
	}
	if len(names) == 0 {
		return nil
	}
	const edge = `[^A-Za-z0-9_./-]`
	return regexp.MustCompile(`(?:^|` + edge + `)(?:(?:refs/remotes/)?origin/HEAD|(?:refs/remotes/origin/|origin/|refs/heads/)?(?:` +
		strings.Join(names, "|") + `))(?:\.\.|$|` + edge + `)`)
}

// DefaultBranchWarnings are the scopes and steps whose words name the default branch (by one of
// branches) without {base}, while no ref naming it feeds their test cache key (their own `refs`,
// receipts.refs or receipts.merge_bases, or those of their receipts.commands entry): a stored pass
// of theirs could stand in for a run after the branch moved. A step with `"cache": false` and a
// setup step never come from the cache and are not named.
func DefaultBranchWarnings(test, receiptsSection map[string]any, branches []string) []string {
	named := branchNamed(branches)
	if named == nil {
		return nil
	}
	everyKey := append(textsOf(receiptsSection["refs"]), textsOf(receiptsSection["merge_bases"])...)
	if slices.ContainsFunc(everyKey, named.MatchString) {
		return nil
	}
	var found []string
	for _, kind := range []string{"scopes", "steps"} {
		entries := objectOf(test[kind])
		for _, name := range sortedKeys(entries) {
			entry := objectOf(entries[name])
			words := textsOf(entry["run"])
			if len(words) == 0 || entry["cache"] == false || isSetup(entry) || slices.Contains(placeholdersOf(words), "base") {
				continue
			}
			index := slices.IndexFunc(words, named.MatchString)
			if index < 0 {
				continue
			}
			command := receipts.CommandEntry(receiptsSection, words)
			keyed := append(textsOf(entry["refs"]), textsOf(command["refs"])...)
			if slices.ContainsFunc(append(keyed, textsOf(command["merge_bases"])...), named.MatchString) {
				continue
			}
			found = append(found, fmt.Sprintf("`test.%s.%s` reads the default branch (%q) without {base}, and no ref of it is in its "+
				"cache key: a stored pass could be reused after the branch moves. Take {base}, name the ref in its `refs` "+
				"(such as [\"origin/%s\"]), or set \"cache\": false", kind, name, words[index], branches[0]))
		}
	}
	return found
}
