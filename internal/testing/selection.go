package scopes

import (
	"fmt"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/config"
)

// selectionMatch is a rule that matched: its name (a path set's in schema 6, its glob below), its
// scope and the paths it matched.
type selectionMatch struct {
	name  string
	scope string
	paths []string
}

type selectionResult struct {
	scope     string
	base      string
	matches   []selectionMatch
	unmatched []string
}

func selectionRange(word string) (string, string, error) {
	base, revision, found := strings.Cut(word, "..")
	if !found || base == "" || revision == "" || strings.Contains(revision, "..") || strings.HasPrefix(revision, ".") {
		return "", "", refused("range must be BASE..REV (two commit refs)")
	}
	return base, revision, nil
}

// selectionProblems checks a total, unambiguous ordering. A linear order cannot contain a cycle. Its
// last entry is the top scope (config.TopScope), whatever its name.
func selectionProblems(section map[string]any) []string {
	raw, present := section["selection"]
	if !present {
		return nil
	}
	selection := objectOf(raw)
	order := textsOf(selection["order"])
	rules := items(selection["rules"])
	scopes := objectOf(section["scopes"])
	var problems []string
	if len(order) == 0 {
		problems = append(problems, "`test.selection.order` needs at least one scope (least to most strict; the last is the top)")
	}
	seen := map[string]bool{}
	for _, name := range order {
		if seen[name] {
			problems = append(problems, fmt.Sprintf("`test.selection.order` repeats `%s`; strictness would be ambiguous", name))
		}
		seen[name] = true
		if !has(scopes, name) {
			problems = append(problems, fmt.Sprintf("`test.selection.order` names undeclared scope `%s`", name))
		}
		switch {
		case name == "focused":
			problems = append(problems, "`test.selection.order` cannot use `focused`: it needs test names")
		case textOf(objectOf(scopes[name])["selector"]) != "":
			problems = append(problems, fmt.Sprintf("`test.selection.order` cannot use `%s`: it needs a test ID", name))
		}
	}
	if len(rules) == 0 {
		problems = append(problems, "`test.selection.rules` needs at least one path rule")
	}
	for index, rawRule := range rules {
		rule := objectOf(rawRule)
		// A schema-6 rule names a path set, which config judges against `paths.sets`.
		pattern, name := textOf(rule["glob"]), textOf(rule["scope"])
		if problem := config.PathGlobProblem(pattern); problem != "" && !has(rule, "set") {
			problems = append(problems, fmt.Sprintf("`test.selection.rules[%d].glob`: %s", index, problem))
		}
		if !seen[name] {
			problems = append(problems, fmt.Sprintf("`test.selection.rules[%d].scope` names `%s` outside `test.selection.order`", index, name))
		}
	}
	return problems
}

