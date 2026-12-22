package adopt

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/zima-oss/jackstay/internal/adopt/jsondoc"
	"github.com/zima-oss/jackstay/internal/adopt/profile"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/install"
)

// readsSchema6 says jackstay `release` (X.Y.Z, a leading v allowed) reads "jackstay_schema": 6. The
// schema-6 step compares a version with config.Schema6Release only here, for this binary and for
// the pin alike; a release candidate counts as its release (install.CompareCore).
func readsSchema6(release string) bool {
	return install.CompareCore(strings.TrimPrefix(release, "v"), config.Schema6Release) >= 0
}

// targetsSchema6 says the prospective file will have schema 6: this jackstay writes it, the file is
// below 6 and outside the upgrade's pin-only step, and either the file or the profile's defaults
// bring a key that needs 6, or the pin reads 6 and the file is new or `--pin` moves the pin.
func (planner *planner) targetsSchema6(original *jsondoc.Object, chosen *profile.Profile) bool {
	if !schemaBelow(original, 6) || !readsSchema6(planner.options.Version) || planner.pinStep(original) {
		return false
	}
	keys := config.Schema6Keys(config.Config(jsondoc.ToPlain(original).(map[string]any)))
	if chosen != nil {
		keys = append(keys, config.Schema6Keys(config.Config(chosen.Defaults))...)
	}
	if len(keys) > 0 {
		return true
	}
	pin := textOf(planner.was("adopt.pin"))
	if planner.options.Pin {
		pin = "v" + planner.options.Version
	}
	return (pin == "" || readsSchema6(pin)) && (!planner.existed || planner.options.Pin)
}

// toSchema6 moves the prospective file to schema 6 when the plan targets it (after toSchema5, which
// brings a file below 5 there first). A schema-5 file that stays at 5 while its pin reads 6 is told
// how to move it. Moving, the file loses its entries for guard rules schema 6 dropped, and its path
// globs move into named path sets (toPathSets).
func (planner *planner) toSchema6(original *jsondoc.Object) error {
	if !schemaBelow(original, 6) || !readsSchema6(planner.options.Version) || planner.pinStep(original) {
		return nil
	}
	if planner.target >= 6 {
		if schemaBelow(planner.document, 6) {
			planner.document.Set("jackstay_schema", json.Number("6"))
		}
		planner.dropRemovedGuardRules()
		return planner.toPathSets(original)
	}
	pin := textOf(planner.eff("adopt.pin"))
	if planner.existed && !schemaBelow(planner.document, 5) && schemaBelow(planner.document, 6) && (pin == "" || readsSchema6(pin)) {
		planner.noteOnce("jackstay.json is schema 5: jackstay " + config.Schema6Release + " reads schema 6; " +
			"`jst adopt --apply --pin` moves it (docs/guide/upgrading.md)")
	}
	return nil
}

// dropRemovedGuardRules takes the entries of guard rules schema 6 dropped (config.RemovedGuardRules)
// out of the file, and says so; an object left empty goes too.
func (planner *planner) dropRemovedGuardRules() {
	for _, id := range config.RemovedGuardRules {
		rules := objectAt(planner.document, "guard", "rules")
		if rules == nil {
			return
		}
		if _, present := rules.Get(id); !present {
			continue
		}
		guard := planner.document.Object("guard")
		if rules = withoutKey(rules, id); len(rules.Keys()) > 0 {
			guard.Set("rules", rules)
		} else {
			guard = withoutKey(guard, "rules")
		}
		if len(guard.Keys()) > 0 {
			planner.document.Set("guard", guard)
		} else {
			planner.document = withoutKey(planner.document, "guard")
		}
		planner.noteOnce(fmt.Sprintf("jackstay %s removed the guard rule `%s`: moving to schema 6 drops guard.rules.%s",
			config.Schema6Release, id, id))
	}
}

