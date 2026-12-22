package config

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// The classes of `paths.classes` (schema 5): what jackstay may do with an ignored file or folder of
// a checkout.
const (
	// PathDisposable is deleted without a word: made again by a tool, or runtime state.
	PathDisposable = "disposable"
	// PathSalvage is moved to `jst trash`, kept and restorable, before a worktree is removed.
	PathSalvage = "salvage"
	// PathKeep keeps the worktree that holds it: nothing is deleted or moved, and the key is named.
	PathKeep = "keep"
)

// pathClassRank orders the classes from the least safe to the safest: a tie between entries goes
// to the safer class.
var pathClassRank = map[string]int{PathDisposable: 1, PathSalvage: 2, PathKeep: 3}

// SalvageLimitMB is the default of `paths.salvage_limit_mb`, and its bounds.
const (
	SalvageLimitMB        = 200
	SalvageLimitMBMinimum = 1
	SalvageLimitMBMaximum = 100000
)

var pathsSection = object("classes", mapOf(str()), "sets", mapOf(texts()),
	"salvage_limit_mb", boundedInteger(SalvageLimitMBMinimum, SalvageLimitMBMaximum, SalvageLimitMB))

// PathClasses are a project's folder classes: `paths.classes` as read, entry by entry.
type PathClasses struct {
	Classes        map[string]string
	SalvageLimitMB int
	// Legacy says the classes are those of a file of schema 4 or below (or of no file):
	// `jackstay:legacy@1`'s, which the guard also applies outside the checkout.
	Legacy bool
}

// PathClasses are the folder classes the configuration gives. A file of schema 5 says them in
// `paths.classes` (with what its `extends` brought in). A file of schema 4 or below has the classes
// of the preset `jackstay:legacy@1`, the lists jackstay held in code before schema 5, and its
// `guard.regenerable` names are disposable too. An entry that cannot be used is left out.
func (config Config) PathClasses() PathClasses {
	section := objectOf(config["paths"])
	schema, _ := numberOf(config["jackstay_schema"])
	if schema < 5 {
		legacy, _ := presetConfig(LegacyPreset)
		section = objectOf(legacy["paths"])
		classes := objectOf(section["classes"])
		for _, raw := range items(objectOf(config["guard"])["regenerable"]) {
			name, _ := raw.(string)
			if name = strings.TrimRight(strings.TrimSpace(name), "/"); RegenerableProblem(name) == "" && !has(classes, name) {
				classes[name] = PathDisposable
			}
		}
		section["classes"] = classes
	}
	found := PathClasses{Classes: map[string]string{}, SalvageLimitMB: boundedValue(section, pathsSection, "salvage_limit_mb"),
		Legacy: schema < 5}
	for entry, raw := range objectOf(section["classes"]) {
		if class, _ := raw.(string); PathClassProblem(entry, class) == "" {
			found.Classes[entry] = class
		}
	}
	return found
}

// ClassesAt are the folder classes of the project around folder, its merged configuration and where
// each value came from. Without a jackstay.json they are those of `jackstay:legacy@1`, as for a file
// of schema 4 or below: an unadopted repository is treated like an old one. A jackstay.json whose
// classes cannot be established (its `extends` cannot be applied, or the file or its `paths`
// section is unusable) gives an error, and no classes: a caller then deletes nothing by class.
func ClassesAt(folder string) (PathClasses, Config, Origins, error) {
	_, file := Find(folder)
	if file == "" {
		return Config{}.PathClasses(), Config{}, nil, nil
	}
	_, loaded, err := Load(folder, []string{"paths"})
	if err != nil {
		return PathClasses{Classes: map[string]string{}}, nil, nil, err
	}
	_, origins, err := ReadResolved(file)
	if err != nil {
		return PathClasses{Classes: map[string]string{}}, nil, nil, err
	}
	return loaded.PathClasses(), loaded, origins, nil
}

