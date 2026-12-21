package config

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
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

// setNamesProblems are what is wrong with a list of path-set names at key, a key that judges the
// repository's diffs (`land.alone`, `land.human_paths`, `test.checks`): see setNameProblem.
func setNamesProblems(key string, names []any, paths map[string]any) []string {
	var found []string
	for index, raw := range names {
		name, _ := raw.(string)
		if problem := setNameProblem(fmt.Sprintf("%s[%d]", key, index), key, name, paths); problem != "" {
			found = append(found, problem)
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

// setNameProblem says what is wrong with one path-set name at where, or "": a name no set has,
// listing the known ones, a set that cannot be used, and, when consumer names a key that judges the
// repository's diffs, a set holding a `~/` glob, which no repository diff matches. The guard's path
// exceptions take home globs, and pass consumer "".
func setNameProblem(where, consumer, name string, paths map[string]any) string {
	sets := objectOf(paths["sets"])
	globs, known := sets[name]
	switch {
	case !known:
		names := "none"
		if len(sets) > 0 {
			names = "`" + strings.Join(sortedKeys(sets), "`, `") + "`"
		}
		return fmt.Sprintf("`%s` (%q) names no set of `paths.sets` (the sets: %s)", where, name, names)
	case len(pathSetProblems(name, globs)) > 0:
		return fmt.Sprintf("`%s` (%q) names a set that cannot be used: see `paths.sets.%s`", where, name, name)
	case consumer != "" && PathSet{Globs: textsAt(sets, name)}.HasHomeGlob():
		return fmt.Sprintf("`%s` (%q) names a set with a `~/` glob, and `%s` judges the repository's paths: "+
			"keep home globs out of that set", where, name, consumer)
	}
	return ""
}

// NamesPathSets says the file is schema 6 or later, where `test.selection.rules[].set`,
// `land.human_paths` and `guard.rules.<id>.paths` name path sets; below 6 they hold globs.
func NamesPathSets(config Config) bool {
	schema, _ := numberOf(config["jackstay_schema"])
	return isInt(config["jackstay_schema"]) && schema >= 6
}

// setConsumers are the sections of a schema-6 file that name path sets: `test` (a selection rule's
// `set`, `checks`), `land` (`human_paths`, `alone`) and `guard` (a rule's `paths`).
func setConsumers(config Config) []string {
	if !NamesPathSets(config) {
		return nil
	}
	var found []string
	test := objectOf(config["test"])
	if slices.ContainsFunc(items(objectOf(test["selection"])["rules"]), func(rule any) bool { return has(objectOf(rule), "set") }) ||
		len(objectOf(test["checks"])) > 0 {
		found = append(found, "test")
	}
	land := objectOf(config["land"])
	if len(items(land["human_paths"])) > 0 || len(items(land["alone"])) > 0 {
		found = append(found, "land")
	}
	rules := objectOf(objectOf(config["guard"])["rules"])
	for _, id := range sortedKeys(rules) {
		if len(items(objectOf(rules[id])["paths"])) > 0 {
			found = append(found, "guard")
			break
		}
	}
	return found
}

// globsOfSets are the globs of the named sets, in the order named, each once.
func (config Config) globsOfSets(names []string) []string {
	sets := config.PathSets()
	globs := []string{}
	for _, name := range names {
		for _, glob := range sets[name].Globs {
			if !slices.Contains(globs, glob) {
				globs = append(globs, glob)
			}
		}
	}
	return globs
}

// SelectionRule is one rule of `test.selection`: what it is reported by (its set's name in schema
// 6, its glob below), the globs it matches with, and the scope it selects.
type SelectionRule struct {
	Name  string
	Globs []string
	Scope string
}

// Matches says whether a path written from the project's top matches a glob of the rule.
func (rule SelectionRule) Matches(file string) bool {
	return slices.ContainsFunc(rule.Globs, func(glob string) bool { return PathMatches(glob, file) })
}

// SelectionRules are the rules of `test.selection`, in their order: in schema 6 each names a path
// set (`{"set": NAME, "scope": S}`); below 6 each holds a glob (`{"glob": G, "scope": S}`).
func (config Config) SelectionRules() []SelectionRule {
	selection := objectOf(objectOf(config["test"])["selection"])
	var rules []SelectionRule
	for _, raw := range items(selection["rules"]) {
		rule := objectOf(raw)
		scope := stringAt(rule, "scope")
		if NamesPathSets(config) {
			name := stringAt(rule, "set")
			rules = append(rules, SelectionRule{Name: name, Globs: config.globsOfSets([]string{name}), Scope: scope})
			continue
		}
		glob := stringAt(rule, "glob")
		rules = append(rules, SelectionRule{Name: glob, Globs: []string{glob}, Scope: scope})
	}
	return rules
}

// selectionSetProblems are what is wrong with the rules of `test.selection` in schema 6: each
// names a known path set by `set`, free of `~/` globs; schema 5's `glob` is refused, naming `set`.
func selectionSetProblems(config Config) []string {
	if !NamesPathSets(config) {
		return nil
	}
	var found []string
	for index, raw := range items(objectOf(objectOf(config["test"])["selection"])["rules"]) {
		rule := objectOf(raw)
		where := fmt.Sprintf("test.selection.rules[%d]", index)
		switch {
		case has(rule, "glob"):
			found = append(found, fmt.Sprintf("`%s.glob` is schema 5's form: in schema 6 a rule names a path set, "+
				"`{\"set\": NAME, \"scope\": S}`, its globs in `paths.sets` (`jst adopt --apply --pin` rewrites a schema-5 file)", where))
		case !has(rule, "set"):
			found = append(found, fmt.Sprintf("`%s.set` is missing: the path set whose paths select the scope", where))
		default:
			if problem := setNameProblem(where+".set", "test.selection", stringAt(rule, "set"), objectOf(config["paths"])); problem != "" {
				found = append(found, problem)
			}
		}
	}
	return found
}

// checkSetProblems are what is wrong with `test.checks`: each CI check names at least one known path
// set, free of `~/` globs (a check is judged by the repository's paths).
func checkSetProblems(config Config) []string {
	var found []string
	checks := objectOf(objectOf(config["test"])["checks"])
	for _, check := range sortedKeys(checks) {
		key := "test.checks." + check
		names := items(checks[check])
		switch {
		case strings.TrimSpace(check) == "":
			found = append(found, "`test.checks` maps an empty check name: write the CI check's name as the host shows it")
		case len(names) == 0:
			found = append(found, fmt.Sprintf("`%s` names no set: list the path sets (`paths.sets`) whose paths the check judges", key))
		default:
			found = append(found, setNamesProblems(key, names, objectOf(config["paths"]))...)
		}
	}
	return found
}

// CheckSets are the path sets `test.checks` maps the CI check to, in the order named, and whether
// the check has an entry.
func (config Config) CheckSets(check string) ([]PathSet, bool) {
	checks := objectOf(objectOf(config["test"])["checks"])
	if !has(checks, check) {
		return nil, false
	}
	sets := config.PathSets()
	var found []PathSet
	for _, name := range textsAt(checks, check) {
		if set, ok := sets[name]; ok {
			found = append(found, set)
		}
	}
	return found, true
}

// CheckNames are the CI checks `test.checks` maps, sorted.
func (config Config) CheckNames() []string {
	return sortedKeys(objectOf(objectOf(config["test"])["checks"]))
}

// guardSetProblems are what is wrong with `guard.rules.<id>.paths` in schema 6: each names a known
// path set, and every glob of it must be one the guard can apply (PatternProblem).
func guardSetProblems(here string, names []any, paths map[string]any) []string {
	var found []string
	for index, raw := range names {
		name, _ := raw.(string)
		where := fmt.Sprintf("%s.paths[%d]", here, index)
		if problem := setNameProblem(where, "", name, paths); problem != "" {
			found = append(found, problem)
			continue
		}
		for globIndex, glob := range textsAt(objectOf(paths["sets"]), name) {
			if problem := PatternProblem(glob); problem != "" {
				found = append(found, fmt.Sprintf("`%s` (%q): `paths.sets.%s[%d]` (%q) %s", where, name, name, globIndex, glob, problem))
			}
		}
	}
	return found
}

// GuardSection is the `guard` section as the guard applies it: in schema 6 each rule's `paths`
// holds the globs of the sets it names, in the order named; below 6 they are as written.
func (config Config) GuardSection() map[string]any {
	section := config.Section("guard")
	if section == nil || !NamesPathSets(config) {
		return section
	}
	rules := objectOf(section["rules"])
	resolved := maps.Clone(section)
	resolvedRules := map[string]any{}
	for id, raw := range rules {
		entry := objectOf(raw)
		if has(entry, "paths") {
			entry = maps.Clone(entry)
			var globs []any
			for _, glob := range config.globsOfSets(textsAt(objectOf(raw), "paths")) {
				globs = append(globs, glob)
			}
			entry["paths"] = globs
		}
		resolvedRules[id] = entry
	}
	if has(section, "rules") {
		resolved["rules"] = resolvedRules
	}
	return resolved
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
