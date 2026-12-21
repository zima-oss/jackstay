package config

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// pathSetName is the syntax of a name in `paths.sets` (schema 6).
var pathSetName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// homePrefix begins a path-set glob anchored at the home folder rather than the project's top.
const homePrefix = "~/"

// PathSet is one named set of `paths.sets`: its name and its globs, in the order written.
type PathSet struct {
	Name  string
	Globs []string
}

// HasHomeGlob says whether a glob of the set begins `~/` (anchored at the home folder).
func (set PathSet) HasHomeGlob() bool {
	for _, glob := range set.Globs {
		if strings.HasPrefix(glob, homePrefix) {
			return true
		}
	}
	return false
}

// Matches says whether a path written from the project's top matches a glob of the set, in any case
// (PathMatchesAnyCase). A `~/` glob never matches such a path.
func (set PathSet) Matches(file string) bool {
	for _, glob := range set.Globs {
		if !strings.HasPrefix(glob, homePrefix) && PathMatchesAnyCase(glob, file) {
			return true
		}
	}
	return false
}

// PathSets are the named path sets of `paths.sets`, by name; a set that cannot be used is left out.
func (config Config) PathSets() map[string]PathSet {
	found := map[string]PathSet{}
	sets := objectOf(objectOf(config["paths"])["sets"])
	for _, name := range sortedKeys(sets) {
		if len(pathSetProblems(name, sets[name])) == 0 {
			found[name] = PathSet{Name: name, Globs: textsAt(sets, name)}
		}
	}
	return found
}

// pathSetsProblems are what is wrong with `paths.sets`: a name outside the syntax, an empty list, or
// a glob that is neither relative to the project's top nor begins `~/`, or that the shared matcher
// cannot use.
func pathSetsProblems(paths map[string]any) []string {
	var found []string
	sets := objectOf(paths["sets"])
	for _, name := range sortedKeys(sets) {
		found = append(found, pathSetProblems(name, sets[name])...)
	}
	return found
}

func pathSetProblems(name string, raw any) []string {
	var found []string
	if !pathSetName.MatchString(name) {
		found = append(found, fmt.Sprintf("`paths.sets` name %q must be lowercase letters, digits and `-`, beginning with a letter", name))
	}
	globs := items(raw)
	if len(globs) == 0 {
		found = append(found, fmt.Sprintf("`paths.sets.%s` lists no glob", name))
	}
	for index, rawGlob := range globs {
		glob, _ := rawGlob.(string)
		if problem := PathGlobProblem(strings.TrimPrefix(glob, homePrefix)); problem != "" {
			found = append(found, fmt.Sprintf("`paths.sets.%s[%d]` (%q): %s", name, index, glob, problem))
		}
	}
	return found
}

// setNamesProblems are what is wrong with a list of path-set names at key (`land.alone`): a name no
// set has, listing the known ones, and a set holding a `~/` glob, which no repository diff matches.
func setNamesProblems(key string, names []any, paths map[string]any) []string {
	var found []string
	sets := objectOf(paths["sets"])
	for index, raw := range names {
		name, _ := raw.(string)
		globs, known := sets[name]
		switch {
		case !known:
			names := "none"
			if len(sets) > 0 {
				names = "`" + strings.Join(sortedKeys(sets), "`, `") + "`"
			}
			found = append(found, fmt.Sprintf("`%s[%d]` (%q) names no set of `paths.sets` (the sets: %s)", key, index, name, names))
		case len(pathSetProblems(name, globs)) > 0:
			found = append(found, fmt.Sprintf("`%s[%d]` (%q) names a set that cannot be used: see `paths.sets.%s`", key, index, name, name))
		case PathSet{Globs: textsAt(sets, name)}.HasHomeGlob():
			found = append(found, fmt.Sprintf("`%s[%d]` (%q) names a set with a `~/` glob, and `%s` judges the repository's paths: "+
				"keep home globs out of that set", key, index, name, key))
		}
	}
	return found
}

// PathMatchesAnyCase is PathMatches, or PathMatches of both in lower case: for a rule that must
// judge more, never less, on a file system that folds case (`.GitHub/x` is `.github/x` there).
// What PathMatches matches it matches.
func PathMatchesAnyCase(pattern, file string) bool {
	return PathMatches(pattern, file) || PathMatches(strings.ToLower(pattern), strings.ToLower(file))
}

// PathMatches matches a path against a glob, both written with `/`: `**` is zero or more whole path
// segments; other wildcards stay within one segment (path.Match), so docs/* does not cover
// docs/nested/file. The one matcher of path globs: test selection, `land.human_paths`, path sets
// and the guard's path exceptions. Memoised, so several `**` stay linear in the path's length.
func PathMatches(pattern, file string) bool {
	parts := strings.Split(pattern, "/")
	pathParts := strings.Split(file, "/")
	type position struct {
		patternIndex int
		pathIndex    int
	}
	results := make(map[position]bool)
	var match func(int, int) bool
	match = func(patternIndex, pathIndex int) bool {
		current := position{patternIndex, pathIndex}
		if result, found := results[current]; found {
			return result
		}
		var matched bool
		if patternIndex == len(parts) {
			matched = pathIndex == len(pathParts)
		} else if parts[patternIndex] == "**" {
			matched = match(patternIndex+1, pathIndex) || pathIndex < len(pathParts) && match(patternIndex, pathIndex+1)
		} else if pathIndex < len(pathParts) {
			segmentMatches, _ := path.Match(parts[patternIndex], pathParts[pathIndex])
			matched = segmentMatches && match(patternIndex+1, pathIndex+1)
		}
		results[current] = matched
		return matched
	}
	return match(0, 0)
}