// Class is the class of a path written from the project's root with `/`, and the entry that gave
// it: ("", "") when no entry covers the path. When several entries cover it, the most specific
// wins: the one with more parts, a `**` part counting for none (`.omc/state` beats `.omc/**`; a
// name is one part). Between entries as specific, the safer class wins (keep, then salvage, then
// disposable), then the entry that sorts first.
func (classes PathClasses) Class(relative string) (string, string) {
	entries := make([]string, 0, len(classes.Classes))
	for entry := range classes.Classes {
		entries = append(entries, entry)
	}
	slices.Sort(entries)
	bestClass, bestEntry, bestParts := "", "", -1
	relative = strings.Trim(relative, "/")
	for _, entry := range entries {
		// PathClasses left out the entries that cannot be used: no need to judge each again.
		if relative == "" || !matchPathUnchecked(entry, relative) {
			continue
		}
		class, parts := classes.Classes[entry], entryParts(entry)
		if parts > bestParts || parts == bestParts && pathClassRank[class] > pathClassRank[bestClass] {
			bestClass, bestEntry, bestParts = class, entry, parts
		}
	}
	return bestClass, bestEntry
}

// entryParts is how specific an entry is: its parts other than `**`.
func entryParts(entry string) int {
	count := 0
	for _, part := range strings.Split(entry, "/") {
		if part != "**" {
			count++
		}
	}
	return count
}

// MatchPath says whether a `paths.classes` entry covers a path written from the project's root with
// `/`. An entry without `/` is a name: it covers a path one of whose parts it matches, at any depth
// (`node_modules` covers `web/node_modules/x`). An entry with `/` is a glob anchored at the
// project's root, where `*` and `?` stay within one part and `**` stands for zero or more whole
// parts: it covers the path it matches and everything below it (`.omc/state` covers
// `.omc/state/x`). An entry that is not usable (PathEntryProblem) covers nothing.
func MatchPath(entry, relative string) bool {
	relative = strings.Trim(relative, "/")
	return relative != "" && PathEntryProblem(entry) == "" && matchPathUnchecked(entry, relative)
}

// matchParts matches a glob's parts against a path's, `**` taking zero or more whole parts.
func matchParts(pattern, parts []string) bool {
	if len(pattern) == 0 {
		return len(parts) == 0
	}
	if pattern[0] == "**" {
		for skip := 0; skip <= len(parts); skip++ {
			if matchParts(pattern[1:], parts[skip:]) {
				return true
			}
		}
		return false
	}
	if len(parts) == 0 {
		return false
	}
	return matchPart(pattern[0], parts[0]) && matchParts(pattern[1:], parts[1:])
}

var (
	wildcards  = regexp.MustCompile(`\[[^\]]*\]|[*?]`)
	notLetters = regexp.MustCompile(`[^A-Za-z0-9]`)
)

// PathClassProblem says why an entry of `paths.classes` with its class cannot be used, or "": the
// class is not one of the three, the entry is not usable (PathEntryProblem), or the entry is
// disposable and could cover an `.env` file (CoversSecret). Salvage and keep never delete, so they
// may cover a folder that holds one.
func PathClassProblem(entry, class string) string {
	if _, known := pathClassRank[class]; !known {
		return "must be \"disposable\", \"salvage\" or \"keep\""
	}
	if problem := PathEntryProblem(entry); problem != "" {
		return problem
	}
	if class == PathDisposable && CoversSecret(entry) {
		return "could cover an `.env` file, which nothing may delete without a word: name the folder more narrowly, or make it salvage"
	}
	return ""
}

// PathEntryProblem says why a `paths.classes` entry cannot be used, or "": a malformed glob, or one
// that would cover nearly everything.
func PathEntryProblem(entry string) string {
	text := strings.TrimSpace(entry)
	switch {
	case text != entry || text == "":
		return "must be a name or a glob, with no space around it"
	case strings.HasPrefix(text, "/"):
		return "starts with `/`: a glob with `/` is anchored at the project's root already, so write it without the leading `/`"
	case strings.HasSuffix(text, "/"):
		return "ends with `/`: write the folder without it (an entry covers what is below it)"
	}
	if !strings.Contains(text, "/") {
		return namePatternProblem(text)
	}
	if problem := PathGlobProblem(text); problem != "" {
		return problem
	}
	for _, part := range strings.Split(text, "/") {
		if !strings.ContainsAny(part, "*?[") {
			return ""
		}
	}
	return "would cover nearly everything: name at least one folder without a wildcard"
}

// CoversSecret says whether an entry could match an `.env` file itself, at any depth: whether its
// last part, as a glob, matches some name of the family `.env` and `.env.<anything>`, or is `**`.
// The answer is exact: the glob and the family are both small automata, and their product is
// searched (globCanMatchSecret). (Every entry covers what is below what it matches; that is the
// folder's, not a match of the file.)
func CoversSecret(entry string) bool {
	parts := strings.Split(entry, "/")
	last := parts[len(parts)-1]
	return last == "**" || globCanMatchSecret(last)
}