// withoutRemovedGuardRules are a profile's defaults without entries for guard rules schema 6 dropped,
// which a file at 6 would be refused for; an object left empty goes too. The profile's own objects
// are not changed.
func withoutRemovedGuardRules(defaults map[string]any) map[string]any {
	guard, _ := defaults["guard"].(map[string]any)
	rules, _ := guard["rules"].(map[string]any)
	if !slices.ContainsFunc(config.RemovedGuardRules, func(id string) bool { _, present := rules[id]; return present }) {
		return defaults
	}
	kept, keptGuard, keptRules := maps.Clone(defaults), maps.Clone(guard), maps.Clone(rules)
	for _, id := range config.RemovedGuardRules {
		delete(keptRules, id)
	}
	if keptGuard["rules"] = keptRules; len(keptRules) == 0 {
		delete(keptGuard, "rules")
	}
	if kept["guard"] = keptGuard; len(keptGuard) == 0 {
		delete(kept, "guard")
	}
	return kept
}

// The sets the schema-6 rewrite names: one per selection scope, the person's paths, one per guard rule.
const (
	scopeSetPrefix = "scope-"
	humanSet       = "human"
	guardSetPrefix = "guard-"
)

// toPathSets rewrites the path globs of the file this plan moves to schema 6 into named path sets
// (docs/guide/upgrading.md): test.selection's glob rules grouped by scope, a set `scope-S` per scope
// holding its globs in their order and one rule `{"set": "scope-S", "scope": S}` per scope at its
// first rule; land.human_paths' globs into the set `human`; guard.rules.ID.paths' globs into
// `guard-ID`. A path is matched by a scope's set exactly when one of its globs matches it, so what
// each key judges is unchanged. An entry of those two lists is a glob when the project's own file
// (below schema 6) lists it, or when no set has its name; any other entry (a profile's reference to
// a set it brings) stays a set's name. So it runs on the whole plan, a profile's land defaults
// included, and again without change. A generated name that a set of other globs already has
// refuses the plan; a set of the same globs is used, and written into the file when only a layer
// below has it.
func (planner *planner) toPathSets(original *jsondoc.Object) error {
	if err := planner.effective(); err != nil {
		return err
	}
	existing := map[string][]string{}
	if raw, present := planner.eff("paths.sets"); present {
		sets, _ := raw.(map[string]any)
		for name, globs := range sets {
			values, _ := globs.([]any)
			existing[name] = []string{}
			for _, value := range values {
				existing[name] = append(existing[name], fmt.Sprint(value))
			}
		}
	}
	planned := map[string][]string{}
	var added []string
	// claim gives globs the set name, or says why it cannot; what claims it names it in the error.
	claim := func(name, what string, globs []string) error {
		if set, there := existing[name]; there {
			if !slices.Equal(set, globs) {
				return &UsageError{fmt.Sprintf("moving jackstay.json to schema 6, %s would become the path set `%s` (%s), "+
					"and `paths.sets.%s` holds other globs (%s): rename that set, then run jst adopt again",
					what, name, jsonList(globs), name, jsonList(set))}
			}
			if !planner.ownsSet(name) {
				planned[name] = globs // a layer below has it: the file names it, so the file holds it too
				added = append(added, name)
			}
			return nil
		}
		if earlier, there := planned[name]; there {
			if !slices.Equal(earlier, globs) {
				return &UsageError{fmt.Sprintf("moving jackstay.json to schema 6, %s would become the path set `%s` (%s), "+
					"which another rewritten list already names (%s): rename a scope, then run jst adopt again",
					what, name, jsonList(globs), jsonList(earlier))}
			}
			return nil
		}
		planned[name] = globs
		added = append(added, name)
		return nil
	}
	// rewriteList moves the globs of a list of set names into the set name, keeping the entries that
	// name sets; the set takes the place of the first glob.
	rewriteList := func(object *jsondoc.Object, key, name, what string, legacy []string) error {
		entries := textsIn(object, key)
		var globs []string
		var kept []any
		for _, entry := range entries {
			if _, isSet := existing[entry]; isSet && !slices.Contains(legacy, entry) {
				kept = append(kept, entry)
				continue
			}
			if len(globs) == 0 {
				kept = append(kept, name)
			}
			if !slices.Contains(globs, entry) {
				globs = append(globs, entry)
			}
		}
		if len(globs) == 0 {
			return nil
		}
		if err := claim(name, what, globs); err != nil {
			return err
		}
		object.Set(key, kept)
		return nil
	}
	document := planner.document
	if selection := objectAt(document, "test", "selection"); selection != nil {
		raw, _ := selection.Get("rules")
		rules, _ := raw.([]any)
		// A glob rule's place goes to its scope's set rule, at the scope's first rule; any other
		// rule stays where it is.
		var rewritten []any
		var scopes []string
		globsOf := map[string][]string{}
		for _, each := range rules {
			rule, _ := each.(*jsondoc.Object)
			glob, hasGlob := any(nil), false
			if rule != nil {
				glob, hasGlob = rule.Get("glob")
			}
			if !hasGlob {
				rewritten = append(rewritten, each)
				continue
			}
			scopeValue, _ := rule.Get("scope")
			scope := fmt.Sprint(scopeValue)
			if !slices.Contains(scopes, scope) {
				scopes = append(scopes, scope)
				setRule := jsondoc.NewObject()
				setRule.Set("set", scopeSetPrefix+setNamePart(scope))
				setRule.Set("scope", scope)
				rewritten = append(rewritten, setRule)
			}
			if text := fmt.Sprint(glob); !slices.Contains(globsOf[scope], text) {
				globsOf[scope] = append(globsOf[scope], text)
			}
		}
		for _, scope := range scopes {
			if err := claim(scopeSetPrefix+setNamePart(scope), fmt.Sprintf("the globs test.selection maps to scope `%s`", scope),
				globsOf[scope]); err != nil {
				return err
			}
		}
		if len(scopes) > 0 {
			selection.Set("rules", rewritten)
		}
	}
	if land := objectAt(document, "land"); land != nil {
		if err := rewriteList(land, "human_paths", humanSet, "land.human_paths", textsIn(objectAt(original, "land"), "human_paths")); err != nil {
			return err
		}
	}
	if rules := objectAt(document, "guard", "rules"); rules != nil {
		ids := rules.Keys()
		slices.Sort(ids)
		for _, id := range ids {
			legacy := textsIn(objectAt(original, "guard", "rules", id), "paths")
			if err := rewriteList(rules.Object(id), "paths", guardSetPrefix+setNamePart(id), "guard.rules."+id+".paths", legacy); err != nil {
				return err
			}
		}
	}
	if len(added) == 0 {
		return nil
	}
	for _, name := range added {
		planner.writeSet(name, planned[name])
	}
	planner.noteOnce("schema 6 names path sets: the path globs of test.selection, land.human_paths and guard.rules.ID.paths " +
		"move into paths.sets (" + strings.Join(added, ", ") + "), and those keys name the sets")
	return planner.effective()
}

