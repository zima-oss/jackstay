package config

import (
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

var pathsSection = object("classes", mapOf(str()),
	"salvage_limit_mb", boundedInteger(SalvageLimitMBMinimum, SalvageLimitMBMaximum, SalvageLimitMB))

// PathClasses are a project's folder classes: `paths.classes` as read, entry by entry.
type PathClasses struct {
	Classes        map[string]string
	SalvageLimitMB int
}

// PathClasses are the folder classes the configuration gives. A file of schema 5 says them in
// `paths.classes` (with what its `extends` brought in). A file of schema 4 or below has the classes
// of the preset `jackstay:legacy@1`, the lists jackstay held in code before schema 5, and its
// `guard.regenerable` names are disposable too. An entry that cannot be used is left out.
func (config Config) PathClasses() PathClasses {
	section := objectOf(config["paths"])
	if schema, _ := numberOf(config["jackstay_schema"]); schema < 5 {
		legacy, _ := presetConfig(LegacyPreset)
		section = objectOf(legacy["paths"])
		classes := objectOf(section["classes"])
		for _, raw := range items(objectOf(config["guard"])["regenerable"]) {
			if name, ok := raw.(string); ok && !strings.Contains(name, "/") && !has(classes, name) {
				classes[name] = PathDisposable
			}
		}
		section["classes"] = classes
	}
	found := PathClasses{Classes: map[string]string{}, SalvageLimitMB: boundedValue(section, pathsSection, "salvage_limit_mb")}
	for entry, raw := range objectOf(section["classes"]) {
		if class, _ := raw.(string); PathClassProblem(entry, class) == "" {
			found.Classes[entry] = class
		}
	}
	return found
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
	for _, entry := range entries {
		if !MatchPath(entry, relative) {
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
	matched, _ := path.Match(pattern[0], parts[0])
	return matched && matchParts(pattern[1:], parts[1:])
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

// secretNames are names of a project's secrets: `.env` and its variants.
var secretNames = []string{".env", ".env.local", ".env.production", ".env.staging", ".env.test", ".env.a.b"}

// CoversSecret says whether an entry could match an `.env` file (`.env`, `.env.*`) itself, at any
// depth: a name that matches such a name, or a glob whose last part does or is `**`. (Every entry
// covers what is below what it matches; that is the folder's, not a match of the file.)
func CoversSecret(entry string) bool {
	parts := strings.Split(entry, "/")
	last := parts[len(parts)-1]
	if last == "**" {
		return true
	}
	for _, name := range secretNames {
		if matched, _ := path.Match(last, name); matched {
			return true
		}
	}
	return false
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
		if matched, _ := path.Match(name, probe); matched {
			return "would match nearly every name"
		}
	}
	return ""
}

// matchPathUnchecked is MatchPath without judging the entry first.
func matchPathUnchecked(entry, relative string) bool {
	parts := strings.Split(relative, "/")
	if !strings.Contains(entry, "/") {
		for _, part := range parts {
			if matched, _ := path.Match(entry, part); matched {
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