// The family's automaton: `.env` read letter by letter, accepted, then `.` and anything at all.
const (
	secretStart = iota
	secretDot
	secretE
	secretN
	secretEnv     // `.env`: accepted
	secretAnyMore // `.env.` and whatever follows: accepted
	secretDead
)

// secretStep is the family's automaton on one rune.
func secretStep(state int, letter rune) int {
	switch {
	case state == secretAnyMore:
		return secretAnyMore
	case state == secretEnv && letter == '.':
		return secretAnyMore
	case state == secretStart && letter == '.':
		return secretDot
	case state == secretDot && letter == 'e':
		return secretE
	case state == secretE && letter == 'n':
		return secretN
	case state == secretN && letter == 'v':
		return secretEnv
	}
	return secretDead
}

// A globToken is one element of a glob part: a literal rune, `?`, `*`, or a class.
type globToken struct {
	kind    byte // 'l' literal, '?' one rune, '*' any runes, '[' a class
	letter  rune
	ranges  [][2]rune
	negated bool
}

// globTokens reads one part of a glob as path.Match does (`\` escapes, `[^…]` and `[!…]` negate);
// false when it is malformed.
func globTokens(pattern string) ([]globToken, bool) {
	runes := []rune(pattern)
	var tokens []globToken
	for index := 0; index < len(runes); index++ {
		switch letter := runes[index]; letter {
		case '*':
			tokens = append(tokens, globToken{kind: '*'})
		case '?':
			tokens = append(tokens, globToken{kind: '?'})
		case '\\':
			if index++; index >= len(runes) {
				return nil, false
			}
			tokens = append(tokens, globToken{kind: 'l', letter: runes[index]})
		case '[':
			token := globToken{kind: '['}
			index++
			if index < len(runes) && (runes[index] == '^' || runes[index] == '!') {
				token.negated = true
				index++
			}
			for first := true; ; first = false {
				if index >= len(runes) {
					return nil, false
				}
				if runes[index] == ']' && !first {
					break
				}
				low, ok := classRune(runes, &index)
				if !ok {
					return nil, false
				}
				high := low
				if index < len(runes) && runes[index] == '-' && index+1 < len(runes) && runes[index+1] != ']' {
					index++
					if high, ok = classRune(runes, &index); !ok {
						return nil, false
					}
				}
				token.ranges = append(token.ranges, [2]rune{low, high})
			}
			tokens = append(tokens, token)
		default:
			tokens = append(tokens, globToken{kind: 'l', letter: letter})
		}
	}
	return tokens, true
}

// classRune reads one rune of a class, escaped or not, and moves past it.
func classRune(runes []rune, index *int) (rune, bool) {
	if runes[*index] == '\\' {
		*index++
		if *index >= len(runes) {
			return 0, false
		}
	}
	letter := runes[*index]
	*index++
	return letter, true
}

// accepts says whether a token takes one rune (never `/`, which no part holds).
func (token globToken) accepts(letter rune) bool {
	switch token.kind {
	case 'l':
		return token.letter == letter
	case '[':
		inside := false
		for _, bounds := range token.ranges {
			inside = inside || bounds[0] <= letter && letter <= bounds[1]
		}
		return inside != token.negated && letter != '/'
	}
	return letter != '/'
}

// secretLetters are the runes the family's automaton tells apart.
var secretLetters = []rune{'.', 'e', 'n', 'v'}

// other is a rune the token takes that the family's automaton does not tell apart (none: false).
func (token globToken) other() bool {
	switch token.kind {
	case 'l':
		return !slices.Contains(secretLetters, token.letter)
	case '[':
		if token.negated {
			return true // finitely many ranges leave runes beyond them, past `v` and `/` too
		}
		for _, bounds := range token.ranges {
			if bounds[1]-bounds[0] > 5 {
				return true
			}
			for letter := bounds[0]; letter <= bounds[1]; letter++ {
				if !slices.Contains(secretLetters, letter) && letter != '/' {
					return true
				}
			}
		}
		return false
	}
	return true
}

