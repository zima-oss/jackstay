package scopes

import (
	"fmt"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/receipts"
)

// refsIn are the pieces of a word that may be refs: the word split at every character other than
// a letter, a digit, `_`, `.`, `/` and `-`, then at `..` (so `main...HEAD` gives `main` and `HEAD`,
// and `git diff main origin/main` gives both refs).
func refsIn(word string) []string {
	var found []string
	inRef := func(character rune) bool {
		return character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' ||
			strings.ContainsRune("_./-", character)
	}
	fields := strings.FieldsFunc(word, func(character rune) bool { return !inRef(character) })
	for _, field := range fields {
		for _, piece := range strings.Split(field, "..") {
			if piece = strings.Trim(piece, "."); piece != "" {
				found = append(found, piece)
			}
		}
	}
	return found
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
// branches, the first the default: `main`, `origin/main`, `origin/HEAD`, in any spelling, alone
// or in a range) without {base}, while that very ref does not feed their test cache key (their
// own `refs` or `merge_bases`, receipts.refs or receipts.merge_bases, or those of their
// receipts.commands entry): a stored pass of theirs could stand in for a run after the branch
// moved. A local branch and its remote ref are two refs. A step with `"cache": false` and a setup
// step never come from the cache and are not named.
func DefaultBranchWarnings(test, receiptsSection map[string]any, branches []string) []string {
	if len(branches) == 0 {
		return nil
	}
	defaultBranch := branches[0]
	defaults := map[string]bool{}
	for _, branch := range branches {
		defaults[branch], defaults["origin/"+branch] = true, true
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
				for _, piece := range refsIn(word) {
					if ref := sameRef(piece, defaultBranch); defaults[ref] && !keyed[ref] && !slices.Contains(unkeyed, ref) {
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
