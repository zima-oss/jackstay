package scopes

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/receipts"
)

// branchNamed finds the refs a word names that stand for the default branch: `origin/main`,
// `refs/heads/main`, `origin/HEAD`, a range such as `main...`, or the bare name; not a path such
// as `cmd/main` or `main.go`. Its group is the ref.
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
	return regexp.MustCompile(`(?:^|` + edge + `)((?:refs/remotes/)?origin/HEAD|(?:refs/remotes/origin/|origin/|refs/heads/)?(?:` +
		strings.Join(names, "|") + `))(?:\.\.|$|` + edge + `)`)
}

// sameRef is a ref in one spelling: `refs/remotes/origin/main` is `origin/main`, `refs/heads/main`
// is `main`, and `origin/HEAD` is the default branch's remote ref (`origin/` and defaultBranch).
func sameRef(ref, defaultBranch string) string {
	ref = strings.TrimPrefix(strings.TrimPrefix(ref, "refs/remotes/"), "refs/heads/")
	if ref == "origin/HEAD" {
		return "origin/" + defaultBranch
	}
	return ref
}

// DefaultBranchWarnings are the scopes and steps whose words name the default branch (by one of
// branches, the first the default) without {base}, while that ref does not feed their test cache
// key (their own `refs` or `merge_bases`, receipts.refs or receipts.merge_bases, or those of their
// receipts.commands entry): a stored pass of theirs could stand in for a run after the branch
// moved. A local branch and its remote ref are two refs. A step with `"cache": false` and a setup
// step never come from the cache and are not named.
func DefaultBranchWarnings(test, receiptsSection map[string]any, branches []string) []string {
	named := branchNamed(branches)
	if named == nil {
		return nil
	}
	defaultBranch := branches[0]
	var found []string
	for _, kind := range []string{"scopes", "steps"} {
		entries := objectOf(test[kind])
		for _, name := range sortedKeys(entries) {
			entry := objectOf(entries[name])
			words := textsOf(entry["run"])
			if len(words) == 0 || entry["cache"] == false || isSetup(entry) || slices.Contains(placeholdersOf(words), "base") {
				continue
			}
			command := receipts.CommandEntry(receiptsSection, words)
			keyed := map[string]bool{}
			for _, source := range []map[string]any{receiptsSection, command, entry} {
				for _, key := range []string{"refs", "merge_bases"} {
					for _, ref := range textsOf(source[key]) {
						keyed[sameRef(ref, defaultBranch)] = true
					}
				}
			}
			var unkeyed []string
			for _, word := range words {
				for _, match := range named.FindAllStringSubmatch(word, -1) {
					if ref := sameRef(match[1], defaultBranch); !keyed[ref] && !slices.Contains(unkeyed, ref) {
						unkeyed = append(unkeyed, ref)
					}
				}
			}
			if len(unkeyed) == 0 {
				continue
			}
			found = append(found, fmt.Sprintf("`test.%s.%s` reads the default branch (%s) without {base}, and that ref is not in its "+
				"cache key: a stored pass could be reused after the branch moves. Take {base}, name the ref in its `refs` and, for a "+
				"`...` diff, its `merge_bases` (such as [%q]), or set \"cache\": false", kind, name, joinComma(unkeyed), unkeyed[0]))
		}
	}
	return found
}