// globCanMatchSecret says whether one glob part matches some name of the `.env` family: a search of
// the product of the glob's tokens and the family's automaton, each rune the automaton tells apart
// tried, and one other rune standing for all the rest. A malformed glob matches nothing.
func globCanMatchSecret(pattern string) bool {
	tokens, ok := globTokens(pattern)
	if !ok {
		return false
	}
	type at struct{ token, state int }
	seen := map[at]bool{}
	var reach func(here at) bool
	reach = func(here at) bool {
		if here.state == secretDead || seen[here] {
			return false
		}
		seen[here] = true
		if here.token == len(tokens) {
			return here.state == secretEnv || here.state == secretAnyMore
		}
		token := tokens[here.token]
		next := here.token + 1
		if token.kind == '*' {
			if reach(at{next, here.state}) {
				return true
			}
			next = here.token // `*` stays after taking a rune
		}
		for _, letter := range secretLetters {
			if token.accepts(letter) && reach(at{next, secretStep(here.state, letter)}) {
				return true
			}
		}
		return token.other() && reach(at{next, secretStep(here.state, 'x')})
	}
	return reach(at{0, secretStart})
}

// namePatternProblem judges a name entry: it must not match nearly every name (the guard's rule
// for its regenerable names).
func namePatternProblem(name string) string {
	if name == "." || name == ".." {
		return "names no folder"
	}
	if _, err := path.Match(name, "x"); err != nil {
		return err.Error()
	}
	letters := notLetters.ReplaceAllString(wildcards.ReplaceAllString(name, ""), "")
	if (strings.HasPrefix(name, "*") && strings.HasSuffix(name, "*")) || len(letters) < 2 {
		return "would match nearly every name"
	}
	for _, probe := range []string{"jst-any-name", "src", "Sources"} {
		if matchPart(name, probe) {
			return "would match nearly every name"
		}
	}
	return ""
}

// matchPart matches one part against one part of a pattern, fnmatch's `[!x]` read as `[^x]`.
func matchPart(pattern, part string) bool {
	matched, err := path.Match(strings.ReplaceAll(pattern, "[!", "[^"), part)
	return err == nil && matched
}

// matchPathUnchecked is MatchPath without judging the entry first.
func matchPathUnchecked(entry, relative string) bool {
	parts := strings.Split(relative, "/")
	if !strings.Contains(entry, "/") {
		for _, part := range parts {
			if matchPart(entry, part) {
				return true
			}
		}
		return false
	}
	pattern := strings.Split(entry, "/")
	for length := 1; length <= len(parts); length++ {
		if matchParts(pattern, parts[:length]) {
			return true
		}
	}
	return false
}

// RegenerableProblem says why a `guard.regenerable` name (schema 4 and below; trimmed of space and a
// trailing `/`) is not applied, or "": it must name one folder, and as a disposable entry it must
// pass PathClassProblem.
func RegenerableProblem(name string) string {
	if strings.Contains(name, "/") {
		return "holds a slash, and one folder name never does"
	}
	return PathClassProblem(name, PathDisposable)
}

// nestedClassProblems refuse a `keep` or `salvage` entry that could match a path at or below a
// `disposable` one, so that a disposable path's subtree is disposable throughout. The judgement is
// on what the patterns can match, not on their text (coversEntry). The reverse, a disposable entry
// inside a salvage or keep one (`.omc/state` in `.omc/**`), is fine.
func nestedClassProblems(classes map[string]any) []string {
	var found []string
	for _, inner := range sortedKeys(classes) {
		if class, _ := classes[inner].(string); class != PathSalvage && class != PathKeep {
			continue
		}
		for _, outer := range sortedKeys(classes) {
			if class, _ := classes[outer].(string); class != PathDisposable || outer == inner || PathEntryProblem(outer) != "" {
				continue
			}
			if coversEntry(outer, inner) {
				found = append(found, fmt.Sprintf("`paths.classes` entry %q (%q) can match a path at or below the disposable entry %q: a disposable path is disposable throughout; drop one of them, or name the disposable folders beside it",
					inner, classes[inner], outer))
				break
			}
		}
	}
	return found
}

