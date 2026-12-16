package config

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// The classes of `paths` (schema 5): what jackstay may do with an ignored file or folder of a
// checkout.
const (
	// PathDisposable is deleted without a word: made again by a tool, or runtime state.
	PathDisposable = "disposable"
	// PathSalvage is moved to `jst trash`, kept and restorable, before a worktree is removed.
	PathSalvage = "salvage"
)

// SalvageLimitMB is the default of `paths.salvage_limit_mb`, and its bounds.
const (
	SalvageLimitMB        = 200
	SalvageLimitMBMinimum = 1
	SalvageLimitMBMaximum = 100000
)

var pathsSection = object("disposable", texts(), "salvage", texts(),
	"salvage_limit_mb", boundedInteger(SalvageLimitMBMinimum, SalvageLimitMBMaximum, SalvageLimitMB))

// PathClasses are a project's folder classes: the `paths` section as read.
type PathClasses struct {
	Disposable, Salvage []string
	SalvageLimitMB      int
}

// PathClasses are the folder classes the configuration gives. A file of schema 5 says them in
// `paths` (with what its `extends` brought in). A file of schema 4 or below has no `paths`: it has
// the classes of the preset `jackstay:legacy@1`, the lists jackstay held in code before schema 5,
// and its `guard.regenerable` names are disposable too.
func (config Config) PathClasses() PathClasses {
	section := objectOf(config["paths"])
	if schema, _ := numberOf(config["jackstay_schema"]); schema < 5 {
		legacy, _ := presetConfig(LegacyPreset)
		section = objectOf(legacy["paths"])
		section["disposable"] = append(slices.Clone(items(section["disposable"])),
			items(objectOf(config["guard"])["regenerable"])...)
	}
	classes := PathClasses{SalvageLimitMB: boundedValue(section, pathsSection, "salvage_limit_mb")}
	for _, raw := range items(section["disposable"]) {
		if entry, ok := raw.(string); ok && PathEntryProblem(entry) == "" && !slices.Contains(classes.Disposable, entry) {
			classes.Disposable = append(classes.Disposable, entry)
		}
	}
	for _, raw := range items(section["salvage"]) {
		if entry, ok := raw.(string); ok && PathEntryProblem(entry) == "" {
			classes.Salvage = append(classes.Salvage, entry)
		}
	}
	return classes
}

// Class is the class of a path written from the project's root with `/`: PathDisposable,
// PathSalvage, or "" when no entry covers it. Where both classes cover a path, disposable wins, so
// a project can salvage a folder (`.omc/**`) and still let the runtime state inside it go
// (`.omc/state`).
func (classes PathClasses) Class(relative string) string {
	for _, entry := range classes.Disposable {
		if MatchPath(entry, relative) {
			return PathDisposable
		}
	}
	for _, entry := range classes.Salvage {
		if MatchPath(entry, relative) {
			return PathSalvage
		}
	}
	return ""
}

// MatchPath says whether a `paths` entry covers a path written from the project's root with `/`.
// An entry without `/` is a name: it covers a path one of whose parts it matches, at any depth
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

// secretProbes are paths no `paths` entry may cover: a project's secrets.
var secretProbes = []string{".env", ".env.local", "config/.env", "app/.env.production"}

// PathEntryProblem says why a `paths` entry cannot be used, or "": a malformed glob, one that would
// cover nearly everything, or one that would cover an `.env` file.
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
		if problem := namePatternProblem(text); problem != "" {
			return problem
		}
	} else {
		if problem := PathGlobProblem(text); problem != "" {
			return problem
		}
		literal := false
		for _, part := range strings.Split(text, "/") {
			literal = literal || !strings.ContainsAny(part, "*?[")
		}
		if !literal {
			return "would cover nearly everything: name at least one folder without a wildcard"
		}
	}
	for _, probe := range secretProbes {
		if matchPathUnchecked(text, probe) {
			return "would cover an `.env` file"
		}
	}
	return ""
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

// matchPathUnchecked is MatchPath without judging the entry first (PathEntryProblem's probes).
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