func (proj *project) selectScope() (selectionResult, error) {
	selection := objectOf(proj.section["selection"])
	if selection == nil {
		return selectionResult{}, refused("`jst test auto` needs `test.selection` in jackstay.json")
	}
	base := proj.options.base
	if base == "" {
		defaultRef, err := proj.git(proj.ctx, proj.root, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
		if err != nil {
			return selectionResult{}, refused("no known default ref; use `--base REF` for `jst test auto`")
		}
		base = strings.TrimSpace(string(defaultRef))
	}
	if strings.HasPrefix(base, "-") || strings.Contains(base, "..") {
		return selectionResult{}, refused("--base must name one commit, without a range or option prefix")
	}
	resolved, err := proj.git(proj.ctx, proj.root, "rev-parse", "--verify", base+"^{commit}")
	if err != nil {
		return selectionResult{}, refused("base `" + base + "` is not a commit")
	}
	commit := strings.TrimSpace(string(resolved))
	status, err := proj.git(proj.ctx, proj.root, "diff", "--name-status", "-z", "--find-renames", commit+"...HEAD", "--")
	if err != nil {
		return selectionResult{}, refused("cannot compare base `" + base + "` with HEAD: " + err.Error())
	}
	paths, err := changedPaths(status)
	if err != nil {
		return selectionResult{}, refused("cannot read changed paths: " + err.Error())
	}
	if proj.options.commit == "" {
		// The run uses the working tree, so its uncommitted and untracked paths count too.
		porcelain, err := proj.git(proj.ctx, proj.root, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames")
		if err != nil {
			return selectionResult{}, refused("cannot read uncommitted paths: " + err.Error())
		}
		uncommitted, err := statusPaths(porcelain)
		if err != nil {
			return selectionResult{}, refused("cannot read uncommitted paths: " + err.Error())
		}
		for _, file := range uncommitted {
			if !slices.Contains(paths, file) {
				paths = append(paths, file)
			}
		}
	}
	result := choose(proj.loaded, paths)
	result.base = base
	return result, nil
}

// SelectedScope is the scope `jst test auto` selects for paths (written from the project's top) by
// the `test.selection` of loaded: the strictest scope a rule matches, or the top scope
// (config.TopScope) when a path matches no rule or there is no path. Without `test.selection`
// every path is unmatched, so it is the top scope.
func SelectedScope(loaded config.Config, paths []string) string {
	return choose(loaded, paths).scope
}

// CompositeDeps are the nodes a composite scope or step of a `test` section (one with no `run`,
// such as `gate`) is made of, in order; none for a node that runs a command or is not declared.
func CompositeDeps(section map[string]any, name string) []string {
	if _, entry := find(section, name); entry != nil && isComposite(entry) {
		return depsOf(entry)
	}
	return nil
}

// choose is the selection for paths: the scope, the rules that matched and the unmatched paths.
func choose(loaded config.Config, paths []string) selectionResult {
	test := loaded.Section("test")
	top := config.TopScope(test)
	result := selectionResult{scope: top}
	order := textsOf(objectOf(test["selection"])["order"])
	chosenRank := -1
	for _, rule := range loaded.SelectionRules() {
		matched := selectionMatch{name: rule.Name, scope: rule.Scope}
		for _, file := range paths {
			if rule.Matches(file) {
				matched.paths = append(matched.paths, file)
			}
		}
		if len(matched.paths) > 0 {
			result.matches = append(result.matches, matched)
			rank := slices.Index(order, matched.scope)
			if rank > chosenRank {
				result.scope, chosenRank = matched.scope, rank
			}
		}
	}
	for _, file := range paths {
		matched := false
		for _, rule := range result.matches {
			if slices.Contains(rule.paths, file) {
				matched = true
				break
			}
		}
		if !matched {
			result.unmatched = append(result.unmatched, file)
		}
	}
	if len(paths) == 0 || len(result.unmatched) > 0 {
		result.scope = top
	}
	return result
}

// changedPaths reads Git's -z name-status stream, including both paths of copies and renames.
func changedPaths(status []byte) ([]string, error) {
	if len(status) == 0 {
		return nil, nil
	}
	if status[len(status)-1] != 0 {
		return nil, fmt.Errorf("incomplete NUL-delimited Git status")
	}
	fields := strings.Split(string(status[:len(status)-1]), "\x00")
	var paths []string
	for index := 0; index < len(fields); {
		change := fields[index]
		index++
		count := 1
		if strings.HasPrefix(change, "R") || strings.HasPrefix(change, "C") {
			count = 2
		}
		if change == "" || index+count > len(fields) {
			return nil, fmt.Errorf("incomplete Git name-status entry")
		}
		for _, file := range fields[index : index+count] {
			if file == "" {
				return nil, fmt.Errorf("empty path in Git name-status entry")
			}
			paths = append(paths, file)
		}
		index += count
	}
	return paths, nil
}

// statusPaths reads `git status --porcelain=v1 -z --no-renames`: one "XY path" entry per path.
func statusPaths(status []byte) ([]string, error) {
	if len(status) == 0 {
		return nil, nil
	}
	if status[len(status)-1] != 0 {
		return nil, fmt.Errorf("incomplete NUL-delimited Git status")
	}
	var paths []string
	for _, entry := range strings.Split(string(status[:len(status)-1]), "\x00") {
		if len(entry) < 4 || entry[2] != ' ' {
			return nil, fmt.Errorf("unexpected Git status entry %q", entry)
		}
		paths = append(paths, entry[3:])
	}
	return paths, nil
}

func (proj *project) printSelection(choice selectionResult) {
	fmt.Fprintf(proj.stdout, "selection: scope=%s base=%s\n", choice.scope, choice.base)
	for _, rule := range choice.matches {
		fmt.Fprintf(proj.stdout, "  rule: %s -> %s (%s)\n", rule.name, rule.scope, joinComma(rule.paths))
	}
	top := config.TopScope(proj.section)
	for _, file := range choice.unmatched {
		fmt.Fprintf(proj.stdout, "  unmatched: %s -> %s\n", file, top)
	}
	if len(choice.matches) == 0 && len(choice.unmatched) == 0 {
		fmt.Fprintf(proj.stdout, "  no changed path -> %s\n", top)
	}
	if when := textOf(objectOf(objectOf(proj.section["scopes"])[choice.scope])["when"]); when != "" {
		fmt.Fprintf(proj.stdout, "  when: %s\n", when)
	}
}