// PresetBeside holds a preset's classes against the classes a file gives itself: clashes are the
// preset's entries the check would refuse beside one of own (nestedClassProblems), sorted, and rest
// the preset's other entries that own does not say already, by the same entry or by a disposable
// one that covers it.
func PresetBeside(name string, own map[string]string) (clashes []string, rest map[string]string, err error) {
	loaded, err := presetConfig(strings.TrimPrefix(name, PresetPrefix))
	if err != nil {
		return nil, nil, err
	}
	rest = map[string]string{}
	classes := objectOf(objectOf(loaded["paths"])["classes"])
	for _, entry := range sortedKeys(classes) {
		class, _ := classes[entry].(string)
		if _, said := own[entry]; said {
			continue // the file's own class replaces the preset's
		}
		clash, covered := false, false
		for other, otherClass := range own {
			if PathClassProblem(other, otherClass) != "" {
				continue
			}
			switch {
			case otherClass == PathDisposable && class != PathDisposable:
				clash = clash || coversEntry(other, entry)
			case otherClass != PathDisposable && class == PathDisposable:
				clash = clash || coversEntry(entry, other)
			case otherClass == PathDisposable && !strings.ContainsAny(entry, "*?["):
				covered = covered || matchPathUnchecked(other, entry)
			}
		}
		switch {
		case clash:
			clashes = append(clashes, entry)
		case !covered:
			rest[entry] = class
		}
	}
	return clashes, rest, nil
}

// coversEntry says whether a protected entry (keep or salvage) can match a path at or below a
// disposable entry. A disposable name (no `/`) can hold anything: a protected name always can be
// below it, and an anchored one can when a part before its last is `**`, or any part (a last `**`
// aside) can match the name. A disposable glob with `/` covers an entry whose leading parts it
// matches.
func coversEntry(outer, inner string) bool {
	if strings.Contains(outer, "/") {
		return matchPathUnchecked(outer, inner)
	}
	if !strings.Contains(inner, "/") {
		return true
	}
	parts := strings.Split(inner, "/")
	for index, part := range parts {
		last := index == len(parts)-1
		if part == "**" {
			if !last {
				return true
			}
			continue
		}
		if partCanMatch(part, outer) {
			return true
		}
	}
	return false
}

// partCanMatch says whether a part of a pattern can match some name a name pattern matches: a
// wildcard part may, when the name is a glob; otherwise each is matched against the other.
func partCanMatch(part, name string) bool {
	if strings.ContainsAny(name, "*?[") {
		return strings.ContainsAny(part, "*?[") || matchPart(name, part)
	}
	return matchPart(part, name)
}

// Uniform says whether everything below a folder (written from the project's root with `/`) has the
// folder's own class: no entry of another class could cover a path inside it more specifically. A
// caller that walks a folder's files needs to look inside only a folder that is not uniform.
func (classes PathClasses) Uniform(folder string) bool {
	folder = strings.Trim(folder, "/")
	own, _ := classes.Class(folder)
	parts := strings.Split(folder, "/")
	for entry, class := range classes.Classes {
		// An entry that covers the folder itself lost to the folder's own there, and covers what
		// is below no more specifically: it loses there too.
		if class == own || matchPathUnchecked(entry, folder) {
			continue
		}
		if !strings.Contains(entry, "/") || extendsBelow(strings.Split(entry, "/"), parts) {
			return false
		}
	}
	return true
}

// extendsBelow says whether a glob's parts could match a path strictly below the path of parts.
func extendsBelow(pattern, parts []string) bool {
	switch {
	case len(pattern) == 0:
		return false // it covers the folder itself, as it covers what is below it
	case pattern[0] == "**":
		return true
	case len(parts) == 0:
		return true
	}
	return matchPart(pattern[0], parts[0]) && extendsBelow(pattern[1:], parts[1:])
}

// ClassOrigin says where a `paths.classes` entry of the configuration came from, for a message: the
// origin of `paths.classes.ENTRY` in a file of schema 5 (`jackstay:NAME`, a local file, or
// `jackstay.json`); in a file of schema 4 or below, `jackstay:legacy@1` or `guard.regenerable`.
func (config Config) ClassOrigin(entry string, origins Origins) string {
	if schema, _ := numberOf(config["jackstay_schema"]); schema < 5 {
		legacy, _ := presetConfig(LegacyPreset)
		if has(objectOf(objectOf(legacy["paths"])["classes"]), entry) {
			return PresetPrefix + LegacyPreset
		}
		return "guard.regenerable"
	}
	if origin := origins["paths.classes."+entry]; origin != "" {
		return origin
	}
	return Name
}