// writeSet writes the set name into the file's own paths.sets, after the sets it has.
func (planner *planner) writeSet(name string, globs []string) {
	paths := planner.document.Object("paths")
	if paths == nil {
		paths = jsondoc.NewObject()
		planner.document.Set("paths", paths)
	}
	sets := paths.Object("sets")
	if sets == nil {
		sets = jsondoc.NewObject()
		paths.Set("sets", sets)
	}
	listed := make([]any, 0, len(globs))
	for _, glob := range globs {
		listed = append(listed, glob)
	}
	sets.Set(name, listed)
}

// ownsSet says whether the file's own paths.sets has the set name.
func (planner *planner) ownsSet(name string) bool {
	sets := objectAt(planner.document, "paths", "sets")
	if sets == nil {
		return false
	}
	_, present := sets.Get(name)
	return present
}

// setNamePart is a scope's or a rule's name in the syntax of a path set's name: lowercase letters,
// digits and `-`, anything else written `-`.
func setNamePart(name string) string {
	return strings.Map(func(character rune) rune {
		switch {
		case character >= 'a' && character <= 'z', character >= '0' && character <= '9', character == '-':
			return character
		case character >= 'A' && character <= 'Z':
			return character - 'A' + 'a'
		}
		return '-'
	}, name)
}

// objectAt is the object at a path of keys, or nil when a step is not an object.
func objectAt(object *jsondoc.Object, keys ...string) *jsondoc.Object {
	for _, key := range keys {
		if object == nil {
			return nil
		}
		object = object.Object(key)
	}
	return object
}

// textsIn are the strings of a list at key of an object (nil object: none).
func textsIn(object *jsondoc.Object, key string) []string {
	if object == nil {
		return nil
	}
	raw, _ := object.Get(key)
	values, _ := raw.([]any)
	var texts []string
	for _, value := range values {
		if text, ok := value.(string); ok {
			texts = append(texts, text)
		}
	}
	return texts
}
